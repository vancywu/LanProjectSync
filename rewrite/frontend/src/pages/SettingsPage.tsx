import { useCallback, useEffect, useMemo, useState } from "react";
import {
  Badge, Button, Field, Input, MessageBar, Select, Switch, Text, makeStyles, tokens,
} from "@/ui/fluent";
import {
  Add24Regular,
  ArrowDownload24Regular,
  ArrowSync24Regular,
  Copy24Regular,
  Delete24Regular,
  Desktop24Regular,
  DocumentText24Regular,
  Eye24Regular,
  EyeOff24Regular,
  FolderOpen24Regular,
  PlugConnected24Regular,
  ShieldLock24Regular,
  WindowConsole20Regular,
} from "@fluentui/react-icons";
import * as api from "@/api";
import type { Project } from "@/api";
import { runCommand, useAppState } from "@/app/state";
import { copyText } from "@/lib/clipboard";
import PageShell from "@/app/PageShell";
import { useShell } from "@/app/AppProvider";
import { monoFontOptions, saveTerminalSettings, type TerminalSettings, useTerminalSettings } from "@/terminal/settings";
import { terminalThemes } from "@/terminal/themes";
import Panel from "@/ui/Panel";
import { List, ListRow } from "@/ui/List";
import ProjectDialog from "@/pages/settings/ProjectDialog";
import UpdateChannel from "@/pages/settings/UpdateChannel";
import ACLRepairDialog from "@/pages/settings/ACLRepairDialog";
import AgentAccessSection from "@/pages/settings/AgentAccessSection";
import type { SettingsSection } from "@/types";

const SETTINGS_SECTIONS = [
  { id: "device", label: "设备", description: "本机名称、配对码、外观主题与身份指纹", icon: <Desktop24Regular /> },
  { id: "sync", label: "同步", description: "传输并行度、校验方式、续传与端口", icon: <ArrowSync24Regular /> },
  { id: "projects", label: "项目", description: "管理本机共享与同步项目", icon: <FolderOpen24Regular /> },
  { id: "access", label: "权限", description: "自动批准授权与本机文件权限修复", icon: <ShieldLock24Regular /> },
  { id: "agent", label: "AI 接入", description: "为本机 Harness 选择可查询的设备和项目", icon: <PlugConnected24Regular /> },
  { id: "terminal", label: "终端", description: "终端字体、主题、字号与默认 Shell", icon: <WindowConsole20Regular /> },
  { id: "updates", label: "更新", description: "更新来源、自动检查与安装", icon: <ArrowDownload24Regular /> },
  { id: "maintenance", label: "维护", description: "清理历史备份或恢复初始设置", icon: <Delete24Regular /> },
  { id: "logs", label: "日志", description: "查看活动记录并导出诊断信息", icon: <DocumentText24Regular /> },
] as const;

