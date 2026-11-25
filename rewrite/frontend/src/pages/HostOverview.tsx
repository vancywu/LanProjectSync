import { useEffect, useMemo, useRef, useState } from "react";
import {
  Badge, Button, Field, Input, Menu, MenuDivider, MenuItem, MenuList, MenuPopover, MenuTrigger,
  Spinner, Tab, TabList, Text, Tooltip, makeStyles, mergeClasses, tokens,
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
  toolbar: {
    display: "flex",
    alignItems: "center",
    gap: "12px",
    flexWrap: "wrap",
    padding: "10px 14px",
    borderRadius: "14px",
    backgroundColor: tokens.colorNeutralBackground1,
    border: "1px solid " + tokens.colorNeutralStroke2,
    boxShadow: "var(--gs-card-shadow, none)",
  },
  search: { flex: "1 1 220px", maxWidth: "340px" },
  toolbarSpacer: { flex: 1 },
  grid: { display: "grid", gridTemplateColumns: "repeat(auto-fill, minmax(332px, 1fr))", gap: "14px" },
  card: {
    height: "100%",
    transitionDuration: "150ms",
    transitionProperty: "box-shadow, border-color",
    ":hover": {
      boxShadow: "var(--gs-card-hover-shadow, none)",
      border: "1px solid " + tokens.colorBrandStroke2,
    },
  },
  cardConnected: {
    border: "1px solid " + tokens.colorBrandStroke2,
  },
  avatarWrap: { position: "relative", display: "grid", placeItems: "center" },
  avatar: { color: tokens.colorBrandForeground1 },
  onlineDot: {
    position: "absolute",
    right: "-2px",
    bottom: "-2px",
    width: "9px",
    height: "9px",
    borderRadius: "50%",
    border: "2px solid " + tokens.colorNeutralBackground1,
    backgroundColor: tokens.colorNeutralForeground4,
  },
  onlineDotOn: { backgroundColor: tokens.colorPaletteGreenForeground1 },
  address: {
    fontFamily: tokens.fontFamilyMonospace,
    fontSize: tokens.fontSizeBase200,
    color: tokens.colorNeutralForeground3,
  },
  badges: { display: "flex", gap: "6px", flexWrap: "wrap", alignItems: "center", minHeight: "22px" },
  specs: {
    display: "flex",
    gap: "8px",
    flexWrap: "wrap",
    alignItems: "center",
    color: tokens.colorNeutralForeground3,
    fontSize: tokens.fontSizeBase200,
    fontVariantNumeric: "tabular-nums",
  },
  specChip: {
    display: "inline-flex",
    alignItems: "center",
    gap: "4px",
    padding: "2px 8px",
    borderRadius: "6px",
    backgroundColor: tokens.colorNeutralBackground2,
    border: "1px solid " + tokens.colorNeutralStroke3,
    color: tokens.colorNeutralForeground2,
    fontSize: "11px",
  },
  footerRow: { display: "flex", alignItems: "center", gap: "6px", width: "100%" },
  connect: { flex: 1, minWidth: 0 },
  quickIconBtn: { minWidth: "32px", paddingInline: "6px" },
  dialogText: { color: tokens.colorNeutralForeground2 },
  emptyState: {
    "& > span:first-child": { width: "52px", height: "52px" },
    "& > span:first-child svg": { width: "28px", height: "28px" },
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
      subtitle="局域网自动发现与协作节点"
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
          className={styles.search}
          value={search}
          placeholder="搜索设备名或地址"
          contentBefore={<Search24Regular />}
          onChange={(_, data) => setSearch(data.value)}
          aria-label="搜索设备"
        />
        <TabList selectedValue={filter} onTabSelect={(_, data) => setFilter(data.value as Filter)}>
          <Tab value="all">全部</Tab>
          <Tab value="online">在线</Tab>
          <Tab value="favorite">收藏</Tab>
        </TabList>
        <span className={styles.toolbarSpacer} />
        {refreshing ? <Spinner size="tiny" label="读取主机信息" /> : null}
      </div>

      {visibleRows.length ? (
        <div className={styles.grid}>
          {visibleRows.map((row) => (
            <Panel
              key={row.key}
              className={mergeClasses(styles.card, row.connected && styles.cardConnected)}
              icon={
                <span className={styles.avatarWrap}>
                  <DesktopRegular className={styles.avatar} />
                  <span
                    className={mergeClasses(styles.onlineDot, row.online && styles.onlineDotOn)}
                    title={row.online ? "在线" : row.verified ? "已配对，当前离线" : "离线"}
                  />
                </span>
              }
              title={row.name}
              description={<span className={styles.address}>{row.address}</span>}
              actions={<>
                <Button
                  appearance="subtle"
                  size="small"
                  icon={row.favorite ? <Star24Filled /> : <Star24Regular />}
                  onClick={() => void favorite(row)}
                  aria-label={row.favorite ? "取消收藏" : "收藏设备"}
                />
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
                <div className={styles.footerRow}>
                  <Button
                    className={styles.connect}
                    appearance={row.connected ? "secondary" : "primary"}
                    disabled={!row.address || (!row.online && !row.verified)}
                    icon={<PlugConnected24Regular />}
                    onClick={() => void connect(row)}
                  >
                    {row.connected ? "断开" : row.online ? "连接" : "重连"}
                  </Button>
                  <Tooltip content="项目同步" relationship="label">
                    <Button
                      className={styles.quickIconBtn}
                      appearance="subtle"
                      icon={<ArrowSync24Regular />}
                      disabled={!row.address || (!row.online && !row.verified)}
                      onClick={() => onOpenSync(hostRef(row))}
                      aria-label="快速打开项目同步"
                    />
                  </Tooltip>
                  <Tooltip content="文件工作区" relationship="label">
                    <Button
                      className={styles.quickIconBtn}
                      appearance="subtle"
                      icon={<FolderOpen24Regular />}
                      disabled={!row.address || (!row.online && !row.verified)}
                      onClick={() => onOpenFiles(hostRef(row))}
                      aria-label="快速打开文件工作区"
                    />
                  </Tooltip>
                  <Tooltip content="打开终端" relationship="label">
                    <Button
                      className={styles.quickIconBtn}
                      appearance="subtle"
                      icon={<WindowConsoleRegular />}
                      disabled={!row.address || (!row.online && !row.verified)}
                      onClick={() => onOpenTerminal(hostRef(row))}
                      aria-label="快速打开远程终端"
                    />
                  </Tooltip>
                </div>
              }
            >
              <div className={styles.badges}>
                {row.verified ? <Badge appearance="tint" color="success">已配对</Badge> : <Badge appearance="tint" color="warning">未配对</Badge>}
                {row.connected ? <Badge appearance="tint" color="brand">已连接</Badge> : null}
                {row.favorite ? <Badge appearance="tint" color="informative">收藏</Badge> : null}
                <Badge appearance="tint" color={row.online ? "subtle" : "subtle"}>{statusText(row)}</Badge>
              </div>
              {row.infoState === "ready" && row.cores ? (
                <div className={styles.specs}>
                  <span className={styles.specChip}>{row.platform} {row.version}</span>
                  <span className={styles.specChip}>{row.cores} 核</span>
                  <span className={styles.specChip}>{formatBytes(row.memory)} 内存</span>
                </div>
              ) : null}
            </Panel>
          ))}
        </div>
      ) : (
        <EmptyState
          className={styles.emptyState}
          icon={<DesktopRegular />}
          title={filter === "all" ? "还没有发现设备" : filter === "online" ? "没有在线设备" : "还没有收藏设备"}
          text="局域网设备会自动发现，也可以手动输入 IP 和端口添加"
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
              <Button
                key={device.id || device.address}
                size="small"
                appearance="outline"
                onClick={() => {
                  setManualAddress(device.address);
                  setManualName(device.name || "");
                }}
              >
                {device.name || device.address}
              </Button>
            ))}
          </div>
        ) : null}
      </AppDialog>
    </PageShell>
  );
}
