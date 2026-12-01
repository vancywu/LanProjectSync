import { useEffect, useMemo, useRef, useState } from "react";
import {
  Badge, Button, Dropdown, Field, Input, Menu, MenuItem, MenuList, MenuPopover, MenuTrigger,
  MessageBar, Option, Select, Spinner, Switch, Tab, TabList, Text, makeStyles, mergeClasses, tokens,
} from "@/ui/fluent";
import {
  ArrowDownload24Regular,
  ArrowLeft24Regular,
  ArrowRight24Regular,
  ArrowSync24Regular,
  ArrowUpload24Regular,
  ChevronDown16Regular,
  ChevronUp16Regular,
  Clock24Regular,
  Folder24Regular,
  FolderOpen24Regular,
  PlugConnected24Regular,
  Send24Regular,
} from "@fluentui/react-icons";
import type { AutoSyncProfile } from "@/api";
import { runCommand, useAppState } from "@/app/state";
import PageShell from "@/app/PageShell";
import { useShell } from "@/app/AppProvider";
import { rememberPrepare } from "@/app/review";
import type { DeviceView } from "@/lib/devices";
import Panel from "@/ui/Panel";

const useStyles = makeStyles({
  embeddedRoot: {
    flex: 1,
    minHeight: 0,
    overflowY: "auto",
    overflowX: "hidden",
    scrollbarGutter: "stable",
    padding: "18px 22px 24px",
  },
  embeddedInner: {
    maxWidth: "1200px",
    margin: "0 auto",
    display: "grid",
    gap: "14px",
  },
  syncPanelBody: { gap: "14px" },
  pairGrid: {
    display: "grid",
    gridTemplateColumns: "minmax(0, 1fr) auto minmax(0, 1fr)",
    alignItems: "stretch",
    gap: "10px",
    "@media (max-width: 820px)": {
      gridTemplateColumns: "minmax(0, 1fr)",
    },
  },
  endpointCard: {
    display: "grid",
    gap: "8px",
    padding: "12px 14px",
    borderRadius: "10px",
    backgroundColor: tokens.colorNeutralBackground2,
    border: "1px solid " + tokens.colorNeutralStroke3,
    minWidth: 0,
  },
  endpointHead: {
    display: "flex",
    alignItems: "center",
    justifyContent: "space-between",
    gap: "8px",
  },
  endpointTag: {
    fontSize: tokens.fontSizeBase100,
    lineHeight: tokens.lineHeightBase100,
    fontWeight: tokens.fontWeightSemibold,
    color: tokens.colorNeutralForeground3,
    letterSpacing: "0.03em",
  },
  arrowColumn: {
    display: "grid",
    placeItems: "center",
    paddingInline: "2px",
    "@media (max-width: 820px)": { display: "none" },
  },
  arrowCircle: {
    width: "34px",
    height: "34px",
    borderRadius: "50%",
    display: "grid",
    placeItems: "center",
    backgroundColor: tokens.colorBrandBackground2,
    color: tokens.colorBrandForeground1,
    border: "1px solid " + tokens.colorBrandStroke2,
  },
  projectField: { minWidth: 0 },
  projectSelect: { width: "100%" },
  pathSlot: { display: "flex", alignItems: "center", gap: "8px", minWidth: 0, minHeight: "22px", overflow: "hidden" },
  path: {
    flex: 1,
    minWidth: 0,
    fontFamily: tokens.fontFamilyBase,
    color: tokens.colorNeutralForeground3,
    fontSize: tokens.fontSizeBase200,
    whiteSpace: "nowrap",
    overflow: "hidden",
    textOverflow: "ellipsis",
  },
  directionBar: {
    display: "flex",
    alignItems: "center",
    gap: "12px",
    flexWrap: "wrap",
    padding: "9px 12px",
    borderRadius: "10px",
    backgroundColor: tokens.colorNeutralBackground2,
    border: "1px solid " + tokens.colorNeutralStroke3,
  },
  directionLabel: { fontWeight: tokens.fontWeightSemibold, color: tokens.colorNeutralForeground1, fontSize: tokens.fontSizeBase200 },
  inlineOptions: { display: "flex", alignItems: "center", gap: "14px", flexWrap: "wrap", minWidth: 0, marginInlineStart: "auto" },
  autoGrid: { display: "grid", gridTemplateColumns: "repeat(auto-fit, minmax(175px, 1fr))", gap: "12px" },
  hint: { color: tokens.colorNeutralForeground3, fontSize: tokens.fontSizeBase200, lineHeight: tokens.lineHeightBase200 },
  error: { color: tokens.colorPaletteRedForeground1, fontSize: tokens.fontSizeBase200 },
  noticeRow: { display: "flex", alignItems: "center", gap: "10px", flexWrap: "wrap" },
  notice: { flex: 1, minWidth: "220px" },
  autoSection: {
    display: "grid",
    gap: "10px",
    padding: "11px 14px",
    border: "1px solid " + tokens.colorNeutralStroke2,
    borderRadius: "10px",
    backgroundColor: tokens.colorNeutralBackground2,
  },
  autoToggle: {
    display: "flex",
    alignItems: "center",
    gap: "8px",
    width: "100%",
    background: "none",
    border: "none",
    cursor: "pointer",
    padding: 0,
    fontSize: tokens.fontSizeBase300,
    fontWeight: tokens.fontWeightSemibold,
    color: tokens.colorNeutralForeground1,
  },
  autoToggleLabel: { flexShrink: 0 },
  autoChevron: { marginLeft: "auto", color: tokens.colorNeutralForeground3, display: "grid", placeItems: "center" },
  autoBody: { display: "grid", gap: "12px", paddingTop: "10px", borderTop: "1px solid " + tokens.colorNeutralStroke3 },
  autoActions: { display: "flex", gap: "8px", flexWrap: "wrap" },
});

