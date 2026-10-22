$ErrorActionPreference = 'Stop'
$target = $PSScriptRoot
$running = Get-Process -Name LanProjectSync -ErrorAction SilentlyContinue
if ($running) { throw 'LanProjectSync is running. Close it before uninstalling.' }
$startMenu = Join-Path $env:APPDATA 'Microsoft\Windows\Start Menu\Programs'
Remove-Item -LiteralPath (Join-Path $startMenu 'LanProjectSync.lnk') -Force -ErrorAction SilentlyContinue
$desktop = [Environment]::GetFolderPath('Desktop')
Remove-Item -LiteralPath (Join-Path $desktop 'LanProjectSync.lnk') -Force -ErrorAction SilentlyContinue
Remove-Item -Path 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall\LanProjectSync' -Recurse -Force -ErrorAction SilentlyContinue
Remove-Item -LiteralPath $target -Recurse -Force
Write-Host 'LanProjectSync uninstalled. User data in %LOCALAPPDATA%\LanProjectSync-Go was kept.'
