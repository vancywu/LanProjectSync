param(
    [string]$Destination = (Join-Path $PSScriptRoot '..'),
    [switch]$SkipChecks,
    [switch]$SkipTests,
    # 这四个参数留空时从 rewrite\VERSION 读取；显式传参仍然优先，用于手工构建旧版本。
    [string]$Version = '',
    [UInt64]$ReleaseSequence = 0,
    [string]$FrontendVersion = '',
    [UInt64]$FrontendSequence = 0,
    [string]$UpdatePublicKeyPath = '',
    [string]$CodeSignThumbprint = '',
    [string]$TimestampUrl = 'http://timestamp.digicert.com'
)
$ErrorActionPreference = 'Stop'
$rewriteRoot = Join-Path $PSScriptRoot 'rewrite'

# 工具链无条件加载：以前只在私有 go.exe 存在时才 source，换机器或换目录后行为不一致。
. (Join-Path $rewriteRoot 'toolchain.ps1')

# 版本单一来源：rewrite\VERSION。脚本默认值与 EXE 内的默认值来自同一份文件。
. (Join-Path $PSScriptRoot 'scripts\version.ps1')
$versionDefaults = Read-VersionFile -RepoRoot $PSScriptRoot
if (-not $Version) { $Version = $versionDefaults.Version }
if ($ReleaseSequence -eq 0) { $ReleaseSequence = $versionDefaults.Sequence }
if (-not $FrontendVersion) { $FrontendVersion = $versionDefaults.FrontendVersion }
if ($FrontendSequence -eq 0) { $FrontendSequence = $versionDefaults.FrontendSequence }
Write-Host ("版本 {0} (序号 {1}) · 前端 {2} (序号 {3}) · 来源 rewrite\VERSION" -f $Version, $ReleaseSequence, $FrontendVersion, $FrontendSequence)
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
	$ldflags = "-X main.appVersion=$Version -X main.releaseSequence=$ReleaseSequence -X main.frontendVersion=$FrontendVersion -X main.frontendSequence=$FrontendSequence"
    if ($UpdatePublicKeyPath) {
        if (-not (Test-Path -LiteralPath $UpdatePublicKeyPath -PathType Leaf)) { throw "missing update public key $UpdatePublicKeyPath" }
        $keyBytes = [System.IO.File]::ReadAllBytes((Resolve-Path -LiteralPath $UpdatePublicKeyPath).Path)
        $keyValue = [Convert]::ToBase64String($keyBytes)
        $ldflags += " -X main.updatePublicKey=$keyValue"
    }
    & wails build -clean -o LanProjectSync.exe -ldflags $ldflags
    if ($LASTEXITCODE -ne 0) { throw 'build failed' }
    if (-not $SkipChecks) {
        if (-not $SkipTests) {
            & go test ./...
            if ($LASTEXITCODE -ne 0) { throw 'checks failed' }
        }
        & go vet ./...
        if ($LASTEXITCODE -ne 0) { throw 'checks failed' }
        $checkReport = Join-Path $env:TEMP ('LanProjectSync-check-' + [guid]::NewGuid().ToString('N') + '.json')
        # Running the freshly built EXE directly from the workspace can be
        # blocked by the workspace's low-integrity/ACL context and can leave
        # Start-Process -Wait hanging. Copy it to the user's normal program
        # directory, then use an explicit timeout.
        $checkDir = Join-Path $env:LOCALAPPDATA ('LanProjectSync-build-check-' + [guid]::NewGuid().ToString('N'))
        $checkExe = Join-Path $checkDir 'LanProjectSync.exe'
        New-Item -ItemType Directory -Path $checkDir -Force | Out-Null
        Copy-Item -LiteralPath (Join-Path $rewriteRoot 'build\bin\LanProjectSync.exe') -Destination $checkExe -Force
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
        $builtExe = Join-Path $rewriteRoot 'build\bin\LanProjectSync.exe'
        & $signtool sign /sha1 $CodeSignThumbprint /fd SHA256 /tr $TimestampUrl /td SHA256 $builtExe
        if ($LASTEXITCODE -ne 0) { throw 'Authenticode signing failed' }
        & $signtool verify /pa /v $builtExe
        if ($LASTEXITCODE -ne 0) { throw 'Authenticode verification failed' }
    }
    New-Item -ItemType Directory -Path $Destination -Force | Out-Null
    $target = Join-Path $Destination 'LanProjectSync.exe'
    Copy-Item -LiteralPath (Join-Path $rewriteRoot 'build\bin\LanProjectSync.exe') -Destination $target -Force
    Write-Host "Built $target"
} finally { Pop-Location }

