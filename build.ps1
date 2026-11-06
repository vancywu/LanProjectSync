param(
    [string]$Destination = (Join-Path $PSScriptRoot '..'),
    [switch]$SkipChecks,
    [switch]$SkipTests,
    [switch]$SkipFrontendBuild,
    # 这四个参数留空时从 rewrite\VERSION 读取；显式传参仍然优先，用于手工构建旧版本。
    [string]$Version = '',
    [UInt64]$ReleaseSequence = 0,
    [string]$UpdatePublicKeyPath = '',
    [string]$CodeSignThumbprint = '',
    [string]$TimestampUrl = 'http://timestamp.digicert.com'
)
$ErrorActionPreference = 'Stop'
$rewriteRoot = Join-Path $PSScriptRoot 'rewrite'
$nativeRoot = Join-Path $rewriteRoot 'native'
$nativeCrate = Join-Path $nativeRoot 'subnetdesk-core'
$nativeBuildScratch = Join-Path $PSScriptRoot 'tmp-native-build'
$nativeTemp = Join-Path $nativeBuildScratch 'windows-temp'
New-Item -ItemType Directory -Path $nativeTemp, (Join-Path $nativeBuildScratch 'vcpkg-downloads') -Force | Out-Null
$env:TEMP = $nativeTemp
$env:TMP = $nativeTemp
$env:VCPKG_DOWNLOADS = Join-Path $nativeBuildScratch 'vcpkg-downloads'
if (-not $env:CARGO_HOME) { $env:CARGO_HOME = Join-Path $nativeRoot 'cargo-home' }
$localRustBin = Join-Path $nativeRoot 'toolchain\rust-msvc\bin'
if (Test-Path -LiteralPath (Join-Path $localRustBin 'cargo.exe')) { $env:Path = "$localRustBin;$env:Path" }
if (-not (Get-Command cargo -ErrorAction SilentlyContinue)) { throw 'Rust Cargo is required to build the embedded remote desktop core' }

# Native codec builds need VCPKG_ROOT even when the required headers are
# already present. Resolve Visual Studio's bundled vcpkg before checking them.
if (-not $env:VCPKG_ROOT) {
    $vcpkgPath = (Get-Command vcpkg.exe -ErrorAction SilentlyContinue).Source
    if (-not $vcpkgPath) {
        foreach ($candidate in @(
            (Join-Path ${env:ProgramFiles(x86)} 'Microsoft Visual Studio\2022\BuildTools\VC\vcpkg\vcpkg.exe'),
            (Join-Path ${env:ProgramFiles(x86)} 'Microsoft Visual Studio\18\BuildTools\VC\vcpkg\vcpkg.exe'),
            (Join-Path ${env:ProgramFiles(x86)} 'Microsoft Visual Studio\17\BuildTools\VC\vcpkg\vcpkg.exe'),
            (Join-Path $env:ProgramFiles 'Microsoft Visual Studio\2022\BuildTools\VC\vcpkg\vcpkg.exe')
        )) {
            if (Test-Path -LiteralPath $candidate) { $vcpkgPath = $candidate; break }
        }
    }
    if (-not $vcpkgPath) { throw 'vcpkg is required to build the embedded remote desktop core (Opus, VPX, AOM and libyuv)' }
    $env:VCPKG_ROOT = Split-Path -Parent $vcpkgPath
}

