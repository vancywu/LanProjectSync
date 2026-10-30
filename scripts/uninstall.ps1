$ErrorActionPreference = 'Stop'
$target = $PSScriptRoot
$running = Get-Process -Name GeneralStore,LanProjectSync -ErrorAction SilentlyContinue
if ($running) { throw 'GeneralStore is running. Close it before uninstalling.' }
$startMenu = Join-Path $env:APPDATA 'Microsoft\Windows\Start Menu\Programs'
Remove-Item -LiteralPath (Join-Path $startMenu 'GeneralStore.lnk') -Force -ErrorAction SilentlyContinue
Remove-Item -LiteralPath (Join-Path $startMenu 'LanProjectSync.lnk') -Force -ErrorAction SilentlyContinue
$desktop = [Environment]::GetFolderPath('Desktop')
Remove-Item -LiteralPath (Join-Path $desktop 'GeneralStore.lnk') -Force -ErrorAction SilentlyContinue
Remove-Item -LiteralPath (Join-Path $desktop 'LanProjectSync.lnk') -Force -ErrorAction SilentlyContinue
Remove-Item -Path 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall\GeneralStore' -Recurse -Force -ErrorAction SilentlyContinue
Remove-Item -Path 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall\LanProjectSync' -Recurse -Force -ErrorAction SilentlyContinue
Get-ChildItem -LiteralPath $target -Force -ErrorAction SilentlyContinue |
    Where-Object { $_.Name -ne 'data' } |
    Remove-Item -Recurse -Force
Write-Host "GeneralStore uninstalled. Persistent data was kept at $(Join-Path $target 'data')."
