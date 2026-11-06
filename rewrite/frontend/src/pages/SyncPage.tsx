import { useEffect, useMemo, useState } from "react";
import {
  Badge, Button, Dropdown, Field, Input, Menu, MenuItem, MenuList, MenuPopover, MenuTrigger, MessageBar, Option, Select, Switch, Tab, TabList,
  Text, makeStyles, tokens,
} from "@/ui/fluent";
import {
  ArrowDownload24Regular, ArrowSync24Regular, ArrowUpload24Regular, Folder24Regular, FolderOpen24Regular, Send24Regular,
} from "@fluentui/react-icons";
import type { AutoSyncProfile } from "@/api";
import { runCommand, useAppState } from "@/app/state";
import PageShell from "@/app/PageShell";
import { useShell } from "@/app/AppProvider";
import { rememberPrepare } from "@/app/review";
import { formatBytes, formatDateTime } from "@/lib/format";
import Panel from "@/ui/Panel";

const useStyles = makeStyles({
  pair: { display: "grid", gridTemplateColumns: "repeat(auto-fit, minmax(260px, 1fr))", alignItems: "start", gap: "16px" },
  projectField: { minWidth: 0 },
  projectSelect: { width: "100%" },
  pathSlot: { display: "flex", alignItems: "center", minWidth: 0, minHeight: 0, overflow: "hidden" },
  path: { flex: 1, minWidth: 0, color: tokens.colorNeutralForeground3, fontSize: tokens.fontSizeBase200, whiteSpace: "nowrap", overflow: "hidden", textOverflow: "ellipsis" },
  direction: {
    display: "flex", alignItems: "center", gap: "12px", minWidth: 0,
    flexWrap: "wrap",
  },
  inlineOptions: { display: "flex", alignItems: "center", gap: "16px", flexWrap: "wrap", minWidth: 0, marginInlineStart: "auto" },
  optionDetails: { display: "grid", gap: "8px", minWidth: 0 },
  syncPanelBody: { gap: "10px" },
  snapshot: {
    display: "grid", gap: "6px", padding: "10px 12px", border: "1px solid " + tokens.colorNeutralStroke3,
    borderRadius: tokens.borderRadiusMedium, backgroundColor: tokens.colorNeutralBackground2,
  },
  snapshotRow: { display: "flex", alignItems: "center", gap: "8px" },
  grow: { flex: 1, minWidth: 0 },
  autoGrid: { display: "grid", gridTemplateColumns: "repeat(auto-fit, minmax(180px, 1fr))", gap: "12px" },
  hint: { color: tokens.colorNeutralForeground3, fontSize: tokens.fontSizeBase200, lineHeight: tokens.lineHeightBase200 },
  error: { color: tokens.colorPaletteRedForeground1, fontSize: tokens.fontSizeBase200 },
  noticeRow: { display: "flex", alignItems: "center", gap: "8px", flexWrap: "wrap" },
  notice: { flex: 1, minWidth: "220px" },
  autoSection: { display: "grid", gap: "10px", padding: "10px 12px", border: "1px solid " + tokens.colorNeutralStroke3, borderRadius: tokens.borderRadiusMedium, backgroundColor: tokens.colorNeutralBackground2 },
  autoToggle: { display: "flex", alignItems: "center", gap: "8px", background: "none", border: "none", cursor: "pointer", padding: 0, fontSize: tokens.fontSizeBase300, fontWeight: tokens.fontWeightSemibold, color: tokens.colorNeutralForeground1 },
  autoToggleLabel: { flexShrink: 0 },
  autoChevron: { marginLeft: "auto", color: tokens.colorNeutralForeground3, fontSize: "12px" },
  autoBody: { display: "grid", gap: "10px", paddingTop: "4px" },
});

function autoErrorHint(message: string): string {
  const text = (message || "").toLowerCase();
  if (text.includes("管理员") || text.includes("权限") || text.includes("access is denied")) return "检查目标目录权限，或以管理员身份运行";
  if (text.includes("连接") || text.includes("network") || text.includes("timeout") || text.includes("i/o")) return "检查网络与防火墙，必要时重新连接设备";
  if (text.includes("版本") || text.includes("不支持")) return "两端升级到同一版本后重试";
  if (text.includes("占用") || text.includes("使用中")) return "关闭占用文件的程序，再到历史页重试";
  return "可在历史页重试失败文件";
}

