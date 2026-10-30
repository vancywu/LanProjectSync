param(
    # 留空时从 rewrite\VERSION 读取；显式传参仍然优先，用于重建历史版本。
    [string]$Version = '',
    [UInt64]$Sequence = 0,
    [string]$FrontendVersion = '',
    [UInt64]$FrontendSequence = 0,
    [Parameter(Mandatory = $true)][string]$Destination,
    [Parameter(Mandatory = $true)][string]$PublicKeyPath,
    [Parameter(Mandatory = $true)][string]$PrivateKeyPath,
    [string]$Notes = '',
    [switch]$SkipBuild,
    # 归档 CHANGELOG 的小节会改动仓库文件；脚本化重建历史版本时可关掉。
    [switch]$SkipChangelog,
    [switch]$SkipChecks,
    [switch]$SkipTests,
    [string]$CodeSignThumbprint = '',
    [string]$TimestampUrl = 'http://timestamp.digicert.com'
)
$ErrorActionPreference = 'Stop'
$repo = Split-Path -Parent $PSScriptRoot
$rewrite = Join-Path $repo 'rewrite'
. (Join-Path $rewrite 'toolchain.ps1')
. (Join-Path $PSScriptRoot 'version.ps1')
$versionDefaults = Read-VersionFile -RepoRoot $repo
if (-not $Version) { $Version = $versionDefaults.Version }
if ($Sequence -eq 0) { $Sequence = $versionDefaults.Sequence }
if (-not $FrontendVersion) { $FrontendVersion = $versionDefaults.FrontendVersion }
if ($FrontendSequence -eq 0) { $FrontendSequence = $versionDefaults.FrontendSequence }
# 已发布的版本与序号不可复用：脚本参数不得低于 VERSION 里的当前值。
Assert-VersionAtLeast -Sequence $Sequence -Minimum $versionDefaults.Sequence
Assert-VersionAtLeast -Sequence $FrontendSequence -Minimum $versionDefaults.FrontendSequence
Write-Host ("发布 {0} (序号 {1}) · 前端 {2} (序号 {3})" -f $Version, $Sequence, $FrontendVersion, $FrontendSequence)
$destinationPath = [IO.Path]::GetFullPath($Destination)
New-Item -ItemType Directory -Path $destinationPath -Force | Out-Null
$exe = Join-Path $destinationPath 'GeneralStore.exe'
$manifest = Join-Path $destinationPath 'update-manifest.json'
$frontendZip = Join-Path $destinationPath 'GeneralStore-frontend.zip'
$frontendManifest = Join-Path $destinationPath 'frontend-manifest.json'
$notesPath = Join-Path $destinationPath 'RELEASE-NOTES.md'
$zip = Join-Path $destinationPath ("GeneralStore-$Version-win64.zip")
$installer = Join-Path $destinationPath 'GeneralStore-Setup.exe'

if (-not $SkipBuild) {
    & (Join-Path $repo 'build.ps1') -Version $Version -ReleaseSequence $Sequence -FrontendVersion $FrontendVersion -FrontendSequence $FrontendSequence -UpdatePublicKeyPath $PublicKeyPath -Destination $destinationPath -SkipChecks:$SkipChecks -SkipTests:$SkipTests -CodeSignThumbprint $CodeSignThumbprint -TimestampUrl $TimestampUrl
    if ($LASTEXITCODE -ne 0) { throw 'build failed' }
}
if (-not (Test-Path -LiteralPath $exe)) { throw "missing $exe" }
if (-not (Test-Path -LiteralPath (Join-Path $destinationPath 'engine\librustdesk.dll'))) { throw 'native remote desktop engine is missing' }
if (-not (Test-Path -LiteralPath (Join-Path $rewrite 'frontend\dist\index.html'))) { throw 'frontend build output is missing' }
Compress-Archive -Path (Join-Path $rewrite 'frontend\dist\*') -DestinationPath $frontendZip -CompressionLevel Optimal -Force
if (-not (Test-Path -LiteralPath $notesPath)) {
    # LF 行尾、无 BOM：与 .gitattributes 对 *.md 的约定一致。
    [IO.File]::WriteAllText($notesPath, "# GeneralStore $Version`n`n$Notes`n", (New-Object Text.UTF8Encoding($false)))
}

