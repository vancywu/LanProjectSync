$toolchainRoot = Join-Path $env:USERPROFILE 'Documents\Codex\.tools\lan-project-sync'
$env:GOROOT = Join-Path $toolchainRoot 'go'
$env:GOPATH = Join-Path $toolchainRoot 'packages'
$env:GOBIN = Join-Path $toolchainRoot 'bin'
$env:GOCACHE = Join-Path $toolchainRoot 'cache'
$env:Path = "$env:GOROOT\bin;$env:GOBIN;$env:Path"
