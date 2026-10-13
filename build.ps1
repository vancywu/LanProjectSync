param(
    [string]$Destination = (Join-Path $PSScriptRoot '..'),
    [switch]$SkipChecks,
    [string]$Version = '0.1.2-dev',
    [UInt64]$ReleaseSequence = 0,
    [string]$UpdatePublicKeyPath = ''
)
$ErrorActionPreference = 'Stop'
$rewriteRoot = Join-Path $PSScriptRoot 'rewrite'
$privateGo = Join-Path $env:USERPROFILE 'Documents\Codex\.tools\lan-project-sync\go\bin\go.exe'
if (Test-Path -LiteralPath $privateGo) { . (Join-Path $rewriteRoot 'toolchain.ps1') }
foreach ($command in @('go','npm.cmd')) {
    if (-not (Get-Command $command -ErrorAction SilentlyContinue)) { throw "缺少开发工具 $command" }
}
if (-not (Get-Command wails -ErrorAction SilentlyContinue)) {
    & go install github.com/wailsapp/wails/v2/cmd/wails@v2.15.0
    if ($LASTEXITCODE -ne 0) { throw 'Wails 安装失败' }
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
    $ldflags = "-X main.appVersion=$Version -X main.releaseSequence=$ReleaseSequence"
    if ($UpdatePublicKeyPath) {
        if (-not (Test-Path -LiteralPath $UpdatePublicKeyPath -PathType Leaf)) { throw "找不到更新验签公钥 $UpdatePublicKeyPath" }
        $keyBytes = [System.IO.File]::ReadAllBytes((Resolve-Path -LiteralPath $UpdatePublicKeyPath).Path)
        $keyValue = [Convert]::ToBase64String($keyBytes)
        $ldflags += " -X main.updatePublicKey=$keyValue"
    }
    & wails build -clean -o LanProjectSync.exe -ldflags $ldflags
    if ($LASTEXITCODE -ne 0) { throw '编译失败' }
    if (-not $SkipChecks) {
        & go test ./...
        if ($LASTEXITCODE -ne 0) { throw '功能测试失败' }
        & go vet ./...
        if ($LASTEXITCODE -ne 0) { throw '静态检查失败' }
        $checkReport = Join-Path $env:TEMP ('LanProjectSync-check-' + [guid]::NewGuid().ToString('N') + '.json')
        $checkProcess = Start-Process -FilePath (Join-Path $rewriteRoot 'build\bin\LanProjectSync.exe') -ArgumentList @('--self-test',('"'+$checkReport+'"')) -WindowStyle Hidden -Wait -PassThru
        if ($checkProcess.ExitCode -ne 0 -or -not (Test-Path -LiteralPath $checkReport)) { throw '可执行文件自检失败' }
        $result = Get-Content -LiteralPath $checkReport -Raw | ConvertFrom-Json
        if (-not $result.ok) { throw '可执行文件自检失败' }
        Remove-Item -LiteralPath $checkReport
    }
    New-Item -ItemType Directory -Path $Destination -Force | Out-Null
    $target = Join-Path $Destination 'LanProjectSync.exe'
    Copy-Item -LiteralPath (Join-Path $rewriteRoot 'build\bin\LanProjectSync.exe') -Destination $target -Force
    Write-Host "已更新 $target"
} finally { Pop-Location }