Copy-Item -LiteralPath (Join-Path $PSScriptRoot 'install.ps1'), (Join-Path $PSScriptRoot 'uninstall.ps1') -Destination $destinationPath -Force
Push-Location $rewrite
try {
    & go run ./cmd/release -asset $frontendZip -product lan-project-sync-frontend -asset-name GeneralStore-frontend.zip -version $FrontendVersion -sequence $FrontendSequence -notes $Notes -private $PrivateKeyPath -out $frontendManifest
    if ($LASTEXITCODE -ne 0) { throw 'frontend manifest signing failed' }
    & go run ./cmd/release-verifier -exe $frontendZip -manifest $frontendManifest -public-key $PublicKeyPath -version $FrontendVersion -sequence $FrontendSequence
    if ($LASTEXITCODE -ne 0) { throw 'frontend manifest verification failed' }
} finally {
    Pop-Location
}
& (Join-Path $PSScriptRoot 'package-installer.ps1') -SourceDir $destinationPath -OutputDir $destinationPath -Version $Version
if ($LASTEXITCODE -ne 0) { throw 'installer packaging failed' }
Push-Location $rewrite
try {
    & go run ./cmd/release -asset $installer -version $Version -sequence $Sequence -notes $Notes -private $PrivateKeyPath -out $manifest
    if ($LASTEXITCODE -ne 0) { throw 'installer manifest signing failed' }
	& go run ./cmd/release-verifier -exe $installer -app-exe $exe -manifest $manifest -public-key $PublicKeyPath -version $Version -sequence $Sequence
    if ($LASTEXITCODE -ne 0) { throw 'installer manifest verification failed' }
} finally {
    Pop-Location
}
Compress-Archive -Path $exe, $installer, (Join-Path $destinationPath 'engine'), (Join-Path $destinationPath 'frontend'), (Join-Path $destinationPath 'SubnetDesk-LICENCE.txt'), $manifest, $frontendZip, $frontendManifest, $notesPath, (Join-Path $PSScriptRoot 'install.ps1'), (Join-Path $PSScriptRoot 'uninstall.ps1'), (Join-Path $destinationPath 'app-version.txt') -DestinationPath $zip -CompressionLevel Optimal -Force
# 校验和清单落盘。以前只 Write-Host 打印，SHA256SUMS.txt 是手工生成的，
# 所以漏掉了 install/uninstall/RELEASE-NOTES，而且行尾是 CRLF，sha256sum -c 会全部失败。
# 现在：对发布目录里的全部产物求哈希，使用 LF 行尾与小写文件名相对路径，
# sha256sum -c 与 certutil 都能直接消费。
$sumsPath = Join-Path $destinationPath 'SHA256SUMS.txt'
$expectedNames = @((
    (Split-Path -Leaf $zip),
    'GeneralStore.exe',
    'engine/librustdesk.dll',
    'SubnetDesk-LICENCE.txt',
    'update-manifest.json',
    'GeneralStore-frontend.zip',
    'frontend-manifest.json',
    'RELEASE-NOTES.md',
    'install.ps1',
    'uninstall.ps1',
    'GeneralStore-Setup.exe',
    'app-version.txt'
))
$present = @(
    Get-ChildItem -LiteralPath $destinationPath -File | ForEach-Object { $_.Name }
    )
$stray = @($present | Where-Object { $_ -notin $expectedNames -and $_ -ne 'SHA256SUMS.txt' })
if ($stray) { Write-Warning "发布目录含计划外文件（不会写入清单）：$($stray -join ', ')" }
$lines = foreach ($name in $expectedNames) {
    $item = Join-Path $destinationPath $name
    if (-not (Test-Path -LiteralPath $item -PathType Leaf)) { throw "发布产物缺失，无法生成校验和：$item" }
    "{0}  {1}" -f (Get-FileHash -Algorithm SHA256 -LiteralPath $item).Hash.ToLowerInvariant(), $name
}
[IO.File]::WriteAllText($sumsPath, (($lines -join "`n") + "`n"), (New-Object Text.UTF8Encoding($false)))
Write-Host "SHA256SUMS.txt：$($lines.Count) 个产物，LF 行尾"
$lines | ForEach-Object { Write-Host ("  {0}" -f $_) }
Write-Host "校验：Set-Location '$destinationPath'; sha256sum -c SHA256SUMS.txt"

# 把 CHANGELOG.md 的“未发布”小节归档成这次的版本号。之前发布完还要手工改一次
# 变更记录，忘了就会出现“代码是 0.10.7、CHANGELOG 还写着未发布”的情况。
if (-not $SkipChangelog) {
    $changelog = Join-Path $repo 'CHANGELOG.md'
    if (Update-Changelog -Path $changelog -Version $Version -Sequence $Sequence) {
        Write-Host "CHANGELOG.md：未发布小节已归档为 $Version（序号 $Sequence）"
    }
}