const useStyles = makeStyles({
  navWrap: {
    display: "flex",
    alignItems: "center",
    gap: "4px",
    flexWrap: "wrap",
    padding: "4px",
    borderRadius: "10px",
    backgroundColor: tokens.colorNeutralBackground1,
    border: "1px solid " + tokens.colorNeutralStroke2,
    boxShadow: "var(--gs-card-shadow, none)",
  },
  navBtn: {
    minWidth: 0,
    minHeight: "32px",
    paddingInline: "11px",
    borderRadius: "7px",
    color: tokens.colorNeutralForeground2,
    gap: "7px",
    ":hover": { backgroundColor: tokens.colorNeutralBackground2, color: tokens.colorNeutralForeground1 },
    "&[aria-current='page']": {
      color: tokens.colorBrandForeground1,
      backgroundColor: tokens.colorBrandBackground2,
      fontWeight: tokens.fontWeightSemibold,
    },
    "&:hover[aria-current='page']": { color: tokens.colorBrandForeground1, backgroundColor: tokens.colorBrandBackground2 },
  },
  content: { display: "flex", flexDirection: "column", gap: "12px", minWidth: 0 },
  row: { display: "grid", gridTemplateColumns: "repeat(2, minmax(0, 1fr))", gap: "12px", alignItems: "start", "@media (max-width: 640px)": { gridTemplateColumns: "1fr" } },
  wide: { gridColumn: "1 / -1" },
  fingerprint: {
    display: "block",
    padding: "8px 11px",
    borderRadius: "7px",
    backgroundColor: tokens.colorNeutralBackground2,
    border: "1px solid " + tokens.colorNeutralStroke3,
    fontFamily: tokens.fontFamilyBase,
    fontVariantNumeric: "tabular-nums",
    fontSize: tokens.fontSizeBase200,
    color: tokens.colorNeutralForeground2,
    overflowWrap: "anywhere",
  },
  codeActions: { display: "flex", alignItems: "center", gap: "2px" },
  manage: { minWidth: "54px" },
  delete: { width: "30px", height: "30px", minWidth: "30px", minHeight: "30px", padding: 0 },
  switches: { display: "flex", alignItems: "center", gap: "20px", flexWrap: "wrap" },
  hint: { color: tokens.colorNeutralForeground3, fontSize: tokens.fontSizeBase200 },
  danger: { color: tokens.colorPaletteRedForeground1 },
  projectRow: { paddingInline: "12px" },
  logs: {
    whiteSpace: "pre-wrap",
    overflowWrap: "anywhere",
    maxHeight: "min(56vh, 600px)",
    minHeight: "200px",
    overflow: "auto",
    scrollbarGutter: "stable",
    fontFamily: tokens.fontFamilyMonospace,
    fontSize: tokens.fontSizeBase200,
    backgroundColor: tokens.colorNeutralBackground2,
    border: "1px solid " + tokens.colorNeutralStroke3,
    padding: "12px",
    borderRadius: "8px",
    margin: 0,
    lineHeight: "22px",
  },
  saveBanner: {
    display: "flex",
    alignItems: "center",
    gap: "10px",
    padding: "8px 12px",
    borderRadius: "9px",
    backgroundColor: tokens.colorBrandBackground2,
    border: "1px solid " + tokens.colorBrandStroke2,
  },
  spacer: { flex: 1 },
});

interface Props {
  initialSection?: SettingsSection;
  onSectionChange?: (section: SettingsSection) => void;
}

