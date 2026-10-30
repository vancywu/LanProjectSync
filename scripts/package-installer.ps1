param(
    [Parameter(Mandatory = $true)][string]$SourceDir,
    [Parameter(Mandatory = $true)][string]$OutputDir,
    [string]$Version = '',
    [string]$Compiler = ''
)
$ErrorActionPreference = 'Stop'
$source = [IO.Path]::GetFullPath($SourceDir)
$output = [IO.Path]::GetFullPath($OutputDir)
if (-not $Version) {
    $versionPath = Join-Path $source 'app-version.txt'
    if (-not (Test-Path -LiteralPath $versionPath)) { throw "missing $versionPath" }
    $Version = (Get-Content -LiteralPath $versionPath -Raw).Trim()
}
if (-not (Test-Path -LiteralPath (Join-Path $source 'GeneralStore.exe'))) { throw 'application files are missing' }
if (-not (Test-Path -LiteralPath (Join-Path $source 'engine\librustdesk.dll') -PathType Leaf)) { throw 'native remote desktop engine is missing' }
if (-not (Test-Path -LiteralPath (Join-Path $source 'SubnetDesk-LICENCE.txt') -PathType Leaf)) { throw 'SubnetDesk license file is missing' }
if (-not (Test-Path -LiteralPath (Join-Path $source 'frontend\dist\index.html'))) { throw 'external frontend files are missing' }
$compilerPath = $Compiler
if (-not $compilerPath -and $env:ISCC_PATH) { $compilerPath = $env:ISCC_PATH }
if (-not $compilerPath) {
    $compilerPath = (Get-Command ISCC.exe -ErrorAction SilentlyContinue).Source
}
if (-not $compilerPath) {
    $roots = @(
        (Join-Path $env:LOCALAPPDATA 'Programs'),
        $env:ProgramFiles,
        ${env:ProgramFiles(x86)}
    ) | Where-Object { $_ }
    foreach ($root in $roots) {
        foreach ($major in @('7', '6')) {
            $candidate = Join-Path $root "Inno Setup $major\ISCC.exe"
            if (Test-Path -LiteralPath $candidate -PathType Leaf) {
                $compilerPath = $candidate
                break
            }
        }
        if ($compilerPath) { break }
    }
}
if (-not $compilerPath -or -not (Test-Path -LiteralPath $compilerPath -PathType Leaf)) {
    throw 'ISCC.exe was not found. Set ISCC_PATH or install Inno Setup 6.7 or later, then rerun this script.'
}
New-Item -ItemType Directory -Path $output -Force | Out-Null
$script = Join-Path $PSScriptRoot 'GeneralStore.iss'
& $compilerPath '/Qp' "/DSourceDir=$source" "/DOutputDir=$output" "/DAppVersion=$Version" $script
if ($LASTEXITCODE -ne 0) { throw "Inno Setup failed with exit code $LASTEXITCODE" }
$installer = Join-Path $output 'GeneralStore-Setup.exe'
if (-not (Test-Path -LiteralPath $installer)) { throw "installer output is missing: $installer" }
Write-Host "Created $installer"
