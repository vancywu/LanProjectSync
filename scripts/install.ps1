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
$termHostSource = Join-Path $source 'GeneralStore-TermHost.exe'
$manifestSource = Join-Path $source 'update-manifest.json'
if (-not (Test-Path -LiteralPath $exeSource)) { throw "missing $exeSource" }

$writingRoots = @(
    (Join-Path $target 'data')
    (Join-Path $env:LOCALAPPDATA 'GeneralStore')
    (Join-Path $env:LOCALAPPDATA 'LanProjectSync-Go')
    (Join-Path $env:LOCALAPPDATA 'LanProjectSync')
)
foreach ($writingRoot in $writingRoots) {
    if (Test-Path -LiteralPath (Join-Path $writingRoot 'integrations\ayakaleaf-pro')) {
        throw "Ayakaleaf data is still present in $writingRoot. Export your papers and run Complete Uninstall in the old GeneralStore before upgrading."
    }
}
$wslRegistry = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Lxss'
if (Test-Path -LiteralPath $wslRegistry) {
    foreach ($entry in Get-ChildItem -LiteralPath $wslRegistry) {
        $distribution = Get-ItemProperty -LiteralPath $entry.PSPath
        if ($distribution.DistributionName -eq 'GeneralStore-Ayakaleaf' -and
            $distribution.BasePath -like '*\integrations\ayakaleaf-pro\wsl') {
            throw 'The GeneralStore Ayakaleaf WSL distribution is still registered. Export your papers and run Complete Uninstall in the old GeneralStore before upgrading.'
        }
    }
}

New-Item -ItemType Directory -Path $target -Force | Out-Null
$running = Get-Process -Name GeneralStore,LanProjectSync -ErrorAction SilentlyContinue
if ($running) { throw 'GeneralStore is running. Close it before installing.' }
Copy-Item -LiteralPath $exeSource -Destination (Join-Path $target 'GeneralStore.exe') -Force
if (Test-Path -LiteralPath $termHostSource) {
    Copy-Item -LiteralPath $termHostSource -Destination (Join-Path $target 'GeneralStore-TermHost.exe') -Force
}
Remove-Item -LiteralPath (Join-Path $target 'engine') -Recurse -Force -ErrorAction SilentlyContinue
Remove-Item -LiteralPath (Join-Path $target 'SubnetDesk-LICENCE.txt') -Force -ErrorAction SilentlyContinue
Remove-Item -LiteralPath (Join-Path $target 'LanProjectSync.exe') -Force -ErrorAction SilentlyContinue
if (Test-Path -LiteralPath $manifestSource) {
    Copy-Item -LiteralPath $manifestSource -Destination (Join-Path $target 'update-manifest.json') -Force
}
$versionFile = Join-Path $source 'app-version.txt'
if (Test-Path -LiteralPath $versionFile) {
    Copy-Item -LiteralPath $versionFile -Destination (Join-Path $target 'app-version.txt') -Force
}
$uninstallSource = Join-Path $PSScriptRoot 'uninstall.ps1'
if (Test-Path -LiteralPath $uninstallSource) {
    Copy-Item -LiteralPath $uninstallSource -Destination (Join-Path $target 'uninstall.ps1') -Force
}
$frontendSource = Join-Path $source 'frontend\dist'
if (Test-Path -LiteralPath $frontendSource) {
    $frontendTarget = Join-Path $target 'frontend\dist'
    if (Test-Path -LiteralPath $frontendTarget) {
        Remove-Item -LiteralPath $frontendTarget -Recurse -Force
    }
    $null = New-Item -ItemType Directory -Path (Split-Path -Parent $frontendTarget) -Force
    Copy-Item -LiteralPath $frontendSource -Destination $frontendTarget -Recurse -Force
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
