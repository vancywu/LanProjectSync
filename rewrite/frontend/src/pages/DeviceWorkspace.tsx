import { Suspense, lazy, useEffect, useMemo, useRef, useState } from "react";
import {
  Badge, Button, Menu, MenuDivider, MenuItem, MenuList, MenuPopover, MenuTrigger,
  MessageBar, ProgressBar, Spinner, Tab, TabList, Text, Tooltip, makeStyles, mergeClasses, tokens,
} from "@/ui/fluent";
import {
  ArrowClockwise24Regular,
  ArrowDownload24Regular,
  ArrowLeft24Regular,
  ArrowSync24Regular,
  ArrowUpload24Regular,
  Copy24Regular,
  Delete24Regular,
  Desktop24Regular,
  Folder24Regular,
  FolderOpen24Regular,
  HardDrive20Regular,
  Info24Regular,
  MoreHorizontal24Regular,
  PlugConnected24Regular,
  Send24Regular,
  Star24Filled,
  Star24Regular,
  Wifi120Regular,
  WindowConsole20Regular,
} from "@fluentui/react-icons";
import * as api from "@/api";
import type { HostMetrics } from "@/api";
import { runCommand, shallowEqual, useAppSelector } from "@/app/state";
import { useShell } from "@/app/AppProvider";
import { METRICS_POLL_MS } from "@/lib/constants";
import { buildDeviceViews, devicePresenceTone, deviceStatusLabel } from "@/lib/devices";
import { copyText } from "@/lib/clipboard";
import { formatBytes, formatRelativeTime, formatSpeed, formatUptime } from "@/lib/format";
import EmptyState from "@/ui/EmptyState";
import Panel from "@/ui/Panel";
import PresenceDot from "@/ui/PresenceDot";
import { useTerminalStore } from "@/terminal/store";
import type { DeviceTab, HostRef } from "@/types";

const SyncPage = lazy(() => import("@/pages/SyncPage"));
const FilesPage = lazy(() => import("@/pages/FilesPage"));
const TerminalPage = lazy(() => import("@/pages/TerminalPage"));

