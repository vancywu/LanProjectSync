param(
    [string]$SourceDir = $PSScriptRoot,
    [string]$InstallDir = (Join-Path $env:LOCALAPPDATA 'Programs\LanProjectSync'),
    [switch]$DesktopShortcut,
    [switch]$NoShortcuts,
    [switch]$NoRegistry
)
$ErrorActionPreference = 'Stop'
$source = [IO.Path]::GetFullPath($SourceDir)
$target = [IO.Path]::GetFullPath($InstallDir)
$exeSource = Join-Path $source 'LanProjectSync.exe'
$manifestSource = Join-Path $source 'update-manifest.json'
$frontendSource = Join-Path $source 'LanProjectSync-frontend.zip'
$frontendManifestSource = Join-Path $source 'frontend-manifest.json'
if (-not (Test-Path -LiteralPath $exeSource)) { throw "missing $exeSource" }
if (-not (Test-Path -LiteralPath $manifestSource)) { throw "missing $manifestSource" }

New-Item -ItemType Directory -Path $target -Force | Out-Null
$running = Get-Process -Name LanProjectSync -ErrorAction SilentlyContinue
if ($running) { throw 'LanProjectSync is running. Close it before installing.' }
Copy-Item -LiteralPath $exeSource -Destination (Join-Path $target 'LanProjectSync.exe') -Force
Copy-Item -LiteralPath $manifestSource -Destination (Join-Path $target 'update-manifest.json') -Force
if ((Test-Path -LiteralPath $frontendSource) -xor (Test-Path -LiteralPath $frontendManifestSource)) {
    throw 'frontend package and signed manifest must be provided together'
}
if ((Test-Path -LiteralPath $frontendSource) -and (Test-Path -LiteralPath $frontendManifestSource)) {
    Copy-Item -LiteralPath $frontendSource -Destination (Join-Path $target 'LanProjectSync-frontend.zip') -Force
    Copy-Item -LiteralPath $frontendManifestSource -Destination (Join-Path $target 'frontend-manifest.json') -Force
}
$uninstallSource = Join-Path $PSScriptRoot 'uninstall.ps1'
if (Test-Path -LiteralPath $uninstallSource) {
    Copy-Item -LiteralPath $uninstallSource -Destination (Join-Path $target 'uninstall.ps1') -Force
}
$version = (Get-Content -LiteralPath $manifestSource -Raw | ConvertFrom-Json).payload.version
if (-not $NoShortcuts) {
    $shell = New-Object -ComObject WScript.Shell
    $startMenu = Join-Path $env:APPDATA 'Microsoft\Windows\Start Menu\Programs'
    $shortcut = $shell.CreateShortcut((Join-Path $startMenu 'LanProjectSync.lnk'))
    $shortcut.TargetPath = Join-Path $target 'LanProjectSync.exe'
    $shortcut.WorkingDirectory = $target
    $shortcut.Description = 'LanProjectSync'
    $shortcut.Save()
    if ($DesktopShortcut) {
        $desktop = [Environment]::GetFolderPath('Desktop')
        $shortcut = $shell.CreateShortcut((Join-Path $desktop 'LanProjectSync.lnk'))
        $shortcut.TargetPath = Join-Path $target 'LanProjectSync.exe'
        $shortcut.WorkingDirectory = $target
        $shortcut.Description = 'LanProjectSync'
        $shortcut.Save()
    }
}
if (-not $NoRegistry) {
    $uninstallKey = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall\LanProjectSync'
    New-Item -Path $uninstallKey -Force | Out-Null
    Set-ItemProperty -Path $uninstallKey -Name DisplayName -Value 'LanProjectSync'
    Set-ItemProperty -Path $uninstallKey -Name DisplayVersion -Value $version
    Set-ItemProperty -Path $uninstallKey -Name InstallLocation -Value $target
    Set-ItemProperty -Path $uninstallKey -Name Publisher -Value 'Vancy'
    Set-ItemProperty -Path $uninstallKey -Name UninstallString -Value ('powershell.exe -NoProfile -ExecutionPolicy Bypass -File "' + (Join-Path $target 'uninstall.ps1') + '"')
}
Write-Host "Installed LanProjectSync $version to $target"
Write-Host 'User data is kept in %LOCALAPPDATA%\LanProjectSync-Go and is not removed by uninstall.'
