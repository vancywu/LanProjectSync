param(
    # 留空时从 rewrite\VERSION 读取；显式传参仍然优先。
    [string]$Version = '',
    [UInt64]$Sequence = 0,
    [Parameter(Mandatory = $true)][string]$Destination,
    [Parameter(Mandatory = $true)][string]$PublicKeyPath,
    [Parameter(Mandatory = $true)][string]$PrivateKeyPath,
    [string]$Notes = '',
    [switch]$SkipBuild
)
$ErrorActionPreference = 'Stop'
$repo = Split-Path -Parent $PSScriptRoot
$rewrite = Join-Path $repo 'rewrite'
. (Join-Path $rewrite 'toolchain.ps1')
. (Join-Path $PSScriptRoot 'version.ps1')
$versionDefaults = Read-VersionFile -RepoRoot $repo
if (-not $Version) { $Version = $versionDefaults.Version }
if ($Sequence -eq 0) { $Sequence = $versionDefaults.FrontendSequence }
Assert-VersionAtLeast -Sequence $Sequence -Minimum $versionDefaults.FrontendSequence
$frontend = Join-Path $rewrite 'frontend'
$destinationPath = [IO.Path]::GetFullPath($Destination)
$zip = Join-Path $destinationPath 'LanProjectSync-frontend.zip'
$manifest = Join-Path $destinationPath 'frontend-manifest.json'
New-Item -ItemType Directory -Path $destinationPath -Force | Out-Null
if (-not $SkipBuild) {
    if (-not (Get-Command npm.cmd -ErrorAction SilentlyContinue)) { throw 'missing npm.cmd' }
    if (-not (Test-Path -LiteralPath (Join-Path $frontend 'node_modules'))) {
        Push-Location $frontend
        try { & npm.cmd ci; if ($LASTEXITCODE -ne 0) { throw 'frontend dependencies failed' } }
        finally { Pop-Location }
    }
    Push-Location $frontend
    try { & npm.cmd run build; if ($LASTEXITCODE -ne 0) { throw 'frontend build failed' } }
    finally { Pop-Location }
}
$dist = Join-Path $frontend 'dist'
if (-not (Test-Path -LiteralPath (Join-Path $dist 'index.html'))) { throw 'frontend build output is missing' }
Compress-Archive -Path (Join-Path $dist '*') -DestinationPath $zip -CompressionLevel Optimal -Force
Push-Location $rewrite
try {
    & go run ./cmd/release -asset $zip -product lan-project-sync-frontend -asset-name LanProjectSync-frontend.zip -version $Version -sequence $Sequence -notes $Notes -private $PrivateKeyPath -out $manifest
    if ($LASTEXITCODE -ne 0) { throw 'frontend manifest signing failed' }
    & go run ./cmd/release-verifier -exe $zip -manifest $manifest -public-key $PublicKeyPath -version $Version -sequence $Sequence
    if ($LASTEXITCODE -ne 0) { throw 'frontend manifest verification failed' }
} finally { Pop-Location }
# 校验和清单落盘，LF 行尾：与 release.ps1 同一约定。
$sumsPath = Join-Path $destinationPath 'SHA256SUMS.txt'
$lines = foreach ($name in @((Split-Path -Leaf $zip), (Split-Path -Leaf $manifest))) {
    $item = Join-Path $destinationPath $name
    if (-not (Test-Path -LiteralPath $item -PathType Leaf)) { throw "发布产物缺失，无法生成校验和：$item" }
    "{0}  {1}" -f (Get-FileHash -Algorithm SHA256 -LiteralPath $item).Hash.ToLowerInvariant(), $name
}
[IO.File]::WriteAllText($sumsPath, (($lines -join "`n") + "`n"), (New-Object Text.UTF8Encoding($false)))
Write-Host "SHA256SUMS.txt：$($lines.Count) 个产物，LF 行尾"
$lines | ForEach-Object { Write-Host ("  {0}" -f $_) }