# SubnetDesk's Windows core uses Opus, VPX, AOM and libyuv headers during bindgen.
# Resolve these through the pinned vcpkg manifest when the active tree lacks any.
$nativeHeaders = @()
if ($env:VCPKG_ROOT) {
    $nativeInclude = Join-Path $env:VCPKG_ROOT 'installed\x64-windows-static\include'
    $nativeHeaders = @(
        (Join-Path $nativeInclude 'opus\opus_multistream.h'),
        (Join-Path $nativeInclude 'vpx\vp8.h'),
        (Join-Path $nativeInclude 'aom\aom.h'),
        (Join-Path $nativeInclude 'libyuv\basic_types.h')
    )
}
if (@($nativeHeaders | Where-Object { -not (Test-Path -LiteralPath $_) }).Count -gt 0) {
    $vcpkgPath = (Get-Command vcpkg.exe -ErrorAction SilentlyContinue).Source
    if (-not $vcpkgPath) {
        foreach ($candidate in @(
            (Join-Path ${env:ProgramFiles(x86)} 'Microsoft Visual Studio\2022\BuildTools\VC\vcpkg\vcpkg.exe'),
            (Join-Path ${env:ProgramFiles(x86)} 'Microsoft Visual Studio\18\BuildTools\VC\vcpkg\vcpkg.exe'),
            (Join-Path ${env:ProgramFiles(x86)} 'Microsoft Visual Studio\17\BuildTools\VC\vcpkg\vcpkg.exe'),
            (Join-Path $env:ProgramFiles 'Microsoft Visual Studio\2022\BuildTools\VC\vcpkg\vcpkg.exe')
        )) {
            if (Test-Path -LiteralPath $candidate) { $vcpkgPath = $candidate; break }
        }
    }
    if (-not $vcpkgPath) { throw 'vcpkg is required to build the embedded remote desktop core (Opus, VPX, AOM and libyuv)' }
    $env:VCPKG_ROOT = Split-Path -Parent $vcpkgPath
    if ($vcpkgPath -match '\\Microsoft Visual Studio\\2022\\') {
        $env:VCPKG_VISUAL_STUDIO_PATH = Split-Path -Parent (Split-Path -Parent (Split-Path -Parent $vcpkgPath))
        $env:VCPKG_PLATFORM_TOOLSET = 'v143'
    }
    $nativeTriplets = Join-Path $nativeRoot 'triplets'
    $nativePorts = Join-Path $nativeRoot 'ports'
    & $vcpkgPath install "--x-manifest-root=$nativeRoot" "--overlay-triplets=$nativeTriplets" "--overlay-ports=$nativePorts" --triplet x64-windows-static
    if ($LASTEXITCODE -ne 0) { throw 'vcpkg could not install the native media dependencies' }
    $manifestTriplet = Join-Path $nativeRoot 'vcpkg_installed\x64-windows-static'
    $wrapperRoot = Join-Path $nativeRoot 'vcpkg-root'
    $wrapperInstalled = Join-Path $wrapperRoot 'installed'
    $wrapperTriplet = Join-Path $wrapperInstalled 'x64-windows-static'
    New-Item -ItemType Directory -Path $wrapperInstalled -Force | Out-Null
    New-Item -ItemType Directory -Path $wrapperTriplet -Force | Out-Null
    Copy-Item -Path (Join-Path $manifestTriplet '*') -Destination $wrapperTriplet -Recurse -Force
    $env:VCPKG_ROOT = $wrapperRoot
}

$clangCandidates = @()
if ($env:LIBCLANG_PATH) { $clangCandidates += $env:LIBCLANG_PATH }
$clangCandidates += @(
    (Join-Path $nativeBuildScratch 'libclang-py\clang\native'),
    (Join-Path $env:ProgramFiles 'LLVM\bin'),
    (Join-Path ${env:ProgramFiles(x86)} 'Microsoft Visual Studio\18\BuildTools\VC\Tools\Llvm\bin'),
    (Join-Path ${env:ProgramFiles(x86)} 'Microsoft Visual Studio\17\BuildTools\VC\Tools\Llvm\bin')
)
$clangDir = $clangCandidates | Where-Object { Test-Path -LiteralPath (Join-Path $_ 'libclang.dll') } | Select-Object -First 1
if (-not $clangDir) { throw 'libclang.dll is required for the SubnetDesk native build; install LLVM and set LIBCLANG_PATH to its bin directory' }
$env:LIBCLANG_PATH = $clangDir

$nativeBuildRoot = Join-Path $nativeCrate 'target\release'
# The Go toolchain setup may export MinGW as CC for cgo/race builds. Rust's
# Windows MSVC target must select the Visual Studio compiler for its C/C++
# dependencies instead of inheriting that GNU compiler.
$goCC = $env:CC
Remove-Item Env:CC -ErrorAction SilentlyContinue
Push-Location $nativeCrate
try {
    & cargo build --lib --features flutter --release
    if ($LASTEXITCODE -ne 0) { throw 'SubnetDesk native core build failed' }
} finally {
    Pop-Location
    if ($goCC) { $env:CC = $goCC } else { Remove-Item Env:CC -ErrorAction SilentlyContinue }
}
$nativeDLL = Join-Path $nativeBuildRoot 'librustdesk.dll'
if (-not (Test-Path -LiteralPath $nativeDLL -PathType Leaf)) { throw "native core output is missing: $nativeDLL" }

# 工具链无条件加载：以前只在私有 go.exe 存在时才 source，换机器或换目录后行为不一致。
. (Join-Path $rewriteRoot 'toolchain.ps1')

