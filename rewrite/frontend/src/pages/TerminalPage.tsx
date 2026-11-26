import { useEffect, useMemo, useRef, useState } from "react";
import {
  Badge, Button, Field, Input, MenuDivider, MenuItem, MenuList, MessageBar, ProgressBar,
  Select, Spinner, Text, Tooltip, makeStyles, tokens,
} from "@/ui/fluent";
import {
  Add24Regular, Dismiss24Regular, Grid24Regular, PlugConnected24Regular, Search24Regular,
  Send24Regular, SplitHorizontal24Regular, SplitVertical24Regular, WindowConsole20Regular,
} from "@fluentui/react-icons";
import type { HostMetrics } from "@/api";
import * as api from "@/api";
import { useAppState } from "@/app/state";
import { useShell } from "@/app/AppProvider";
import type { DeviceView } from "@/lib/devices";
import { formatBytes } from "@/lib/format";
import { STORAGE_KEYS, TERMINAL_MONITOR_POLL_MS } from "@/lib/constants";
import TerminalPane, { type TerminalPaneHandle } from "@/terminal/TerminalPane";
import TerminalSidebar from "@/terminal/TerminalSidebar";
import { useTerminalSettings } from "@/terminal/settings";
import {
  addPane, closePane, closeTab, focusTab, openTerminal, restartPane, sendToActive, setActivePane,
  setLayout, setPaneState, useTerminalStore,
} from "@/terminal/store";
import AppDialog from "@/ui/AppDialog";
import ContextMenu from "@/ui/ContextMenu";
import EmptyState from "@/ui/EmptyState";
import PageBar from "@/ui/PageBar";

const useStyles = makeStyles({
  root: { display: "flex", flexDirection: "column", height: "100%", minHeight: 0, backgroundColor: "transparent" },
  body: { flex: 1, display: "flex", minHeight: 0 },
  main: { flex: 1, display: "flex", flexDirection: "column", minWidth: 0, minHeight: 0 },
  grow: { flex: 1 },
  panes: { flex: 1, display: "flex", minWidth: 0, minHeight: 0, position: "relative", gap: "8px", padding: "8px" },
  pane: {
    display: "flex",
    flexDirection: "column",
    minWidth: 0,
    minHeight: 0,
    border: "1px solid " + tokens.colorNeutralStroke2,
    borderRadius: "10px",
    overflow: "hidden",
    backgroundColor: tokens.colorNeutralBackground1,
    boxShadow: "var(--gs-card-shadow, none)",
  },
  paneActive: {
    border: "1px solid " + tokens.colorBrandStroke2,
  },
  paneHead: {
    display: "flex",
    alignItems: "center",
    gap: "8px",
    padding: "4px 8px 4px 12px",
    minHeight: "32px",
    backgroundColor: tokens.colorNeutralBackground2,
    borderBottom: "1px solid " + tokens.colorNeutralStroke3,
    fontSize: tokens.fontSizeBase200,
    lineHeight: tokens.lineHeightBase200,
    color: tokens.colorNeutralForeground2,
    fontWeight: tokens.fontWeightMedium,
  },
  paneBody: { flex: 1, minHeight: 0 },
  gate: { flex: 1, display: "grid", placeItems: "center", padding: "24px", textAlign: "center" },
  gateInner: { display: "grid", gap: "10px", maxWidth: "420px", justifyItems: "center" },
  side: {
    width: "296px",
    flexShrink: 0,
    borderLeft: "1px solid " + tokens.colorNeutralStroke2,
    display: "flex",
    flexDirection: "column",
    minHeight: 0,
    backgroundColor: tokens.colorNeutralBackground1,
  },
  sideHead: {
    display: "flex",
    alignItems: "center",
    gap: "8px",
    minHeight: "44px",
    padding: "0 10px 0 12px",
    borderBottom: "1px solid " + tokens.colorNeutralStroke3,
    fontWeight: tokens.fontWeightSemibold,
  },
  sideBody: {
    flex: 1,
    overflow: "auto",
    scrollbarGutter: "stable",
    padding: "10px",
    display: "grid",
    gap: "8px",
    alignContent: "start",
  },
  cmd: {
    display: "grid",
    gap: "3px",
    padding: "9px 11px",
    width: "100%",
    minHeight: "unset",
    border: "1px solid " + tokens.colorNeutralStroke2,
    borderRadius: "8px",
    backgroundColor: tokens.colorNeutralBackground2,
    cursor: "pointer",
    textAlign: "left",
    justifyContent: "start",
    ":hover": { border: "1px solid " + tokens.colorBrandStroke1 },
  },
  mono: { fontFamily: tokens.fontFamilyMonospace, fontSize: tokens.fontSizeBase200 },
  metric: {
    display: "grid",
    gap: "5px",
    padding: "9px 11px",
    border: "1px solid " + tokens.colorNeutralStroke2,
    borderRadius: "8px",
    backgroundColor: tokens.colorNeutralBackground2,
    fontVariantNumeric: "tabular-nums",
  },
  hint: { color: tokens.colorNeutralForeground3, fontSize: tokens.fontSizeBase200 },
});

