param(
    [Parameter(Mandatory = $true)][string]$Version,
    [Parameter(Mandatory = $true)][UInt64]$Sequence,
    [Parameter(Mandatory = $true)][string]$Destination,
    [Parameter(Mandatory = $true)][string]$PublicKeyPath,
    [Parameter(Mandatory = $true)][string]$PrivateKeyPath,
    [string]$Notes = '',
    [switch]$SkipBuild
)
$ErrorActionPreference = 'Stop'
$repo = Split-Path -Parent $PSScriptRoot
$rewrite = Join-Path $repo 'rewrite'
$toolchain = Join-Path $rewrite 'toolchain.ps1'
if (Test-Path -LiteralPath $toolchain) { . $toolchain }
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
Get-FileHash -Algorithm SHA256 -LiteralPath $zip, $manifest | ForEach-Object {
    Write-Host ("{0}  {1}" -f $_.Hash, $_.Path)
}
