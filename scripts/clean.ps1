<#
.SYNOPSIS
    清理本仓库的构建与测试噪声。

.DESCRIPTION
    删除前端 dist、Go 构建输出、测试临时二进制、Playwright 报告、覆盖率与缓存。
    默认只报告将要删除什么以及释放多少空间；加 -Apply 才真删。
    不会删除 source\VERSION、文档、源码、发布目录或任何项目数据。

.EXAMPLE
    .\scripts\clean.ps1                # 预览
    .\scripts\clean.ps1 -Apply         # 真删
    .\scripts\clean.ps1 -Apply -Deep   # 连 Go 构建缓存与测试临时目录一起清
#>
[CmdletBinding()]
param(
    [switch]$Apply,
    [switch]$Deep,
    [string]$ToolchainRoot = (Join-Path $env:USERPROFILE 'Documents\Codex\.tools\lan-project-sync')
)
$ErrorActionPreference = 'Stop'
$repo = Split-Path -Parent $PSScriptRoot
$rewrite = Join-Path $repo 'rewrite'

function Get-SizeText { param([string]$Path) if (-not (Test-Path -LiteralPath $Path)) { return '不存在' }
    if ((Get-Item -LiteralPath $Path).PSIsContainer) {
        $bytes = (Get-ChildItem -LiteralPath $Path -Recurse -File -ErrorAction SilentlyContinue | Measure-Object -Property Length -Sum).Sum
        if (-not $bytes) { $bytes = 0 }
        return ('{0:N1} MB' -f ($bytes / 1MB))
    }
    return ('{0:N1} KB' -f ((Get-Item -LiteralPath $Path).Length / 1KB))
}

$targets = New-Object System.Collections.ArrayList
function Add-Target { param([string]$Path, [string]$Why)
    if (Test-Path -LiteralPath $Path) { [void]$targets.Add([pscustomobject]@{ Path = $Path; Why = $Why; Size = Get-SizeText -Path $Path }) }
}

Add-Target -Path (Join-Path $rewrite 'build') -Why 'wails 构建输出（含 bin 与 appicon.png）'
Add-Target -Path (Join-Path $rewrite 'output') -Why '构建与自检中间产物'
Add-Target -Path (Join-Path $rewrite 'frontend\dist') -Why 'Vite 产物；下次 npm run build 会重建'
Add-Target -Path (Join-Path $rewrite 'frontend\test-results') -Why 'Playwright 失败trace'
Add-Target -Path (Join-Path $rewrite 'frontend\playwright-report') -Why 'Playwright 报告'
Add-Target -Path (Join-Path $rewrite 'frontend\blob-report') -Why 'Playwright blob 报告'
Add-Target -Path (Join-Path $rewrite 'frontend\.vitest-cache') -Why 'vitest 缓存'
Add-Target -Path (Join-Path $rewrite 'frontend\coverage') -Why '覆盖率输出'
Add-Target -Path (Join-Path $rewrite 'frontend\.build-tmp-ui') -Why 'UI 测试临时目录'
foreach ($stale in @(Get-ChildItem -LiteralPath $repo -Filter '*.out' -File -ErrorAction SilentlyContinue)) { Add-Target -Path $stale.FullName -Why '分析/测量临时输出' }
foreach ($stale in @(Get-ChildItem -LiteralPath $rewrite -Filter '*.out' -File -ErrorAction SilentlyContinue)) { Add-Target -Path $stale.FullName -Why '分析/测量临时输出' }
foreach ($stale in @(Get-ChildItem -LiteralPath $repo -Directory -Filter '.gocache*' -ErrorAction SilentlyContinue)) { Add-Target -Path $stale.FullName -Why '本地 Go 构建缓存副本' }
Add-Target -Path (Join-Path $rewrite 'rsrc_windows_amd64.syso') -Why 'Windows 资源中间文件；build.ps1 会重新生成'
foreach ($stale in @(Get-ChildItem -LiteralPath $repo -Directory -Filter 'release-*' -ErrorAction SilentlyContinue)) { Add-Target -Path $stale.FullName -Why '本地临时发布构建目录' }
foreach ($stale in @(Get-ChildItem -LiteralPath $repo -Filter '.DS_Store' -File -Recurse -ErrorAction SilentlyContinue | Where-Object { $_.FullName -notmatch '[\\/](\.git|node_modules)[\\/]' })) { Add-Target -Path $stale.FullName -Why 'macOS Finder 元数据缓存' }