const useStyles = makeStyles({
  root: {
    display: "flex",
    flexDirection: "column",
    height: "100%",
    minHeight: 0,
    minWidth: 0,
    overflow: "hidden",
  },
  header: {
    display: "flex",
    alignItems: "center",
    gap: "8px",
    flexWrap: "wrap",
    minHeight: "54px",
    padding: "7px 14px",
    flexShrink: 0,
    borderBottom: "1px solid " + tokens.colorNeutralStroke2,
    backgroundColor: tokens.colorNeutralBackground1,
    zIndex: 2,
  },
  identity: {
    display: "flex",
    alignItems: "center",
    gap: "8px",
    minWidth: 0,
  },
  backBtn: {
    minWidth: "28px",
    width: "28px",
    height: "28px",
    padding: 0,
  },
  avatar: {
    position: "relative",
    width: "30px",
    height: "30px",
    borderRadius: "8px",
    backgroundColor: tokens.colorBrandBackground2,
    color: tokens.colorBrandForeground1,
    display: "grid",
    placeItems: "center",
    flexShrink: 0,
    "& svg": { width: "17px", height: "17px" },
  },
  avatarDot: {
    position: "absolute",
    right: "-2px",
    bottom: "-2px",
    border: "2px solid " + tokens.colorNeutralBackground1,
    borderRadius: "50%",
  },
  nameBlock: {
    display: "grid",
    gap: "1px",
    minWidth: 0,
    maxWidth: "200px",
  },
  titleRow: {
    display: "flex",
    alignItems: "center",
    gap: "6px",
    minWidth: 0,
  },
  name: {
    fontSize: tokens.fontSizeBase300,
    fontWeight: tokens.fontWeightSemibold,
    color: tokens.colorNeutralForeground1,
    whiteSpace: "nowrap",
    overflow: "hidden",
    textOverflow: "ellipsis",
  },
  addr: {
    fontFamily: tokens.fontFamilyBase,
    fontSize: tokens.fontSizeBase100,
    lineHeight: tokens.lineHeightBase100,
    fontVariantNumeric: "tabular-nums",
    color: tokens.colorNeutralForeground3,
    whiteSpace: "nowrap",
    overflow: "hidden",
    textOverflow: "ellipsis",
  },
  tabsWrap: {
    display: "flex",
    alignItems: "center",
    marginInlineStart: "6px",
  },
  spacer: { flex: 1, minWidth: "4px" },
  actions: {
    display: "flex",
    alignItems: "center",
    gap: "6px",
    flexWrap: "wrap",
  },
  body: {
    flex: 1,
    minHeight: 0,
    minWidth: 0,
    overflow: "hidden",
    display: "flex",
    flexDirection: "column",
  },
  overviewScroll: {
    flex: 1,
    minHeight: 0,
    overflowY: "auto",
    overflowX: "hidden",
    scrollbarGutter: "stable",
    padding: "18px 22px 24px",
  },
  overviewInner: {
    maxWidth: "1320px",
    margin: "0 auto",
    display: "grid",
    gap: "14px",
  },
  metricsGrid: {
    display: "grid",
    gridTemplateColumns: "repeat(auto-fit, minmax(220px, 1fr))",
    gap: "12px",
  },
  metricCard: {
    display: "grid",
    gap: "8px",
    padding: "13px 15px",
    borderRadius: "10px",
    border: "1px solid " + tokens.colorNeutralStroke2,
    backgroundColor: tokens.colorNeutralBackground1,
    boxShadow: "var(--gs-card-shadow)",
  },
  metricHead: {
    display: "flex",
    alignItems: "center",
    justifyContent: "space-between",
    gap: "8px",
  },
  metricLabel: {
    display: "inline-flex",
    alignItems: "center",
    gap: "6px",
    color: tokens.colorNeutralForeground2,
    fontSize: tokens.fontSizeBase200,
    fontWeight: tokens.fontWeightSemibold,
  },
  metricVal: {
    fontSize: tokens.fontSizeBase500,
    lineHeight: tokens.lineHeightBase500,
    fontWeight: tokens.fontWeightSemibold,
    fontVariantNumeric: "tabular-nums",
    color: tokens.colorNeutralForeground1,
  },
  metricSub: {
    fontSize: tokens.fontSizeBase100,
    lineHeight: tokens.lineHeightBase100,
    color: tokens.colorNeutralForeground3,
    fontVariantNumeric: "tabular-nums",
    whiteSpace: "nowrap",
    overflow: "hidden",
    textOverflow: "ellipsis",
  },
  twoCol: {
    display: "grid",
    gridTemplateColumns: "minmax(0, 1.35fr) minmax(0, 1fr)",
    gap: "14px",
    alignItems: "start",
    "@media (max-width: 980px)": { gridTemplateColumns: "minmax(0, 1fr)" },
  },
  projRow: {
    display: "flex",
    alignItems: "center",
    gap: "10px",
    padding: "9px 12px",
    borderRadius: "9px",
    border: "1px solid " + tokens.colorNeutralStroke3,
    backgroundColor: tokens.colorNeutralBackground2,
  },
  projName: {
    flex: 1,
    minWidth: 0,
    fontWeight: tokens.fontWeightSemibold,
    overflow: "hidden",
    textOverflow: "ellipsis",
    whiteSpace: "nowrap",
  },
  kvGrid: {
    display: "grid",
    gridTemplateColumns: "116px minmax(0, 1fr)",
    gap: "8px 12px",
    padding: "10px 12px",
    borderRadius: "9px",
    backgroundColor: tokens.colorNeutralBackground2,
    border: "1px solid " + tokens.colorNeutralStroke3,
    fontSize: tokens.fontSizeBase200,
  },
  kvLabel: { color: tokens.colorNeutralForeground3 },
  kvVal: { color: tokens.colorNeutralForeground1, fontVariantNumeric: "tabular-nums", overflowWrap: "anywhere" },
  mono: { fontFamily: tokens.fontFamilyBase, fontVariantNumeric: "tabular-nums" },
  diskRow: { display: "grid", gap: "4px" },
  diskHead: { display: "flex", justifyContent: "space-between", fontSize: tokens.fontSizeBase200, fontVariantNumeric: "tabular-nums" },
  quickRow: { display: "flex", gap: "8px", flexWrap: "wrap" },
  emptyBox: {
    flex: 1,
    display: "grid",
    placeItems: "center",
    padding: "24px",
  },
});