export default function SettingsPage({ initialSection = "device", onSectionChange }: Props) {
  const styles = useStyles();
  const state = useAppState();
  const isMac = state.platform === "darwin";
  const terminalSettings = useTerminalSettings();
  const { mode, toggleMode, notify, ask } = useShell();
  const projects = state.projects;
  const syncAuthorizations = state.sync_authorizations;
  const [section, setSection] = useState<SettingsSection>(initialSection);
  const [form, setForm] = useState({ name: state.name, code: state.code, parallel: state.parallel, backup_enabled: state.backup_enabled, full_check: state.full_check, resume_enabled: state.resume_enabled, port: state.port });
  const [dirty, setDirty] = useState(false);
  const [showCode, setShowCode] = useState(false);
  const [backupProject, setBackupProject] = useState("");
  const [project, setProject] = useState<Project | null>(null);
  const [aclOpen, setACLOpen] = useState(false);
  const [logs, setLogs] = useState<string[] | null>(null);
  const [logsLoading, setLogsLoading] = useState(false);
  const [logsError, setLogsError] = useState("");
  const [fontSizeDraft, setFontSizeDraft] = useState(String(terminalSettings.fontSize));

  useEffect(() => {
    setSection(initialSection);
  }, [initialSection]);

  useEffect(() => {
    setFontSizeDraft(String(terminalSettings.fontSize));
  }, [terminalSettings.fontSize]);

  useEffect(() => {
    if (!dirty) setForm({ name: state.name, code: state.code, parallel: state.parallel, backup_enabled: state.backup_enabled, full_check: state.full_check, resume_enabled: state.resume_enabled, port: state.port });
  }, [state.name, state.code, state.parallel, state.backup_enabled, state.full_check, state.resume_enabled, state.port, dirty]);

  const loadLogs = useCallback(async () => {
    setLogsLoading(true);
    setLogsError("");
    try {
      setLogs(await api.logs());
    } catch (error) {
      setLogsError(String(error));
    } finally {
      setLogsLoading(false);
    }
  }, []);

  useEffect(() => {
    if (section === "logs" && logs === null && !logsError) void loadLogs();
  }, [section, logs, logsError, loadLogs]);

  const parallelOptions = useMemo(() => Array.from({ length: 32 }, (_, index) => index + 1), []);
  const busy = state.busy || state.receiving;
  const runningTerminalCount = state.terminal.sessions.filter((session) => session.state === "running").length;
  const runningTerminals = runningTerminalCount > 0;
  const sectionInfo = useMemo(() => {
    const base = SETTINGS_SECTIONS.find((item) => item.id === section) || SETTINGS_SECTIONS[0];
    if (isMac && base.id === "access") {
      return { ...base, description: "自动批准授权管理" };
    }
    return base;
  }, [isMac, section]);

  function selectSection(next: SettingsSection) {
    setSection(next);
    onSectionChange?.(next);
  }

  async function save() {
    try {
      await api.action({ action: "settings", ...form });
      setDirty(false);
      notify("设置已保存", "success");
    } catch (error) {
      notify(String(error), "error");
    }
  }

  function discardChanges() {
    setForm({ name: state.name, code: state.code, parallel: state.parallel, backup_enabled: state.backup_enabled, full_check: state.full_check, resume_enabled: state.resume_enabled, port: state.port });
    setDirty(false);
  }

  async function copyCode() {
    if (await copyText(state.code)) {
      notify("配对码已复制", "success");
    } else {
      void runCommand({ action: "copy-code" });
    }
  }

  async function clearLogs() {
    try {
      await api.action({ action: "clear-logs" });
      setLogs([]);
      setLogsError("");
      notify("日志已清空", "success");
    } catch (error) {
      notify(String(error), "error");
    }
  }

  function commitFontSize() {
    const trimmed = fontSizeDraft.trim();
    const parsed = Number(trimmed);
    if (!trimmed || !Number.isFinite(parsed)) {
      setFontSizeDraft(String(terminalSettings.fontSize));
      return;
    }
    const clamped = Math.min(24, Math.max(10, Math.round(parsed)));
    saveTerminalSettings({ fontSize: clamped });
    setFontSizeDraft(String(clamped));
  }

  return (
    <PageShell
      title="设置"
      subtitle={sectionInfo.description}
      actions={dirty ? <>
        <Button appearance="secondary" disabled={busy} onClick={discardChanges}>放弃修改</Button>
        <Button appearance="primary" disabled={busy} onClick={() => void save()}>保存更改</Button>
      </> : null}
    >
      <nav className={styles.navWrap} aria-label="设置类别">
        {SETTINGS_SECTIONS.map((item) => (
          <Button
            key={item.id}
            type="button"
            size="small"
            appearance="transparent"
            icon={item.icon}
            className={styles.navBtn}
            aria-current={section === item.id ? "page" : undefined}
            onClick={() => selectSection(item.id)}
          >
            <span>{item.label}</span>
            {item.id === "access" && syncAuthorizations.length > 0 ? <Badge density="compact" appearance="tint" color="informative">{syncAuthorizations.length}</Badge> : null}
          </Button>
        ))}
      </nav>

      {dirty ? (
        <div className={styles.saveBanner}>
          <Text weight="semibold" size={200} style={{ color: tokens.colorBrandForeground1 }}>有尚未保存的更改</Text>
          <span className={styles.spacer} />
          <Button size="small" appearance="secondary" disabled={busy} onClick={discardChanges}>取消</Button>
          <Button size="small" appearance="primary" disabled={busy} onClick={() => void save()}>保存更改</Button>
        </div>
      ) : null}

      <div className={styles.content}>
        {section === "device" ? (
          <>
            <Panel title="设备身份" icon={<Desktop24Regular />}>
              <div className={styles.row}>
                <Field label="设备名称">
                  <Input value={form.name} onChange={(_, data) => { setForm({ ...form, name: data.value }); setDirty(true); }} />
                </Field>
                <Field label="配对码" hint="对端首次连接时输入">
                  <Input
                    value={form.code}
                    type={showCode ? "text" : "password"}
                    onChange={(_, data) => { setForm({ ...form, code: data.value }); setDirty(true); }}
                    contentAfter={
                      <span className={styles.codeActions}>
                        <Button appearance="transparent" size="small" icon={showCode ? <EyeOff24Regular /> : <Eye24Regular />} onClick={() => setShowCode((value) => !value)} aria-label={showCode ? "隐藏配对码" : "显示配对码"} />
                        <Button appearance="transparent" size="small" icon={<Copy24Regular />} onClick={() => void copyCode()} aria-label="复制配对码" />
                      </span>
                    }
                  />
                </Field>
                <Field className={styles.wide} label="本机证书指纹">
                  <Text className={styles.fingerprint}>{state.fingerprint || "尚未生成"}</Text>
                </Field>
              </div>
            </Panel>
            <Panel title="外观偏好">
              <Switch checked={mode === "dark"} label={mode === "dark" ? "当前为深色模式" : "当前为浅色模式"} onChange={toggleMode} />
            </Panel>
          </>
        ) : null}

        {section === "sync" ? (
          <Panel title="同步与传输" icon={<ArrowSync24Regular />}>
            <div className={styles.row}>
              <Field label="历史备份">
                <Select value={String(form.backup_enabled)} onChange={(event) => { setForm({ ...form, backup_enabled: event.target.value === "true" }); setDirty(true); }}>
                  <option value="false">关闭</option><option value="true">开启</option>
                </Select>
              </Field>
              <Field label="同步检查">
                <Select value={String(form.full_check)} onChange={(event) => { setForm({ ...form, full_check: event.target.value === "true" }); setDirty(true); }}>
                  <option value="false">快速检查</option><option value="true">完整校验</option>
                </Select>
              </Field>
              <Field label="断点续传" hint="关闭后不保留中断记录">
                <Select value={String(form.resume_enabled)} onChange={(event) => { setForm({ ...form, resume_enabled: event.target.value === "true" }); setDirty(true); }}>
                  <option value="false">关闭</option><option value="true">开启</option>
                </Select>
              </Field>
              <Field label="并行传输">
                <Select value={String(form.parallel)} onChange={(event) => { setForm({ ...form, parallel: Number(event.target.value) }); setDirty(true); }}>
                  {parallelOptions.map((value) => <option key={value} value={value}>{value}</option>)}
                </Select>
              </Field>
              <Field label="传输端口">
                <Input type="number" value={String(form.port)} onChange={(_, data) => { setForm({ ...form, port: Number(data.value) }); setDirty(true); }} />
              </Field>
            </div>
          </Panel>
        ) : null}

        {section === "projects" ? (
          <Panel
            title="本机共享项目"
            icon={<FolderOpen24Regular />}
            actions={<Button size="small" appearance="primary" icon={<Add24Regular />} disabled={busy} onClick={() => void runCommand({ action: "add-project" })}>添加项目</Button>}
          >
            <List>
              {projects.length === 0 ? <Text className={styles.hint}>还没有添加项目</Text> : projects.map((item) => (
                <ListRow
                  key={item.id}
                  className={styles.projectRow}
                  title={item.name}
                  subtitle={item.path}
                  mono
                  badge={item.file_write ? <Badge density="compact" appearance="tint" color="warning">可写</Badge> : <Badge density="compact" appearance="tint" color="informative">只读</Badge>}
                  actions={<>
                    <Button size="small" className={styles.manage} disabled={busy} onClick={() => setProject(item)}>管理</Button>
                    <Button
                      size="small"
                      className={styles.delete}
                      icon={<Delete24Regular />}
                      disabled={busy}
                      aria-label="移除项目"
                      onClick={() => ask("移除项目", "仅移除同步配置，项目文件保留", () => { void runCommand({ action: "remove-project", id: item.id }); })}
                    />
                  </>}
                />
              ))}
            </List>
          </Panel>
        ) : null}

        {section === "updates" ? (
          <Panel title="软件更新" icon={<ArrowDownload24Regular />} description={state.version ? `当前版本 v${state.version}` : "当前版本未知"}>
            {state.update ? (
              <UpdateChannel
                label="GeneralStore"
                currentVersion={state.version}
                channel={state.update}
                installLabel="安装并重启"
                busy={busy}
                onCheck={() => void runCommand({ action: "check-updates" })}
                onDownload={() => void runCommand({ action: "download-update" })}
                onInstall={() => void runCommand({ action: "install-update" })}
                onCancel={() => void runCommand({ action: "cancel-update" })}
                onUseGitee={() => void runCommand({ action: "use-gitee-update" })}
                extra={runningTerminalCount > 0 && state.terminal?.persistent ? (
                  <MessageBar intent="info">
                    当前有 {runningTerminalCount} 个托管终端，更新重启期间不中断
                  </MessageBar>
                ) : undefined}
              />
            ) : null}
            {state.update ? (
              <div className={styles.switches}>
                <Switch checked={state.update.preferences.auto_check} label="自动检查更新" onChange={(_, data) => { void api.action({ action: "update-preferences", auto_check: data.checked, auto_download: state.update!.preferences.auto_download }); }} />
                <Switch checked={state.update.preferences.auto_download} label="发现更新后自动下载" onChange={(_, data) => { void api.action({ action: "update-preferences", auto_check: state.update!.preferences.auto_check, auto_download: data.checked }); }} />
              </div>
            ) : null}
          </Panel>
        ) : null}

        {section === "terminal" ? (
          <Panel title="终端外观" icon={<WindowConsole20Regular />}>
            <div className={styles.row}>
              <Field label="字体">
                <Select value={terminalSettings.fontFamily} onChange={(event) => saveTerminalSettings({ fontFamily: event.target.value })}>
                  {monoFontOptions.map((font) => <option key={font.value} value={font.value}>{font.label}</option>)}
                </Select>
              </Field>
              <Field label="字号" hint="范围 10–24">
                <Input
                  type="number"
                  min={10}
                  max={24}
                  value={fontSizeDraft}
                  onChange={(_, data) => {
                    setFontSizeDraft(data.value);
                    const trimmed = data.value.trim();
                    if (!trimmed) return;
                    const value = Number(trimmed);
                    if (Number.isInteger(value) && value >= 10 && value <= 24) saveTerminalSettings({ fontSize: value });
                  }}
                  onBlur={commitFontSize}
                />
              </Field>
              <Field label="主题">
                <Select value={terminalSettings.theme} onChange={(event) => saveTerminalSettings({ theme: event.target.value })}>
                  {Object.values(terminalThemes).map((theme) => <option key={theme.name} value={theme.name}>{theme.label}</option>)}
                </Select>
              </Field>
              <Field label="默认 Shell">
                <Select value={terminalSettings.shell} onChange={(event) => saveTerminalSettings({ shell: event.target.value as TerminalSettings["shell"] })}>
                  <option value="powershell">PowerShell</option>
                  <option value="cmd">命令提示符</option>
                  <option value="zsh">Zsh (macOS)</option>
                  <option value="bash">Bash (macOS)</option>
                </Select>
              </Field>
            </div>
            <Switch checked={terminalSettings.cursorBlink} label="光标闪烁" onChange={(_, data) => saveTerminalSettings({ cursorBlink: data.checked })} />
          </Panel>
        ) : null}

        {section === "access" ? (
          <>
            <Panel title="项目自动批准" icon={<ShieldLock24Regular />} badge={<Badge appearance="tint" color="informative">{syncAuthorizations.length} 项</Badge>} description="已授权设备可免审批同步">
              <List>
                {syncAuthorizations.length === 0 ? <Text className={styles.hint}>尚未设置自动批准授权</Text> : syncAuthorizations.map((grant) => (
                  <ListRow
                    key={grant.id}
                    title={grant.name}
                    subtitle={grant.project}
                    actions={<Button size="small" onClick={() => ask("撤销自动批准", "此设备之后需要手动批准", () => { void runCommand({ action: "revoke-sync-authorization", id: grant.id }); })}>撤销</Button>}
                  />
                ))}
              </List>
            </Panel>
            {!isMac ? (
              <Panel title="本机文件权限" icon={<FolderOpen24Regular />} badge={<Badge appearance="tint" color="warning">管理员创建的文件</Badge>} description="修复当前账户无法访问的项目文件">
                <div><Button icon={<FolderOpen24Regular />} disabled={busy} onClick={() => setACLOpen(true)}>检查并修复文件权限</Button></div>
              </Panel>
            ) : null}
          </>
        ) : null}

        {section === "agent" ? <AgentAccessSection /> : null}

        {section === "maintenance" ? (
          <>
            <Panel title="清理历史备份" icon={<Delete24Regular />} description="仅删除历史副本，不删项目文件">
              <Field label="清理范围">
                <Select value={backupProject} onChange={(event) => setBackupProject(event.target.value)}>
                  <option value="">所有项目</option>
                  {projects.map((item) => <option key={item.id} value={item.id}>{item.name}</option>)}
                </Select>
              </Field>
              <div>
                <Button icon={<Delete24Regular />} disabled={busy} onClick={() => ask("清理备份", "清理后无法恢复旧版本", () => { void runCommand({ action: "clear-backups", project: backupProject }); })}>清理备份</Button>
              </div>
            </Panel>
            <Panel title="恢复初始状态" icon={<Delete24Regular />} description="清除设置与记录，保留项目文件">
              <div>
                <Button
                  appearance="outline"
                  className={styles.danger}
                  disabled={busy}
                  onClick={() => ask("恢复初始状态", runningTerminals ? "结束本机终端并清除设置和历史，保留项目文件与 Papilot 数据" : "清除设置、终端授权和历史，保留项目文件与 Papilot 数据", () => { void runCommand({ action: "reset-data" }); })}
                >
                  恢复初始状态
                </Button>
              </div>
            </Panel>
          </>
        ) : null}

        {section === "logs" ? (
          <Panel
            title="活动日志"
            icon={<DocumentText24Regular />}
            badge={<Badge appearance="tint" color="subtle">{logs === null ? "—" : logs.length}</Badge>}
            actions={<>
              <Button size="small" icon={<ArrowSync24Regular />} disabled={logsLoading} onClick={() => void loadLogs()}>刷新</Button>
              <Button size="small" icon={<DocumentText24Regular />} onClick={() => void runCommand({ action: "export-diagnostics" })}>导出诊断</Button>
              <Button size="small" icon={<Delete24Regular />} disabled={logsLoading || !logs?.length} onClick={() => ask("清空日志", "清除已保存的活动日志", () => { void clearLogs(); })}>清空日志</Button>
            </>}
          >
            {logsError ? <MessageBar intent="error">日志读取失败：{logsError}</MessageBar> : null}
            <pre className={styles.logs}>{logsLoading && logs === null ? "正在加载日志…" : logs?.length ? logs.join("\n") : logs === null ? "日志尚未加载" : "暂无日志"}</pre>
          </Panel>
        ) : null}
      </div>

      <ProjectDialog project={project} onClose={() => setProject(null)} />
      {!isMac ? <ACLRepairDialog open={aclOpen} onClose={() => setACLOpen(false)} /> : null}
    </PageShell>
  );
}
