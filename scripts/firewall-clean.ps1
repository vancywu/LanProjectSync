<#
.SYNOPSIS
    审计并整理本机的 Windows 防火墙规则。

.DESCRIPTION
    这台机器因为反复运行 go test、反复构建未签名 EXE，堆积了大量按程序路径匹配的入站放行规则
    （engine.test.exe、lanprojectsync.test.exe、各次试验版 EXE）。这些规则 remote=Any、localport=Any，
    既无法审计；而且程序路径每次不同，所以每次都要重新放行。

    默认只审计与报告，不需要管理员权限。加 -Apply 才会：
      1. 删除全部测试二进制与试验版 EXE 的遗留规则；
      2. 删除全部旧的 lanprojectsync.exe 程序规则；
      3. 建立 5 条小而明确的端口规则（端口规则不绑定程序路径，换目录/换版本/重新构建都不再弹窗）：
         · GeneralStore 传输       TCP 47831        仅局域网段
         · GeneralStore 发现       UDP 47832        仅局域网段
         · GeneralStore 测试回环   TCP+UDP 49152-65535  仅 127.0.0.1
         · GeneralStore 控制服务   TCP 49152-65535      仅 127.0.0.1（--web / --serve）

    局域网段自动从本机私有网段推断，但会跳过 WSL / Hyper-V / VPN / 环回这类虚拟接口。
    实验室网段不在自动结果里时，用 -LanSubnets 显式指定。

.EXAMPLE
    .\scripts\firewall-clean.ps1                                   # 审计与预览
    .\scripts\firewall-clean.ps1 -Apply                            # 整理（自动请求管理员权限）
    .\scripts\firewall-clean.ps1 -Apply -LanSubnets 192.168.3.0/24 # 显式指定局域网段
#>
[CmdletBinding()]
param(
    [switch]$Apply,
    [string[]]$LanSubnets = @(),
    [int]$TcpPort = 47831,
    [int]$UdpPort = 47832,
    [string]$Profiles = 'Private,Public',
    [string]$ExcludeInterfaces = 'vEthernet|WSL|Hyper-V|Loopback|TAP|utun|VPN|Virtual',
    [switch]$PreauthorizeGoBuild,
    [string]$GOTMPDIR = (Join-Path $env:USERPROFILE 'Documents\Codex\.tools\lan-project-sync\gotmp')
)
$ErrorActionPreference = 'Stop'
$sw = [Diagnostics.Stopwatch]::StartNew()
$ProfileList = @($Profiles.Split(',') | ForEach-Object { $_.Trim() })