function autoErrorHint(message: string): string {
  const text = (message || "").toLowerCase();
  if (text.includes("管理员") || text.includes("权限") || text.includes("access is denied")) return "检查目标目录权限，或以管理员身份运行";
  if (text.includes("连接") || text.includes("network") || text.includes("timeout") || text.includes("i/o")) return "检查网络与防火墙，必要时重新连接设备";
  if (text.includes("版本") || text.includes("不支持")) return "两端升级到同一版本后重试";
  if (text.includes("占用") || text.includes("使用中")) return "关闭占用文件的程序，再到历史页重试";
  return "可在历史页重试失败文件";
}

interface Props {
  embedded?: boolean;
  device?: DeviceView;
  preferredRemoteProject?: string;
  connecting?: boolean;
  onConnect?: () => void;
}

export default function SyncPage({ embedded = false, device, preferredRemoteProject, connecting = false, onConnect }: Props) {
  const styles = useStyles();
  const state = useAppState();
  const { notify } = useShell();
  const [local, setLocal] = useState("");
  const [remote, setRemote] = useState("");
  const [direction, setDirection] = useState<"push" | "pull">("push");
  const [mirror, setMirror] = useState(false);
  const [auto, setAuto] = useState({ enabled: false, watch: false, schedule: "off", time: "09:00", direction: "push", conflict_keep: true });
  const [autoOpen, setAutoOpen] = useState(false);
  const manualDirection = useRef(direction);
  manualDirection.current = direction;

  const peerReady = device ? device.activePeer && !!state.peer : !!state.peer;
  const peerName = device?.name || state.peer?.name || "";
  const autoForLocal: AutoSyncProfile | null = state.auto_sync.find((profile) => profile.project === local) || null;
  const autoEnabled = autoForLocal?.enabled ?? false;
  const autoWatch = autoForLocal?.watch ?? false;
  const autoSchedule = autoForLocal?.schedule || "off";
  const autoTime = autoForLocal?.time || "09:00";
  const autoDirection = autoForLocal?.direction;
  const autoConflictKeep = autoForLocal?.conflict_keep !== false;
  const peerProjects = peerReady ? (state.peer?.projects ?? []) : [];
  const active = state.busy || state.receiving;

  useEffect(() => {
    if (!state.projects.some((project) => project.id === local)) setLocal(state.projects[0]?.id || "");
  }, [state.projects, local]);

  useEffect(() => {
    if (!peerReady) { setRemote(""); return; }
    if (preferredRemoteProject && peerProjects.some((project) => project.id === preferredRemoteProject)) {
      setRemote(preferredRemoteProject);
      return;
    }
    const saved = state.mappings?.[local];
    if (saved && peerProjects.some((project) => project.id === saved)) { setRemote(saved); return; }
    const project = state.projects.find((item) => item.id === local);
    const matches = peerProjects.filter((item) => item.name === project?.name);
    setRemote(matches.length === 1 ? matches[0].id : peerProjects.length === 1 ? peerProjects[0].id : "");
  }, [local, peerReady, state.peer?.id, peerProjects, state.mappings, state.projects, preferredRemoteProject]);

  useEffect(() => {
    setAuto({
      enabled: autoEnabled,
      watch: autoWatch,
      schedule: autoSchedule,
      time: autoTime,
      direction: autoDirection || manualDirection.current,
      conflict_keep: autoConflictKeep,
    });
  }, [local, autoEnabled, autoWatch, autoSchedule, autoTime, autoDirection, autoConflictKeep]);

  const localProject = state.projects.find((project) => project.id === local);
  const remoteProjectObj = peerProjects.find((project) => project.id === remote);
  const ready = peerReady && !!localProject && !!remoteProjectObj && !active;
  const showPeerProjectEmpty = peerReady && peerProjects.length === 0;

  const localOptions = useMemo(() => state.projects.map((project) => ({
    value: project.id,
    label: state.projects.filter((item) => item.name === project.name).length > 1 ? project.name + " · " + project.path : project.name,
  })), [state.projects]);

  const remoteOptions = useMemo(() => peerProjects.map((project) => {
    const peers = peerProjects.filter((item) => item.name === project.name);
    return { value: project.id, label: peers.length > 1 ? project.name + " · 项目 " + (peers.findIndex((item) => item.id === project.id) + 1) : project.name };
  }), [peerProjects]);

  function prepare() {
    rememberPrepare({ project: local, remote, direction, mirror });
    void runCommand({ action: "prepare", kind: "project", project: local, remote, direction, mirror });
  }

  function saveAuto() {
    void runCommand({
      action: "auto-sync-settings", project: local, remote, direction, mirror,
      auto_enabled: auto.enabled, auto_watch: auto.watch, auto_schedule: auto.schedule, auto_time: auto.time,
      auto_direction: auto.direction, auto_conflict_keep: auto.conflict_keep,
    });
  }

  const content = (
    <>
      <Panel
        title="差异对比与同步"
        icon={<FolderOpen24Regular />}
        bodyClassName={styles.syncPanelBody}
        actions={<>
          <Menu>
            <MenuTrigger disableButtonEnhancement>
              <Button size="small" icon={<Send24Regular />} disabled={!peerReady || active}>直接发送</Button>
            </MenuTrigger>
            <MenuPopover>
              <MenuList>
                <MenuItem icon={<Send24Regular />} onClick={() => void runCommand({ action: "prepare", kind: "file" })}>发送文件</MenuItem>
                <MenuItem icon={<Folder24Regular />} onClick={() => void runCommand({ action: "prepare", kind: "directory" })}>发送文件夹</MenuItem>
              </MenuList>
            </MenuPopover>
          </Menu>
          <Button size="small" appearance="primary" icon={<ArrowSync24Regular />} disabled={!ready} onClick={prepare}>检查变更并同步</Button>
        </>}
      >
        {!state.projects.length ? (
          <div className={styles.noticeRow}>
            <MessageBar className={styles.notice} intent="info">请先添加本机同步项目</MessageBar>
            <Button size="small" appearance="outline" onClick={() => void runCommand({ action: "add-project" })} disabled={active}>添加项目</Button>
          </div>
        ) : !peerReady ? (
          <div className={styles.noticeRow}>
            <MessageBar className={styles.notice} intent={device && !device.verified ? "warning" : "info"}>
              {connecting ? `正在连接 ${peerName}…` : device ? `请先连接 ${device.name}` : "请先连接设备"}
            </MessageBar>
            {connecting ? <Spinner size="tiny" /> : onConnect && device?.address ? (
              <Button size="small" appearance="primary" icon={<PlugConnected24Regular />} onClick={onConnect}>
                {device.verified ? "立即连接" : "配对并连接"}
              </Button>
            ) : null}
          </div>
        ) : null}

        <div className={styles.pairGrid}>
          <div className={styles.endpointCard}>
            <div className={styles.endpointHead}>
              <span className={styles.endpointTag}>本机工作区</span>
              {localProject ? <Badge density="compact" appearance="tint" color="subtle">{localProject.excludes?.length || 0} 条排除规则</Badge> : null}
            </div>
            <Field className={styles.projectField} label="本机项目">
              <Dropdown
                className={styles.projectSelect}
                value={localOptions.find((item) => item.value === local)?.label || ""}
                selectedOptions={local ? [local] : []}
                disabled={active || !state.projects.length}
                onOptionSelect={(_, data) => setLocal(data.optionValue || "")}
              >
                {localOptions.map((item) => <Option key={item.value} value={item.value}>{item.label}</Option>)}
              </Dropdown>
            </Field>
            <div className={styles.pathSlot}>
              {localProject?.path ? <Text className={styles.path} title={localProject.path}>{localProject.path}</Text> : <Text className={styles.hint}>未选择本机目录</Text>}
            </div>
          </div>

          <div className={styles.arrowColumn} aria-hidden="true">
            <span className={styles.arrowCircle}>
              {direction === "push" ? <ArrowRight24Regular /> : <ArrowLeft24Regular />}
            </span>
          </div>

          <div className={styles.endpointCard}>
            <div className={styles.endpointHead}>
              <span className={styles.endpointTag}>{peerName || "对端设备"}</span>
              {remoteProjectObj ? (
                <Badge density="compact" appearance="tint" color={remoteProjectObj.file_write ? "warning" : "informative"}>
                  {remoteProjectObj.file_write ? "允许写入" : "只读"}
                </Badge>
              ) : null}
            </div>
            <Field className={styles.projectField} label="对端项目">
              <Dropdown
                className={styles.projectSelect}
                value={remoteOptions.find((item) => item.value === remote)?.label || ""}
                selectedOptions={remote ? [remote] : []}
                disabled={active || !peerReady || !peerProjects.length}
                onOptionSelect={(_, data) => setRemote(data.optionValue || "")}
              >
                {remoteOptions.map((item) => <Option key={item.value} value={item.value}>{item.label}</Option>)}
              </Dropdown>
            </Field>
            <div className={styles.pathSlot}>
              {showPeerProjectEmpty
                ? <Text className={styles.path}>对方没有可同步项目</Text>
                : <Text className={styles.hint}>{peerReady ? `来自 ${peerName}` : "连接后加载对端项目"}</Text>}
            </div>
          </div>
        </div>

        <div className={styles.directionBar}>
          <Text className={styles.directionLabel}>同步方向</Text>
          <TabList selectedValue={direction} onTabSelect={(_, data) => setDirection(data.value as "push" | "pull")}>
            <Tab value="push" icon={<ArrowUpload24Regular />} disabled={active}>发送到对端</Tab>
            <Tab value="pull" icon={<ArrowDownload24Regular />} disabled={active}>从对端取回</Tab>
          </TabList>
          <div className={styles.inlineOptions}>
            <Switch checked={mirror} disabled={active} onChange={(_, data) => setMirror(data.checked)} label="镜像模式（删除多余项）" />
          </div>
        </div>

        {mirror ? (
          <MessageBar intent="warning">
            镜像模式会删除目标端多余文件，请在预览中确认。
          </MessageBar>
        ) : null}

        <div className={styles.autoSection}>
          <button type="button" className={styles.autoToggle} onClick={() => setAutoOpen(!autoOpen)} aria-expanded={autoOpen}>
            <Clock24Regular style={{ width: 16, height: 16, color: tokens.colorBrandForeground1 }} />
            <span className={styles.autoToggleLabel}>自动同步策略</span>
            {autoForLocal?.enabled ? (
              <Badge density="compact" appearance="tint" color="success">
                已启用 · {autoForLocal.schedule === "off" ? "目录监听" : autoForLocal.schedule}
              </Badge>
            ) : (
              <Badge density="compact" appearance="tint" color="subtle">未启用</Badge>
            )}
            <span className={styles.autoChevron} aria-hidden="true">{autoOpen ? <ChevronUp16Regular /> : <ChevronDown16Regular />}</span>
          </button>
          {autoOpen ? (
            <div className={styles.autoBody}>
              <Switch checked={auto.enabled} disabled={active || !peerReady} onChange={(_, data) => setAuto({ ...auto, enabled: data.checked })} label="启用自动同步" />
              <div className={styles.autoGrid}>
                <Field label="运行频率">
                  <Select value={auto.schedule} disabled={active || !auto.enabled} onChange={(event) => setAuto({ ...auto, schedule: event.target.value })}>
                    <option value="off">仅目录变化时</option>
                    <option value="15m">每 15 分钟</option>
                    <option value="1h">每小时</option>
                    <option value="daily">每天固定时间</option>
                  </Select>
                </Field>
                {auto.schedule === "daily" ? (
                  <Field label="运行时间">
                    <Input type="time" value={auto.time} disabled={active || !auto.enabled} onChange={(_, data) => setAuto({ ...auto, time: data.value })} />
                  </Field>
                ) : null}
                <Field label="自动同步方向">
                  <Select value={auto.direction} disabled={active || !auto.enabled} onChange={(event) => setAuto({ ...auto, direction: event.target.value })}>
                    <option value="push">发送到对端</option>
                    <option value="pull">从对端取回</option>
                    <option value="both">双向同步</option>
                  </Select>
                </Field>
              </div>
              <Switch checked={auto.watch} disabled={active || !auto.enabled} onChange={(_, data) => setAuto({ ...auto, watch: data.checked })} label="实时监视项目目录变化" />
              {auto.direction !== "push" ? (
                <Switch checked={auto.conflict_keep} disabled={active || !auto.enabled} onChange={(_, data) => setAuto({ ...auto, conflict_keep: data.checked })} label="保留冲突副本 (.lps-conflicts)" />
              ) : null}
              {autoForLocal?.last_error ? (
                <div>
                  <Text className={styles.error}>{autoForLocal.last_error}</Text>
                  <div className={styles.hint}>{autoErrorHint(autoForLocal.last_error)}</div>
                </div>
              ) : autoForLocal?.last_result ? <Text className={styles.hint}>上次运行：{autoForLocal.last_result}</Text> : null}
              <div className={styles.autoActions}>
                <Button size="small" appearance="primary" disabled={active || !peerReady} onClick={saveAuto}>保存策略</Button>
                <Button size="small" disabled={active || !autoForLocal} onClick={() => void runCommand({ action: "auto-sync-run", project: local })}>立即运行一次</Button>
                {autoForLocal ? (
                  <Button size="small" appearance="subtle" disabled={active} onClick={() => { void runCommand({ action: "auto-sync-remove", project: local }); notify("已关闭自动同步"); }}>
                    关闭自动同步
                  </Button>
                ) : null}
              </div>
            </div>
          ) : null}
        </div>
      </Panel>
    </>
  );

  if (embedded) {
    return (
      <div className={mergeClasses(styles.embeddedRoot, "stable-scroll")}>
        <div className={styles.embeddedInner}>{content}</div>
      </div>
    );
  }

  return (
    <PageShell
      title="项目同步"
      subtitle={state.peer ? "对端 · " + state.peer.name : undefined}
    >
      {content}
    </PageShell>
  );
}
