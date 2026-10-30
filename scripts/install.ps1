param(
    [string]$SourceDir = $PSScriptRoot,
    [string]$InstallDir = (Join-Path $env:LOCALAPPDATA 'Programs\GeneralStore'),
    [switch]$DesktopShortcut,
    [switch]$NoShortcuts,
    [switch]$NoRegistry
)
$ErrorActionPreference = 'Stop'
$source = [IO.Path]::GetFullPath($SourceDir)
$target = [IO.Path]::GetFullPath($InstallDir)
$exeSource = Join-Path $source 'GeneralStore.exe'
$engineSource = Join-Path $source 'engine\librustdesk.dll'
$licenseSource = Join-Path $source 'SubnetDesk-LICENCE.txt'
$frontendDirSource = Join-Path $source 'frontend\dist'
$manifestSource = Join-Path $source 'update-manifest.json'
$frontendZipSource = Join-Path $source 'GeneralStore-frontend.zip'
$frontendManifestSource = Join-Path $source 'frontend-manifest.json'
if (-not (Test-Path -LiteralPath $exeSource)) { throw "missing $exeSource" }
if (-not (Test-Path -LiteralPath $engineSource -PathType Leaf)) { throw "missing native remote desktop core at $engineSource" }
if (-not (Test-Path -LiteralPath $licenseSource -PathType Leaf)) { throw "missing SubnetDesk license at $licenseSource" }
if (-not (Test-Path -LiteralPath (Join-Path $frontendDirSource 'index.html'))) { throw "missing installed frontend files at $frontendDirSource" }

New-Item -ItemType Directory -Path $target -Force | Out-Null
$running = Get-Process -Name GeneralStore,LanProjectSync -ErrorAction SilentlyContinue
if ($running) { throw 'GeneralStore is running. Close it before installing.' }
Copy-Item -LiteralPath $exeSource -Destination (Join-Path $target 'GeneralStore.exe') -Force
$engineDir = Join-Path $target 'engine'
New-Item -ItemType Directory -Path $engineDir -Force | Out-Null
Copy-Item -LiteralPath $engineSource -Destination (Join-Path $engineDir 'librustdesk.dll') -Force
Copy-Item -LiteralPath $licenseSource -Destination (Join-Path $target 'SubnetDesk-LICENCE.txt') -Force
Remove-Item -LiteralPath (Join-Path $target 'LanProjectSync.exe') -Force -ErrorAction SilentlyContinue
$installedFrontend = Join-Path $target 'frontend\dist'
New-Item -ItemType Directory -Path $installedFrontend -Force | Out-Null
Copy-Item -Path (Join-Path $frontendDirSource '*') -Destination $installedFrontend -Recurse -Force
if (Test-Path -LiteralPath $manifestSource) {
    Copy-Item -LiteralPath $manifestSource -Destination (Join-Path $target 'update-manifest.json') -Force
}
$versionFile = Join-Path $source 'app-version.txt'
if (Test-Path -LiteralPath $versionFile) {
    Copy-Item -LiteralPath $versionFile -Destination (Join-Path $target 'app-version.txt') -Force
}
if ((Test-Path -LiteralPath $frontendZipSource) -xor (Test-Path -LiteralPath $frontendManifestSource)) {
    throw 'frontend package and signed manifest must be provided together'
}
if ((Test-Path -LiteralPath $frontendZipSource) -and (Test-Path -LiteralPath $frontendManifestSource)) {
    Copy-Item -LiteralPath $frontendZipSource -Destination (Join-Path $target 'GeneralStore-frontend.zip') -Force
    Copy-Item -LiteralPath $frontendManifestSource -Destination (Join-Path $target 'frontend-manifest.json') -Force
}
$uninstallSource = Join-Path $PSScriptRoot 'uninstall.ps1'
if (Test-Path -LiteralPath $uninstallSource) {
    Copy-Item -LiteralPath $uninstallSource -Destination (Join-Path $target 'uninstall.ps1') -Force
}
$version = if (Test-Path -LiteralPath $versionFile) { (Get-Content -LiteralPath $versionFile -Raw).Trim() } elseif (Test-Path -LiteralPath $manifestSource) { (Get-Content -LiteralPath $manifestSource -Raw | ConvertFrom-Json).payload.version } else { '0.0.0' }
if (-not $NoShortcuts) {
    $shell = New-Object -ComObject WScript.Shell
    $startMenu = Join-Path $env:APPDATA 'Microsoft\Windows\Start Menu\Programs'
    Remove-Item -LiteralPath (Join-Path $startMenu 'LanProjectSync.lnk') -Force -ErrorAction SilentlyContinue
    $shortcut = $shell.CreateShortcut((Join-Path $startMenu 'GeneralStore.lnk'))
    $shortcut.TargetPath = Join-Path $target 'GeneralStore.exe'
    $shortcut.WorkingDirectory = $target
    $shortcut.Description = 'GeneralStore'
    $shortcut.Save()
    if ($DesktopShortcut) {
        $desktop = [Environment]::GetFolderPath('Desktop')
        Remove-Item -LiteralPath (Join-Path $desktop 'LanProjectSync.lnk') -Force -ErrorAction SilentlyContinue
        $shortcut = $shell.CreateShortcut((Join-Path $desktop 'GeneralStore.lnk'))
        $shortcut.TargetPath = Join-Path $target 'GeneralStore.exe'
        $shortcut.WorkingDirectory = $target
        $shortcut.Description = 'GeneralStore'
        $shortcut.Save()
    }
}
if (-not $NoRegistry) {
    $uninstallKey = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall\GeneralStore'
    Remove-Item -Path 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall\LanProjectSync' -Recurse -Force -ErrorAction SilentlyContinue
    New-Item -Path $uninstallKey -Force | Out-Null
    Set-ItemProperty -Path $uninstallKey -Name DisplayName -Value 'GeneralStore'
    Set-ItemProperty -Path $uninstallKey -Name DisplayVersion -Value $version
    Set-ItemProperty -Path $uninstallKey -Name InstallLocation -Value $target
    Set-ItemProperty -Path $uninstallKey -Name Publisher -Value 'Vancy'
    Set-ItemProperty -Path $uninstallKey -Name UninstallString -Value ('powershell.exe -NoProfile -ExecutionPolicy Bypass -File "' + (Join-Path $target 'uninstall.ps1') + '"')
}
Write-Host "Installed GeneralStore $version to $target"
Write-Host "Persistent data is stored under $target\data. Previous LocalAppData data is migrated on first launch."
