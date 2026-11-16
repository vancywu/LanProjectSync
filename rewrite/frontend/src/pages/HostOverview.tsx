import { useEffect, useMemo, useRef, useState } from "react";
import {
  Badge, Button, Field, Input, Menu, MenuDivider, MenuItem, MenuList, MenuPopover, MenuTrigger,
  Spinner, Tab, TabList, Text, makeStyles, mergeClasses, tokens,
} from "@/ui/fluent";
import {
  Add24Regular, ArrowClockwise24Regular, ArrowSync24Regular, ArrowUpload24Regular, Search24Regular,
  Copy24Regular, Delete24Regular, DesktopRegular, Folder24Regular, FolderOpen24Regular, MoreHorizontal24Regular,
  PlugConnected24Regular, Star24Filled, Star24Regular, WindowConsoleRegular,
} from "@fluentui/react-icons";
import * as api from "@/api";
import type { Peer, HostMetrics } from "@/api";
import { runCommand, useAppState } from "@/app/state";
import PageShell from "@/app/PageShell";
import { useShell } from "@/app/AppProvider";
import { formatBytes, formatRelativeTime } from "@/lib/format";
import type { HostRef } from "@/types";
import AppDialog from "@/ui/AppDialog";
import EmptyState from "@/ui/EmptyState";
import Panel from "@/ui/Panel";
import { DEVICE_ONLINE_SECONDS, MAX_METRIC_HOSTS, METRICS_CACHE_MS, METRICS_POLL_MS, DEVICE_PLACEHOLDER_ADDRESS, DEFAULT_PORT } from "@/lib/constants";
import MetricStrip from "@/ui/MetricStrip";

