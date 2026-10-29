<#
.SYNOPSIS
    本地统一验证入口，分四档：Quick / FrontendOnly / Full / Race。

.DESCRIPTION
    不带参数等价于 -Full。四档的定位：

      -Quick         改完代码就跑：gofmt、go mod verify、go vet、go test -short。目标 20 秒内。
      -FrontendOnly  只改 Vue/TS 时跑：npm run build（含 vue-tsc 类型检查）+ vitest 单元测试。
      -Full          提交前与发布前跑：前端构建与单元测试、Go 全套检查与完整测试、E2E、git diff --check。
      -Race          改了传输/应用/续传/多路径核心时跑：CGO_ENABLED=1 go test -race 只扫核心包。

    需要真实 WebView2 或联网的测试仍由 -Integration 显式开启；-SkipE2E 可跳过 Playwright。
    每一档都会打印各阶段耗时，便于确认 -Quick 仍然够快。

.EXAMPLE
    .\scripts\verify.ps1 -Quick
    .\scripts\verify.ps1 -FrontendOnly
    .\scripts\verify.ps1
    .\scripts\verify.ps1 -Race
    .\scripts\verify.ps1 -Integration
#>
[CmdletBinding()]
param(
    [switch]$Quick,
    [switch]$FrontendOnly,
    [switch]$Full,
    [switch]$Race,
    [switch]$Integration,
    [switch]$SkipFrontend,
    [switch]$SkipE2E
)

$ErrorActionPreference = 'Stop'
# 重定向到文件时（CI、批处理日志）默认用控制台编码，中文会变成乱码；统一成 UTF-8。
try { [Console]::OutputEncoding = [Text.Encoding]::UTF8 } catch { }
$startedAt = Get-Date
$repo = Split-Path -Parent $PSScriptRoot
$rewrite = Join-Path $repo 'rewrite'
$frontend = Join-Path $rewrite 'frontend'

# 档位互斥：四档只能选一个。
$chosen = @()
if ($Quick) { $chosen += 'Quick' }
if ($FrontendOnly) { $chosen += 'FrontendOnly' }
if ($Race) { $chosen += 'Race' }
if ($Full) { $chosen += 'Full' }
if ($chosen.Count -gt 1) { throw ('档位互斥，只能选一个：' + ($chosen -join ' / ')) }
$tier = if ($chosen.Count -eq 1) { $chosen[0] } else { 'Full' }
if ($SkipFrontend -and $tier -eq 'FrontendOnly') { throw '-FrontendOnly 不能与 -SkipFrontend 同时使用' }
Write-Host ('==> 档位：' + $tier) -ForegroundColor Magenta

function Resolve-Tool {
    param([string]$Name, [string]$Override)
    if ($Override) {
        if (-not (Test-Path -LiteralPath $Override)) {
            throw "找不到 $Name：$Override"
        }
        return (Resolve-Path -LiteralPath $Override).Path
    }
    $command = Get-Command $Name -ErrorAction SilentlyContinue
    if ($command) {
        return $command.Source
    }
    return $null
}

$stageTimes = [ordered]@{}
function Invoke-Stage {
    param([string]$Name, [scriptblock]$Command)
    $stageStart = Get-Date
    Write-Host ('==> ' + $Name) -ForegroundColor Cyan
    & $Command
    if ($LASTEXITCODE -ne 0) {
        throw "$Name 失败（退出码 $LASTEXITCODE）"
    }
    $stageTimes[$Name] = [math]::Round(((Get-Date) - $stageStart).TotalSeconds, 1)
    Write-Host ('    用时 {0}s' -f $stageTimes[$Name]) -ForegroundColor DarkGray
}

$go = Resolve-Tool 'go' $env:LPS_GO
if (-not $go) {
    $toolchain = Join-Path $rewrite 'toolchain.ps1'
    if (Test-Path -LiteralPath $toolchain) {
        Write-Host "==> 加载 $toolchain" -ForegroundColor Cyan
        . $toolchain
        $go = Resolve-Tool 'go' $null
    }
}
if (-not $go) {
    throw '未找到 go。请安装 Go，或设置 LPS_GO 指向 go.exe，或配置 rewrite/toolchain.ps1。'
}

$gofmt = Join-Path (Split-Path -Parent $go) 'gofmt.exe'
if (-not (Test-Path -LiteralPath $gofmt)) {
    $gofmt = Resolve-Tool 'gofmt' $null
}
if (-not $gofmt) {
    throw '未找到 gofmt，请检查 Go 安装。'
}

function Ensure-FrontendDist {
    param([string]$Reason)
    if (-not (Test-Path -LiteralPath (Join-Path $frontend 'dist\index.html'))) {
        throw "Go 主程序嵌入 frontend/dist（$Reason）；先执行 npm.cmd run build，或使用 -FrontendOnly。"
    }
}

