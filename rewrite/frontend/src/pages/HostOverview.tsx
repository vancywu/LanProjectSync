import { useEffect, useMemo, useRef, useState } from "react";
import {
  Badge, Button, Input, Menu, MenuDivider, MenuItem, MenuList, MenuPopover, MenuTrigger,
  Spinner, Tab, TabList, Text, Tooltip, makeStyles, mergeClasses, tokens,
} from "@/ui/fluent";
import {
  Add24Regular,
  ArrowClockwise24Regular,
  ArrowDownload24Regular,
  ArrowRight20Regular,
  ArrowSync24Regular,
  ArrowUpload24Regular,
  Copy24Regular,
  Delete24Regular,
  Desktop24Regular,
  DesktopRegular,
  Eye24Regular,
  EyeOff24Regular,
  Folder24Regular,
  FolderOpen24Regular,
  Laptop24Regular,
  MoreHorizontal24Regular,
  PlugConnected24Regular,
  Search24Regular,
  Settings24Regular,
  Star24Filled,
  Star24Regular,
  WindowConsoleRegular,
} from "@fluentui/react-icons";
import * as api from "@/api";
import type { HostMetrics } from "@/api";
import { runCommand, useAppState } from "@/app/state";
import PageShell from "@/app/PageShell";
import { useShell } from "@/app/AppProvider";
import { buildDeviceViews, devicePresenceTone, deviceStatusLabel, type DeviceView } from "@/lib/devices";
import { copyText } from "@/lib/clipboard";
import { formatBytes } from "@/lib/format";
import { jobWaiting } from "@/lib/jobs";
import type { DeviceTab, HostRef, NavTarget, SettingsSection } from "@/types";
import EmptyState from "@/ui/EmptyState";
import Panel from "@/ui/Panel";
import MetricStrip from "@/ui/MetricStrip";
import PresenceDot from "@/ui/PresenceDot";
import { MAX_METRIC_HOSTS, METRICS_CACHE_MS, METRICS_POLL_MS } from "@/lib/constants";