if ($Deep) {
    Add-Target -Path (Join-Path $ToolchainRoot 'gotmp') -Why 'GOTMPDIR：测试临时 EXE 的集中位置'
    Add-Target -Path (Join-Path $ToolchainRoot 'cache') -Why 'GOCACHE：删后下次构建会重新编译'
    foreach ($stale in @(Get-ChildItem -LiteralPath ([IO.Path]::GetFullPath($env:TEMP)) -Filter 'LanProjectSync-check-*.json' -File -ErrorAction SilentlyContinue)) {
        Add-Target -Path $stale.FullName -Why 'build.ps1 自检报告残留'
    }
    foreach ($stale in @(Get-ChildItem -LiteralPath ([IO.Path]::GetFullPath($env:TEMP)) -Directory -Filter 'LanProjectSync-build-check-*' -ErrorAction SilentlyContinue)) {
        Add-Target -Path $stale.FullName -Why 'build.ps1 自检目录残留'
    }
    foreach ($stale in @(Get-ChildItem -LiteralPath ([IO.Path]::GetFullPath($env:TEMP)) -Filter 'GeneralStore-check-*.json' -File -ErrorAction SilentlyContinue)) {
        Add-Target -Path $stale.FullName -Why 'build.ps1 自检报告残留'
    }
    foreach ($stale in @(Get-ChildItem -LiteralPath ([IO.Path]::GetFullPath($env:TEMP)) -Directory -Filter 'GeneralStore-build-check-*' -ErrorAction SilentlyContinue)) {
        Add-Target -Path $stale.FullName -Why 'build.ps1 自检目录残留'
    }
    foreach ($stale in @(Get-ChildItem -LiteralPath ([IO.Path]::GetFullPath($env:TEMP)) -Filter '*.test.exe' -File -ErrorAction SilentlyContinue)) {
        Add-Target -Path $stale.FullName -Why '历史 go test 临时二进制'
    }
    $workspaceParent = Split-Path -Parent $repo
    foreach ($stale in @(Get-ChildItem -LiteralPath $workspaceParent -Directory -Filter '.tmp-release-*' -ErrorAction SilentlyContinue)) {
        Add-Target -Path $stale.FullName -Why '历史发布构建临时目录'
    }
    foreach ($stale in @(Get-ChildItem -LiteralPath $workspaceParent -Directory -Filter 'preview-*' -ErrorAction SilentlyContinue)) {
        Add-Target -Path $stale.FullName -Why '历史预览构建目录'
    }
}

if (-not $targets) { Write-Host '没有可清理的目标。'; return }
$totalBytes = 0
Write-Host ('将要清理 {0} 项目：' -f $targets.Count)
foreach ($item in $targets) {
    Write-Host ('  [{0}] {1} · {2}' -f $item.Size, $item.Path, $item.Why)
    $parsed = 0
    if ($item.Size -match '^([0-9.,]+) MB$') { $totalBytes += ([double]$Matches[1].Replace(',', '') * 1MB) } elseif ($item.Size -match '^([0-9.,]+) KB$') { $totalBytes += ([double]$Matches[1].Replace(',', '') * 1KB) }
}
Write-Host ('合计约 {0:N1} MB' -f ($totalBytes / 1MB))
if (-not $Apply) {
    Write-Host ''
    Write-Host '预览模式：没有删除任何文件。加 -Apply 才真删。' -ForegroundColor Yellow
    return
}
foreach ($item in $targets) {
    try { Remove-Item -LiteralPath $item.Path -Recurse -Force -ErrorAction Stop; Write-Host ('已删除 ' + $item.Path) }
    catch { Write-Warning ('删除失败：' + $item.Path + ' · ' + $_.Exception.Message) }
}
Write-Host '清理完成。' -ForegroundColor Green
