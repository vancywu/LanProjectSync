param(
    [Parameter(Mandatory = $true)][string]$Version,
    [Parameter(Mandatory = $true)][UInt64]$Sequence,
    [string]$FrontendVersion = '',
    [UInt64]$FrontendSequence = 0,
    [Parameter(Mandatory = $true)][string]$Destination,
    [Parameter(Mandatory = $true)][string]$PublicKeyPath,
    [Parameter(Mandatory = $true)][string]$PrivateKeyPath,
    [string]$Notes = '',
    [switch]$SkipBuild,
    [switch]$SkipTests,
    [string]$CodeSignThumbprint = '',
    [string]$TimestampUrl = 'http://timestamp.digicert.com'
)
$ErrorActionPreference = 'Stop'
if (-not $FrontendVersion) { $FrontendVersion = $Version }
if ($FrontendSequence -eq 0) { $FrontendSequence = $Sequence }
$repo = Split-Path -Parent $PSScriptRoot
$rewrite = Join-Path $repo 'rewrite'
$toolchain = Join-Path $rewrite 'toolchain.ps1'
if (Test-Path -LiteralPath $toolchain) { . $toolchain }
$destinationPath = [IO.Path]::GetFullPath($Destination)
New-Item -ItemType Directory -Path $destinationPath -Force | Out-Null
$exe = Join-Path $destinationPath 'LanProjectSync.exe'
$manifest = Join-Path $destinationPath 'update-manifest.json'
$frontendZip = Join-Path $destinationPath 'LanProjectSync-frontend.zip'
$frontendManifest = Join-Path $destinationPath 'frontend-manifest.json'
$notesPath = Join-Path $destinationPath 'RELEASE-NOTES.md'
$zip = Join-Path $destinationPath ("LanProjectSync-$Version-win64.zip")

if (-not $SkipBuild) {
    & (Join-Path $repo 'build.ps1') -Version $Version -ReleaseSequence $Sequence -FrontendVersion $FrontendVersion -FrontendSequence $FrontendSequence -UpdatePublicKeyPath $PublicKeyPath -Destination $destinationPath -SkipTests:$SkipTests -CodeSignThumbprint $CodeSignThumbprint -TimestampUrl $TimestampUrl
    if ($LASTEXITCODE -ne 0) { throw 'build failed' }
}
if (-not (Test-Path -LiteralPath $exe)) { throw "missing $exe" }
if (-not (Test-Path -LiteralPath (Join-Path $rewrite 'frontend\dist\index.html'))) { throw 'frontend build output is missing' }
Compress-Archive -Path (Join-Path $rewrite 'frontend\dist\*') -DestinationPath $frontendZip -CompressionLevel Optimal -Force
if (-not (Test-Path -LiteralPath $notesPath)) {
    Set-Content -LiteralPath $notesPath -Value "# LanProjectSync $Version`r`n`r`n$Notes`r`n" -Encoding UTF8
}

Push-Location $rewrite
try {
    & go run ./cmd/release -asset $exe -version $Version -sequence $Sequence -notes $Notes -private $PrivateKeyPath -out $manifest
    if ($LASTEXITCODE -ne 0) { throw 'manifest signing failed' }
    & go run ./cmd/release-verifier -exe $exe -manifest $manifest -public-key $PublicKeyPath -version $Version -sequence $Sequence
    if ($LASTEXITCODE -ne 0) { throw 'manifest verification failed' }
    & go run ./cmd/release -asset $frontendZip -product lan-project-sync-frontend -asset-name LanProjectSync-frontend.zip -version $FrontendVersion -sequence $FrontendSequence -notes $Notes -private $PrivateKeyPath -out $frontendManifest
    if ($LASTEXITCODE -ne 0) { throw 'frontend manifest signing failed' }
    & go run ./cmd/release-verifier -exe $frontendZip -manifest $frontendManifest -public-key $PublicKeyPath -version $FrontendVersion -sequence $FrontendSequence
    if ($LASTEXITCODE -ne 0) { throw 'frontend manifest verification failed' }
} finally {
    Pop-Location
}

Compress-Archive -LiteralPath $exe, $manifest, $frontendZip, $frontendManifest, $notesPath, (Join-Path $PSScriptRoot 'install.ps1'), (Join-Path $PSScriptRoot 'uninstall.ps1') -DestinationPath $zip -CompressionLevel Optimal -Force
Copy-Item -LiteralPath (Join-Path $PSScriptRoot 'install.ps1'), (Join-Path $PSScriptRoot 'uninstall.ps1') -Destination $destinationPath -Force
Get-FileHash -Algorithm SHA256 -LiteralPath $zip, $exe, $manifest, $frontendZip, $frontendManifest | ForEach-Object {
    Write-Host ("{0}  {1}" -f $_.Hash, $_.Path)
}