export default function SyncPage() {
  const styles = useStyles();
  const state = useAppState();
  const { notify } = useShell();
  const [local, setLocal] = useState("");
  const [remote, setRemote] = useState("");
  const [direction, setDirection] = useState<"push" | "pull">("push");
  const [mirror, setMirror] = useState(false);
  const [snapshotSync, setSnapshotSync] = useState(state.snapshot_enabled);
  const [auto, setAuto] = useState({ enabled: false, watch: false, schedule: "off", time: "09:00", direction: "push", conflict_keep: true });
  const [autoOpen, setAutoOpen] = useState(false);

  const autoForLocal: AutoSyncProfile | null = (state.auto_sync || []).find((profile) => profile.project === local) || null;
  const active = state.busy || state.receiving;

  useEffect(() => {
    if (!state.projects.some((project) => project.id === local)) setLocal(state.projects[0]?.id || "");
  }, [state.projects, local]);

  useEffect(() => {
    const peerProjects = state.peer?.projects || [];
    const saved = state.mappings?.[local];
    if (saved && peerProjects.some((project) => project.id === saved)) { setRemote(saved); return; }
    const project = state.projects.find((item) => item.id === local);
    const matches = peerProjects.filter((item) => item.name === project?.name);
    setRemote(matches.length === 1 ? matches[0].id : peerProjects.length === 1 ? peerProjects[0].id : "");
  }, [local, state.peer?.id, state.mappings]);

  useEffect(() => {
    const profile = autoForLocal;
    if (profile) {
      setAuto({ enabled: profile.enabled, watch: profile.watch, schedule: profile.schedule || "off", time: profile.time || "09:00", direction: profile.direction || "push", conflict_keep: profile.conflict_keep !== false });
    } else {
      setAuto({ enabled: false, watch: false, schedule: "off", time: "09:00", direction: direction === "pull" ? "pull" : "push", conflict_keep: true });
    }
  }, [autoForLocal, direction]);

  const ready = !!state.peer && state.projects.some((project) => project.id === local) && (state.peer?.projects || []).some((project) => project.id === remote) && !active;
  const localProject = state.projects.find((project) => project.id === local);
  const showPeerProjectEmpty = !!state.peer && !(state.peer.projects || []).length;

  const localOptions = useMemo(() => state.projects.map((project) => ({
    value: project.id,
    label: state.projects.filter((item) => item.name === project.name).length > 1 ? project.name + " · " + project.path : project.name,
  })), [state.projects]);
  const remoteOptions = useMemo(() => (state.peer?.projects || []).map((project) => {
    const peers = (state.peer?.projects || []).filter((item) => item.name === project.name);
    return { value: project.id, label: peers.length > 1 ? project.name + " · 项目 " + (peers.findIndex((item) => item.id === project.id) + 1) : project.name };
  }), [state.peer?.projects]);

  function prepare() {
    // Pulls create the staged copy on the peer; pushes create it locally.
    // The setting gates copies created by this machine.
    const snapshot = direction === "pull" ? snapshotSync : (state.snapshot_enabled && snapshotSync);
    rememberPrepare({ project: local, remote, direction, mirror, snapshot });
    void runCommand({ action: "prepare", kind: "project", project: local, remote, direction, mirror, snapshot });
  }

  function saveAuto() {
    void runCommand({
      action: "auto-sync-settings", project: local, remote, direction, mirror,
      auto_enabled: auto.enabled, auto_watch: auto.watch, auto_schedule: auto.schedule, auto_time: auto.time,
      auto_direction: auto.direction, auto_conflict_keep: auto.conflict_keep,
    });
  }

  return (
    <PageShell
      title="项目同步"
      subtitle={state.peer ? "已连接 · " + state.peer.name : undefined}

    >
      <Panel title="同步项目" icon={<FolderOpen24Regular />} bodyClassName={styles.syncPanelBody} actions={<>
        <Menu>
          <MenuTrigger disableButtonEnhancement>
            <Button size="small" icon={<Send24Regular />} disabled={!state.peer || active}>发送</Button>
          </MenuTrigger>
          <MenuPopover>
            <MenuList>
              <MenuItem icon={<Send24Regular />} onClick={() => void runCommand({ action: "prepare", kind: "file" })}>发送文件</MenuItem>
              <MenuItem icon={<Folder24Regular />} onClick={() => void runCommand({ action: "prepare", kind: "directory" })}>发送文件夹</MenuItem>
            </MenuList>
          </MenuPopover>
        </Menu>
        <Button size="small" appearance="primary" icon={<ArrowSync24Regular />} disabled={!ready} onClick={prepare}>检查并同步</Button>
      </>}>
        {!state.projects.length || !state.peer ? (
          <div className={styles.noticeRow}>
            <MessageBar className={styles.notice} intent="info">
              {!state.projects.length ? "先添加本机项目，再选择对端项目" : "连接一台设备后即可选择对端项目"}
            </MessageBar>
            <Button size="small" appearance="outline" onClick={() => void runCommand({ action: "add-project" })} disabled={active}>添加项目</Button>
          </div>
        ) : null}

        <div className={styles.pair}>
            <Field className={styles.projectField} label="本机项目">
            <Dropdown className={styles.projectSelect} value={localOptions.find((item) => item.value === local)?.label || ""} selectedOptions={local ? [local] : []}
              disabled={active || !state.projects.length} onOptionSelect={(_, data) => setLocal(data.optionValue || "")}>
              {localOptions.map((item) => <Option key={item.value} value={item.value}>{item.label}</Option>)}
            </Dropdown>
            <div className={styles.pathSlot}>
              {localProject?.path ? <Text className={styles.path} title={localProject.path}>{localProject.path}</Text> : null}
            </div>
          </Field>
          <Field className={styles.projectField} label="对端项目">
            <Dropdown className={styles.projectSelect} value={remoteOptions.find((item) => item.value === remote)?.label || ""} selectedOptions={remote ? [remote] : []}
              disabled={active || !state.peer?.projects.length} onOptionSelect={(_, data) => setRemote(data.optionValue || "")}>
              {remoteOptions.map((item) => <Option key={item.value} value={item.value}>{item.label}</Option>)}
            </Dropdown>
            <div className={styles.pathSlot}>
              {showPeerProjectEmpty ? <Text className={styles.path}>对方没有可同步项目</Text> : localProject?.path ? <span className={styles.path} aria-hidden="true">&nbsp;</span> : null}
            </div>
          </Field>
        </div>

        <div className={styles.direction}>
          <Text weight="semibold">传输方向</Text>
          <TabList selectedValue={direction} onTabSelect={(_, data) => setDirection(data.value as "push" | "pull")}>
            <Tab value="push" icon={<ArrowUpload24Regular />} disabled={active}>发送到对端</Tab>
            <Tab value="pull" icon={<ArrowDownload24Regular />} disabled={active}>从对端取回</Tab>
          </TabList>
          <div className={styles.inlineOptions}>
            <Switch checked={mirror} disabled={active} onChange={(_, data) => setMirror(data.checked)} label="镜像同步：删除目标端多余内容" />
            <Switch checked={direction === "pull" ? snapshotSync : (snapshotSync && state.snapshot_enabled)} disabled={active || (direction === "push" && !state.snapshot_enabled)} onChange={(_, data) => setSnapshotSync(data.checked)}
              label={direction === "pull" ? "传输前暂存副本：从对端取回时使用" : (state.snapshot_enabled ? "传输前暂存副本：发送前复制源项目" : "传输前暂存副本：已在设置中关闭")} />
          </div>
        </div>


        {snapshotSync && direction === "pull" ? <Text className={styles.hint}>需要对端开启暂存副本；复制期间发生变化的文件会导致操作失败</Text> : null}

        {state.snapshot?.length ? (
          <div className={styles.optionDetails}>
            <div className={styles.snapshot}>
              <div className={styles.snapshotRow}>
                <Text weight="semibold">待处理快照 {state.snapshot.length}</Text>
                {state.snapshot_storage?.used ? <Text className={styles.hint}>占用 {formatBytes(state.snapshot_storage.used)}{state.snapshot_storage.max ? " / " + formatBytes(state.snapshot_storage.max) : ""}</Text> : null}
                <span className={styles.grow} />
                <Button size="small" disabled={active} onClick={() => runCommand({ action: "discard-stale-snapshots" })}>清理过期</Button>
              </div>
              {state.snapshot.map((snap) => (
                <div key={snap.id} className={styles.snapshotRow}>
                  <div className={styles.grow}><Text>{snap.project}</Text> <Text className={styles.hint}>{formatDateTime(snap.created)}</Text></div>
                  <Button size="small" disabled={active} onClick={() => runCommand({ action: "discard-snapshot", id: snap.id })}>删除</Button>
                </div>
              ))}
            </div>
          </div>
        ) : null}
      <div className={styles.autoSection}>
          <button type="button" className={styles.autoToggle} onClick={() => setAutoOpen(!autoOpen)} aria-expanded={autoOpen}>
            <span className={styles.autoToggleLabel}>自动同步</span>
            {autoForLocal?.enabled ? <Badge appearance="tint" color="success">已启用</Badge> : <Badge appearance="tint" color="subtle">未启用</Badge>}
            <span className={styles.autoChevron} aria-hidden="true">{autoOpen ? "▴" : "▾"}</span>
          </button>
          {autoOpen ? (
            <div className={styles.autoBody}>
        <Switch checked={auto.enabled} disabled={active || !state.peer} onChange={(_, data) => setAuto({ ...auto, enabled: data.checked })} label="启用自动同步" />
        <div className={styles.autoGrid}>
          <Field label="运行频率">
            <Select value={auto.schedule} disabled={active || !auto.enabled} onChange={(event) => setAuto({ ...auto, schedule: event.target.value })}>
              <option value="off">仅目录变化时</option><option value="15m">每 15 分钟</option><option value="1h">每小时</option><option value="daily">每天固定时间</option>
            </Select>
          </Field>
          {auto.schedule === "daily" ? <Field label="运行时间"><Input type="time" value={auto.time} disabled={active || !auto.enabled} onChange={(_, data) => setAuto({ ...auto, time: data.value })} /></Field> : null}
          <Field label="自动同步方向">
            <Select value={auto.direction} disabled={active || !auto.enabled} onChange={(event) => setAuto({ ...auto, direction: event.target.value })}>
              <option value="push">发送到对端</option><option value="pull">从对端取回</option><option value="both">双向同步</option>
            </Select>
          </Field>
        </div>
        <Switch checked={auto.watch} disabled={active || !auto.enabled} onChange={(_, data) => setAuto({ ...auto, watch: data.checked })} label="监视项目目录" />
        {auto.direction !== "push" ? <Switch checked={auto.conflict_keep} disabled={active || !auto.enabled} onChange={(_, data) => setAuto({ ...auto, conflict_keep: data.checked })} label="保留冲突副本" /> : null}
        {autoForLocal?.last_error ? (
          <div><Text className={styles.error}>{autoForLocal.last_error}</Text><div className={styles.hint}>{autoErrorHint(autoForLocal.last_error)}</div></div>
        ) : autoForLocal?.last_result ? <Text className={styles.hint}>上次运行：{autoForLocal.last_result}</Text> : null}
        <div style={{ display: "flex", gap: 8, flexWrap: "wrap" }}>
          <Button appearance="primary" disabled={active || !state.peer} onClick={saveAuto}>保存设置</Button>
          <Button disabled={active || !autoForLocal} onClick={() => void runCommand({ action: "auto-sync-run", project: local })}>立即运行一次</Button>
          {autoForLocal ? <Button appearance="subtle" disabled={active} onClick={() => { void runCommand({ action: "auto-sync-remove", project: local }); notify("已关闭自动同步"); }}>关闭自动同步</Button> : null}
        </div>
      
            </div>
          ) : null}
        </div>
      </Panel>
    </PageShell>
  );
}