interface Props {
  active?: boolean;
  deviceKey: string;
  tab: DeviceTab;
  preferredRemoteProject?: string;
  onTabChange: (tab: DeviceTab, remoteProject?: string) => void;
  onBackOverview: () => void;
  onOpenTerminalAt: (hostKey: string, project: string, dir: string) => void;
  onSend: (host: HostRef, kind: "file" | "directory") => void;
}

export default function DeviceWorkspace({
  active = true, deviceKey, tab, preferredRemoteProject, onTabChange, onBackOverview, onOpenTerminalAt, onSend,
}: Props) {
  const styles = useStyles();
  const state = useAppSelector((s) => ({
    devices: s.devices,
    connections: s.connections,
    peer: s.peer,
    auto_sync: s.auto_sync,
  }), shallowEqual);
  const terminalTabs = useTerminalStore().tabs;
  const { notify, ask } = useShell();
  const devices = useMemo(() => buildDeviceViews(state), [state.devices, state.connections, state.peer]);
  const device = devices.find((item) => item.key === deviceKey) || null;
  const [terminalMounted, setTerminalMounted] = useState(() => tab === "terminal" || terminalTabs.length > 0);

  useEffect(() => {
    if (tab === "terminal" || terminalTabs.length > 0) setTerminalMounted(true);
  }, [tab, terminalTabs.length]);

  const [connecting, setConnecting] = useState(false);
  const [metrics, setMetrics] = useState<HostMetrics | null>(null);
  const [latency, setLatency] = useState(0);
  const [metricsLoading, setMetricsLoading] = useState(false);
  const manualDisconnectRef = useRef<string>("");

  const hostRef: HostRef | null = device ? {
    key: device.key,
    name: device.name,
    address: device.address,
    online: device.online,
    projects: device.projects,
  } : null;

  async function connectNow() {
    if (!device?.address || connecting) return;
    manualDisconnectRef.current = "";
    setConnecting(true);
    try {
      if (!device.verified) notify("首次连接需要配对，请在弹窗中输入对方配对码");
      await runCommand({ action: "connect", address: device.address });
    } finally {
      setConnecting(false);
    }
  }

  async function disconnectNow() {
    if (!device) return;
    manualDisconnectRef.current = device.key;
    await runCommand({ action: "disconnect", address: device.address });
  }

  // Silently ensure peer connection when entering Sync / Files on a verified & online device.
  useEffect(() => {
    manualDisconnectRef.current = "";
  }, [deviceKey]);

  useEffect(() => {
    if (!device || device.activePeer || !device.online || !device.verified || !device.address) return;
    if (tab === "overview" || manualDisconnectRef.current === device.key || connecting) return;
    let live = true;
    setConnecting(true);
    void runCommand({ action: "connect", address: device.address }).finally(() => {
      if (live) setConnecting(false);
    });
    return () => { live = false; };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [deviceKey, tab, device?.activePeer, device?.online, device?.verified]);

  // Poll host metrics when inspecting visible Device Overview.
  useEffect(() => {
    if (!active || tab !== "overview" || !device || !device.online || !device.verified) {
      if (!device || !device.online || !device.verified) {
        setMetrics(null);
        setLatency(0);
      }
      return;
    }
    let live = true;
    const load = async () => {
      if (document.visibilityState === "hidden") return;
      setMetricsLoading(true);
      const [pingRes, dataRes] = await Promise.allSettled([
        api.pingHost(device.key),
        api.hostMetrics(device.key),
      ]);
      if (!live) return;
      if (pingRes.status === "fulfilled") setLatency(pingRes.value || 0);
      if (dataRes.status === "fulfilled" && dataRes.value) setMetrics(dataRes.value);
      setMetricsLoading(false);
    };
    const onVisibility = () => {
      if (document.visibilityState === "visible") void load();
    };
    void load();
    const timer = window.setInterval(() => { void load(); }, METRICS_POLL_MS);
    document.addEventListener("visibilitychange", onVisibility);
    return () => {
      live = false;
      window.clearInterval(timer);
      document.removeEventListener("visibilitychange", onVisibility);
    };
  }, [active, device?.key, device?.online, device?.verified, tab]);

  if (!device || !hostRef) {
    return (
      <div className={styles.emptyBox}>
        <EmptyState
          icon={<Desktop24Regular />}
          title="未找到该协作设备"
          text="该设备可能已被移除，或尚未被局域网广播发现"
          action={<Button appearance="primary" onClick={onBackOverview}>返回设备总览</Button>}
        />
      </div>
    );
  }

  const tone = devicePresenceTone(device);
  const statusText = deviceStatusLabel(device, latency);
  const relatedAutoSync = state.auto_sync.filter((rule) => rule.peer_name === device.name);

  function copyAddress() {
    if (!device?.address) return;
    void copyText(device.address).then((ok) => notify(ok ? "地址已复制" : "无法写入剪贴板", ok ? "success" : "error"));
  }

  async function toggleFavorite() {
    if (!device?.address) return;
    await runCommand({ action: "favorite", address: device.address });
    notify(device.favorite ? "已取消收藏" : "已加入收藏", "success");
  }

  function forgetDevice() {
    if (!device) return;
    ask("移除设备", `移除 ${device.name} 并清除证书信任，下次连接需要重新配对`, () => {
      void runCommand({ action: "forget-peer", address: device.address }).then((ok) => {
        if (ok) onBackOverview();
      });
    });
  }

  return (
    <div className={styles.root}>
      <header className={styles.header}>
        <div className={styles.identity}>
          <Tooltip content="返回设备总览" relationship="label">
            <Button
              size="small"
              appearance="subtle"
              className={styles.backBtn}
              icon={<ArrowLeft24Regular />}
              onClick={onBackOverview}
              aria-label="返回设备总览"
            />
          </Tooltip>
          <span className={styles.avatar}>
            <Desktop24Regular />
            <PresenceDot tone={tone} size="sm" className={styles.avatarDot} />
          </span>
          <div className={styles.nameBlock}>
            <div className={styles.titleRow}>
              <span className={styles.name} title={device.name}>{device.name}</span>
              <Badge
                density="compact"
                appearance="tint"
                color={device.activePeer ? "brand" : device.online ? (device.verified ? "success" : "warning") : "subtle"}
              >
                {statusText}
              </Badge>
            </div>
            <span className={styles.addr} title={device.address || "活动连接"}>{device.address || "活动会话"}</span>
          </div>
        </div>

        <div className={styles.tabsWrap}>
          <TabList selectedValue={tab} onTabSelect={(_, data) => onTabChange(data.value as DeviceTab)}>
            <Tab value="overview" icon={<Info24Regular />}>概览</Tab>
            <Tab value="sync" icon={<ArrowSync24Regular />}>项目同步</Tab>
            <Tab value="files" icon={<FolderOpen24Regular />}>文件管理</Tab>
            <Tab value="terminal" icon={<WindowConsole20Regular />}>远程终端</Tab>
          </TabList>
        </div>

        <span className={styles.spacer} />

        <div className={styles.actions}>
          {connecting ? <Spinner size="tiny" label="连接中" /> : null}
          <Menu>
            <MenuTrigger disableButtonEnhancement>
              <Button size="small" icon={<Send24Regular />} disabled={!device.address && !device.activePeer}>发送</Button>
            </MenuTrigger>
            <MenuPopover>
              <MenuList>
                <MenuItem icon={<ArrowUpload24Regular />} onClick={() => onSend(hostRef, "file")}>发送文件到此设备</MenuItem>
                <MenuItem icon={<Folder24Regular />} onClick={() => onSend(hostRef, "directory")}>发送文件夹到此设备</MenuItem>
              </MenuList>
            </MenuPopover>
          </Menu>

          {device.activePeer ? (
            <Button size="small" appearance="secondary" icon={<PlugConnected24Regular />} onClick={() => void disconnectNow()}>
              断开
            </Button>
          ) : (
            <Button
              size="small"
              appearance="primary"
              icon={<PlugConnected24Regular />}
              disabled={connecting || !device.address}
              onClick={() => void connectNow()}
            >
              {!device.verified ? "配对并连接" : device.online ? "连接" : "重连"}
            </Button>
          )}

          <Tooltip content={device.favorite ? "取消收藏" : "收藏设备"} relationship="label">
            <Button
              size="small"
              appearance="subtle"
              icon={device.favorite ? <Star24Filled /> : <Star24Regular />}
              disabled={!device.address}
              onClick={() => void toggleFavorite()}
              aria-label={device.favorite ? "取消收藏" : "收藏设备"}
            />
          </Tooltip>

          <Menu>
            <MenuTrigger disableButtonEnhancement>
              <Button size="small" appearance="subtle" icon={<MoreHorizontal24Regular />} aria-label="更多设备操作" />
            </MenuTrigger>
            <MenuPopover>
              <MenuList>
                <MenuItem icon={<Copy24Regular />} disabled={!device.address} onClick={copyAddress}>复制地址</MenuItem>
                <MenuItem icon={<WindowConsole20Regular />} disabled={!device.online && !device.activePeer} onClick={() => onOpenTerminalAt(device.key, "", "")}>新建远程终端</MenuItem>
                <MenuDivider />
                <MenuItem icon={<Delete24Regular />} disabled={!device.address} onClick={forgetDevice}>移除设备</MenuItem>
              </MenuList>
            </MenuPopover>
          </Menu>
        </div>
      </header>

      <div className={styles.body}>
        {tab === "overview" ? (
          <div className={mergeClasses(styles.overviewScroll, "stable-scroll")}>
            <div className={styles.overviewInner}>
              {!device.verified && device.online ? (
                <MessageBar intent="warning">
                  此设备尚未与本机配对；点击右上角“配对并连接”输入对方配对码后，即可使用项目同步、双栏文件与远程终端。
                </MessageBar>
              ) : !device.online && !device.activePeer ? (
                <MessageBar intent="info">
                  当前未检测到 {device.name} 的在线广播{device.seen ? `（上次在线 ${formatRelativeTime(device.seen)}）` : ""}；如果设备位于异地或跨网段，可点击“重连”直接尝试连接。
                </MessageBar>
              ) : null}

              {metrics ? (
                <div className={styles.metricsGrid}>
                  <div className={styles.metricCard}>
                    <div className={styles.metricHead}>
                      <span className={styles.metricLabel}>CPU 负载</span>
                      <Badge density="compact" appearance="tint" color={metrics.cpu.percent > 85 ? "danger" : "brand"}>
                        {metrics.cpu.percent.toFixed(0)}%
                      </Badge>
                    </div>
                    <ProgressBar value={Math.min(1, metrics.cpu.percent / 100)} />
                    <span className={styles.metricSub}>
                      {metrics.cpu.cores} 核 {metrics.cpu.threads} 线程{metrics.cpu.mhz ? ` · ${(metrics.cpu.mhz / 1000).toFixed(2)} GHz` : ""}
                    </span>
                  </div>

                  <div className={styles.metricCard}>
                    <div className={styles.metricHead}>
                      <span className={styles.metricLabel}>内存占用</span>
                      <Badge density="compact" appearance="tint" color={metrics.memory.percent > 85 ? "warning" : "informative"}>
                        {metrics.memory.percent.toFixed(0)}%
                      </Badge>
                    </div>
                    <ProgressBar value={Math.min(1, metrics.memory.percent / 100)} />
                    <span className={styles.metricSub}>
                      {formatBytes(metrics.memory.used)} / {formatBytes(metrics.memory.total)}
                    </span>
                  </div>

                  <div className={styles.metricCard}>
                    <div className={styles.metricHead}>
                      <span className={styles.metricLabel}><Wifi120Regular /> 网络吞吐</span>
                      {latency ? <Badge density="compact" appearance="tint" color="success">{latency} ms</Badge> : null}
                    </div>
                    <div className={styles.metricVal}>
                      ↓ {formatSpeed(metrics.network.download_rate)}
                    </div>
                    <span className={styles.metricSub}>
                      ↑ {formatSpeed(metrics.network.upload_rate)} · 累计发送 {formatBytes(metrics.network.sent)}
                    </span>
                  </div>

                  <div className={styles.metricCard}>
                    <div className={styles.metricHead}>
                      <span className={styles.metricLabel}><HardDrive20Regular /> 存储空间</span>
                      <span className={styles.metricSub}>{metrics.disks.length} 个卷</span>
                    </div>
                    {metrics.disks.length ? (
                      metrics.disks.slice(0, 2).map((disk) => (
                        <div key={disk.mount} className={styles.diskRow}>
                          <div className={styles.diskHead}>
                            <span>{disk.mount}</span>
                            <span>{disk.percent.toFixed(0)}% · 剩余 {formatBytes(disk.free)}</span>
                          </div>
                          <ProgressBar value={Math.min(1, disk.percent / 100)} />
                        </div>
                      ))
                    ) : (
                      <span className={styles.metricSub}>系统运行时间 {formatUptime(metrics.host.uptime)}</span>
                    )}
                  </div>
                </div>
              ) : (
                <Panel
                  tight
                  title="实时硬件状态"
                  icon={<Desktop24Regular />}
                  description={device.online && device.verified ? "正在获取对端主机指标" : "连接并配对后显示 CPU、内存、磁盘与网络指标"}
                  actions={device.online && device.verified ? (
                    <Button size="small" icon={<ArrowClockwise24Regular />} disabled={metricsLoading} onClick={() => void api.hostMetrics(device.key).then(setMetrics).catch(() => undefined)}>
                      刷新指标
                    </Button>
                  ) : null}
                >
                  <Text style={{ color: tokens.colorNeutralForeground3, fontSize: tokens.fontSizeBase200 }}>
                    {device.online && device.verified ? "等待对端主机返回采样数据…" : "设备离线或尚未配对时无法读取硬件遥测。"}
                  </Text>
                </Panel>
              )}

              <div className={styles.twoCol}>
                <Panel
                  title="对端共享项目"
                  icon={<FolderOpen24Regular />}
                  badge={<Badge appearance="tint" color="subtle">{device.projects.length}</Badge>}
                  description={device.activePeer ? "可直接在此发起同步、浏览文件或打开终端" : "连接此设备后即可读取完整共享项目列表"}
                >
                  {device.projects.length === 0 ? (
                    <EmptyState
                      compact
                      title={device.activePeer ? "对方暂未共享任何项目" : "尚未加载项目列表"}
                      text={device.activePeer ? "可先在对端“软件设置 → 共享项目”中添加项目目录" : "点击下方连接设备，立即获取共享目录并启用全部协作工具"}
                      action={!device.activePeer && device.address ? (
                        <Button size="small" appearance="primary" disabled={connecting} onClick={() => void connectNow()}>
                          {!device.verified ? "配对并连接" : "连接设备"}
                        </Button>
                      ) : undefined}
                    />
                  ) : device.projects.map((proj) => (
                    <div key={proj.id} className={styles.projRow}>
                      <Folder24Regular style={{ color: tokens.colorBrandForeground1, flexShrink: 0 }} />
                      <span className={styles.projName} title={proj.name}>{proj.name}</span>
                      <Badge density="compact" appearance="tint" color={proj.file_write ? "warning" : "informative"}>
                        {proj.file_write ? "可写" : "只读"}
                      </Badge>
                      <Button size="small" appearance="subtle" icon={<ArrowSync24Regular />} onClick={() => onTabChange("sync", proj.id)}>
                        同步
                      </Button>
                      <Button size="small" appearance="subtle" icon={<FolderOpen24Regular />} onClick={() => onTabChange("files", proj.id)}>
                        文件
                      </Button>
                      <Tooltip content="在该项目目录打开终端" relationship="label">
                        <Button
                          size="small"
                          appearance="subtle"
                          icon={<WindowConsole20Regular />}
                          onClick={() => onOpenTerminalAt(device.key, proj.id, "")}
                          aria-label={`在 ${proj.name} 中打开终端`}
                        />
                      </Tooltip>
                    </div>
                  ))}
                </Panel>

                <Panel
                  title="节点信息与快捷操作"
                  icon={<Info24Regular />}
                  description="网络地址、系统环境与针对此设备的自动同步规则"
                >
                  <div className={styles.kvGrid}>
                    <span className={styles.kvLabel}>网络地址</span>
                    <span className={mergeClasses(styles.kvVal, styles.mono)}>{device.address || "—"}</span>
                    <span className={styles.kvLabel}>信任状态</span>
                    <span className={styles.kvVal}>{device.verified ? "已完成证书配对" : "未配对"}</span>
                    {metrics ? (
                      <>
                        <span className={styles.kvLabel}>系统平台</span>
                        <span className={styles.kvVal}>{metrics.host.platform} {metrics.host.version} ({metrics.host.arch})</span>
                        <span className={styles.kvLabel}>运行时长</span>
                        <span className={styles.kvVal}>{formatUptime(metrics.host.uptime)}</span>
                      </>
                    ) : null}
                    <span className={styles.kvLabel}>自动同步</span>
                    <span className={styles.kvVal}>
                      {relatedAutoSync.length ? `${relatedAutoSync.filter((r) => r.enabled).length} / ${relatedAutoSync.length} 条已启用` : "尚未配置"}
                    </span>
                  </div>

                  <div className={styles.quickRow}>
                    <Button size="small" icon={<ArrowSync24Regular />} onClick={() => onTabChange("sync")}>项目同步</Button>
                    <Button size="small" icon={<FolderOpen24Regular />} onClick={() => onTabChange("files")}>浏览双栏文件</Button>
                    <Button size="small" icon={<WindowConsole20Regular />} disabled={!device.online && !device.activePeer} onClick={() => onOpenTerminalAt(device.key, "", "")}>打开远程终端</Button>
                    <Button size="small" icon={<ArrowUpload24Regular />} disabled={!device.address && !device.activePeer} onClick={() => onSend(hostRef, "file")}>发送文件</Button>
                    <Button size="small" icon={<ArrowDownload24Regular />} disabled={!device.address && !device.activePeer} onClick={() => onSend(hostRef, "directory")}>发送文件夹</Button>
                  </div>
                </Panel>
              </div>
            </div>
          </div>
        ) : null}

        <Suspense fallback={<div className={styles.emptyBox}><Spinner size="medium" label="正在加载工作区…" /></div>}>
          {tab === "sync" ? (
            <SyncPage
              embedded
              device={device}
              preferredRemoteProject={preferredRemoteProject}
              connecting={connecting}
              onConnect={() => void connectNow()}
            />
          ) : null}

          {tab === "files" ? (
            <FilesPage
              embedded
              device={device}
              preferredRemoteProject={preferredRemoteProject}
              connecting={connecting}
              onConnect={() => void connectNow()}
              onOpenTerminal={onOpenTerminalAt}
            />
          ) : null}

          {terminalMounted ? (
            <div style={{ flex: 1, minHeight: 0, display: tab === "terminal" ? "flex" : "none", flexDirection: "column" }}>
              <TerminalPage
                embedded
                device={device}
                onConnect={() => void connectNow()}
              />
            </div>
          ) : null}
        </Suspense>
      </div>
    </div>
  );
}
