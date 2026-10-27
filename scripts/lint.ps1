<#
.SYNOPSIS
    静态检查：复杂度闸门 + 依赖漏洞扫描。

.DESCRIPTION
    分两段，互不依赖：

      1. 复杂度闸门。golangci-lint 只开 funlen / gocyclo / gocognit / dupl 四个检查器，
         阈值写在仓库根的 .golangci.yml 里。目的不是追求漂亮数字，而是拦住
         “又一个 600 行的 handle()”这种回退——当前已有的大函数会作为例外列在配置里，
         新增的同类函数会被直接拦下。

      2. govulncheck。只报“你的代码真的调用了有漏洞的函数”的结论，
         比升级一堆无关依赖更值得响应。

.EXAMPLE
    .\scripts\lint.ps1                  # 两段都跑
    .\scripts\lint.ps1 -ComplexityOnly
    .\scripts\lint.ps1 -VulnOnly
#>
[CmdletBinding()]
param(
    [switch]$ComplexityOnly,
    [switch]$VulnOnly,
    [string]$Config = ""
)
$ErrorActionPreference = "Stop"
$RepoRoot = Split-Path -Parent $PSScriptRoot
. (Join-Path $RepoRoot "rewrite\toolchain.ps1")
$Go = if ($env:LPS_GO) { $env:LPS_GO } else { "go" }
$Failed = 0

if (-not $Config) { $Config = Join-Path $RepoRoot ".golangci.yml" }

if (-not $VulnOnly) {
    Write-Host "==> 复杂度闸门（funlen / gocyclo / gocognit / dupl）" -ForegroundColor Cyan
    $lint = Get-Command golangci-lint -ErrorAction SilentlyContinue
    if (-not $lint) {
        Write-Host "    未安装 golangci-lint，跳过。安装：" -ForegroundColor Yellow
        Write-Host "    go install github.com/golangci/golangci-lint/cmd/golangci-lint@latest" -ForegroundColor Yellow
    } else {
        Push-Location (Join-Path $RepoRoot "rewrite")
        try {
            & golangci-lint run --config $Config ./...
            if ($LASTEXITCODE -ne 0) { $Failed = 1 }
        } finally { Pop-Location }
    }
}

if (-not $ComplexityOnly) {
    Write-Host "==> govulncheck（只报真正被调用到的漏洞）" -ForegroundColor Cyan
    Push-Location (Join-Path $RepoRoot "rewrite")
    try {
        & $Go run golang.org/x/vuln/cmd/govulncheck@v1.9.0 ./...
        if ($LASTEXITCODE -ne 0) { $Failed = 1 }
    } finally { Pop-Location }
}

if ($Failed -ne 0) { throw "静态检查未通过" }
Write-Host "静态检查通过。" -ForegroundColor Green