const useStyles = makeStyles({
  localCard: {
    display: "flex",
    alignItems: "center",
    gap: "12px",
    flexWrap: "wrap",
    padding: "10px 14px",
    borderRadius: "10px",
    backgroundColor: tokens.colorNeutralBackground1,
    border: "1px solid " + tokens.colorNeutralStroke2,
    boxShadow: "var(--gs-card-shadow)",
  },
  localIcon: {
    width: "32px",
    height: "32px",
    borderRadius: "8px",
    backgroundColor: tokens.colorBrandBackground2,
    color: tokens.colorBrandForeground1,
    display: "grid",
    placeItems: "center",
    flexShrink: 0,
  },
  localInfo: { display: "grid", gap: "1px", minWidth: "140px" },
  localTitle: { fontWeight: tokens.fontWeightSemibold, fontSize: tokens.fontSizeBase300 },
  localSub: { fontSize: tokens.fontSizeBase200, lineHeight: tokens.lineHeightBase200, color: tokens.colorNeutralForeground3, fontVariantNumeric: "tabular-nums" },
  codeBox: {
    display: "inline-flex",
    alignItems: "center",
    gap: "6px",
    padding: "3px 8px",
    borderRadius: "7px",
    backgroundColor: tokens.colorNeutralBackground2,
    border: "1px solid " + tokens.colorNeutralStroke3,
    fontSize: tokens.fontSizeBase200,
  },
  codeMono: {
    fontFamily: tokens.fontFamilyBase,
    fontVariantNumeric: "tabular-nums",
    color: tokens.colorNeutralForeground1,
    letterSpacing: "0.02em",
  },
  spacer: { flex: 1 },
  toolbar: {
    display: "flex",
    alignItems: "center",
    gap: "10px",
    flexWrap: "wrap",
    padding: "8px 12px",
    borderRadius: "10px",
    backgroundColor: tokens.colorNeutralBackground1,
    border: "1px solid " + tokens.colorNeutralStroke2,
    boxShadow: "var(--gs-card-shadow)",
  },
  search: { flex: "1 1 210px", maxWidth: "320px" },
  grid: { display: "grid", gridTemplateColumns: "repeat(auto-fill, minmax(310px, 1fr))", gap: "12px" },
  card: {
    height: "100%",
    transitionDuration: "140ms",
    transitionProperty: "box-shadow, border-color",
    ":hover": {
      boxShadow: "var(--gs-card-hover-shadow)",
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
    border: "2px solid " + tokens.colorNeutralBackground1,
    borderRadius: "50%",
  },
  address: {
    fontFamily: tokens.fontFamilyBase,
    fontSize: tokens.fontSizeBase100,
    lineHeight: tokens.lineHeightBase100,
    fontVariantNumeric: "tabular-nums",
    color: tokens.colorNeutralForeground3,
  },
  statusRow: { display: "flex", gap: "6px", flexWrap: "wrap", alignItems: "center" },
  specs: {
    display: "flex",
    gap: "6px",
    flexWrap: "wrap",
    alignItems: "center",
    fontSize: tokens.fontSizeBase100,
    lineHeight: tokens.lineHeightBase100,
    fontVariantNumeric: "tabular-nums",
  },
  specChip: {
    display: "inline-flex",
    alignItems: "center",
    gap: "4px",
    padding: "2px 7px",
    borderRadius: "5px",
    backgroundColor: tokens.colorNeutralBackground2,
    border: "1px solid " + tokens.colorNeutralStroke3,
    color: tokens.colorNeutralForeground2,
  },
  footerRow: { display: "flex", alignItems: "center", gap: "6px", width: "100%" },
  primaryBtn: { flex: 1, minWidth: 0 },
  quickIconBtn: { minWidth: "28px", paddingInline: "5px" },
});

type Filter = "all" | "online" | "connected" | "favorite";

interface Props {
  onOpenDevice: (host: HostRef, tab?: DeviceTab) => void;
  onOpenTerminal: (host: HostRef) => void;
  onSend: (host: HostRef, kind: "file" | "directory") => void;
  onAddDevice: () => void;
  onNavigateGlobal: (target: Exclude<NavTarget, "device">, section?: SettingsSection) => void;
}

export default function HostOverview({
  onOpenDevice, onOpenTerminal, onSend, onAddDevice, onNavigateGlobal,
}: Props) {
  const styles = useStyles();
  const state = useAppState();
  const { notify, ask } = useShell();
  const [filter, setFilter] = useState<Filter>("all");
  const [refreshing, setRefreshing] = useState(false);
  const [metricsVersion, setMetricsVersion] = useState(0);
  const [search, setSearch] = useState("");
  const [showCode, setShowCode] = useState(false);
  const metrics = useRef(new Map<string, { at: number; data: HostMetrics; latency: number }>());
  const refreshingRef = useRef(false);
  const visibleRowsRef = useRef<DeviceView[]>([]);
  const [menuKey, setMenuKey] = useState("");

  const devices = useMemo(() => buildDeviceViews(state), [state]);

  const visibleRows = useMemo(() => devices
    .filter((row) => {
      if (filter === "online") return row.online;
      if (filter === "connected") return row.connected;
      if (filter === "favorite") return row.favorite;
      return true;
    })
    .filter((row) => !search.trim() || `${row.name} ${row.address}`.toLowerCase().includes(search.trim().toLowerCase())),
  [devices, filter, search]);
  visibleRowsRef.current = visibleRows;

  const onlineCount = devices.filter((row) => row.online).length;
  const pendingCount = state.jobs.filter((job) => !job.outgoing && jobWaiting(job) && !job.auto_approved).length +
    state.terminal.requests.filter((req) => req.state === "waiting").length;
  const activePeer = devices.find((row) => row.activePeer) || null;
  const targetKeys = visibleRows
    .filter((row) => row.online && row.verified)
    .slice(0, MAX_METRIC_HOSTS)
    .map((row) => row.key)
    .join(",");

  async function refreshMetrics(force = false) {
    if (refreshingRef.current) return;
    if (!force && typeof document !== "undefined" && document.visibilityState === "hidden") return;
    refreshingRef.current = true;
    setRefreshing(true);
    try {
      const targets = visibleRowsRef.current.filter((row) => row.online && row.verified).slice(0, MAX_METRIC_HOSTS);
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
      setMetricsVersion((value) => value + 1);
    } finally {
      refreshingRef.current = false;
      setRefreshing(false);
    }
  }

  useEffect(() => {
    void refreshMetrics(false);
    const timer = window.setInterval(() => { void refreshMetrics(false); }, METRICS_POLL_MS);
    const onVisibility = () => {
      if (document.visibilityState === "visible") void refreshMetrics(false);
    };
    document.addEventListener("visibilitychange", onVisibility);
    return () => {
      window.clearInterval(timer);
      document.removeEventListener("visibilitychange", onVisibility);
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [targetKeys]);

  function hostRef(row: DeviceView): HostRef {
    return { key: row.key, name: row.name, address: row.address, online: row.online, projects: row.projects };
  }

  async function connectOrPair(row: DeviceView) {
    if (!row.address) return;
    if (!row.verified) notify("首次连接需要配对，请在弹窗中输入对方配对码");
    await runCommand({ action: "connect", address: row.address });
  }

  async function favorite(row: DeviceView) {
    setMenuKey("");
    await runCommand({ action: "favorite", address: row.address });
    notify(row.favorite ? "已取消收藏" : "已加入收藏", "success");
  }

  async function forget(row: DeviceView) {
    setMenuKey("");
    ask("移除设备", "移除设备并清除证书信任，下次连接需要重新配对", () => {
      void runCommand({ action: "forget-peer", address: row.address });
    });
  }

  function copyAddress(row: DeviceView) {
    setMenuKey("");
    void copyText(row.address).then((ok) => notify(ok ? "地址已复制" : "无法写入剪贴板", ok ? "success" : "error"));
  }

  function copyLocalCode() {
    void copyText(state.code).then((ok) => {
      if (ok) notify("本机配对码已复制", "success");
      else void runCommand({ action: "copy-code" });
    });
  }

  // Trigger dependency read for metricsVersion so cards re-render when cache updates.
  void metricsVersion;

  return (
    <PageShell
      title="主机总览"
      subtitle="选择任意设备进入专属工作区，进行项目同步、文件传输与远程终端"
      actions={<>
        <Button icon={<ArrowClockwise24Regular />} onClick={() => void refreshMetrics(true)} disabled={refreshing}>
          {refreshing ? "刷新中" : "刷新"}
        </Button>
        <Button appearance="primary" icon={<Add24Regular />} onClick={onAddDevice}>添加设备</Button>
      </>}
    >
      <MetricStrip items={[
        { label: "在线设备", value: onlineCount, icon: <Desktop24Regular />, hint: `共发现 ${devices.length} 台设备` },
        {
          label: "当前连接",
          value: activePeer?.name || state.peer?.name || "未连接",
          icon: <PlugConnected24Regular />,
          hint: activePeer ? "点击进入设备工作区" : "选择下方设备建立连接",
          onClick: activePeer ? () => onOpenDevice(hostRef(activePeer), "overview") : undefined,
        },
        {
          label: "待审批申请",
          value: pendingCount,
          icon: <ArrowDownload24Regular />,
          hint: pendingCount > 0 ? "点击前往审批" : "暂无待处理申请",
          onClick: () => onNavigateGlobal("receive"),
        },
        {
          label: "本机共享项目",
          value: state.projects.length,
          icon: <FolderOpen24Regular />,
          hint: "点击管理共享目录与排除规则",
          onClick: () => onNavigateGlobal("settings", "projects"),
        },
      ]} />

      <div className={styles.localCard}>
        <span className={styles.localIcon}><Laptop24Regular /></span>
        <div className={styles.localInfo}>
          <Text className={styles.localTitle}>本机 · {state.name || "工作站"}</Text>
          <Text className={styles.localSub}>监听端口 :{state.port} · 指纹 {state.fingerprint ? state.fingerprint.slice(0, 11) + "…" : "未生成"}</Text>
        </div>
        <div className={styles.codeBox}>
          <Text style={{ color: tokens.colorNeutralForeground3, fontSize: tokens.fontSizeBase100 }}>配对码</Text>
          <span className={styles.codeMono}>{showCode ? (state.code || "—") : "••••••••••••"}</span>
          <Button size="small" appearance="subtle" icon={showCode ? <EyeOff24Regular /> : <Eye24Regular />} onClick={() => setShowCode((v) => !v)} aria-label={showCode ? "隐藏配对码" : "显示配对码"} />
          <Button size="small" appearance="subtle" icon={<Copy24Regular />} onClick={copyLocalCode} aria-label="复制本机配对码" />
        </div>
        <span className={styles.spacer} />
        <Button size="small" appearance="subtle" icon={<Settings24Regular />} onClick={() => onNavigateGlobal("settings", "device")}>
          本机设置
        </Button>
      </div>

      <div className={styles.toolbar}>
        <Input
          className={styles.search}
          value={search}
          placeholder="搜索设备名或 IP 地址"
          contentBefore={<Search24Regular />}
          onChange={(_, data) => setSearch(data.value)}
          aria-label="搜索设备"
        />
        <TabList selectedValue={filter} onTabSelect={(_, data) => setFilter(data.value as Filter)}>
          <Tab value="all">全部 {devices.length}</Tab>
          <Tab value="online">在线 {onlineCount}</Tab>
          <Tab value="connected">已连接</Tab>
          <Tab value="favorite">收藏</Tab>
        </TabList>
        <span className={styles.spacer} />
        {refreshing ? <Spinner size="tiny" label="读取主机指标" /> : null}
      </div>

      {visibleRows.length ? (
        <div className={styles.grid}>
          {visibleRows.map((row) => {
            const cached = metrics.current.get(row.key);
            const latency = cached?.latency || 0;
            const hostInfo = cached?.data.host;
            const cpuPct = cached?.data.cpu?.percent;
            const memPct = cached?.data.memory?.percent;
            const canQuickAction = !!row.address && (row.online || row.verified || row.connected);

            return (
              <Panel
                key={row.key}
                tight
                className={mergeClasses(styles.card, row.activePeer && styles.cardConnected)}
                icon={
                  <span className={styles.avatarWrap}>
                    <DesktopRegular className={styles.avatar} />
                    <PresenceDot
                      tone={devicePresenceTone(row)}
                      size="sm"
                      className={styles.onlineDot}
                      title={deviceStatusLabel(row, latency)}
                    />
                  </span>
                }
                title={row.name}
                description={<span className={styles.address}>{row.address}</span>}
                actions={<>
                  <Button
                    appearance="subtle"
                    size="small"
                    icon={row.favorite ? <Star24Filled style={{ color: tokens.colorPaletteYellowForeground1 }} /> : <Star24Regular />}
                    onClick={() => void favorite(row)}
                    aria-label={row.favorite ? "取消收藏" : "收藏设备"}
                  />
                  <Menu open={menuKey === row.key} onOpenChange={(_, data) => setMenuKey(data.open ? row.key : "")}>
                    <MenuTrigger disableButtonEnhancement>
                      <Button appearance="subtle" size="small" icon={<MoreHorizontal24Regular />} aria-label="更多操作" />
                    </MenuTrigger>
                    <MenuPopover>
                      <MenuList>
                        <MenuItem icon={<Desktop24Regular />} onClick={() => { setMenuKey(""); onOpenDevice(hostRef(row), "overview"); }}>进入设备工作区</MenuItem>
                        <MenuItem icon={<ArrowSync24Regular />} onClick={() => { setMenuKey(""); onOpenDevice(hostRef(row), "sync"); }}>项目同步</MenuItem>
                        <MenuItem icon={<FolderOpen24Regular />} onClick={() => { setMenuKey(""); onOpenDevice(hostRef(row), "files"); }}>文件工作区</MenuItem>
                        <MenuItem icon={<WindowConsoleRegular />} onClick={() => { setMenuKey(""); onOpenTerminal(hostRef(row)); }}>打开终端</MenuItem>
                        <MenuDivider />
                        <MenuItem icon={<ArrowUpload24Regular />} onClick={() => { setMenuKey(""); onSend(hostRef(row), "file"); }}>发送文件</MenuItem>
                        <MenuItem icon={<Folder24Regular />} onClick={() => { setMenuKey(""); onSend(hostRef(row), "directory"); }}>发送文件夹</MenuItem>
                        <MenuDivider />
                        {row.activePeer ? (
                          <MenuItem icon={<PlugConnected24Regular />} onClick={() => { setMenuKey(""); void runCommand({ action: "disconnect", address: row.address }); }}>断开连接</MenuItem>
                        ) : (
                          <MenuItem icon={<PlugConnected24Regular />} disabled={!row.address} onClick={() => { setMenuKey(""); void connectOrPair(row); }}>{row.verified ? "连接设备" : "配对并连接"}</MenuItem>
                        )}
                        <MenuItem icon={<Copy24Regular />} onClick={() => copyAddress(row)}>复制地址</MenuItem>
                        <MenuItem icon={<Delete24Regular />} onClick={() => void forget(row)}>移除设备</MenuItem>
                      </MenuList>
                    </MenuPopover>
                  </Menu>
                </>}
                footer={
                  <div className={styles.footerRow}>
                    {row.verified || row.connected ? (
                      <Button
                        className={styles.primaryBtn}
                        appearance={row.activePeer ? "primary" : "secondary"}
                        icon={<ArrowRight20Regular />}
                        iconPosition="after"
                        onClick={() => onOpenDevice(hostRef(row), "overview")}
                      >
                        {row.activePeer ? "进入工作区" : row.online ? "进入工作区" : "查看设备"}
                      </Button>
                    ) : (
                      <Button
                        className={styles.primaryBtn}
                        appearance="primary"
                        disabled={!row.address || !row.online}
                        icon={<PlugConnected24Regular />}
                        onClick={() => void connectOrPair(row)}
                      >
                        配对并连接
                      </Button>
                    )}

                    <Tooltip content="项目同步" relationship="label">
                      <Button
                        className={styles.quickIconBtn}
                        appearance="subtle"
                        size="small"
                        icon={<ArrowSync24Regular />}
                        disabled={!canQuickAction}
                        onClick={() => onOpenDevice(hostRef(row), "sync")}
                        aria-label="快速打开项目同步"
                      />
                    </Tooltip>
                    <Tooltip content="文件管理" relationship="label">
                      <Button
                        className={styles.quickIconBtn}
                        appearance="subtle"
                        size="small"
                        icon={<FolderOpen24Regular />}
                        disabled={!canQuickAction}
                        onClick={() => onOpenDevice(hostRef(row), "files")}
                        aria-label="快速打开文件工作区"
                      />
                    </Tooltip>
                    <Tooltip content="远程终端" relationship="label">
                      <Button
                        className={styles.quickIconBtn}
                        appearance="subtle"
                        size="small"
                        icon={<WindowConsoleRegular />}
                        disabled={!canQuickAction}
                        onClick={() => onOpenTerminal(hostRef(row))}
                        aria-label="快速打开远程终端"
                      />
                    </Tooltip>
                  </div>
                }
              >
                <div className={styles.statusRow}>
                  <Badge
                    density="compact"
                    appearance="tint"
                    color={row.activePeer || row.connected ? "brand" : row.online ? (row.verified ? "success" : "warning") : "subtle"}
                  >
                    {deviceStatusLabel(row, latency)}
                  </Badge>
                  {row.projects.length > 0 ? (
                    <Badge density="compact" appearance="tint" color="subtle">{row.projects.length} 个共享项目</Badge>
                  ) : null}
                </div>
                {hostInfo && hostInfo.cores ? (
                  <div className={styles.specs}>
                    <span className={styles.specChip}>{hostInfo.platform}</span>
                    <span className={styles.specChip}>{hostInfo.cores} 核 · {formatBytes(hostInfo.memory, 0)}</span>
                    {cpuPct !== undefined && memPct !== undefined ? (
                      <span className={styles.specChip}>CPU {cpuPct.toFixed(0)}% · 内存 {memPct.toFixed(0)}%</span>
                    ) : null}
                  </div>
                ) : null}
              </Panel>
            );
          })}
        </div>
      ) : (
        <EmptyState
          icon={<DesktopRegular />}
          title={filter === "all" ? "还没有发现设备" : filter === "online" ? "没有在线设备" : filter === "connected" ? "暂无已连接设备" : "还没有收藏设备"}
          text="局域网设备会自动发现，也可以手动输入 IP 和端口添加"
          action={<Button appearance="primary" icon={<Add24Regular />} onClick={onAddDevice}>添加设备</Button>}
        />
      )}
    </PageShell>
  );
}