type MenuState = { x: number; y: number; hasSelection: boolean } | null;

interface Props {
  embedded?: boolean;
  device?: DeviceView;
  onConnect?: () => void;
}

export default function TerminalPage({ embedded = false, device, onConnect }: Props) {
  const styles = useStyles();
  const snapshot = useTerminalStore();
  const state = useAppState();
  const settings = useTerminalSettings();
  const { notify, ask } = useShell();
  const [scope, setScope] = useState<"device" | "all">(embedded && device ? "device" : "all");
  const panesRef = useRef(new Map<string, TerminalPaneHandle | null>());
  const [menu, setMenu] = useState<MenuState>(null);
  const [quickOpen, setQuickOpen] = useState(false);
  const [monitorOpen, setMonitorOpen] = useState(false);
  const [pickerOpen, setPickerOpen] = useState(false);
  const [pickerHost, setPickerHost] = useState("");
  const [pickerProject, setPickerProject] = useState("");
  const [pickerDir, setPickerDir] = useState("");
  const [commands, setCommands] = useState<{ id: string; name: string; command: string }[]>(() => {
    try { const raw = localStorage.getItem(STORAGE_KEYS.quickCommands); if (raw) return JSON.parse(raw); } catch { /* ignore */ }
    return [{ id: "qc-1", name: "查看磁盘", command: "df -h" }, { id: "qc-2", name: "当前目录", command: "pwd" }, { id: "qc-3", name: "查看进程", command: "ps aux | head -20" }];
  });
  const [newName, setNewName] = useState("");
  const [newCommand, setNewCommand] = useState("");
  const [metrics, setMetrics] = useState<HostMetrics | null>(null);
  const [metricsError, setMetricsError] = useState("");

  useEffect(() => {
    if (embedded && device?.key === "__hosted__") {
      setScope("all");
    }
  }, [embedded, device?.key]);

  const visibleTabs = useMemo(() => {
    if (!device || scope === "all") return snapshot.tabs;
    return snapshot.tabs.filter((item) => item.hostKey === device.key);
  }, [snapshot.tabs, device, scope]);

  const tab = useMemo(() => {
    const active = visibleTabs.find((item) => item.id === snapshot.active);
    return active || visibleTabs[0] || null;
  }, [visibleTabs, snapshot.active]);

  const devices = useMemo(() => {
    const map = new Map<string, { key: string; name: string; address: string; online: boolean }>();
    if (state.peer) map.set(state.peer.id, { key: state.peer.id, name: state.peer.name, address: "", online: true });
    for (const connection of state.connections) map.set(connection.id, { key: connection.id, name: connection.name, address: connection.address, online: true });
    for (const item of state.devices) if (item.connected && !map.has(item.id)) map.set(item.id, { key: item.id, name: item.name, address: item.address, online: true });
    if (device && (device.online || device.verified) && device.key !== "__hosted__" && !map.has(device.key)) {
      map.set(device.key, { key: device.key, name: device.name, address: device.address, online: device.online });
    }
    return [...map.values()];
  }, [state.peer, state.connections, state.devices, device]);

  const activePane = tab?.panes.find((pane) => pane.id === tab.activePane) || tab?.panes[0];

  useEffect(() => {
    if (!monitorOpen || !tab) return;
    let live = true;
    const load = () => { void api.hostMetrics(tab.hostKey).then((value) => { if (live) { setMetrics(value); setMetricsError(""); } }).catch((error) => { if (live) setMetricsError(String(error)); }); };
    load();
    const timer = setInterval(load, TERMINAL_MONITOR_POLL_MS);
    return () => { live = false; clearInterval(timer); };
  }, [monitorOpen, tab?.hostKey]);

  function saveCommands(next: { id: string; name: string; command: string }[]) {
    setCommands(next);
    try { localStorage.setItem(STORAGE_KEYS.quickCommands, JSON.stringify(next)); } catch { /* ignore */ }
  }

  async function runCommandText(command: string): Promise<boolean> {
    const sent = await sendToActive(command);
    if (!sent) notify("没有运行中的终端会话", "warning");
    return sent;
  }

  function openPicker() {
    const preferred = device && device.key !== "__hosted__" ? device.key : (devices[0]?.key || state.peer?.id || "");
    setPickerHost(preferred);
    setPickerProject(state.peer?.id === preferred ? (state.peer?.projects[0]?.id || "") : "");
    setPickerDir("");
    setPickerOpen(true);
  }

  function confirmPicker() {
    const chosen = devices.find((item) => item.key === pickerHost);
    if (!chosen) { notify("请选择已连接的设备", "warning"); return; }
    setPickerOpen(false);
    void openTerminal({
      hostKey: chosen.key,
      hostName: chosen.name,
      address: chosen.address,
      project: pickerProject,
      projectName: state.peer?.projects.find((project) => project.id === pickerProject)?.name,
      dir: pickerDir,
      newTab: true,
    });
  }

  function requestClose(id: string) {
    const target = snapshot.tabs.find((item) => item.id === id);
    const stopsRemote = !!target?.panes.some((pane) => pane.state === "running" && !pane.viewOnly);
    ask(stopsRemote ? "结束终端" : "关闭终端视图", stopsRemote ? "将终止对端进程" : "只关闭本机视图", () => { void closeTab(id, (message) => notify(message, "warning")); });
  }

  function requestClosePane(tabId: string, paneId: string) {
    const pane = snapshot.tabs.find((item) => item.id === tabId)?.panes.find((item) => item.id === paneId);
    if (!pane || pane.viewOnly || pane.state !== "running") { void closePane(tabId, paneId); return; }
    ask("结束终端", "将终止对端进程", () => { void closePane(tabId, paneId, (message) => notify(message, "warning")); });
  }

  const runningCount = tab?.panes.filter((pane) => pane.state === "running").length || 0;
  const canLaunchOnDevice = !device || device.key === "__hosted__" || device.connected || (device.online && device.verified);

  return (
    <div className={styles.root}>
      <div className={styles.body}>
        <TerminalSidebar
          tabs={visibleTabs}
          allCount={snapshot.tabs.length}
          scope={scope}
          onScopeChange={setScope}
          showScopeSwitch={!!device && device.key !== "__hosted__"}
          active={tab?.id || null}
          onSelect={focusTab}
          onClose={requestClose}
          onNew={openPicker}
        />
        <div className={styles.main}>
          {tab ? (
            <PageBar
              title={tab.title}
              icon={<WindowConsole20Regular />}
              meta={tab.hostName + (tab.projectName ? " · " + tab.projectName : "") + (tab.dir ? " / " + tab.dir : "")}
              badge={<Badge density="compact" appearance="tint" color={tab.status === "ready" ? (runningCount ? "success" : "subtle") : tab.status === "error" || tab.status === "rejected" ? "danger" : "warning"}>{tab.status === "ready" ? (runningCount ? runningCount + " 会话" : tab.panes.some((pane) => pane.state === "ended") ? "已终止" : "已退出") : tab.status === "waiting" ? "等待批准" : tab.status === "requesting" ? "申请授权" : tab.status === "rejected" ? "已拒绝" : "连接异常"}</Badge>}
              actions={<>
                <Tooltip content="新窗格" relationship="label"><Button size="small" appearance="subtle" icon={<Add24Regular />} disabled={tab.status !== "ready" || tab.panes.length >= 4} onClick={() => void addPane(tab.id)} aria-label="新窗格" /></Tooltip>
                <Tooltip content={tab.layout === "row" ? "上下分屏" : "左右分屏"} relationship="label"><Button size="small" appearance="subtle" icon={<SplitHorizontal24Regular />} disabled={tab.status !== "ready" || tab.panes.length >= 4} onClick={async () => { setLayout(tab.id, tab.layout === "row" ? "column" : "row"); if (tab.panes.length < 2) await addPane(tab.id); }} aria-label="切换分屏" /></Tooltip>
                <Tooltip content="快捷命令" relationship="label"><Button size="small" appearance={quickOpen ? "primary" : "subtle"} icon={<Send24Regular />} onClick={() => { setQuickOpen(!quickOpen); setMonitorOpen(false); }} aria-label="快捷命令" /></Tooltip>
                <Tooltip content="主机监视" relationship="label"><Button size="small" appearance={monitorOpen ? "primary" : "subtle"} icon={<Grid24Regular />} onClick={() => { setMonitorOpen(!monitorOpen); setQuickOpen(false); }} aria-label="主机监视" /></Tooltip>
                <Tooltip content="结束终端" relationship="label"><Button size="small" appearance="subtle" icon={<Dismiss24Regular />} onClick={() => requestClose(tab.id)} aria-label="关闭标签" /></Tooltip>
              </>}
            />
          ) : null}
          <div className={styles.panes} style={{ flexDirection: tab?.layout === "row" ? "row" : "column" }}>
            {!tab ? (
              <div className={styles.gate}>
                <EmptyState
                  icon={<WindowConsole20Regular />}
                  title={device && device.key !== "__hosted__" ? `${device.name} · 远程终端` : "终端工作区"}
                  text={canLaunchOnDevice ? "新建远程终端，首次连接需要对方批准" : `请先配对并连接 ${device?.name} 后再打开远程终端`}
                  action={canLaunchOnDevice ? (
                    <Button appearance="primary" icon={<Add24Regular />} onClick={openPicker}>新建终端</Button>
                  ) : onConnect ? (
                    <Button appearance="primary" icon={<PlugConnected24Regular />} onClick={onConnect}>配对并连接</Button>
                  ) : undefined}
                />
              </div>
            ) : tab.panes.length === 0 ? (
              <div className={styles.gate}>
                <div className={styles.gateInner}>
                  {tab.status === "requesting" || tab.status === "waiting" ? <Spinner size="small" label={tab.message} /> : null}
                  {tab.status === "rejected" || tab.status === "error" ? <MessageBar intent="error">{tab.message}</MessageBar> : null}
                  {tab.status === "error" || tab.status === "rejected" ? <Button appearance="primary" onClick={() => void addPane(tab.id)}>重新申请</Button> : null}
                </div>
              </div>
            ) : tab.panes.map((pane, index) => (
              <div
                key={pane.id}
                className={pane.id === activePane?.id && tab.panes.length > 1 ? styles.pane + " " + styles.paneActive : styles.pane}
                style={tab.panes.length === 1 ? { flex: "1 1 auto" } : tab.panes.length === 2 ? (index === 0 ? { flex: "0 0 " + (tab.ratio * 100) + "%" } : { flex: "1 1 0" }) : { flex: "1 1 0" }}
                onClick={() => setActivePane(tab.id, pane.id)}>
                <div className={styles.paneHead}>
                  <span>{pane.name}</span>
                  <Badge density="compact" size="small" appearance="tint" color={pane.state === "running" ? "success" : pane.state === "ended" ? "danger" : "subtle"}>{pane.state === "running" ? "运行中" : pane.state === "ended" ? "对端已终止" : "已退出 " + pane.exit}</Badge>
                  <span className={styles.grow} />
                  <Button size="small" appearance="subtle" icon={<Dismiss24Regular />} aria-label={pane.viewOnly ? "关闭终端视图" : "结束终端"} onClick={() => requestClosePane(tab.id, pane.id)} />
                </div>
                <div className={styles.paneBody}>
                  {pane.state === "running" ? (
                    <TerminalPane key={pane.id} ref={(handle) => { panesRef.current.set(pane.id, handle); }} hostKey={tab.hostKey} sessionId={pane.sessionId} settings={settings} readOnly={pane.viewOnly}
                      onExit={(code, exitState) => {
                        const paneState = exitState === "ended" ? "ended" : "exited";
                        setPaneState(tab.id, pane.id, paneState, code);
                        if (paneState === "ended" && !pane.closing) notify(pane.viewOnly ? "终端已结束" : "对端已终止终端", "warning");
                      }}
                      onContextMenu={(event) => setMenu(event)} />
                  ) : (
                    <div className={styles.gate}><div className={styles.gateInner}><Text>{pane.state === "ended" ? "对端已终止终端" : `终端已退出（${pane.exit}）`}</Text><Button size="small" onClick={() => pane.viewOnly ? void closePane(tab.id, pane.id) : void restartPane(tab.id, pane.id, (message) => notify(message, "warning"))}>{pane.viewOnly ? "移除" : "新建会话"}</Button></div></div>
                  )}
                </div>
              </div>
            ))}
          </div>
        </div>

        {quickOpen ? (
          <aside className={styles.side}>
            <div className={styles.sideHead}><Send24Regular /><span>快捷命令</span><span className={styles.grow} /><Button size="small" appearance="subtle" icon={<Dismiss24Regular />} onClick={() => setQuickOpen(false)} aria-label="关闭" /></div>
            <div className={styles.sideBody}>
              {commands.map((command) => (
                <Button key={command.id} type="button" size="small" appearance="transparent" className={styles.cmd} onClick={() => { void runCommandText(command.command).then((sent) => { if (sent) notify("已发送：" + command.command); }); }}>
                  <Text weight="semibold">{command.name}</Text>
                  <Text className={styles.mono}>{command.command}</Text>
                </Button>
              ))}
              <Field label="名称"><Input size="small" value={newName} onChange={(_, data) => setNewName(data.value)} /></Field>
              <Field label="命令"><Input size="small" className={styles.mono} value={newCommand} onChange={(_, data) => setNewCommand(data.value)} onKeyDown={(event) => { if (event.key === "Enter" && newCommand.trim()) { saveCommands([...commands, { id: "qc-" + Date.now(), name: newName.trim() || newCommand.trim(), command: newCommand.trim() }]); setNewName(""); setNewCommand(""); } }} /></Field>
              <Button size="small" appearance="primary" disabled={!newCommand.trim()} onClick={() => { saveCommands([...commands, { id: "qc-" + Date.now(), name: newName.trim() || newCommand.trim(), command: newCommand.trim() }]); setNewName(""); setNewCommand(""); }}>添加命令</Button>
            </div>
          </aside>
        ) : null}

        {monitorOpen ? (
          <aside className={styles.side}>
            <div className={styles.sideHead}><Grid24Regular /><span>主机监视</span><span className={styles.grow} /><Button size="small" appearance="subtle" icon={<Dismiss24Regular />} onClick={() => setMonitorOpen(false)} aria-label="关闭" /></div>
            <div className={styles.sideBody}>
              {metricsError ? <MessageBar intent="error">{metricsError}</MessageBar> : !metrics ? <Spinner size="small" label="读取主机指标" /> : (
                <>
                  <div className={styles.metric}><Text weight="semibold">{metrics.host.name || tab?.hostName}</Text><Text className={styles.hint}>{metrics.host.platform} {metrics.host.version} · {metrics.host.arch}</Text></div>
                  <div className={styles.metric}><Text size={200}>CPU {metrics.cpu.percent.toFixed(0) + "%"}</Text><ProgressBar value={metrics.cpu.percent / 100} /><Text className={styles.hint}>{metrics.cpu.cores} 核 / {metrics.cpu.threads} 线程</Text></div>
                  <div className={styles.metric}><Text size={200}>内存 {metrics.memory.percent.toFixed(0) + "%"}</Text><ProgressBar value={metrics.memory.percent / 100} /><Text className={styles.hint}>{formatBytes(metrics.memory.used)} / {formatBytes(metrics.memory.total)}</Text></div>
                  {metrics.disks.map((disk) => <div key={disk.mount} className={styles.metric}><Text size={200}>{disk.mount} {disk.percent.toFixed(0) + "%"}</Text><ProgressBar value={disk.percent / 100} /><Text className={styles.hint}>{formatBytes(disk.total - disk.free)} / {formatBytes(disk.total)}</Text></div>)}
                </>
              )}
            </div>
          </aside>
        ) : null}
      </div>

      <ContextMenu at={menu} onClose={() => setMenu(null)}>
        <MenuList>
          <MenuItem disabled={!menu?.hasSelection} onClick={() => { if (activePane) void panesRef.current.get(activePane.id)?.copy(); setMenu(null); }}>复制</MenuItem>
          <MenuItem onClick={() => { if (activePane) void panesRef.current.get(activePane.id)?.paste(); setMenu(null); }}>粘贴</MenuItem>
          <MenuItem onClick={() => { if (activePane) panesRef.current.get(activePane.id)?.selectAll(); setMenu(null); }}>全选</MenuItem>
          <MenuItem onClick={() => { if (activePane) panesRef.current.get(activePane.id)?.clear(); setMenu(null); }}>清屏</MenuItem>
          <MenuItem icon={<Search24Regular />} onClick={() => { if (activePane) panesRef.current.get(activePane.id)?.search(); setMenu(null); }}>查找</MenuItem>
          <MenuDivider />
          <MenuItem icon={<SplitHorizontal24Regular />} disabled={!tab || tab.panes.length >= 4} onClick={() => { if (tab) { setLayout(tab.id, "row"); if (tab.panes.length < 2) void addPane(tab.id); } setMenu(null); }}>左右分屏</MenuItem>
          <MenuItem icon={<SplitVertical24Regular />} disabled={!tab || tab.panes.length >= 4} onClick={() => { if (tab) { setLayout(tab.id, "column"); if (tab.panes.length < 2) void addPane(tab.id); } setMenu(null); }}>上下分屏</MenuItem>
          <MenuItem disabled={!activePane || activePane.viewOnly} onClick={() => { if (tab && activePane) void restartPane(tab.id, activePane.id, (message) => notify(message, "warning")); setMenu(null); }}>新建会话</MenuItem>
          <MenuItem disabled={!activePane} onClick={() => { if (tab && activePane) requestClosePane(tab.id, activePane.id); setMenu(null); }}>{activePane?.viewOnly ? "关闭终端视图" : "结束终端"}</MenuItem>
        </MenuList>
      </ContextMenu>

      <AppDialog
        open={pickerOpen}
        onClose={() => setPickerOpen(false)}
        title="新建终端"
        size="small"
        footer={<>
          <Button appearance="secondary" onClick={() => setPickerOpen(false)}>取消</Button>
          <Button appearance="primary" disabled={!pickerHost} onClick={confirmPicker}>打开终端</Button>
        </>}
      >
        <Field label="设备" hint="首次连接需对方批准">
          <Select value={pickerHost} onChange={(event) => { setPickerHost(event.target.value); setPickerProject(""); }}>
            {devices.map((item) => <option key={item.key} value={item.key}>{item.name}{item.address ? " · " + item.address : ""}</option>)}
          </Select>
        </Field>
        <Field label="项目（可选）">
          <Select value={pickerProject} onChange={(event) => setPickerProject(event.target.value)}>
            <option value="">不指定项目</option>
            {(state.peer?.projects ?? []).map((project) => <option key={project.id} value={project.id}>{project.name}</option>)}
          </Select>
        </Field>
        <Field label="项目内目录（可选）"><Input value={pickerDir} placeholder="src/components" onChange={(_, data) => setPickerDir(data.value)} /></Field>
      </AppDialog>
    </div>
  );
}
