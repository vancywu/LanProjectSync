import { useEffect, useMemo, useRef, useState } from "react";
import {
  Badge, Button, Card, Dialog, DialogActions, DialogBody, DialogContent, DialogSurface, DialogTitle,
  Field, Input, Menu, MenuDivider, MenuItem, MenuList, MenuPopover, MenuTrigger, Spinner, Tab, TabList,
  Text, Tooltip, makeStyles, tokens,
} from "@fluentui/react-components";
import {
  Add24Regular, ArrowClockwise24Regular, ArrowDownload24Regular, ArrowSync24Regular, ArrowUpload24Regular,
  Copy24Regular, Delete24Regular, DesktopRegular, Folder24Regular, FolderOpen24Regular, MoreHorizontal24Regular,
  PlugConnected24Regular, Search24Regular, Star24Filled, Star24Regular, WindowConsoleRegular,
} from "@fluentui/react-icons";
import * as api from "@/api";
import type { Peer, HostMetrics } from "@/api";
import { runCommand, useAppState } from "@/app/state";
import PageShell from "@/app/PageShell";
import { useShell } from "@/app/AppProvider";
import { formatBytes, formatRelativeTime } from "@/lib/format";
import type { HostRef } from "@/types";

const useStyles = makeStyles({
  stats: { display: "grid", gridTemplateColumns: "repeat(auto-fit, minmax(160px, 1fr))", gap: "18px" },
  stat: { padding: "14px 18px", gap: "0" },
  statLabel: { color: tokens.colorNeutralForeground3, fontSize: tokens.fontSizeBase200, lineHeight: tokens.lineHeightBase200 },
  statValue: { fontSize: tokens.fontSizeBase600, lineHeight: tokens.lineHeightBase600, fontWeight: tokens.fontWeightSemibold, fontVariantNumeric: "tabular-nums" },
  toolbar: { display: "flex", alignItems: "center", gap: "12px", flexWrap: "wrap", minHeight: "32px" },
  search: { width: "300px", maxWidth: "100%" },
  grid: { display: "grid", gridTemplateColumns: "repeat(auto-fill, minmax(300px, 1fr))", gap: "18px" },
  hostCard: { padding: "18px", gap: "14px", display: "flex", flexDirection: "column", border: "1px solid " + tokens.colorNeutralStroke2 },
  hostHead: { display: "flex", alignItems: "center", gap: "10px" },
  avatar: { width: "36px", height: "36px", borderRadius: "8px", display: "grid", placeItems: "center", backgroundColor: tokens.colorNeutralBackground3, color: tokens.colorNeutralForeground2, flexShrink: 0 },
  hostName: { fontWeight: tokens.fontWeightSemibold, fontSize: tokens.fontSizeBase400, whiteSpace: "nowrap", overflow: "hidden", textOverflow: "ellipsis" },
  hostAddr: { color: tokens.colorNeutralForeground3, fontSize: tokens.fontSizeBase200, fontFamily: tokens.fontFamilyMonospace },
  dot: { width: "8px", height: "8px", borderRadius: "50%", flexShrink: 0 },
  badges: { display: "flex", gap: "6px", flexWrap: "wrap", alignItems: "center", minHeight: "22px" },
  status: { color: tokens.colorNeutralForeground3, fontSize: tokens.fontSizeBase200, whiteSpace: "nowrap" },
  specs: { display: "flex", gap: "10px", flexWrap: "wrap", color: tokens.colorNeutralForeground3, fontSize: tokens.fontSizeBase200 },
  hostActions: { display: "flex", gap: "8px", marginTop: "auto", paddingTop: "12px", borderTop: "1px solid " + tokens.colorNeutralStroke3 },
  grow: { flex: 1 },
  empty: { display: "grid", placeItems: "center", gap: "6px", padding: "48px 0", color: tokens.colorNeutralForeground3, textAlign: "center" },
});

type Row = {
  key: string; id: string; name: string; address: string; online: boolean; verified: boolean;
  favorite: boolean; connected: boolean; seen: number; latency: number; platform: string;
  version: string; cores: number; memory: number; infoState: "idle" | "ready";
};

type Filter = "all" | "online" | "favorite";

interface Props {
  onOpenSync: (host: HostRef) => void;
  onOpenFiles: (host: HostRef) => void;
  onOpenTerminal: (host: HostRef) => void;
  onSend: (host: HostRef, kind: "file" | "directory") => void;
}

