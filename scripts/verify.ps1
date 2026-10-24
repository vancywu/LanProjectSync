<#
.SYNOPSIS
    Runs the repository verification gate used locally and in CI.

.DESCRIPTION
    Checks Go formatting, module integrity, vet, the default test suite, and
    the Vue/TypeScript type check. Integration tests that need a real WebView2
    desktop or network access are opt-in via -Integration.

.EXAMPLE
    powershell -NoProfile -ExecutionPolicy Bypass -File .\scripts\verify.ps1

.EXAMPLE
    powershell -NoProfile -ExecutionPolicy Bypass -File .\scripts\verify.ps1 -Integration
#>
[CmdletBinding()]
param(
    [switch]$Integration,
    [switch]$SkipFrontend
)

$ErrorActionPreference = 'Stop'
$repo = Split-Path -Parent $PSScriptRoot
$rewrite = Join-Path $repo 'rewrite'
$frontend = Join-Path $rewrite 'frontend'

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

function Invoke-Native {
    param([string]$Name, [scriptblock]$Command)
    Write-Host "==> $Name" -ForegroundColor Cyan
    & $Command
    if ($LASTEXITCODE -ne 0) {
        throw "$Name 失败（退出码 $LASTEXITCODE）"
    }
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

# The main Go package embeds frontend/dist. On a clean checkout the directory
# does not exist until Vite builds it, so prepare the assets before Go checks.
if (-not $SkipFrontend) {
    $npm = Resolve-Tool 'npm.cmd' $null
    if (-not $npm) {
        throw '未找到 npm.cmd，请安装 Node.js。'
    }
    Push-Location $frontend
    try {
        Invoke-Native 'npm run build' { & $npm run build }
    } finally {
        Pop-Location
    }
} elseif (-not (Test-Path -LiteralPath (Join-Path $frontend 'dist'))) {
    throw 'Go 主程序嵌入 frontend/dist；请先执行 npm.cmd run build，或不使用 -SkipFrontend。'
}

Push-Location $rewrite
try {
    Write-Host '==> gofmt' -ForegroundColor Cyan
    $unformatted = @(& $gofmt -l . 2>&1)
    if ($LASTEXITCODE -ne 0) {
        throw "gofmt 失败（退出码 $LASTEXITCODE）"
    }
    $unformatted = @($unformatted | Where-Object {
        $_ -and ($_ -notmatch '^(\.\\)?(output|build)[\\/]')
    })
    if ($unformatted.Count -gt 0) {
        $unformatted | ForEach-Object { Write-Host "  $_" }
        throw '存在未格式化的 Go 文件，请运行 gofmt -w。'
    }

    Invoke-Native 'go mod verify' { & $go mod verify }
    Invoke-Native 'go vet ./...' { & $go vet ./... }

    if ($Integration) {
        $env:LPS_INTEGRATION = '1'
        Write-Host '==> go test ./... (包含集成测试)' -ForegroundColor Cyan
    } else {
        Remove-Item Env:LPS_INTEGRATION -ErrorAction SilentlyContinue
        Write-Host '==> go test ./...' -ForegroundColor Cyan
    }
    & $go test ./... -count=1 -timeout 15m
    if ($LASTEXITCODE -ne 0) {
        throw "go test 失败（退出码 $LASTEXITCODE）"
    }
} finally {
    Pop-Location
}

if ($SkipFrontend) {
    Write-Host '==> 跳过前端构建与类型检查' -ForegroundColor Yellow
}

if (Test-Path -LiteralPath (Join-Path $repo '.git')) {
    Push-Location $repo
    try {
        $git = Resolve-Tool 'git' $null
        if ($git) {
            Invoke-Native 'git diff --check' { & $git diff --check }
        }
    } finally {
        Pop-Location
    }
}

Write-Host ''
Write-Host '验证通过。' -ForegroundColor Green
