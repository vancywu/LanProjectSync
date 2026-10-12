param([string]$Python = "python", [string]$Destination = (Join-Path $PSScriptRoot ".."))
$ErrorActionPreference = "Stop"
Push-Location $PSScriptRoot
try {
    & $Python -m PyInstaller --noconfirm --clean --onefile --windowed --name LanProjectSync --icon (Join-Path $PSScriptRoot "app.ico") --runtime-hook (Join-Path $PSScriptRoot "lansync\pyi_tcl_init.py") --add-data ((Join-Path $PSScriptRoot "app.ico") + ";.") --add-data ((Join-Path $PSScriptRoot "lansync\assets\lucide") + ";lansync\assets\lucide") --distpath $Destination --workpath (Join-Path $env:TEMP "LanProjectSync-build") --specpath (Join-Path $env:TEMP "LanProjectSync-build") --add-data ((Join-Path $PSScriptRoot "lansync\assets\web") + ";lansync\assets\web") --collect-all customtkinter --collect-all PIL --exclude-module numpy --exclude-module pandas --exclude-module matplotlib --hidden-import cryptography.hazmat.bindings._rust main.py
    if ($LASTEXITCODE -ne 0) { throw "EXE build failed" }
} finally { Pop-Location }
