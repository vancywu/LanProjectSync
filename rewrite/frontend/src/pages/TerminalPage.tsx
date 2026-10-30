import { useEffect, useMemo, useRef, useState } from "react";
import {
  Badge, Button, Dialog, DialogActions, DialogBody, DialogContent, DialogSurface, DialogTitle,
  Field, Input, Menu, MenuDivider, MenuItem, MenuList, MenuPopover, MenuTrigger, MessageBar,
  ProgressBar, Select, Spinner, Text, Tooltip, makeStyles, tokens,
} from "@fluentui/react-components";
import {
  Add24Regular, ArrowClockwise24Regular, Dismiss24Regular, FullScreenMaximize24Regular,
  Grid24Regular, Search24Regular, Send24Regular, SplitHorizontal24Regular, SplitVertical24Regular,
  WindowConsole20Regular,
} from "@fluentui/react-icons";
import type { HostMetrics } from "@/api";
import * as api from "@/api";
import { useAppState } from "@/app/state";
import { useShell } from "@/app/AppProvider";
import { formatBytes } from "@/lib/format";
import TerminalPane, { type TerminalPaneHandle } from "@/terminal/TerminalPane";
import TerminalSidebar from "@/terminal/TerminalSidebar";
import { useTerminalSettings } from "@/terminal/settings";
import {
  addPane, closePane, closeTab, focusTab, openTerminal, restartPane, sendToActive, setActivePane,
  setLayout, setPaneState, setRatio, useTerminalStore,
} from "@/terminal/store";
import type { HostRef } from "@/types";

const useStyles = makeStyles({
  root: { display: "flex", flexDirection: "column", height: "100%", minHeight: 0 },
  bar: { display: "flex", alignItems: "center", gap: "10px", padding: "10px 14px", minHeight: "52px", borderBottom: "1px solid " + tokens.colorNeutralStroke2, flexWrap: "wrap" },
  body: { flex: 1, display: "flex", minHeight: 0 },
  main: { flex: 1, display: "flex", flexDirection: "column", minWidth: 0, minHeight: 0 },
  headCopy: { display: "grid", gap: "1px", minWidth: 0, maxWidth: "min(46vw, 440px)" },
  headTitle: { fontWeight: tokens.fontWeightSemibold, fontSize: tokens.fontSizeBase300, lineHeight: tokens.lineHeightBase300, whiteSpace: "nowrap", overflow: "hidden", textOverflow: "ellipsis" },
  headMeta: { color: tokens.colorNeutralForeground3, fontSize: tokens.fontSizeBase200, lineHeight: tokens.lineHeightBase100, whiteSpace: "nowrap", overflow: "hidden", textOverflow: "ellipsis" },
  panes: { flex: 1, display: "flex", minWidth: 0, minHeight: 0, position: "relative" },
  pane: { display: "flex", flexDirection: "column", minWidth: 0, minHeight: 0, border: "1px solid " + tokens.colorNeutralStroke3 },
  paneHead: { display: "flex", alignItems: "center", gap: "8px", padding: "5px 10px", minHeight: "30px", backgroundColor: tokens.colorNeutralBackground2, borderBottom: "1px solid " + tokens.colorNeutralStroke3, fontSize: tokens.fontSizeBase200, lineHeight: tokens.lineHeightBase200, color: tokens.colorNeutralForeground3 },
  paneBody: { flex: 1, minHeight: 0 },
  splitter: { width: "5px", cursor: "col-resize", backgroundColor: tokens.colorNeutralBackground3, ":hover": { backgroundColor: tokens.colorBrandBackground2 } },
  splitterCol: { height: "5px", cursor: "row-resize", backgroundColor: tokens.colorNeutralBackground3 },
  gate: { flex: 1, display: "grid", placeItems: "center", padding: "24px", textAlign: "center" },
  gateInner: { display: "grid", gap: "10px", maxWidth: "420px", justifyItems: "center" },
  side: { width: "340px", flexShrink: 0, borderLeft: "1px solid " + tokens.colorNeutralStroke2, display: "flex", flexDirection: "column", minHeight: 0, backgroundColor: tokens.colorNeutralBackground2 },
  sideHead: { display: "flex", alignItems: "center", gap: "8px", padding: "12px 14px", borderBottom: "1px solid " + tokens.colorNeutralStroke3, fontWeight: tokens.fontWeightSemibold },
  sideBody: { flex: 1, overflow: "auto", padding: "14px", display: "grid", gap: "10px", alignContent: "start" },
  cmd: { display: "grid", gap: "2px", padding: "8px", border: "1px solid " + tokens.colorNeutralStroke3, borderRadius: tokens.borderRadiusMedium, backgroundColor: tokens.colorNeutralBackground1, cursor: "pointer", textAlign: "left", ":hover": { border: "1px solid " + tokens.colorBrandStroke1 } },
  mono: { fontFamily: tokens.fontFamilyMonospace, fontSize: tokens.fontSizeBase200 },
  empty: { flex: 1, display: "grid", placeItems: "center", padding: "30px", textAlign: "center" },
  devices: { display: "flex", gap: "8px", flexWrap: "wrap", justifyContent: "center", marginTop: "8px" },
  metric: { display: "grid", gap: "2px", padding: "8px", border: "1px solid " + tokens.colorNeutralStroke3, borderRadius: tokens.borderRadiusMedium, backgroundColor: tokens.colorNeutralBackground1 },
});