const useStyles = makeStyles({
  toolbar: { display: "flex", alignItems: "center", gap: "12px", flexWrap: "wrap", minHeight: "40px" },
  grid: { display: "grid", gridTemplateColumns: "repeat(auto-fill, minmax(320px, 1fr))", gap: "12px" },
  card: { height: "100%" },
  avatar: { color: tokens.colorNeutralForeground2 },
  dot: { width: "8px", height: "8px", borderRadius: "50%", flexShrink: 0 },
  badges: { display: "flex", gap: "6px", flexWrap: "wrap", alignItems: "center", minHeight: "22px" },
  status: { color: tokens.colorNeutralForeground3, fontSize: tokens.fontSizeBase300, lineHeight: tokens.lineHeightBase300 },
  specs: { display: "flex", gap: "10px", flexWrap: "wrap", color: tokens.colorNeutralForeground3, fontSize: tokens.fontSizeBase200 },
  connect: { flex: 1, minWidth: 0 },
  dialogText: { color: tokens.colorNeutralForeground2 },
  emptyState: {
    "& > span:first-child": { width: "44px", height: "44px", fontSize: "36px" },
    "& > span:first-child svg": { width: "34px", height: "34px" },
  },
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
  const [filter, setFilter] = useState<Filter>("all");
  const [manualOpen, setManualOpen] = useState(false);
  const [manualAddress, setManualAddress] = useState("");
  const [manualName, setManualName] = useState("");
  const [refreshing, setRefreshing] = useState(false);
  const [metricsVersion, setMetricsVersion] = useState(0);
  const [search, setSearch] = useState("");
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
      online: Date.now() / 1000 - (device.seen || 0) < DEVICE_ONLINE_SECONDS,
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

  const visibleRows = useMemo(() => rows
    .filter((row) => filter === "all" ? true : filter === "online" ? row.online : row.favorite)
    .filter((row) => !search.trim() || `${row.name} ${row.address}`.toLowerCase().includes(search.trim().toLowerCase()))
    .sort((a, b) => (Number(b.online) - Number(a.online)) || (Number(b.favorite) - Number(a.favorite)) || a.name.localeCompare(b.name, "zh-CN")),
  [rows, filter, search]);

  const onlineCount = rows.filter((row) => row.online).length;
  const pairedCount = rows.filter((row) => row.verified).length;

  async function refreshMetrics(force = false) {
    if (refreshing) return;
    setRefreshing(true);
    const targets = visibleRows.filter((row) => row.online && row.verified).slice(0, MAX_METRIC_HOSTS);
    await Promise.all(targets.map(async (row) => {
      const cached = metrics.current.get(row.key);
      const needs = force || !cached || Date.now() - cached.at > METRICS_CACHE_MS;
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
    const timer = window.setInterval(() => { void refreshMetrics(false); }, METRICS_POLL_MS);
    return () => window.clearInterval(timer);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [state.devices.length, state.peer?.id]);

  function hostRef(row: Row): HostRef {
    return { key: row.key, name: row.name, address: row.address, online: row.online };
  }

  function statusText(row: Row): string {
    if (!row.online) {
      if (!row.verified) return "未配对 · 离线";
      return row.seen ? "上次在线 " + formatRelativeTime(row.seen) : "已配对 · 当前离线";
    }
    if (!row.verified) return "未配对";
    return row.latency ? row.latency + " ms" : "LAN 直连";
  }

  async function connect(row: Row) {
    if (row.connected) { void runCommand({ action: "disconnect", address: row.address }); return; }
    // A paired device that is temporarily not announcing is still worth
    // retrying: its saved address may work before discovery hears it again.
    if (!row.address || (!row.online && !row.verified)) return;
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
    ask("移除设备", "移除设备并清除证书信任，下次连接需要重新配对", () => {
      void runCommand({ action: "forget-peer", address: row.address });
    });
  }

  function copyAddress(row: Row) {
    setMenuKey("");
    navigator.clipboard?.writeText(row.address).then(() => notify("地址已复制", "success")).catch(() => notify("无法写入剪贴板", "error"));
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
      subtitle="局域网设备"
      actions={<>
        <Button icon={<ArrowClockwise24Regular />} onClick={() => void refreshMetrics(true)} disabled={refreshing}>
          {refreshing ? "刷新中" : "刷新"}
        </Button>
        <Button appearance="primary" icon={<Add24Regular />} onClick={() => setManualOpen(true)}>添加设备</Button>
      </>}
    >
      <MetricStrip items={[
        { label: "在线设备", value: onlineCount },
        { label: "已配对", value: pairedCount },
        { label: "当前连接", value: state.peer?.name || "—" },
      ]} />

      <div className={styles.toolbar}>
        <Input
          value={search}
          placeholder="搜索设备或地址"
          contentBefore={<Search24Regular />}
          onChange={(_, data) => setSearch(data.value)}
          aria-label="搜索设备"
        />
        <TabList selectedValue={filter} onTabSelect={(_, data) => setFilter(data.value as Filter)}>
          <Tab value="all">全部</Tab>
          <Tab value="online">在线</Tab>
          <Tab value="favorite">收藏</Tab>
        </TabList>
        {refreshing ? <Spinner size="tiny" label="读取主机信息" /> : null}
      </div>

      {visibleRows.length ? (
        <div className={styles.grid}>
          {visibleRows.map((row) => (
            <Panel
              key={row.key}
              className={styles.card}
              icon={<DesktopRegular className={styles.avatar} />}
              title={row.name}
              description={<span className={styles.specs}>{row.address}</span>}
              actions={<>
                <span className={styles.dot} style={{ backgroundColor: row.online ? tokens.colorPaletteGreenForeground1 : tokens.colorNeutralForeground4 }} title={row.online ? "在线" : row.verified ? "已配对，当前离线" : "离线"} />
                <Button appearance="subtle" size="small" icon={row.favorite ? <Star24Filled /> : <Star24Regular />} onClick={() => void favorite(row)} aria-label={row.favorite ? "取消收藏" : "收藏设备"} />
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
              </>}
              footer={
                <Button
                  className={styles.connect}
                  appearance={row.connected ? "secondary" : "primary"}
                  disabled={!row.address || (!row.online && !row.verified)}
                  icon={<PlugConnected24Regular />}
                  onClick={() => void connect(row)}
                >
                  {row.connected ? "断开" : row.online ? "连接" : "重连"}
                </Button>
              }
            >
              <div className={styles.badges}>
                {row.verified ? <Badge appearance="tint" color="success">已配对</Badge> : <Badge appearance="tint" color="warning">未配对</Badge>}
                {row.connected ? <Badge appearance="tint" color="brand">已连接</Badge> : null}
                {row.favorite ? <Badge appearance="tint" color="informative">收藏</Badge> : null}
              </div>
              <div className={styles.specs}>
                <span>{statusText(row)}</span>
                {row.infoState === "ready" && row.cores ? <span>{row.platform} {row.version} · {row.cores} 核 · {formatBytes(row.memory)} 内存</span> : null}
              </div>
            </Panel>
          ))}
        </div>
      ) : (
        <EmptyState
          className={styles.emptyState}
          icon={<DesktopRegular />}
          title={filter === "all" ? "还没有发现设备" : filter === "online" ? "没有在线设备" : "还没有收藏设备"}
          text="设备会自动发现，也可手动添加地址"
          action={<Button appearance="primary" icon={<Add24Regular />} onClick={() => setManualOpen(true)}>添加设备</Button>}
        />
      )}

      <AppDialog
        open={manualOpen}
        onClose={() => setManualOpen(false)}
        title="添加设备"
        size="small"
        footer={<>
          <Button appearance="secondary" onClick={() => setManualOpen(false)}>取消</Button>
          <Button appearance="primary" disabled={!manualAddress.trim()} onClick={submitManual}>连接</Button>
        </>}
      >
        <Field label="对端地址">
          <Input
            autoFocus
            value={manualAddress}
            placeholder={DEVICE_PLACEHOLDER_ADDRESS + ":" + DEFAULT_PORT}
            onChange={(_, data) => setManualAddress(data.value)}
            onKeyDown={(event) => { if (event.key === "Enter") submitManual(); }}
          />
        </Field>
        <Field label="备注名称（可选）">
          <Input value={manualName} onChange={(_, data) => setManualName(data.value)} />
        </Field>
        {state.devices.length ? (
          <div className={mergeClasses(styles.badges, styles.dialogText)}>
            <Text size={200}>最近设备</Text>
            {state.devices.slice(0, 4).map((device) => (
              <Button key={device.id || device.address} size="small" appearance="outline" onClick={() => {
                setManualAddress(device.address);
                setManualName(device.name || "");
              }}>{device.name || device.address}</Button>
            ))}
          </div>
        ) : null}
      </AppDialog>
    </PageShell>
  );
}