# ---------------------------------------------------------------- 前端
if ($tier -in @('Full', 'FrontendOnly')) {
    $npm = Resolve-Tool 'npm.cmd' $null
    if (-not $npm) { throw '未找到 npm.cmd，请安装 Node.js。' }
    Push-Location $frontend
    try {
        Invoke-Stage 'npm run build（含 vue-tsc 类型检查）' { & $npm run build }
        if (Test-Path -LiteralPath (Join-Path $frontend 'package.json')) {
            $scripts = Get-Content -LiteralPath (Join-Path $frontend 'package.json') -Raw | ConvertFrom-Json
            if ($scripts.scripts.'test:unit') {
                Invoke-Stage 'npm run test:unit（vitest）' { & $npm run test:unit }
            } else {
                Write-Host '    package.json 里没有 test:unit 脚本，跳过单元测试阶段' -ForegroundColor Yellow
            }
        }
        $node = Resolve-Tool 'node.exe' $null
        if ($node) {
            Invoke-Stage 'contrast（Fluent 令牌 WCAG 对比度）' { & $node (Join-Path $repo 'scripts\contrast.mjs') }
        } else {
            Write-Host '    未找到 node.exe，跳过对比度检查' -ForegroundColor Yellow
        }
        if ($tier -eq 'Full' -and -not $SkipE2E) {
            $scripts2 = Get-Content -LiteralPath (Join-Path $frontend 'package.json') -Raw | ConvertFrom-Json
            if ($scripts2.scripts.'test:e2e') {
                Invoke-Stage 'npm run test:e2e（Playwright）' { & $npm run test:e2e }
            }
        }
    } finally {
        Pop-Location
    }
} elseif (-not (Test-Path -LiteralPath (Join-Path $frontend 'dist\index.html'))) {
    Ensure-FrontendDist -Reason $tier
}
if ($tier -eq 'FrontendOnly') {
    Write-Host ''
    Write-Host '前端验证通过。' -ForegroundColor Green
    return
}

# ---------------------------------------------------------------- Go
Push-Location $rewrite
try {
    if ($Integration) {
        $env:LPS_INTEGRATION = '1'
        Write-Host '    已开启 LPS_INTEGRATION：会运行依赖真实 WebView2/联网的测试' -ForegroundColor Yellow
    } else {
        Remove-Item Env:LPS_INTEGRATION -ErrorAction SilentlyContinue
    }

    if ($tier -eq 'Race') {
        $compiler = $null
        foreach ($candidate in @('gcc','x86_64-w64-mingw32-gcc','clang','cc')) {
            $found = Get-Command $candidate -ErrorAction SilentlyContinue
            if ($found) { $compiler = $found.Source; break }
        }
        if (-not $compiler) {
            throw '-Race 需要 C 工具链（go 的 race 检测依赖 cgo）。安装其一即可：winget install BrianRobins.Gcc 或 choco install mingw；装好后重新打开终端。'
        }
        Write-Host ('    使用 C 编译器：' + $compiler) -ForegroundColor DarkGray
        $env:CGO_ENABLED = '1'
        try {
            Invoke-Stage 'go test -race（核心包，-short）' {
                & $go test -race -count=1 -short -timeout 20m ./internal/engine ./internal/updater ./internal/terminal ./internal/app
            }
        } finally {
            Remove-Item Env:CGO_ENABLED -ErrorAction SilentlyContinue
        }
    } else {
        Invoke-Stage 'gofmt' {
            $unformatted = @(& $gofmt -l . 2>&1)
            if ($LASTEXITCODE -ne 0) { throw "gofmt 失败（退出码 $LASTEXITCODE）" }
            $unformatted = @($unformatted | Where-Object {
                $_ -and ($_ -notmatch '^(\.\\)?(output|build)[\\/]')
            })
            if ($unformatted.Count -gt 0) {
                $unformatted | ForEach-Object { Write-Host "  $_" }
                throw '存在未格式化的 Go 文件，请运行 gofmt -w。'
            }
            $LASTEXITCODE = 0
        }
        Invoke-Stage 'go mod verify' { & $go mod verify }
        Invoke-Stage 'go vet ./...' { & $go vet ./... }
        if ($tier -eq 'Quick') {
            Invoke-Stage 'go test ./... -short（Quick 档）' { & $go test ./... -count=1 -short -timeout 5m }
        } else {
            Invoke-Stage 'go test ./...（完整套件）' { & $go test ./... -count=1 -timeout 20m }
        }
    }
} finally {
    Pop-Location
}

if (Test-Path -LiteralPath (Join-Path $repo '.git')) {
    Push-Location $repo
    try {
        $git = Resolve-Tool 'git' $null
        if ($git) {
            Invoke-Stage 'git diff --check' { & $git diff --check }
        }
    } finally {
        Pop-Location
    }
}

Write-Host ''
Write-Host ('验证通过（{0} 档）。' -f $tier) -ForegroundColor Green
if ($stageTimes.Count -gt 0) {
    $total = ($stageTimes.Values | Measure-Object -Sum).Sum
    Write-Host ('阶段耗时：' + (($stageTimes.GetEnumerator() | ForEach-Object { '{0}={1}s' -f $_.Key, $_.Value }) -join ' · ')) -ForegroundColor DarkGray
    Write-Host ('合计 {0}s · 全程 {1}s' -f [math]::Round($total, 1), [math]::Round(((Get-Date) - $startedAt).TotalSeconds, 1)) -ForegroundColor DarkGray
    if ($tier -eq 'Quick' -and $total -gt 25) {
        Write-Host '注意：Quick 档已超过 25 秒。若有新的慢测试进入默认路径，应把它们改成 testing.Short() 可跳过。' -ForegroundColor Yellow
    }
}
