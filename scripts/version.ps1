# 版本读取辅助脚本。被 build.ps1 / release.ps1 / release-frontend.ps1 / verify.ps1 点源加载。
# 版本与发布序号的单一来源是 rewrite\VERSION；脚本不再各自硬编码默认值。

function Read-VersionFile {
    param([Parameter(Mandatory = $true)][string]$RepoRoot)
    $path = Join-Path (Join-Path $RepoRoot 'rewrite') 'VERSION'
    if (-not (Test-Path -LiteralPath $path)) {
        throw "缺少版本单一来源：$path"
    }
    $values = [ordered]@{}
    # 必须显式按 UTF-8 读：PowerShell 5.1 的 Get-Content 默认按本地代码页解码，
    # 会把中文注释里的字节对成非法序列，甚至吞掉紧随其后的换行，导致行被并起来。
    $lines = [IO.File]::ReadAllLines($path, (New-Object Text.UTF8Encoding($false)))
    $lineNumber = 0
    foreach ($raw in $lines) {
        $lineNumber++
        $line = $raw.Trim()
        if ($lineNumber -eq 1) { $line = $line.TrimStart([char]0xFEFF) }
        if (-not $line -or $line.StartsWith('#')) { continue }
        $parts = $line.Split('=', 2)
        if ($parts.Count -ne 2) { throw "VERSION 第 $lineNumber 行缺少 '='：$line" }
        $key = $parts[0].Trim().ToLower()
        $value = $parts[1].Trim()
        if (-not $value) { throw "VERSION 的 $key 为空（第 $lineNumber 行）" }
        switch ($key) {
            'version'           { $values.Version = $value }
            'sequence'          { $values.Sequence = $value }
            'frontend_version'  { $values.FrontendVersion = $value }
            'frontend_sequence' { $values.FrontendSequence = $value }
            default             { throw "VERSION 含未知字段：$key（第 $lineNumber 行）" }
        }
    }    foreach ($required in @('Version', 'Sequence', 'FrontendVersion', 'FrontendSequence')) {
        if (-not $values.Contains($required)) { throw "VERSION 缺少字段：$required" }
    }
    foreach ($key in @('Sequence', 'FrontendSequence')) {
        $parsed = [UInt64]0
        if (-not [UInt64]::TryParse([string]$values[$key], [ref]$parsed) -or $parsed -eq 0) {
            throw "VERSION 的 $key 必须是大于 0 的整数，实际：$($values[$key])"
        }
        $values[$key] = $parsed
    }
    return [pscustomobject]$values
}

function Assert-VersionAtLeast {
    # 校验脚本参数不低于 VERSION 里的默认值：已发布的版本与序号不可复用。
    param(
        [Parameter(Mandatory = $true)][ValidateScript({ $_ -eq [UInt64]$_ })][UInt64]$Sequence,
        [Parameter(Mandatory = $true)][UInt64]$Minimum
    )
    if ($Sequence -lt $Minimum) {
        throw "发布序号 $Sequence 低于 VERSION 中的 $Minimum；已发布的版本与序号不可复用。"
    }
}

# 把 CHANGELOG.md 的“未发布”小节归档成具体版本，并重新留一个空的未发布节。
# 发布脚本调用；单独成函数是为了能在临时文件上验证，而不必真的发一次版。
function Update-Changelog {
    param(
        [Parameter(Mandatory = $true)][string]$Path,
        [Parameter(Mandatory = $true)][string]$Version,
        [Parameter(Mandatory = $true)][UInt64]$Sequence,
        [string]$Date = (Get-Date -Format 'yyyy-MM-dd')
    )
    if (-not (Test-Path -LiteralPath $Path)) { throw "缺少变更记录：$Path" }
    $utf8 = New-Object Text.UTF8Encoding($false)
    $text = [IO.File]::ReadAllText($Path, $utf8)
    if ($text.Contains("## $Version")) {
        Write-Warning "CHANGELOG 已存在 $Version 的小节，保持不变"
        return $false
    }
    $pattern = '(?m)^## 未发布[ \t]*\r?\n'
    if ($text -notmatch $pattern) { throw "CHANGELOG 缺少 '## 未发布' 小节，无法归档" }
    $section = "## 未发布" + "`n`n" + "（暂无：发布时本小节会自动归档到下面的版本标题）" + "`n`n" + "## $Version（序号 $Sequence，$Date）" + "`n"
    $updated = [regex]::Replace($text, $pattern, { param($m) $section }, 1)
    [IO.File]::WriteAllText($Path, $updated, $utf8)
    return $true
}
