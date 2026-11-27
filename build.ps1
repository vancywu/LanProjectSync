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
    [string]$TimestampUrl = 'http://timestamp.digicert.com',
    [switch]$NoNetBird
)
$ErrorActionPreference = 'Stop'
$rewriteRoot = Join-Path $PSScriptRoot 'rewrite'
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
    # Embed application icon, version attributes, and PerMonitorV2 DPI manifest via COFF .syso.
    $manifestPath = Join-Path $rewriteRoot 'app.manifest'
    $sysoPath = Join-Path $rewriteRoot 'rsrc_windows_amd64.syso'
    & go run ./cmd/winresgen -ico (Join-Path $PSScriptRoot 'app.ico') -manifest $manifestPath -version $Version -out $sysoPath
    if ($LASTEXITCODE -ne 0) { throw 'winresgen failed' }
    # The frontend uses the Wails runtime bridge directly and imports no generated
    # wailsjs/go wrappers. Skip generating those unused files during every build.
    $wailsArgs = @('build', '-clean', '-skipbindings', '-m', '-nopackage', '-o', 'GeneralStore.exe', '-ldflags', $ldflags)
    if ($NoNetBird) { $wailsArgs += @('-tags', 'nonetbird') }
    if ($SkipFrontendBuild) { $wailsArgs += '-s' }
    & wails @wailsArgs
    if ($LASTEXITCODE -ne 0) { throw 'build failed' }
    $termHostOut = Join-Path $rewriteRoot 'build\bin\GeneralStore-TermHost.exe'
    & go build -trimpath -ldflags '-s -w -H=windowsgui' -o $termHostOut ./cmd/termhost
    if ($LASTEXITCODE -ne 0) { throw 'termhost build failed' }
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
        Copy-Item -LiteralPath $termHostOut -Destination (Join-Path $checkDir 'GeneralStore-TermHost.exe') -Force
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
        foreach ($signTarget in @((Join-Path $rewriteRoot 'build\bin\GeneralStore.exe'), $termHostOut)) {
            & $signtool sign /sha1 $CodeSignThumbprint /fd SHA256 /tr $TimestampUrl /td SHA256 $signTarget
            if ($LASTEXITCODE -ne 0) { throw 'Authenticode signing failed' }
            & $signtool verify /pa /v $signTarget
            if ($LASTEXITCODE -ne 0) { throw 'Authenticode verification failed' }
        }
    }
    New-Item -ItemType Directory -Path $Destination -Force | Out-Null
    $target = Join-Path $Destination 'GeneralStore.exe'
    Copy-Item -LiteralPath (Join-Path $rewriteRoot 'build\bin\GeneralStore.exe') -Destination $target -Force
    Copy-Item -LiteralPath $termHostOut -Destination (Join-Path $Destination 'GeneralStore-TermHost.exe') -Force
    Remove-Item -LiteralPath (Join-Path $Destination 'engine') -Recurse -Force -ErrorAction SilentlyContinue
    Remove-Item -LiteralPath (Join-Path $Destination 'SubnetDesk-LICENCE.txt') -Force -ErrorAction SilentlyContinue
    $frontendSource = Join-Path $rewriteRoot 'frontend\dist'
    if (-not (Test-Path -LiteralPath (Join-Path $frontendSource 'index.html') -PathType Leaf)) { throw 'frontend output is missing' }
    $frontendTarget = Join-Path $Destination 'frontend\dist'
    New-Item -ItemType Directory -Path $frontendTarget -Force | Out-Null
    Copy-Item -Path (Join-Path $frontendSource '*') -Destination $frontendTarget -Recurse -Force
    Set-Content -LiteralPath (Join-Path $Destination 'app-version.txt') -Value $Version -Encoding ascii
    Write-Host "Built multi-file app package in $Destination"
} finally { Pop-Location }