type MenuState = { x: number; y: number; hasSelection: boolean } | null;

export default function TerminalPage({ onOpenHost, onHosted }: { onOpenHost: (host: HostRef) => void; onHosted: () => void }) {
  const styles = useStyles();
  const snapshot = useTerminalStore();
  const state = useAppState();
  const settings = useTerminalSettings();
  const { notify } = useShell();
  const tab = snapshot.tabs.find((item) => item.id === snapshot.active) || null;
  const panesRef = useRef(new Map<string, TerminalPaneHandle | null>());
  const [menu, setMenu] = useState<MenuState>(null);
  const [quickOpen, setQuickOpen] = useState(false);
  const [monitorOpen, setMonitorOpen] = useState(false);
  const [pickerOpen, setPickerOpen] = useState(false);
  const [pickerHost, setPickerHost] = useState("");
  const [pickerProject, setPickerProject] = useState("");
  const [pickerDir, setPickerDir] = useState("");
  const [commands, setCommands] = useState<{ id: string; name: string; command: string }[]>(() => {
    try { const raw = localStorage.getItem("lps.quick.commands.v1"); if (raw) return JSON.parse(raw); } catch { /* ignore */ }
    return [{ id: "qc-1", name: "查看磁盘", command: "df -h" }, { id: "qc-2", name: "当前目录", command: "pwd" }, { id: "qc-3", name: "查看进程", command: "ps aux | head -20" }];
  });
  const [newName, setNewName] = useState("");
  const [newCommand, setNewCommand] = useState("");
  const [metrics, setMetrics] = useState<HostMetrics | null>(null);
  const [metricsError, setMetricsError] = useState("");

  const devices = useMemo(() => {
    const map = new Map<string, { key: string; name: string; address: string; online: boolean }>();
    if (state.peer) map.set(state.peer.id, { key: state.peer.id, name: state.peer.name, address: "", online: true });
    for (const connection of state.connections) map.set(connection.id, { key: connection.id, name: connection.name, address: connection.address, online: true });
    for (const device of state.devices) if (device.connected && !map.has(device.id)) map.set(device.id, { key: device.id, name: device.name, address: device.address, online: true });
    return [...map.values()];
  }, [state.peer, state.connections, state.devices]);

  const activePane = tab?.panes.find((pane) => pane.id === tab.activePane) || tab?.panes[0];

  useEffect(() => {
    if (!monitorOpen || !tab) return;
    let live = true;
    const load = () => { void api.hostMetrics(tab.hostKey).then((value) => { if (live) { setMetrics(value); setMetricsError(""); } }).catch((error) => { if (live) setMetricsError(String(error)); }); };
    load();
    const timer = setInterval(load, 3000);
    return () => { live = false; clearInterval(timer); };
  }, [monitorOpen, tab?.hostKey]);

  function saveCommands(next: { id: string; name: string; command: string }[]) {
    setCommands(next);
    try { localStorage.setItem("lps.quick.commands.v1", JSON.stringify(next)); } catch { /* ignore */ }
  }

  async function runCommandText(command: string) {
    if (!(await sendToActive(command))) notify("没有运行中的终端会话", "warning");
  }

  function openPicker() {
    setPickerHost(devices[0]?.key || state.peer?.id || "");
    setPickerProject(state.peer?.projects?.[0]?.id || "");
    setPickerDir("");
    setPickerOpen(true);
  }

  function confirmPicker() {
    const device = devices.find((item) => item.key === pickerHost);
    if (!device) { notify("请选择已连接的设备", "warning"); return; }
    setPickerOpen(false);
    void openTerminal({ hostKey: device.key, hostName: device.name, address: device.address, project: pickerProject, projectName: state.peer?.projects?.find((project) => project.id === pickerProject)?.name, dir: pickerDir, newTab: true });
  }

  const runningCount = tab?.panes.filter((pane) => pane.state === "running").length || 0;

  return (
    <div className={styles.root}>
      <div className={styles.body}>
        <TerminalSidebar tabs={snapshot.tabs} active={snapshot.active} hosted={state.terminal?.sessions?.filter((session) => session.state === "running").length || 0} onSelect={focusTab} onClose={(id) => { if (window.confirm("结束这个终端？对端进程也会被终止。")) void closeTab(id); }} onNew={openPicker} onHosted={onHosted} />
        <div className={styles.main}>
        <div className={styles.bar}>
          <WindowConsole20Regular style={{ fontSize: 18 }} />
          <div className={styles.headCopy}>
            <span className={styles.headTitle}>{tab ? tab.title : "终端"}</span>
            <span className={styles.headMeta}>{tab ? tab.hostName + (tab.projectName ? " · " + tab.projectName : "") + (tab.dir ? " / " + tab.dir : "") : "选择左侧会话，或新建远程终端"}</span>
          </div>
          {tab ? (
            <>
              <Badge appearance="tint" color={tab.status === "ready" ? "success" : tab.status === "error" || tab.status === "rejected" ? "danger" : "warning"}>{tab.status === "ready" ? runningCount + " 个会话" : tab.status === "waiting" ? "等待授权" : tab.status === "requesting" ? "申请授权" : tab.status === "rejected" ? "已拒绝" : "连接异常"}</Badge>
              <span style={{ flex: 1 }} />
              <Tooltip content="新窗格" relationship="label"><Button appearance="subtle" icon={<Add24Regular />} disabled={tab.status !== "ready" || tab.panes.length >= 4} onClick={() => void addPane(tab.id)} aria-label="新窗格" /></Tooltip>
              <Tooltip content={tab.layout === "row" ? "垂直分屏（左右）" : "水平分屏（上下）"} relationship="label"><Button appearance="subtle" icon={<SplitHorizontal24Regular />} disabled={tab.status !== "ready" || tab.panes.length >= 4} onClick={async () => { setLayout(tab.id, tab.layout === "row" ? "column" : "row"); if (tab.panes.length < 2) await addPane(tab.id); }} aria-label="切换分屏" /></Tooltip>
              <Tooltip content="快捷命令" relationship="label"><Button size="small" appearance={quickOpen ? "primary" : "subtle"} icon={<Send24Regular />} onClick={() => { setQuickOpen(!quickOpen); setMonitorOpen(false); }} aria-label="快捷命令" /></Tooltip>
              <Tooltip content="主机监视" relationship="label"><Button size="small" appearance={monitorOpen ? "primary" : "subtle"} icon={<Grid24Regular />} onClick={() => { setMonitorOpen(!monitorOpen); setQuickOpen(false); }} aria-label="主机监视" /></Tooltip>
              <Tooltip content="重新创建会话" relationship="label"><Button appearance="subtle" icon={<ArrowClockwise24Regular />} onClick={() => { if (activePane) void restartPane(tab.id, activePane.id); }} aria-label="重新创建会话" /></Tooltip>
              <Tooltip content="关闭标签" relationship="label"><Button appearance="subtle" icon={<Dismiss24Regular />} onClick={() => { if (window.confirm("结束当前终端？对端进程也会被终止。")) void closeTab(tab.id); }} aria-label="关闭标签" /></Tooltip>
            </>
          ) : null}
        </div>
        <div className={styles.panes} style={{ flexDirection: tab?.layout === "row" ? "row" : "column" }}>
          {!tab ? (
            <div className={styles.empty}>
              <div className={styles.gateInner}>
                <WindowConsole20Regular style={{ fontSize: 28, color: tokens.colorNeutralForeground3 }} />
                <Text weight="semibold" size={500}>终端工作区</Text>
                <Text size={200} style={{ color: tokens.colorNeutralForeground3 }}>从左侧选择会话，或新建远程终端；首次连接需要对方批准。</Text>
                <div className={styles.devices}>
                  <Button appearance="primary" icon={<Add24Regular />} onClick={openPicker}>新建终端</Button>
                  {state.peer ? <Button icon={<WindowConsole20Regular />} onClick={() => onOpenHost({ key: state.peer!.id, name: state.peer!.name, address: "", online: true })}>连接 {state.peer.name}</Button> : null}
                </div>
                {devices.length ? <Text size={200} style={{ color: tokens.colorNeutralForeground3 }}>已连接：{devices.map((device) => device.name).join("、")}</Text> : <Text size={200} style={{ color: tokens.colorNeutralForeground3 }}>先在主机页连接一台设备。</Text>}
              </div>
            </div>
          ) : tab.panes.length === 0 ? (
            <div className={styles.gate}>
              <div className={styles.gateInner}>
                {tab.status === "requesting" || tab.status === "waiting" ? <Spinner size="small" label={tab.message} /> : null}
                {tab.status === "rejected" ? <MessageBar intent="error">{tab.message}</MessageBar> : null}
                {tab.status === "error" ? <MessageBar intent="error">{tab.message}</MessageBar> : null}
                <Text weight="semibold">{tab.hostName} · {tab.title}</Text>
                <Text size={200} style={{ color: tokens.colorNeutralForeground3 }}>{tab.projectName || tab.project || "未选择项目"}{tab.dir ? " / " + tab.dir : ""}</Text>
                {tab.status === "error" || tab.status === "rejected" ? <Button appearance="primary" onClick={() => void addPane(tab.id)}>重新申请</Button> : null}
              </div>
            </div>
          ) : tab.panes.map((pane, index) => (
            <div key={pane.id} className={styles.pane}
              style={tab.panes.length === 1 ? { flex: "1 1 auto" } : tab.panes.length === 2 ? (index === 0 ? { flex: "0 0 " + (tab.ratio * 100) + "%" } : { flex: "1 1 0" }) : { flex: "1 1 0" }}
              onClick={() => setActivePane(tab.id, pane.id)}>
              <div className={styles.paneHead}>
                <WindowConsole20Regular style={{ fontSize: 18 }} />
                <span>{pane.name}</span>
                <Badge size="small" appearance="tint" color={pane.state === "running" ? "success" : "subtle"}>{pane.state === "running" ? "运行中" : "已结束 " + pane.exit}</Badge>
                <span style={{ flex: 1 }} />
                <Button appearance="subtle" icon={<Dismiss24Regular />} aria-label="结束窗格" onClick={() => void closePane(tab.id, pane.id)} />
              </div>
              <div className={styles.paneBody}>
                {pane.state === "running" ? (
                  <TerminalPane key={pane.id} ref={(handle) => { panesRef.current.set(pane.id, handle); }} hostKey={tab.hostKey} sessionId={pane.sessionId} settings={settings}
                    onExit={(code) => setPaneState(tab.id, pane.id, "exited", code)}
                    onContextMenu={(event) => setMenu(event)} />
                ) : (
                  <div className={styles.gate}><div className={styles.gateInner}><Text>会话已结束（退出码 {pane.exit}）</Text><Button size="small" onClick={() => void restartPane(tab.id, pane.id)}>重新启动</Button></div></div>
                )}
              </div>
            </div>
          ))}
        </div>
        </div>

        {quickOpen ? (
          <aside className={styles.side}>
            <div className={styles.sideHead}><Send24Regular /><span>快捷命令</span><span style={{ flex: 1 }} /><Button appearance="subtle" icon={<Dismiss24Regular />} onClick={() => setQuickOpen(false)} aria-label="关闭" /></div>
            <div className={styles.sideBody}>
              {commands.map((command) => (
                <button key={command.id} type="button" className={styles.cmd} onClick={() => { void runCommandText(command.command); notify("已发送：" + command.command); }}>
                  <Text weight="semibold">{command.name}</Text>
                  <Text className={styles.mono}>{command.command}</Text>
                </button>
              ))}
              <Field label="名称"><Input size="small" value={newName} onChange={(_, data) => setNewName(data.value)} /></Field>
              <Field label="命令"><Input size="small" className={styles.mono} value={newCommand} onChange={(_, data) => setNewCommand(data.value)} onKeyDown={(event) => { if (event.key === "Enter" && newCommand.trim()) { saveCommands([...commands, { id: "qc-" + Date.now(), name: newName.trim() || newCommand.trim(), command: newCommand.trim() }]); setNewName(""); setNewCommand(""); } }} /></Field>
              <Button size="small" appearance="primary" disabled={!newCommand.trim()} onClick={() => { saveCommands([...commands, { id: "qc-" + Date.now(), name: newName.trim() || newCommand.trim(), command: newCommand.trim() }]); setNewName(""); setNewCommand(""); }}>添加命令</Button>
            </div>
          </aside>
        ) : null}

        {monitorOpen ? (
          <aside className={styles.side}>
            <div className={styles.sideHead}><Grid24Regular /><span>主机监视</span><span style={{ flex: 1 }} /><Button appearance="subtle" icon={<Dismiss24Regular />} onClick={() => setMonitorOpen(false)} aria-label="关闭" /></div>
            <div className={styles.sideBody}>
              {metricsError ? <MessageBar intent="error">{metricsError}</MessageBar> : !metrics ? <Spinner size="small" label="读取主机指标" /> : (
                <>
                  <div className={styles.metric}><Text weight="semibold">{metrics.host.name || tab?.hostName}</Text><Text size={200} style={{ color: tokens.colorNeutralForeground3 }}>{metrics.host.platform} {metrics.host.version} · {metrics.host.arch}</Text></div>
                  <div className={styles.metric}><Text size={200}>CPU {metrics.cpu.percent.toFixed(0) + "%"}</Text><ProgressBar value={metrics.cpu.percent / 100} /><Text size={200} style={{ color: tokens.colorNeutralForeground3 }}>{metrics.cpu.cores} 核 / {metrics.cpu.threads} 线程</Text></div>
                  <div className={styles.metric}><Text size={200}>内存 {metrics.memory.percent.toFixed(0) + "%"}</Text><ProgressBar value={metrics.memory.percent / 100} /><Text size={200} style={{ color: tokens.colorNeutralForeground3 }}>{formatBytes(metrics.memory.used)} / {formatBytes(metrics.memory.total)}</Text></div>
                  {metrics.disks.map((disk) => <div key={disk.mount} className={styles.metric}><Text size={200}>{disk.mount} {disk.percent.toFixed(0) + "%"}</Text><ProgressBar value={disk.percent / 100} /><Text size={200} style={{ color: tokens.colorNeutralForeground3 }}>{formatBytes(disk.total - disk.free)} / {formatBytes(disk.total)}</Text></div>)}
                </>
              )}
            </div>
          </aside>
        ) : null}
      </div>

      <Menu open={!!menu} onOpenChange={(_, data) => { if (!data.open) setMenu(null); }}>
        <MenuTrigger disableButtonEnhancement><span style={{ position: "fixed", left: menu?.x || 0, top: menu?.y || 0, width: 1, height: 1 }} /></MenuTrigger>
        <MenuPopover>
          <MenuList>
            <MenuItem disabled={!menu?.hasSelection} onClick={() => { if (activePane) void panesRef.current.get(activePane.id)?.copy(); setMenu(null); }}>复制</MenuItem>
            <MenuItem onClick={() => { if (activePane) void panesRef.current.get(activePane.id)?.paste(); setMenu(null); }}>粘贴</MenuItem>
            <MenuItem onClick={() => { if (activePane) panesRef.current.get(activePane.id)?.selectAll(); setMenu(null); }}>全选</MenuItem>
            <MenuItem onClick={() => { if (activePane) panesRef.current.get(activePane.id)?.clear(); setMenu(null); }}>清屏</MenuItem>
            <MenuItem icon={<Search24Regular />} onClick={() => { if (activePane) panesRef.current.get(activePane.id)?.search(); setMenu(null); }}>查找</MenuItem>
            <MenuDivider />
            <MenuItem icon={<SplitHorizontal24Regular />} disabled={!tab || tab.panes.length >= 4} onClick={() => { if (tab) { setLayout(tab.id, "row"); if (tab.panes.length < 2) void addPane(tab.id); } setMenu(null); }}>水平切分</MenuItem>
            <MenuItem icon={<SplitVertical24Regular />} disabled={!tab || tab.panes.length >= 4} onClick={() => { if (tab) { setLayout(tab.id, "column"); if (tab.panes.length < 2) void addPane(tab.id); } setMenu(null); }}>垂直切分</MenuItem>
            <MenuItem disabled={!activePane} onClick={() => { if (tab && activePane) void restartPane(tab.id, activePane.id); setMenu(null); }}>重新启动会话</MenuItem>
            <MenuItem disabled={!activePane} onClick={() => { if (tab && activePane) void closePane(tab.id, activePane.id); setMenu(null); }}>结束窗格</MenuItem>
          </MenuList>
        </MenuPopover>
      </Menu>

      <Dialog open={pickerOpen} onOpenChange={(_, data) => setPickerOpen(data.open)}>
        <DialogSurface style={{ maxWidth: 460 }}>
          <DialogBody>
            <DialogTitle>新建终端</DialogTitle>
            <DialogContent>
              <div style={{ display: "grid", gap: 10 }}>
                <Field label="设备"><Select value={pickerHost} onChange={(event) => { setPickerHost(event.target.value); setPickerProject(""); }}>{devices.map((device) => <option key={device.key} value={device.key}>{device.name}{device.address ? " · " + device.address : ""}</option>)}</Select></Field>
                <Field label="项目（可选）"><Select value={pickerProject} onChange={(event) => setPickerProject(event.target.value)}><option value="">不指定项目</option>{(state.peer?.projects || []).map((project) => <option key={project.id} value={project.id}>{project.name}</option>)}</Select></Field>
                <Field label="项目内目录（可选）"><Input value={pickerDir} placeholder="src/components" onChange={(_, data) => setPickerDir(data.value)} /></Field>
                <Text size={200} style={{ color: tokens.colorNeutralForeground3 }}>首次连接需要对方在“终端访问申请”中批准；批准后本次运行不再重复询问。</Text>
              </div>
            </DialogContent>
            <DialogActions>
              <Button appearance="secondary" onClick={() => setPickerOpen(false)}>取消</Button>
              <Button appearance="primary" disabled={!pickerHost} onClick={confirmPicker}>打开终端</Button>
            </DialogActions>
          </DialogBody>
        </DialogSurface>
      </Dialog>
    </div>
  );
}