# Let the Wails/Go compiler use the task's writable temporary root instead of
# the shared Codex toolchain cache, which can be read-only in managed sessions.
$buildScratch = Join-Path $env:TEMP 'GeneralStore-build'
$env:GOCACHE = Join-Path $buildScratch 'gocache'
$env:GOTMPDIR = Join-Path $buildScratch 'gotmp'
$env:GOPATH = Join-Path $buildScratch 'gopath'
$env:GOBIN = Join-Path $buildScratch 'bin'
if ($env:GENERALSTORE_GOCACHE) { $env:GOCACHE = [IO.Path]::GetFullPath($env:GENERALSTORE_GOCACHE) }
if ($env:GENERALSTORE_GOTMPDIR) { $env:GOTMPDIR = [IO.Path]::GetFullPath($env:GENERALSTORE_GOTMPDIR) }
New-Item -ItemType Directory -Path $env:GOCACHE, $env:GOTMPDIR, $env:GOPATH, $env:GOBIN -Force | Out-Null

# 版本单一来源：rewrite\VERSION。脚本默认值与 EXE 内的默认值来自同一份文件。
. (Join-Path $PSScriptRoot 'scripts\version.ps1')
$versionDefaults = Read-VersionFile -RepoRoot $PSScriptRoot
if (-not $Version) { $Version = $versionDefaults.Version }
if ($ReleaseSequence -eq 0) { $ReleaseSequence = $versionDefaults.Sequence }
Write-Host ("版本 {0} (序号 {1}) · 来源 rewrite\VERSION" -f $Version, $ReleaseSequence)
foreach ($command in @('go','npm.cmd')) {
    if (-not (Get-Command $command -ErrorAction SilentlyContinue)) { throw "missing tool $command" }
}
if (-not (Get-Command wails -ErrorAction SilentlyContinue)) {
    & go install github.com/wailsapp/wails/v2/cmd/wails@v2.15.0
    if ($LASTEXITCODE -ne 0) { throw 'Wails install failed' }
    $goBin = Join-Path (& go env GOPATH) 'bin'
    $env:Path = "$goBin;$env:Path"
}
Add-Type -AssemblyName System.Drawing
$iconSource = New-Object System.Drawing.Icon((Join-Path $PSScriptRoot 'app.ico'),256,256)
$iconImage = $iconSource.ToBitmap()
New-Item -ItemType Directory -Path (Join-Path $rewriteRoot 'build') -Force | Out-Null
$iconImage.Save((Join-Path $rewriteRoot 'build\appicon.png'),[System.Drawing.Imaging.ImageFormat]::Png)
$iconImage.Dispose()
$iconSource.Dispose()
Push-Location $rewriteRoot
try {
	# The Go packages live at the module root, cmd, and internal. Avoid walking
	# the embedded Rust target tree under native/ during compile checks.
	$goPackages = @('.', './cmd/...', './internal/...')
	# -s -w 剥离符号表与 DWARF 调试信息，发布 EXE 可减重约三成；版本号注入保持不变。
	$ldflags = "-s -w -X main.appVersion=$Version -X main.releaseSequence=$ReleaseSequence"
    if ($UpdatePublicKeyPath) {
        if (-not (Test-Path -LiteralPath $UpdatePublicKeyPath -PathType Leaf)) { throw "missing update public key $UpdatePublicKeyPath" }
        $keyBytes = [System.IO.File]::ReadAllBytes((Resolve-Path -LiteralPath $UpdatePublicKeyPath).Path)
        $keyValue = [Convert]::ToBase64String($keyBytes)
        $ldflags += " -X main.updatePublicKey=$keyValue"
    }
    # The frontend uses the Wails runtime bridge directly and imports no generated
    # wailsjs/go wrappers. Skip generating those unused files during every build.
    $wailsArgs = @('build', '-clean', '-skipbindings', '-m', '-nopackage', '-o', 'GeneralStore.exe', '-ldflags', $ldflags)
    if ($SkipFrontendBuild) { $wailsArgs += '-s' }
    & wails @wailsArgs
    if ($LASTEXITCODE -ne 0) { throw 'build failed' }
    if (-not $SkipChecks) {
        if (-not $SkipTests) {
            & go test @goPackages
            if ($LASTEXITCODE -ne 0) { throw 'checks failed' }
        }
        & go vet @goPackages
        if ($LASTEXITCODE -ne 0) { throw 'checks failed' }
        $checkReport = Join-Path $env:TEMP ('GeneralStore-check-' + [guid]::NewGuid().ToString('N') + '.json')
        # Running the freshly built EXE directly from the workspace can be
        # blocked by the workspace's low-integrity/ACL context and can leave
        # Start-Process -Wait hanging. Copy it to the user's normal program
        # directory, then use an explicit timeout.
        $checkDir = Join-Path $env:LOCALAPPDATA ('GeneralStore-build-check-' + [guid]::NewGuid().ToString('N'))
        $checkExe = Join-Path $checkDir 'GeneralStore.exe'
        New-Item -ItemType Directory -Path $checkDir -Force | Out-Null
        Copy-Item -LiteralPath (Join-Path $rewriteRoot 'build\bin\GeneralStore.exe') -Destination $checkExe -Force
        $checkFrontend = Join-Path $checkDir 'frontend\dist'
        New-Item -ItemType Directory -Path $checkFrontend -Force | Out-Null
        Copy-Item -Path (Join-Path $rewriteRoot 'frontend\dist\*') -Destination $checkFrontend -Recurse -Force
        try {
            $checkProcess = Start-Process -FilePath $checkExe -ArgumentList @('--self-test',('"'+$checkReport+'"')) -WindowStyle Hidden -PassThru
            if (-not $checkProcess.WaitForExit(180000)) {
                Stop-Process -Id $checkProcess.Id -Force -ErrorAction SilentlyContinue
                throw 'self-test failed'
            }
            if ($checkProcess.ExitCode -ne 0 -or -not (Test-Path -LiteralPath $checkReport)) { throw 'self-test failed' }
            $result = Get-Content -LiteralPath $checkReport -Raw | ConvertFrom-Json
            if (-not $result.ok) { throw 'self-test failed' }
        } finally {
            Remove-Item -LiteralPath $checkDir -Recurse -Force -ErrorAction SilentlyContinue
            Remove-Item -LiteralPath $checkReport -Force -ErrorAction SilentlyContinue
        }
    }
    if ($CodeSignThumbprint) {
        $signtool = (Get-Command signtool.exe -ErrorAction SilentlyContinue).Source
        if (-not $signtool) {
            $kits = Join-Path ${env:ProgramFiles(x86)} 'Windows Kits\10\bin'
            $signtool = Get-ChildItem -Path $kits -Filter signtool.exe -Recurse -ErrorAction SilentlyContinue |
                Where-Object { $_.FullName -match '\\x64\\' } |
                Sort-Object FullName -Descending |
                Select-Object -First 1 -ExpandProperty FullName
        }
        if (-not $signtool) { throw 'signtool.exe not found; install Windows SDK or omit CodeSignThumbprint' }
        $builtExe = Join-Path $rewriteRoot 'build\bin\GeneralStore.exe'
        & $signtool sign /sha1 $CodeSignThumbprint /fd SHA256 /tr $TimestampUrl /td SHA256 $builtExe
        if ($LASTEXITCODE -ne 0) { throw 'Authenticode signing failed' }
        & $signtool verify /pa /v $builtExe
        if ($LASTEXITCODE -ne 0) { throw 'Authenticode verification failed' }
    }
    New-Item -ItemType Directory -Path $Destination -Force | Out-Null
    $target = Join-Path $Destination 'GeneralStore.exe'
    Copy-Item -LiteralPath (Join-Path $rewriteRoot 'build\bin\GeneralStore.exe') -Destination $target -Force
    $engineTarget = Join-Path $Destination 'engine'
    New-Item -ItemType Directory -Path $engineTarget -Force | Out-Null
    Copy-Item -LiteralPath $nativeDLL -Destination (Join-Path $engineTarget 'librustdesk.dll') -Force
    Copy-Item -LiteralPath (Join-Path $nativeRoot 'subnetdesk-core\LICENCE') -Destination (Join-Path $Destination 'SubnetDesk-LICENCE.txt') -Force
    $frontendSource = Join-Path $rewriteRoot 'frontend\dist'
    if (-not (Test-Path -LiteralPath (Join-Path $frontendSource 'index.html') -PathType Leaf)) { throw 'frontend output is missing' }
    $frontendTarget = Join-Path $Destination 'frontend\dist'
    New-Item -ItemType Directory -Path $frontendTarget -Force | Out-Null
    Copy-Item -Path (Join-Path $frontendSource '*') -Destination $frontendTarget -Recurse -Force
    Set-Content -LiteralPath (Join-Path $Destination 'app-version.txt') -Value $Version -Encoding ascii
    Write-Host "Built multi-file app package in $Destination"
} finally { Pop-Location }

