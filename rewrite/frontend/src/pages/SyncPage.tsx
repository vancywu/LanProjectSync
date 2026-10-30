import { Fragment, useEffect, useMemo, useState } from "react";
import {
  Badge, Button, Card, Dropdown, Field, Input, MessageBar, Option, Select, Switch, Tab, TabList,
  Text, makeStyles, tokens,
} from "@fluentui/react-components";
import {
  ArrowDownload24Regular, ArrowSync24Regular, ArrowUpload24Regular, Folder24Regular,
  FolderOpen24Regular, Send24Regular, Settings24Regular, WindowConsole20Regular,
} from "@fluentui/react-icons";
import type { AutoSyncProfile } from "@/api";
import { runCommand, useAppState } from "@/app/state";
import PageShell from "@/app/PageShell";
import { useShell } from "@/app/AppProvider";
import { rememberPrepare } from "@/app/review";
import { formatBytes, formatDateTime } from "@/lib/format";
import type { HostRef } from "@/types";

const useStyles = makeStyles({
  body: { width: "100%" },
  card: { padding: "16px", display: "grid", gap: "14px" },
  cardHead: { display: "flex", alignItems: "center", gap: "10px" },
  icon: { width: "34px", height: "34px", borderRadius: "10px", display: "grid", placeItems: "center", backgroundColor: tokens.colorNeutralBackground3, color: tokens.colorNeutralForeground2 },
  cardTitle: { fontWeight: tokens.fontWeightSemibold, fontSize: tokens.fontSizeBase400 },
  pair: { display: "grid", gridTemplateColumns: "repeat(auto-fit, minmax(260px, 1fr))", gap: "16px" },
  direction: { display: "flex", alignItems: "center", justifyContent: "space-between", gap: "12px", padding: "12px 0", borderTop: "1px solid " + tokens.colorNeutralStroke3, borderBottom: "1px solid " + tokens.colorNeutralStroke3, flexWrap: "wrap" },
  dirLabel: { display: "grid" },
  options: { display: "grid", gap: "10px" },
  option: { display: "flex", alignItems: "flex-start", gap: "10px" },
  snapshot: { display: "grid", gap: "6px", padding: "10px", border: "1px solid " + tokens.colorNeutralStroke3, borderRadius: tokens.borderRadiusMedium, backgroundColor: tokens.colorNeutralBackground3 },
  snapshotRow: { display: "flex", alignItems: "center", gap: "8px" },
  grow: { flex: 1, minWidth: 0 },
  footer: { display: "flex", gap: "8px", alignItems: "center" },
  autoGrid: { display: "grid", gridTemplateColumns: "repeat(auto-fit, minmax(180px, 1fr))", gap: "12px" },
  hint: { color: tokens.colorNeutralForeground3, fontSize: tokens.fontSizeBase200 },
  error: { color: tokens.colorPaletteRedForeground1 },
});

const STEPS = ["选择项目", "核对清单", "执行同步"];

function autoErrorHint(message: string): string {
  const text = (message || "").toLowerCase();
  if (text.includes("管理员") || text.includes("权限") || text.includes("access is denied")) return "检查目标目录权限，或重启并在 UAC 中选择“是”。";
  if (text.includes("连接") || text.includes("network") || text.includes("timeout") || text.includes("i/o")) return "检查两台设备网络、防火墙和默认端口 47831；必要时重新连接。";
  if (text.includes("版本") || text.includes("不支持")) return "两端升级到同一版本后重试。";
  if (text.includes("占用") || text.includes("使用中")) return "关闭占用目标文件的程序，然后在历史页重试失败文件。";
  return "可在历史页查看失败文件并重试；诊断包位于设置页。";
}

