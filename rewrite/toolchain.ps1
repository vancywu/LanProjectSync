$toolchainRoot = Join-Path $env:USERPROFILE 'Documents\Codex\.tools\lan-project-sync'
$env:GOROOT = Join-Path $toolchainRoot 'go'
if ($env:GENERALSTORE_GOROOT) {
    $requestedGoRoot = [IO.Path]::GetFullPath($env:GENERALSTORE_GOROOT)
    if (-not (Test-Path -LiteralPath (Join-Path $requestedGoRoot 'bin\go.exe') -PathType Leaf)) {
        throw "GENERALSTORE_GOROOT does not contain bin\go.exe: $requestedGoRoot"
    }
    $env:GOROOT = $requestedGoRoot
}
$env:GOPATH = Join-Path $toolchainRoot 'packages'
$env:GOBIN = Join-Path $toolchainRoot 'bin'
if ($env:GENERALSTORE_GOPATH) { $env:GOPATH = [IO.Path]::GetFullPath($env:GENERALSTORE_GOPATH) }
if ($env:GENERALSTORE_GOBIN) { $env:GOBIN = [IO.Path]::GetFullPath($env:GENERALSTORE_GOBIN) }
if ($env:GENERALSTORE_GOMODCACHE) { $env:GOMODCACHE = [IO.Path]::GetFullPath($env:GENERALSTORE_GOMODCACHE) }
$goCachePath = Join-Path $toolchainRoot 'cache'
if ($env:GENERALSTORE_GOCACHE) {
    $goCachePath = [IO.Path]::GetFullPath($env:GENERALSTORE_GOCACHE)
}
$env:GOCACHE = $goCachePath
$env:Path = "$env:GOROOT\bin;$env:GOBIN;$env:Path"

# -race 需要 cgo：把本机 MinGW 的 gcc 加进 PATH（存在才加，缺失时 -Race 档会给出安装提示）。
$mingwBin = Join-Path $toolchainRoot 'mingw64\bin'
if (Test-Path -LiteralPath (Join-Path $mingwBin 'gcc.exe')) {
    $env:Path = "$mingwBin;$env:Path"
    $env:CC = Join-Path $mingwBin 'gcc.exe'
}

# 固定工具链：显式声明跟随 go.mod 里的版本，不再依赖 GOTOOLCHAIN=auto 的静默下载行为。
# 本地 GOROOT 版本不足时会按这条声明解析出确定的工具链，构建可复现。
$goMod = Join-Path $PSScriptRoot 'go.mod'
$required = 'local'
if (Test-Path -LiteralPath $goMod) {
    $declared = Select-String -LiteralPath $goMod -Pattern '^go\s+([0-9][0-9.]*)\s*$' | Select-Object -First 1
    if ($declared) { $required = 'go' + $declared.matches[0].Groups[1].Value }
}
$env:GOTOOLCHAIN = if ($env:GENERALSTORE_GOROOT) { 'local' } else { $required }

# 测试临时二进制集中到这里：路径稳定、可预授权、可一键清理，不再每次产生新临时目录里的新 EXE。
$goTempPath = Join-Path $toolchainRoot 'gotmp'
if ($env:GENERALSTORE_GOTMPDIR) {
    $goTempPath = [IO.Path]::GetFullPath($env:GENERALSTORE_GOTMPDIR)
}
$env:GOTMPDIR = $goTempPath
New-Item -ItemType Directory -Path $env:GOTMPDIR -Force | Out-Null
