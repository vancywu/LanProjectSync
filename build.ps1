param([string]$Python = "python", [string]$Destination = (Join-Path $PSScriptRoot ".."))
$ErrorActionPreference = "Stop"
Push-Location $PSScriptRoot
try {
    $TclLibrary = (& $Python -c "import tkinter; print(tkinter.Tcl().eval('info library'))").Trim()
    $TkVersion = (& $Python -c "import _tkinter; print(_tkinter.TK_VERSION)").Trim()
    $TkLibrary = Join-Path (Split-Path $TclLibrary -Parent) "tk$TkVersion"
    if (!(Test-Path (Join-Path $TclLibrary "init.tcl")) -or !(Test-Path (Join-Path $TkLibrary "tk.tcl"))) {
        throw "Python's Tcl/Tk runtime libraries could not be located."
    }
    $TclData = $TclLibrary + ";_tcl_data"
    $TkData = $TkLibrary + ";_tk_data"
    & $Python -m PyInstaller --noconfirm --clean --onefile --windowed --name LanProjectSync --icon (Join-Path $PSScriptRoot "app.ico") --add-data ((Join-Path $PSScriptRoot "app.ico") + ";.") --add-data ((Join-Path $PSScriptRoot "lansync\assets\lucide") + ";lansync\assets\lucide") --add-data $TclData --add-data $TkData --distpath $Destination --workpath (Join-Path $env:TEMP "LanProjectSync-build") --specpath (Join-Path $env:TEMP "LanProjectSync-build") --collect-all customtkinter --collect-all PIL --exclude-module numpy --exclude-module pandas --exclude-module matplotlib --hidden-import cryptography.hazmat.bindings._rust main.py
    if ($LASTEXITCODE -ne 0) { throw "EXE build failed" }
} finally { Pop-Location }
