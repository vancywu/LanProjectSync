param(
    # 留空时从 rewrite\VERSION 读取；显式传参仍然优先，用于重建历史版本。
    [string]$Version = '',
    [UInt64]$Sequence = 0,
    [Parameter(Mandatory = $true)][string]$Destination,
    [Parameter(Mandatory = $true)][string]$PublicKeyPath,
    [Parameter(Mandatory = $true)][string]$PrivateKeyPath,
    [string]$Notes = '',
    [switch]$SkipBuild,
    [switch]$SkipFrontendBuild,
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
. (Join-Path $PSScriptRoot 'code-signing.ps1')
$versionDefaults = Read-VersionFile -RepoRoot $repo
if (-not $Version) { $Version = $versionDefaults.Version }
if ($Sequence -eq 0) { $Sequence = $versionDefaults.Sequence }
# 已发布的版本与序号不可复用：脚本参数不得低于 VERSION 里的当前值。
Assert-VersionAtLeast -Sequence $Sequence -Minimum $versionDefaults.Sequence
Write-Host ("发布 {0} (序号 {1})" -f $Version, $Sequence)
$destinationPath = [IO.Path]::GetFullPath($Destination)
New-Item -ItemType Directory -Path $destinationPath -Force | Out-Null

$installer = Join-Path $destinationPath 'GeneralStore-Setup.exe'
$manifest = Join-Path $destinationPath 'update-manifest.json'
$stageParent = (Resolve-Path -LiteralPath ([IO.Path]::GetTempPath())).ProviderPath
$stageDir = Join-Path $stageParent ('GeneralStore-release-' + [guid]::NewGuid().ToString('N'))

try {
    New-Item -ItemType Directory -Path $stageDir | Out-Null
    $stageExe = ''
    $candidateInstaller = $installer
    $candidateManifest = Join-Path $stageDir 'update-manifest.json'
    if (-not $SkipBuild) {
        & (Join-Path $repo 'build.ps1') -Version $Version -ReleaseSequence $Sequence -UpdatePublicKeyPath $PublicKeyPath -Destination $stageDir -SkipChecks:$SkipChecks -SkipTests:$SkipTests -SkipFrontendBuild:$SkipFrontendBuild -CodeSignThumbprint $CodeSignThumbprint -TimestampUrl $TimestampUrl
        if ($LASTEXITCODE -ne 0) { throw 'build failed' }

        $stageExe = Join-Path $stageDir 'GeneralStore.exe'
        $termHost = Join-Path $stageDir 'GeneralStore-TermHost.exe'
        if (-not (Test-Path -LiteralPath $stageExe)) { throw "missing $stageExe" }
        if (-not (Test-Path -LiteralPath $termHost)) { throw "missing $termHost" }
        if (-not (Test-Path -LiteralPath (Join-Path $stageDir 'frontend\dist\index.html'))) { throw 'frontend build output is missing' }

        Copy-Item -LiteralPath (Join-Path $PSScriptRoot 'install.ps1'), (Join-Path $PSScriptRoot 'uninstall.ps1') -Destination $stageDir -Force
        $packageDir = Join-Path $stageDir 'package'
        & (Join-Path $PSScriptRoot 'package-installer.ps1') -SourceDir $stageDir -OutputDir $packageDir -Version $Version
        if ($LASTEXITCODE -ne 0) { throw 'installer packaging failed' }
        $candidateInstaller = Join-Path $packageDir 'GeneralStore-Setup.exe'
    } elseif (-not (Test-Path -LiteralPath $installer)) {
        throw "missing $installer (or omit -SkipBuild to rebuild)"
    }

    if ($CodeSignThumbprint) {
        if ($SkipBuild) {
            Assert-GeneralStoreCodeSignature -Path $candidateInstaller -Thumbprint $CodeSignThumbprint
        } else {
            Invoke-GeneralStoreCodeSigning -Paths $candidateInstaller -Thumbprint $CodeSignThumbprint -TimestampUrl $TimestampUrl
        }
    }

    Push-Location $rewrite
    try {
        & go run ./cmd/release -platform windows -arch amd64 -asset $candidateInstaller -version $Version -sequence $Sequence -notes $Notes -private $PrivateKeyPath -out $candidateManifest
        if ($LASTEXITCODE -ne 0) { throw 'installer manifest signing failed' }
        if ($stageExe -and (Test-Path -LiteralPath $stageExe)) {
            & go run ./cmd/release-verifier -exe $candidateInstaller -app-exe $stageExe -manifest $candidateManifest -public-key $PublicKeyPath -version $Version -sequence $Sequence
        } else {
            & go run ./cmd/release-verifier -exe $candidateInstaller -manifest $candidateManifest -public-key $PublicKeyPath -version $Version -sequence $Sequence
        }
        if ($LASTEXITCODE -ne 0) { throw 'installer manifest verification failed' }
    } finally {
        Pop-Location
    }
    if (-not $SkipBuild) { Copy-Item -LiteralPath $candidateInstaller -Destination $installer -Force }
    Copy-Item -LiteralPath $candidateManifest -Destination $manifest -Force
} finally {
    if (Test-Path -LiteralPath $stageDir) {
        $resolved = Get-Item -LiteralPath $stageDir -Force
        if ($resolved.FullName -eq $stageDir -and (Split-Path -Parent $resolved.FullName) -eq $stageParent -and
            -not ($resolved.Attributes -band [IO.FileAttributes]::ReparsePoint)) {
            Remove-Item -LiteralPath $resolved.FullName -Recurse -Force
        }
    }
}

Write-Host 'Windows 发布产物（仅保留规范文件，SHA-256）：'
foreach ($name in @('GeneralStore-Setup.exe', 'update-manifest.json')) {
    $item = Join-Path $destinationPath $name
    if (-not (Test-Path -LiteralPath $item -PathType Leaf)) { throw "发布产物缺失：$item" }
    $hash = (Get-FileHash -Algorithm SHA256 -LiteralPath $item).Hash.ToLowerInvariant()
    Write-Host ("  {0}  {1}" -f $hash, $name)
}

# 把 CHANGELOG.md 的“未发布”小节归档成这次的版本号。
if (-not $SkipChangelog) {
    $changelog = Join-Path $repo 'CHANGELOG.md'
    if (Update-Changelog -Path $changelog -Version $Version -Sequence $Sequence) {
        Write-Host "CHANGELOG.md：未发布小节已归档为 $Version（序号 $Sequence）"
    }
}