export default function HostOverview({ onOpenSync, onOpenFiles, onOpenTerminal, onSend }: Props) {
  const styles = useStyles();
  const state = useAppState();
  const { notify, ask } = useShell();
  const [query, setQuery] = useState("");
  const [filter, setFilter] = useState<Filter>("all");
  const [manualOpen, setManualOpen] = useState(false);
  const [manualAddress, setManualAddress] = useState("");
  const [manualName, setManualName] = useState("");
  const [refreshing, setRefreshing] = useState(false);
  const [metricsVersion, setMetricsVersion] = useState(0);
  const metrics = useRef(new Map<string, { at: number; data: HostMetrics; latency: number }>());
  const [menuKey, setMenuKey] = useState("");

  const rows = useMemo<Row[]>(() => state.devices.map((device: Peer) => {
    const key = device.id || device.address;
    const cached = metrics.current.get(key);
    return {
      key,
      id: device.id,
      name: device.name || device.address,
      address: device.address,
      online: Date.now() / 1000 - (device.seen || 0) < 14,
      verified: device.verified,
      favorite: device.favorite,
      connected: device.connected || key === state.peer?.id,
      seen: device.seen,
      latency: cached?.latency || 0,
      platform: cached?.data.host.platform || "Windows",
      version: cached?.data.host.version || "",
      cores: cached?.data.host.cores || cached?.data.cpu.cores || 0,
      memory: cached?.data.host.memory || 0,
      infoState: cached ? "ready" : "idle",
    };
  }), [state.devices, state.peer?.id, metricsVersion]);

  const visibleRows = useMemo(() => {
    const needle = query.trim().toLowerCase();
    return rows
      .filter((row) => filter === "all" ? true : filter === "online" ? row.online : row.favorite)
      .filter((row) => !needle || row.name.toLowerCase().includes(needle) || row.address.toLowerCase().includes(needle))
      .sort((a, b) => (Number(b.online) - Number(a.online)) || (Number(b.favorite) - Number(a.favorite)) || a.name.localeCompare(b.name, "zh-CN"));
  }, [rows, filter, query]);

  const onlineCount = rows.filter((row) => row.online).length;
  const pairedCount = rows.filter((row) => row.verified).length;
  const favoriteCount = rows.filter((row) => row.favorite).length;

  async function refreshMetrics(force = false) {
    if (refreshing) return;
    setRefreshing(true);
    const targets = visibleRows.filter((row) => row.online && row.verified).slice(0, 12);
    await Promise.all(targets.map(async (row) => {
      const cached = metrics.current.get(row.key);
      const needs = force || !cached || Date.now() - cached.at > 60_000;
      const [ping, data] = await Promise.allSettled([
        api.pingHost(row.key),
        needs ? api.hostMetrics(row.key) : Promise.resolve(cached?.data),
      ]);
      const latency = ping.status === "fulfilled" ? ping.value : 0;
      const next = data.status === "fulfilled" && data.value ? data.value : cached?.data;
      if (next) metrics.current.set(row.key, { at: needs ? Date.now() : cached?.at || Date.now(), data: next, latency });
    }));
    setRefreshing(false);
    setMetricsVersion((value) => value + 1);
  }

  useEffect(() => {
    void refreshMetrics(false);
    const timer = window.setInterval(() => { void refreshMetrics(false); }, 30_000);
    return () => window.clearInterval(timer);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [state.devices.length, state.peer?.id]);

  function hostRef(row: Row): HostRef {
    return { key: row.key, name: row.name, address: row.address, online: row.online };
  }

  function statusText(row: Row): string {
    if (!row.online) return formatRelativeTime(row.seen);
    if (!row.verified) return "未配对";
    return row.latency ? row.latency + " ms" : "LAN 直连";
  }

  async function connect(row: Row) {
    if (!row.online) return;
    if (row.connected) { void runCommand({ action: "disconnect", address: row.address }); return; }
    if (!row.verified) notify("首次连接需要配对，请在弹窗中输入对方配对码");
    await runCommand({ action: "connect", address: row.address });
  }

  async function favorite(row: Row) {
    setMenuKey("");
    await runCommand({ action: "favorite", address: row.address });
    notify(row.favorite ? "已取消收藏" : "已加入收藏", "success");
  }

  async function forget(row: Row) {
    setMenuKey("");
    ask("移除设备", "移除该设备并清除已保存的证书信任？下次连接需要重新配对。", () => {
      void runCommand({ action: "forget-peer", address: row.address });
    });
  }

  function copyAddress(row: Row) {
    setMenuKey("");
    navigator.clipboard?.writeText(row.address).catch(() => notify("无法写入剪贴板", "error"));
    notify("地址已复制", "success");
  }

  function submitManual() {
    const address = manualAddress.trim();
    if (!address) return;
    setManualOpen(false);
    if (manualName.trim()) notify("连接 " + manualName.trim() + " …");
    void runCommand({ action: "connect", address });
    setManualAddress("");
    setManualName("");
  }

  return (
    <PageShell
      title="主机总览"
      subtitle="同一局域网内的设备会自动出现。连接后可同步项目、浏览文件或打开终端。"
      actions={<>
        <Button icon={<ArrowClockwise24Regular />} onClick={() => void refreshMetrics(true)} disabled={refreshing}>
          {refreshing ? "刷新中" : "刷新"}
        </Button>
        <Button appearance="primary" icon={<Add24Regular />} onClick={() => setManualOpen(true)}>添加设备</Button>
      </>}
    >
      <div className={styles.stats}>
        <Card className={styles.stat}><Text className={styles.statLabel}>在线设备</Text><Text className={styles.statValue}>{onlineCount}</Text></Card>
        <Card className={styles.stat}><Text className={styles.statLabel}>已配对</Text><Text className={styles.statValue}>{pairedCount}</Text></Card>
        <Card className={styles.stat}><Text className={styles.statLabel}>收藏</Text><Text className={styles.statValue}>{favoriteCount}</Text></Card>
        <Card className={styles.stat}><Text className={styles.statLabel}>当前连接</Text><Text className={styles.statValue}>{state.peer ? state.peer.name : "—"}</Text></Card>
      </div>

      <div className={styles.toolbar}>
        <Input className={styles.search} contentBefore={<Search24Regular />} placeholder="搜索名称或地址" value={query}
          onChange={(_, data) => setQuery(data.value)} aria-label="搜索设备" />
        <TabList selectedValue={filter} onTabSelect={(_, data) => setFilter(data.value as Filter)}>
          <Tab value="all">全部</Tab>
          <Tab value="online">在线</Tab>
          <Tab value="favorite">收藏</Tab>
        </TabList>
        {refreshing ? <Spinner size="tiny" label="正在读取主机信息" /> : null}
      </div>

      {visibleRows.length ? (
        <div className={styles.grid}>
          {visibleRows.map((row) => (
            <Card key={row.key} className={styles.hostCard} onContextMenu={(event) => { event.preventDefault(); setMenuKey(row.key); }}>
              <div className={styles.hostHead}>
                <div className={styles.avatar}><DesktopRegular style={{ fontSize: 18 }} /></div>
                <div style={{ minWidth: 0, flex: 1 }}>
                  <div className={styles.hostName} title={row.name}>{row.name}</div>
                  <div className={styles.hostAddr}>{row.address}</div>
                </div>
                <span className={styles.dot} style={{ backgroundColor: row.online ? tokens.colorPaletteGreenForeground1 : tokens.colorNeutralForeground4 }} title={row.online ? "在线" : "离线"} />
                <Menu open={menuKey === row.key} onOpenChange={(_, data) => setMenuKey(data.open ? row.key : "")}>
                  <MenuTrigger disableButtonEnhancement>
                    <Button appearance="subtle" size="small" icon={<MoreHorizontal24Regular />} aria-label="更多操作" />
                  </MenuTrigger>
                  <MenuPopover>
                    <MenuList>
                      <MenuItem icon={<ArrowSync24Regular />} onClick={() => { setMenuKey(""); onOpenSync(hostRef(row)); }}>项目同步</MenuItem>
                      <MenuItem icon={<FolderOpen24Regular />} onClick={() => { setMenuKey(""); onOpenFiles(hostRef(row)); }}>文件工作区</MenuItem>
                      <MenuItem icon={<WindowConsoleRegular />} onClick={() => { setMenuKey(""); onOpenTerminal(hostRef(row)); }}>打开终端</MenuItem>
                      <MenuDivider />
                      <MenuItem icon={<ArrowUpload24Regular />} onClick={() => { setMenuKey(""); onSend(hostRef(row), "file"); }}>发送文件</MenuItem>
                      <MenuItem icon={<Folder24Regular />} onClick={() => { setMenuKey(""); onSend(hostRef(row), "directory"); }}>发送文件夹</MenuItem>
                      <MenuDivider />
                      <MenuItem icon={row.favorite ? <Star24Filled /> : <Star24Regular />} onClick={() => void favorite(row)}>{row.favorite ? "取消收藏" : "加入收藏"}</MenuItem>
                      <MenuItem icon={<Copy24Regular />} onClick={() => copyAddress(row)}>复制地址</MenuItem>
                      <MenuItem icon={<Delete24Regular />} onClick={() => void forget(row)}>移除设备</MenuItem>
                    </MenuList>
                  </MenuPopover>
                </Menu>
              </div>

              <div className={styles.badges}>
                {row.verified ? <Badge appearance="tint" color="success">已配对</Badge> : <Badge appearance="tint" color="warning">未配对</Badge>}
                {row.connected ? <Badge appearance="tint" color="brand">已连接</Badge> : null}
                {row.favorite ? <Badge appearance="tint" color="informative">收藏</Badge> : null}
              </div>
              <Text className={styles.status}>{statusText(row)}</Text>

              {row.infoState === "ready" && row.cores ? (
                <div className={styles.specs}>
                  <span>{row.platform} {row.version}</span><span>{row.cores} 核</span><span>{formatBytes(row.memory)} 内存</span>
                </div>
              ) : null}

              <div className={styles.hostActions}>
                <Button className={styles.grow} appearance={row.connected ? "secondary" : "primary"} disabled={!row.online}
                  icon={<PlugConnected24Regular />} onClick={() => void connect(row)}>{row.connected ? "断开" : "连接"}</Button>
                <Tooltip content="打开终端" relationship="label">
                  <Button disabled={!row.online} icon={<WindowConsoleRegular />} onClick={() => onOpenTerminal(hostRef(row))} aria-label="终端" />
                </Tooltip>
                <Tooltip content="文件工作区" relationship="label">
                  <Button disabled={!row.online} icon={<FolderOpen24Regular />} onClick={() => onOpenFiles(hostRef(row))} aria-label="文件" />
                </Tooltip>
              </div>
            </Card>
          ))}
        </div>
      ) : (
        <div className={styles.empty}>
          <ArrowDownload24Regular style={{ fontSize: 28 }} />
          <Text weight="semibold">正在寻找局域网设备</Text>
          <Text>连接同一局域网即可自动发现，也可以手动添加 IP 地址。</Text>
          <Button appearance="primary" icon={<Add24Regular />} onClick={() => setManualOpen(true)} style={{ marginTop: 8 }}>手动添加</Button>
        </div>
      )}

      <Dialog open={manualOpen} onOpenChange={(_, data) => setManualOpen(data.open)}>
        <DialogSurface>
          <DialogBody>
            <DialogTitle>添加设备</DialogTitle>
            <DialogContent style={{ display: "grid", gap: "12px" }}>
              <Field label="对端地址" hint="例如 192.168.1.20:47831；VPN 或跨网段时填写虚拟 IP">
                <Input value={manualAddress} placeholder="192.168.1.20:47831" onChange={(_, data) => setManualAddress(data.value)}
                  onKeyDown={(event) => { if (event.key === "Enter") submitManual(); }} />
              </Field>
              <Field label="备注名称（可选）">
                <Input value={manualName} onChange={(_, data) => setManualName(data.value)} />
              </Field>
              {state.devices.length ? (
                <div style={{ marginTop: 12 }}>
                  <Text size={200} style={{ color: tokens.colorNeutralForeground3 }}>最近设备</Text>
                  <div style={{ display: "flex", flexWrap: "wrap", gap: 6, marginTop: 6 }}>
                    {state.devices.slice(0, 6).map((device) => (
                      <Button key={device.id || device.address} size="small" appearance="outline" onClick={() => setManualAddress(device.address)}>
                        {device.name || device.address}
                      </Button>
                    ))}
                  </div>
                </div>
              ) : null}
            </DialogContent>
            <DialogActions>
              <Button appearance="secondary" onClick={() => setManualOpen(false)}>取消</Button>
              <Button appearance="primary" disabled={!manualAddress.trim()} onClick={submitManual}>连接</Button>
            </DialogActions>
          </DialogBody>
        </DialogSurface>
      </Dialog>
    </PageShell>
  );
}