$isAdmin = (New-Object Security.Principal.WindowsPrincipal([Security.Principal.WindowsIdentity]::GetCurrent())).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)
if ($Apply -and -not $isAdmin) {
    Write-Host '-Apply 需要管理员权限，正在请求提权……' -ForegroundColor Yellow
    $argLine = '-Apply'
    if ($LanSubnets) { $argLine += ' -LanSubnets ' + ($LanSubnets -join ',') }
    if ($Profiles -ne 'Private,Public') { $argLine += " -Profiles '$Profiles'" }
    if ($ExcludeInterfaces -ne 'vEthernet|WSL|Hyper-V|Loopback|TAP|utun|VPN|Virtual') { $argLine += " -ExcludeInterfaces '$ExcludeInterfaces'" }
    if ($PreauthorizeGoBuild) { $argLine += ' -PreauthorizeGoBuild' }
    Start-Process -FilePath powershell.exe -Verb RunAs -ArgumentList @('-NoProfile','-ExecutionPolicy','Bypass','-File',"`"$PSCommandPath`"", $argLine)
    return
}

# 遗留规则：go test 生成的 *.test.exe，以及历次试验构建的 EXE。
$stalePattern = '(\.test\.exe$|^(lanprojectsync|generalstore)-trial)'
$appPattern = '^(lanprojectsync|generalstore)(\.exe)?$'

Write-Host '== 规则审计 ==' -ForegroundColor Cyan
# 一次性枚举所有规则的过滤器再本地关联：逐条调用 Get-NetFirewall*Filter 在两千条规则上会慢到分钟级。
$all = @(Get-NetFirewallRule -ErrorAction SilentlyContinue)
Write-Host ('本机规则总数：{0}' -f $all.Count)
$stale = @($all | Where-Object { $_.DisplayName -match $stalePattern })
$app = @($all | Where-Object { $_.DisplayName -match $appPattern -and $_.DisplayName -notmatch $stalePattern })
$managed = @($all | Where-Object { $_.DisplayName -like 'GeneralStore *' -or $_.DisplayName -like 'LanProjectSync *' })
Write-Host ('  测试/试验遗留规则：{0} 条' -f $stale.Count)
Write-Host ('  旧 lanprojectsync.exe 程序规则：{0} 条' -f $app.Count)
Write-Host ('  本脚本管理的端口规则：{0} 条' -f $managed.Count)
foreach ($group in ($stale | Group-Object DisplayName | Sort-Object Count -Descending | Select-Object -First 12)) {
    Write-Host ('    {0} × {1}' -f $group.Name, $group.Count)
}
if ($app.Count -gt 0) {
    Write-Host '  旧应用规则绑定的程序路径（去重，最多 12 条）：'
    $sample = @($app | Select-Object -First 60)
    $names = @($sample | ForEach-Object { $_.Name })
    $filterMap = @{}
    foreach ($f in @(Get-NetFirewallApplicationFilter -ErrorAction SilentlyContinue | Where-Object { $names -contains $_.RuleName })) {
        $filterMap[$f.RuleName] = $f.Program
    }
    foreach ($program in @($names | ForEach-Object { $filterMap[$_] } | Where-Object { $_ } | Sort-Object -Unique | Select-Object -First 12)) {
        Write-Host ('    ' + $program)
    }
}
Write-Host '  这些规则 remote=Any、localport=Any、按程序路径匹配：程序一换路径就要重新放行。' -ForegroundColor Yellow

# 局域网段推断
if (-not $LanSubnets) {
    $detected = @{}
    Write-Host ''
    Write-Host '== 网段推断 ==' -ForegroundColor Cyan
    foreach ($ip in @(Get-NetIPAddress -AddressFamily IPv4 -ErrorAction SilentlyContinue)) {
        if ($ip.PrefixOrigin -eq 'WellKnown' -or $ip.IPAddress -like '127.*' -or $ip.IPAddress -like '169.254.*') { continue }
        if ($ip.InterfaceAlias -match $ExcludeInterfaces) {
            Write-Host ('  跳过虚拟接口：{0} ({1})' -f $ip.InterfaceAlias, $ip.IPAddress) -ForegroundColor DarkGray
            continue
        }
        $octets = @($ip.IPAddress.Split('.') | ForEach-Object { [int]$_ })
        $private = ($octets[0] -eq 10) -or ($octets[0] -eq 192 -and $octets[1] -ge 168 -and $octets[1] -le 169) -or ($octets[0] -ge 172 -and $octets[0] -le 31)
        if (-not $private) { continue }
        if ($ip.PrefixLength -ge 24) { $network = ('{0}.{1}.{2}.0' -f $octets[0], $octets[1], $octets[2]); $mask = '/24' }
        elseif ($ip.PrefixLength -ge 16) { $network = ('{0}.{1}.0.0' -f $octets[0], $octets[1]); $mask = '/16' }
        else { $network = ('{0}.0.0.0' -f $octets[0]); $mask = '/8' }
        $detected[$network + $mask] = $ip.InterfaceAlias
    }
    if ($detected.Count -eq 0) { throw '没有检测到私有网段；请用 -LanSubnets 显式指定，例如 -LanSubnets 192.168.3.0/24' }
    $LanSubnets = @($detected.Keys | Sort-Object)
    Write-Host '  将使用的局域网段（可删可加，删加请用 -LanSubnets）：'
    foreach ($entry in $detected.GetEnumerator()) { Write-Host ('    {0}  ← {1}' -f $entry.Key, $entry.Value) }
} else {
    Write-Host ('  使用显式指定的网段：{0}' -f ($LanSubnets -join ', '))
}
Write-Host ''
Write-Host '== 将要建立的端口规则 ==' -ForegroundColor Cyan
Write-Host ('  作用配置文件：{0}' -f ($ProfileList -join ','))
Write-Host ('  1. GeneralStore 传输       TCP {0}       remote={1}' -f $TcpPort, ($LanSubnets -join ','))
Write-Host ('  2. GeneralStore 发现       UDP {0}       remote={1}' -f $UdpPort, ($LanSubnets -join ','))
Write-Host '  3. GeneralStore 测试回环   TCP 49152-65535 remote=127.0.0.1'
Write-Host '  4. GeneralStore 测试回环   UDP 49152-65535 remote=127.0.0.1'
Write-Host '  5. GeneralStore 控制服务   TCP 49152-65535 remote=127.0.0.1'
if ($PreauthorizeGoBuild) { Write-Host ('  6. 预授权 GOTMPDIR 内的测试二进制：{0}' -f $GOTMPDIR) }

if (-not $Apply) {
    Write-Host ''
    Write-Host ('审计用时 {0}s。预览模式：没有增删任何规则；加 -Apply 才执行（会自动请求管理员权限）。' -f [math]::Round($sw.Elapsed.TotalSeconds, 1)) -ForegroundColor Yellow
    return
}

Write-Host ''
Write-Host '== 执行 ==' -ForegroundColor Cyan
$removed = 0
$failed = 0
foreach ($rule in @($stale + $app + $managed)) {
    try { Remove-NetFirewallRule -Name $rule.Name -ErrorAction Stop; $removed++ }
    catch { $failed++; Write-Warning ('删除失败：' + $rule.DisplayName + ' · ' + $_.Exception.Message) }
}
Write-Host ('已删除遗留与旧规则：{0} 条（失败 {1} 条）' -f $removed, $failed)

function Ensure-PortRule {
    param([string]$Name, [string]$Protocol, [string]$LocalPort, [string[]]$RemoteAddresses, [string]$Description)
    New-NetFirewallRule -DisplayName $Name -Direction Inbound -Action Allow -Protocol $Protocol -LocalPort $LocalPort -RemoteAddress $RemoteAddresses -Profile $ProfileList -Description $Description | Out-Null
    Write-Host ('  已建立：{0} ({1} {2})' -f $Name, $Protocol, $LocalPort)
}

Ensure-PortRule -Name 'GeneralStore 传输' -Protocol TCP -LocalPort ([string]$TcpPort) -RemoteAddresses $LanSubnets -Description 'GeneralStore 传输端口，仅允许局域网段；不绑定程序路径，换版本或换目录不再弹窗'
Ensure-PortRule -Name 'GeneralStore 发现' -Protocol UDP -LocalPort ([string]$UdpPort) -RemoteAddresses $LanSubnets -Description 'GeneralStore UDP 设备发现，仅允许局域网段'
Ensure-PortRule -Name 'GeneralStore 测试回环' -Protocol TCP -LocalPort '49152-65535' -RemoteAddresses @('127.0.0.1') -Description 'Go 测试双端内核的回环 TCP 通信；远端仅环回'
Ensure-PortRule -Name 'GeneralStore 测试回环 UDP' -Protocol UDP -LocalPort '49152-65535' -RemoteAddresses @('127.0.0.1') -Description 'Go 测试的回环 UDP 通信；远端仅环回'
Ensure-PortRule -Name 'GeneralStore 控制服务' -Protocol TCP -LocalPort '49152-65535' -RemoteAddresses @('127.0.0.1') -Description '浏览器模式 --web / --serve 的本机控制服务；远端仅环回'

if ($PreauthorizeGoBuild) {
    if (-not (Test-Path -LiteralPath $GOTMPDIR)) { Write-Warning ('GOTMPDIR 不存在：' + $GOTMPDIR) }
    else {
        $bins = @(Get-ChildItem -LiteralPath $GOTMPDIR -Filter '*.test.exe' -Recurse -File -ErrorAction SilentlyContinue)
        foreach ($bin in $bins) {
            $name = 'GeneralStore 测试二进制 ' + $bin.Name
            Remove-NetFirewallRule -DisplayName $name -ErrorAction SilentlyContinue
            New-NetFirewallRule -DisplayName $name -Direction Inbound -Action Allow -Program $bin.FullName -Profile $ProfileList -Description 'GOTMPDIR 内路径已固定的测试二进制' | Out-Null
            Write-Host ('  已预授权：' + $bin.FullName)
        }
        if (-not $bins) { Write-Host '  GOTMPDIR 内暂无测试二进制；跑过一次 go test 后再用 -PreauthorizeGoBuild。' }
    }
}

$now = @(Get-NetFirewallRule -ErrorAction SilentlyContinue)
Write-Host ''
Write-Host ('整理后本机规则总数：{0}（整理前 {1}）· 用时 {2}s' -f $now.Count, $all.Count, [math]::Round($sw.Elapsed.TotalSeconds, 1)) -ForegroundColor Green
Write-Host '提示：端口规则与程序路径无关，所以重新构建、换目录、升级到新版本都不需要再放行。'