export default function SyncPage({ onOpenTerminal }: { onOpenTerminal: (host: HostRef) => void }) {
  const styles = useStyles();
  const state = useAppState();
  const { notify } = useShell();
  const [local, setLocal] = useState("");
  const [remote, setRemote] = useState("");
  const [direction, setDirection] = useState<"push" | "pull">("push");
  const [mirror, setMirror] = useState(false);
  const [snapshotSync, setSnapshotSync] = useState(true);
  const [auto, setAuto] = useState({ enabled: false, watch: false, schedule: "off", time: "09:00", direction: "push", conflict_keep: true });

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
  const step = active ? 3 : state.preview ? 2 : 1;
  const localProject = state.projects.find((project) => project.id === local);
  const autoNext = autoForLocal?.next_run ? formatDateTime(autoForLocal.next_run) : "";

  const localOptions = useMemo(() => state.projects.map((project) => ({
    value: project.id,
    label: state.projects.filter((item) => item.name === project.name).length > 1 ? project.name + " · " + project.path : project.name,
  })), [state.projects]);
  const remoteOptions = useMemo(() => (state.peer?.projects || []).map((project) => {
    const peers = (state.peer?.projects || []).filter((item) => item.name === project.name);
    return { value: project.id, label: peers.length > 1 ? project.name + " · 项目 " + (peers.findIndex((item) => item.id === project.id) + 1) : project.name };
  }), [state.peer?.projects]);

  function prepare() {
    const snapshot = snapshotSync && (direction === "pull" || state.snapshot_available);
    rememberPrepare({ project: local, remote, direction, mirror, snapshot });
    void runCommand({
      action: "prepare", kind: "project", project: local, remote, direction, mirror,
      snapshot,
    });
  }

  function saveAuto() {
    void runCommand({
      action: "auto-sync-settings", project: local, remote, direction, mirror,
      auto_enabled: auto.enabled, auto_watch: auto.watch, auto_schedule: auto.schedule, auto_time: auto.time,
      auto_direction: auto.direction, auto_conflict_keep: auto.conflict_keep,
    });
  }

  function openTerminal() {
    if (!state.peer) return;
    const device = state.devices.find((item) => item.id === state.peer?.id);
    onOpenTerminal({ key: state.peer.id, name: state.peer.name, address: device?.address || "", online: true });
  }

  return (
    <PageShell
      title="项目同步"
      subtitle="选择两端项目，核对变更清单后再执行。镜像同步会删除目标端多余内容。"
      bodyClassName={styles.body}
      actions={<>
        <Button icon={<Send24Regular />} disabled={!state.peer || active} onClick={() => void runCommand({ action: "prepare", kind: "file" })}>发送文件</Button>
        <Button icon={<Folder24Regular />} disabled={!state.peer || active} onClick={() => void runCommand({ action: "prepare", kind: "directory" })}>发送文件夹</Button>
        <Button icon={<WindowConsole20Regular />} disabled={!state.peer || active} onClick={openTerminal}>打开终端</Button>
        <Button appearance="primary" icon={<ArrowSync24Regular />} disabled={!ready} onClick={prepare}>检查并同步</Button>
      </>}
    >
        <div style={{ display: "flex", gap: 8, alignItems: "center", flexWrap: "wrap" }}>
          {STEPS.map((label, index) => (
            <Fragment key={label}>
              <Badge appearance={index + 1 === step ? "filled" : "outline"} color={index + 1 < step ? "success" : index + 1 === step ? "brand" : "informative"}>
                {index + 1}. {label}
              </Badge>
              {index < STEPS.length - 1 ? <Text size={200} style={{ color: "var(--colorNeutralForeground4)" }}>›</Text> : null}
            </Fragment>
          ))}
        </div>

        <Card className={styles.card}>
          <div className={styles.cardHead}>
            <div className={styles.icon}><FolderOpen24Regular style={{ fontSize: 20 }} /></div>
            <Text className={styles.cardTitle}>同步项目</Text>
          </div>

          {!state.projects.length || !state.peer ? (
            <MessageBar intent="info">
              {!state.projects.length ? "先添加本机项目，再选择对端项目。" : "连接一台设备后即可选择对端项目。"}
              <Button size="small" appearance="outline" style={{ marginInlineStart: 8 }}
                onClick={() => void runCommand({ action: "add-project" })} disabled={active}>添加项目</Button>
            </MessageBar>
          ) : null}

          <div className={styles.pair}>
            <Field label="本机项目">
              <Dropdown value={localOptions.find((item) => item.value === local)?.label || ""} selectedOptions={local ? [local] : []}
                disabled={active || !state.projects.length} onOptionSelect={(_, data) => setLocal(data.optionValue || "")}>
                {localOptions.map((item) => <Option key={item.value} value={item.value}>{item.label}</Option>)}
              </Dropdown>
              {localProject ? <Text className={styles.hint} title={localProject.path}>{localProject.path}</Text> : null}
            </Field>
            <Field label="对端项目">
              <Dropdown value={remoteOptions.find((item) => item.value === remote)?.label || ""} selectedOptions={remote ? [remote] : []}
                disabled={active || !state.peer?.projects.length} onOptionSelect={(_, data) => setRemote(data.optionValue || "")}>
                {remoteOptions.map((item) => <Option key={item.value} value={item.value}>{item.label}</Option>)}
              </Dropdown>
              {!state.peer?.projects.length ? <Text className={styles.hint}>对方没有可同步项目</Text> : null}
            </Field>
          </div>

          <div className={styles.direction}>
            <div className={styles.dirLabel}><Text weight="semibold">传输方向</Text><Text className={styles.hint}>目标端内容会按此方向更新</Text></div>
            <TabList selectedValue={direction} onTabSelect={(_, data) => setDirection(data.value as "push" | "pull")}>
              <Tab value="push" icon={<ArrowUpload24Regular />} disabled={active}>发送到对端</Tab>
              <Tab value="pull" icon={<ArrowDownload24Regular />} disabled={active}>从对端取回</Tab>
            </TabList>
          </div>

          <details>
            <summary style={{ cursor: "pointer", color: tokens.colorNeutralForeground2, fontWeight: tokens.fontWeightSemibold }}>
              <Settings24Regular style={{ fontSize: 16, verticalAlign: -2, marginInlineEnd: 6 }} />高级选项
            </summary>
            <div className={styles.options} style={{ marginTop: 10 }}>
              <Switch checked={mirror} disabled={active} onChange={(_, data) => setMirror(data.checked)} label="镜像同步（删除目标端多余内容，操作前会单独确认）" />
              <Switch checked={snapshotSync} disabled={active || (direction === "push" && !state.snapshot_available)} onChange={(_, data) => setSnapshotSync(data.checked)}
                label="一致性快照（适合训练或程序仍在写入项目时同步）" />
              {snapshotSync && direction === "push" && !state.snapshot_available ? <Text className={styles.hint}>创建快照需要以管理员身份运行</Text> : null}
              {snapshotSync && direction === "pull" ? <Text className={styles.hint}>对端需要以管理员身份运行</Text> : null}

              {state.snapshot?.length ? (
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
              ) : null}
            </div>
          </details>

          <div className={styles.footer}>
            <Text className={styles.hint}>检查后会先显示变更清单，确认后才传输。</Text>
          </div>
        </Card>

        <Card className={styles.card}>
          <div className={styles.cardHead}>
            <div className={styles.icon}><ArrowSync24Regular style={{ fontSize: 20 }} /></div>
            <div className={styles.grow}>
              <Text className={styles.cardTitle}>自动同步</Text>
              <div className={styles.hint}>{autoForLocal?.enabled ? (auto.watch ? "目录变化时自动运行" : "按计划自动运行") : "按计划或目录变化自动保持项目一致"}{autoForLocal?.enabled && autoNext ? " · 下次 " + autoNext : ""}</div>
            </div>
            <Badge appearance="tint" color={autoForLocal?.enabled ? "success" : "subtle"}>{autoForLocal?.enabled ? "已启用" : "未启用"}</Badge>
          </div>
          <Switch checked={auto.enabled} disabled={active || !state.peer} onChange={(_, data) => setAuto({ ...auto, enabled: data.checked })} label="启用自动同步（使用当前选中的项目和设备）" />
          <div className={styles.autoGrid}>
            <Field label="运行频率">
              <Select value={auto.schedule} disabled={active || !auto.enabled} onChange={(event) => setAuto({ ...auto, schedule: event.target.value })}>
                <option value="off">仅目录变化时</option><option value="15m">每 15 分钟</option><option value="1h">每小时</option><option value="daily">每天固定时间</option>
              </Select>
            </Field>
            {auto.schedule === "daily" ? <Field label="运行时间"><Input type="time" value={auto.time} disabled={active || !auto.enabled} onChange={(_, data) => setAuto({ ...auto, time: data.value })} /></Field> : null}
            <Field label="同步方向">
              <Select value={auto.direction} disabled={active || !auto.enabled} onChange={(event) => setAuto({ ...auto, direction: event.target.value })}>
                <option value="push">发送到对端</option><option value="pull">从对端取回</option><option value="both">双向同步</option>
              </Select>
            </Field>
          </div>
          <Switch checked={auto.watch} disabled={active || !auto.enabled} onChange={(_, data) => setAuto({ ...auto, watch: data.checked })} label="监视项目目录（文件变化后自动启动同步）" />
          {auto.direction !== "push" ? <Switch checked={auto.conflict_keep} disabled={active || !auto.enabled} onChange={(_, data) => setAuto({ ...auto, conflict_keep: data.checked })} label="保留冲突副本（覆盖本机文件前先保留原版本）" /> : null}
          <div className={styles.footer}>
            <Button disabled={active || !state.peer} onClick={saveAuto}>保存设置</Button>
            <Button appearance="outline" disabled={active || !autoForLocal} onClick={() => runCommand({ action: "auto-sync-run", project: local })}>立即运行一次</Button>
            {autoForLocal ? <Button appearance="subtle" disabled={active} onClick={() => runCommand({ action: "auto-sync-remove", project: local })}>关闭自动同步</Button> : null}
          </div>
          {autoForLocal?.last_error ? <div className={styles.error}>{autoForLocal.last_error}<div className={styles.hint}>{autoErrorHint(autoForLocal.last_error)}</div></div> : autoForLocal?.last_result ? <Text className={styles.hint}>上次运行：{autoForLocal.last_result}</Text> : null}
        </Card>
    </PageShell>
  );
}