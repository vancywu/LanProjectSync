import { useEffect, useMemo, useState } from "react";
import {
  Badge, Button, Card, Dialog, DialogActions, DialogBody, DialogContent, DialogSurface, DialogTitle,
  Field, Input, MessageBar, ProgressBar, Select, Switch, Text, Textarea, makeStyles, tokens,
} from "@fluentui/react-components";
import { Add24Regular, Copy24Regular, Delete24Regular, DocumentText24Regular, FolderOpen24Regular } from "@fluentui/react-icons";
import * as api from "@/api";
import type { Project } from "@/api";
import { runCommand, useAppState } from "@/app/state";
import PageShell from "@/app/PageShell";
import { useShell } from "@/app/AppProvider";
import { formatBytes } from "@/lib/format";
import { monoFontOptions, saveTerminalSettings, useTerminalSettings } from "@/terminal/settings";
import { terminalThemes } from "@/terminal/themes";

const useStyles = makeStyles({
  grid: { columns: "2", columnGap: "18px", "@media (max-width: 1100px)": { columns: "1" } },
  card: { breakInside: "avoid", marginBottom: "18px", padding: "18px", display: "flex", flexDirection: "column", gap: "14px" },
  cardHead: { display: "flex", alignItems: "center", gap: "8px", flexWrap: "wrap" },
  cardTitle: { flex: 1, fontWeight: tokens.fontWeightSemibold, fontSize: tokens.fontSizeBase400 },
  row: { display: "grid", gridTemplateColumns: "repeat(2, minmax(0, 1fr))", gap: "12px", "@media (max-width: 640px)": { gridTemplateColumns: "1fr" } },
  full: { gridColumn: "1 / -1" },
  fingerprint: { fontFamily: tokens.fontFamilyMonospace, fontSize: tokens.fontSizeBase200, color: tokens.colorNeutralForeground3, overflowWrap: "anywhere" },
  list: { display: "grid", gap: "6px" },
  listRow: { display: "flex", alignItems: "center", gap: "10px", padding: "10px 12px", borderRadius: tokens.borderRadiusMedium, border: "1px solid " + tokens.colorNeutralStroke3 },
  copy: { flex: 1, minWidth: 0, display: "grid" },
  copyTitle: { fontWeight: tokens.fontWeightSemibold, whiteSpace: "nowrap", overflow: "hidden", textOverflow: "ellipsis" },
  copySub: { color: tokens.colorNeutralForeground3, fontSize: tokens.fontSizeBase200, whiteSpace: "nowrap", overflow: "hidden", textOverflow: "ellipsis" },
  footer: { display: "flex", alignItems: "center", gap: "8px", flexWrap: "wrap" },
  spacer: { flex: 1 },
  logs: { whiteSpace: "pre-wrap", maxHeight: "260px", overflow: "auto", fontFamily: tokens.fontFamilyMonospace, fontSize: tokens.fontSizeBase200, backgroundColor: tokens.colorNeutralBackground3, padding: "12px", borderRadius: tokens.borderRadiusMedium, margin: 0 },
  chips: { display: "flex", flexWrap: "wrap", gap: "6px" },
});

const PRESETS: { label: string; rules: string[] }[] = [
  { label: "临时文件", rules: ["*.tmp", "*.temp", "~$*"] },
  { label: "日志", rules: ["*.log"] },
  { label: "构建与依赖", rules: ["node_modules", "dist", "build", ".next", "target"] },
  { label: "系统杂项", rules: ["Thumbs.db", ".DS_Store"] },
  { label: "Python 缓存", rules: ["__pycache__", ".venv"] },
];

export default function SettingsPage() {
  const styles = useStyles();
  const state = useAppState();
  const terminalSettings = useTerminalSettings();
  const { notify, ask } = useShell();
  // Native Go slices that are empty may serialize as null; never assume arrays.
  const projects = Array.isArray(state.projects) ? state.projects : [];
  const syncAuthorizations = Array.isArray(state.sync_authorizations) ? state.sync_authorizations : [];
  const safeLogs = Array.isArray(state.logs) ? state.logs : [];
  const [form, setForm] = useState({ name: state.name, code: state.code, parallel: state.parallel, backup_enabled: state.backup_enabled, full_check: state.full_check, port: state.port });
  const [dirty, setDirty] = useState(false);
  const [showCode, setShowCode] = useState(false);
  const [logs, setLogs] = useState<string[]>(safeLogs);
  const [backupProject, setBackupProject] = useState("");
  const [project, setProject] = useState<Project | null>(null);
  const [projectName, setProjectName] = useState("");
  const [projectWrite, setProjectWrite] = useState(false);
  const [rules, setRules] = useState<string[]>([]);
  const [customRule, setCustomRule] = useState("");
  const [projectError, setProjectError] = useState("");

  useEffect(() => {
    if (!dirty) setForm({ name: state.name, code: state.code, parallel: state.parallel, backup_enabled: state.backup_enabled, full_check: state.full_check, port: state.port });
  }, [state.name, state.code, state.parallel, state.backup_enabled, state.full_check, state.port, dirty]);

  useEffect(() => { void api.logs().then((list) => setLogs(Array.isArray(list) ? list : [])).catch(() => {}); }, []);
  useEffect(() => { if (!dirty) setLogs(safeLogs); }, [safeLogs, dirty]);

  const parallelOptions = useMemo(() => Array.from({ length: 32 }, (_, index) => index + 1), []);
  const busy = state.busy || state.receiving;

  async function save() {
    try {
      await api.action({ action: "settings", ...form });
      setDirty(false);
      notify("设置已保存", "success");
    } catch (error) {
      notify(String(error), "error");
    }
  }

  async function copyCode() {
    if (!navigator.clipboard?.writeText) { void runCommand({ action: "copy-code" }); return; }
    try { await navigator.clipboard.writeText(state.code); notify("配对码已复制", "success"); } catch { void runCommand({ action: "copy-code" }); }
  }

  function openProject(project: Project) {
    setProject(project);
    setProjectName(project.name);
    setProjectWrite(!!project.file_write);
    setRules(project.excludes || []);
    setProjectError("");
  }

  function togglePreset(preset: { rules: string[] }) {
    const all = preset.rules.every((rule) => rules.includes(rule));
    setRules((current) => all ? current.filter((rule) => !preset.rules.includes(rule)) : [...new Set([...current, ...preset.rules])]);
  }

  function addRule() {
    const rule = customRule.trim();
    if (!rule || /[\r\n]/.test(rule)) return;
    setRules((current) => current.includes(rule) ? current : [...current, rule]);
    setCustomRule("");
  }

  async function saveProject() {
    if (!project) return;
    try {
      await api.action({ action: "project-settings", id: project.id, name: projectName, file_write: projectWrite, rules });
      setProject(null);
      notify("项目设置已保存", "success");
    } catch (error) {
      setProjectError(String(error));
    }
  }

  return (
    <PageShell title="设置" subtitle="本机身份、传输策略、项目与数据清理。所有改动写入后立即生效。">
      <div className={styles.grid}>
        <Card className={styles.card}>
          <div className={styles.cardHead}><Text className={styles.cardTitle}>设备</Text><Badge appearance="tint" color="brand">v{state.version}</Badge></div>
          <Field label="设备名称"><Input value={form.name} onChange={(_, data) => { setForm({ ...form, name: data.value }); setDirty(true); }} /></Field>
          <Field label="配对码" hint="对端连接时需要输入这串码；至少 16 位">
            <Input value={form.code} type={showCode ? "text" : "password"} onChange={(_, data) => { setForm({ ...form, code: data.value }); setDirty(true); }}
              contentAfter={<Button appearance="transparent" size="small" icon={<Copy24Regular />} onClick={() => void copyCode()} aria-label="复制配对码" />} />
          </Field>
          <div className={styles.footer}>
            <Button size="small" onClick={() => setShowCode((value) => !value)}>{showCode ? "隐藏配对码" : "显示配对码"}</Button>
          </div>
          <Field label="本机证书指纹" hint="首次连接会记住对端指纹（TOFU），之后变化会被拒绝">
            <Text className={styles.fingerprint}>{state.fingerprint || "尚未生成"}</Text>
          </Field>
        </Card>

        <Card className={styles.card}>
          <div className={styles.cardHead}><Text className={styles.cardTitle}>同步与传输</Text></div>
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
            <Field label="并行传输">
              <Select value={String(form.parallel)} onChange={(event) => { setForm({ ...form, parallel: Number(event.target.value) }); setDirty(true); }}>
                {parallelOptions.map((value) => <option key={value} value={value}>{value}</option>)}
              </Select>
            </Field>
            <Field label="传输端口">
              <Input type="number" value={String(form.port)} onChange={(_, data) => { setForm({ ...form, port: Number(data.value) }); setDirty(true); }} />
            </Field>
          </div>
          <div className={styles.footer}>
            <Button icon={<FolderOpen24Regular />} onClick={() => void runCommand({ action: "open-browser" })}>打开网页版</Button>
            <span className={styles.spacer} />
            <Button appearance="primary" disabled={busy || !dirty} onClick={() => void save()}>保存设置</Button>
          </div>
          {dirty ? <MessageBar intent="warning">有未保存的修改。</MessageBar> : null}
        </Card>

        <Card className={styles.card}>
          <div className={styles.cardHead}><Text className={styles.cardTitle}>项目</Text><span className={styles.spacer} /><Button size="small" icon={<Add24Regular />} disabled={busy} onClick={() => void runCommand({ action: "add-project" })}>添加项目</Button></div>
          <div className={styles.list}>
            {projects.length === 0 ? <Text>还没有添加项目。</Text> : projects.map((item) => (
              <div key={item.id} className={styles.listRow}>
                <div className={styles.copy}>
                  <span className={styles.copyTitle}>{item.name}</span>
                  <span className={styles.copySub} title={item.path}>{item.path}</span>
                </div>
                {item.file_write ? <Badge appearance="tint" color="warning">可写</Badge> : null}
                <Button size="small" disabled={busy} onClick={() => openProject(item)}>管理</Button>
                <Button size="small" icon={<Delete24Regular />} disabled={busy} aria-label="移除项目"
                  onClick={() => ask("移除项目", "项目文件会保留，只移除同步配置。", () => { void runCommand({ action: "remove-project", id: item.id }); })} />
              </div>
            ))}
          </div>
        </Card>

        <Card className={styles.card}>
          <div className={styles.cardHead}><Text className={styles.cardTitle}>软件更新</Text><Text size={200} style={{ color: tokens.colorNeutralForeground3 }}>内核 {state.version || "读取中"} · 界面 {state.frontend_version || state.version}</Text><span className={styles.spacer} /><Button size="small" disabled={!!state.update?.status.includes("正在检查")} onClick={() => void runCommand({ action: "check-updates" })}>检查</Button></div>
          {state.update ? (
            <>
              <div className={styles.listRow}>
                <div className={styles.copy}><span className={styles.copyTitle}>内核</span><span className={styles.copySub}>{state.update.status}{state.update.available ? " · 发现 " + state.update.latest_version : ""}</span></div>
                {state.update.available && !state.update.can_install ? <Button size="small" disabled={state.update.status.includes("正在下载")} onClick={() => void runCommand({ action: "download-update" })}>{state.update.downloaded ? "已下载" : "下载"}</Button> : null}
                {state.update.can_install ? <Button size="small" appearance="primary" disabled={busy} onClick={() => void runCommand({ action: "install-update" })}>安装并重启</Button> : null}
                {state.update.status.includes("正在下载") || state.update.status.includes("正在检查") ? <Button size="small" onClick={() => void runCommand({ action: "cancel-update" })}>取消</Button> : null}
              </div>
              {state.update.error ? <MessageBar intent="error">{state.update.error}</MessageBar> : null}
              {state.update.available && state.update.total > 0 ? <div className={styles.footer}><ProgressBar style={{ flex: 1 }} value={Math.min(1, state.update.progress / state.update.total)} /><Text size={200}>{formatBytes(state.update.progress)} / {formatBytes(state.update.total)}</Text></div> : null}
              {state.update.gitee_available && state.update.source !== "gitee" ? <MessageBar intent="info">Gitee 正式版 {state.update.gitee_version} 可用 <Button size="small" appearance="transparent" onClick={() => void runCommand({ action: "use-gitee-update" })}>切换</Button></MessageBar> : null}
            </>
          ) : null}
          {state.frontend_update ? (
            <>
              <div className={styles.listRow}>
                <div className={styles.copy}><span className={styles.copyTitle}>界面资源</span><span className={styles.copySub}>{state.frontend_update.status}{state.frontend_update.available ? " · 发现 " + state.frontend_update.latest_version : ""}</span></div>
                <Button size="small" disabled={state.frontend_update.status.includes("正在检查")} onClick={() => void runCommand({ action: "check-frontend-updates" })}>检查</Button>
                {state.frontend_update.available && !state.frontend_update.can_install ? <Button size="small" disabled={state.frontend_update.status.includes("正在下载")} onClick={() => void runCommand({ action: "download-frontend-update" })}>{state.frontend_update.downloaded ? "已下载" : "下载"}</Button> : null}
                {state.frontend_update.can_install ? <Button size="small" appearance="primary" onClick={() => void runCommand({ action: "apply-frontend-update" })}>应用界面更新</Button> : null}
                {state.frontend_update.status.includes("正在下载") || state.frontend_update.status.includes("正在检查") ? <Button size="small" onClick={() => void runCommand({ action: "cancel-frontend-update" })}>取消</Button> : null}
              </div>
              {state.frontend_update.error ? <MessageBar intent="error">{state.frontend_update.error}</MessageBar> : null}
              {state.frontend_update.available && state.frontend_update.total > 0 ? <div className={styles.footer}><ProgressBar style={{ flex: 1 }} value={Math.min(1, state.frontend_update.progress / state.frontend_update.total)} /><Text size={200}>{formatBytes(state.frontend_update.progress)} / {formatBytes(state.frontend_update.total)}</Text></div> : null}
            </>
          ) : null}
          {state.update ? <div className={styles.footer}><Switch checked={state.update.preferences.auto_check} label="自动检查内核" onChange={(_, data) => { void api.action({ action: "update-preferences", auto_check: data.checked, auto_download: state.update!.preferences.auto_download }); }} /><Switch checked={state.update.preferences.auto_download} label="自动下载内核" onChange={(_, data) => { void api.action({ action: "update-preferences", auto_check: state.update!.preferences.auto_check, auto_download: data.checked }); }} /></div> : null}
          {state.frontend_reload_required ? <MessageBar intent="warning">界面更新已应用，重新加载后生效；传输与本机服务持续运行 <Button size="small" onClick={() => window.location.reload()}>重新加载</Button></MessageBar> : null}
        </Card>

        <Card className={styles.card}>
          <div className={styles.cardHead}><Text className={styles.cardTitle}>终端</Text><Text size={200} style={{ color: tokens.colorNeutralForeground3 }}>修改立即生效</Text></div>
          <div className={styles.row}>
            <Field label="字体"><Select value={terminalSettings.fontFamily} onChange={(event) => saveTerminalSettings({ fontFamily: event.target.value })}>{monoFontOptions.map((font) => <option key={font.value} value={font.value}>{font.label}</option>)}</Select></Field>
            <Field label="字号"><Input type="number" min={10} max={24} value={String(terminalSettings.fontSize)} onChange={(_, data) => { const value = Number(data.value); if (value >= 10 && value <= 24) saveTerminalSettings({ fontSize: value }); }} /></Field>
            <Field label="主题"><Select value={terminalSettings.theme} onChange={(event) => saveTerminalSettings({ theme: event.target.value })}>{Object.values(terminalThemes).map((theme) => <option key={theme.name} value={theme.name}>{theme.label}</option>)}</Select></Field>
            <Field label="默认 Shell"><Select value={terminalSettings.shell} onChange={(event) => saveTerminalSettings({ shell: event.target.value as "powershell" | "cmd" })}><option value="powershell">PowerShell</option><option value="cmd">命令提示符</option></Select></Field>
          </div>
          <Switch checked={terminalSettings.cursorBlink} label="光标闪烁" onChange={(_, data) => saveTerminalSettings({ cursorBlink: data.checked })} />
        </Card>

        {syncAuthorizations.length ? (
          <Card className={styles.card}>
            <div className={styles.cardHead}><Text className={styles.cardTitle}>项目自动批准</Text><Text size={200} style={{ color: tokens.colorNeutralForeground3 }}>仅对已授权设备和项目生效</Text></div>
            <div className={styles.list}>
              {syncAuthorizations.map((grant) => (
                <div key={grant.id} className={styles.listRow}>
                  <div className={styles.copy}><span className={styles.copyTitle}>{grant.name}</span><span className={styles.copySub}>{grant.project}</span></div>
                  <Button size="small" onClick={() => ask("撤销自动批准", "该设备后续同步此项目需手动批准。", () => { void runCommand({ action: "revoke-sync-authorization", id: grant.id }); })}>撤销</Button>
                </div>
              ))}
            </div>
          </Card>
        ) : null}

        <Card className={styles.card}>
          <div className={styles.cardHead}><Text className={styles.cardTitle}>数据清理</Text></div>
          <Field label="清理范围">
            <Select value={backupProject} onChange={(event) => setBackupProject(event.target.value)}>
              <option value="">所有项目</option>
              {projects.map((item) => <option key={item.id} value={item.id}>{item.name}</option>)}
            </Select>
          </Field>
          <div className={styles.footer}>
            <Button icon={<Delete24Regular />} disabled={busy} onClick={() => ask("清理备份", "清理后无法恢复旧版本。", () => { void runCommand({ action: "clear-backups", project: backupProject }); })}>清理备份</Button>
            <span className={styles.spacer} />
            <Button appearance="outline" disabled={busy}
              onClick={() => ask("恢复初始状态", Array.isArray(state.terminal?.sessions) && state.terminal!.sessions.some((session) => session.state === "running") ? "会结束本机终端并清除设置和历史，保留项目文件。" : "清除设置、终端授权和历史，保留项目文件。", () => { void runCommand({ action: "reset-data" }); })}>恢复初始状态</Button>
          </div>
        </Card>

      </div>

        <Card className={styles.card}>
          <div className={styles.cardHead}><Text className={styles.cardTitle}>日志</Text><span className={styles.spacer} />
            <Button size="small" icon={<DocumentText24Regular />} disabled={busy} onClick={() => void runCommand({ action: "export-diagnostics" })}>导出诊断</Button>
            <Button size="small" onClick={() => ask("清空日志", "清除已保存的活动日志。", () => { void api.action({ action: "clear-logs" }).then(() => { setLogs([]); notify("日志已清空", "success"); }).catch((error) => notify(String(error), "error")); })}>清空日志</Button>
          </div>
          <pre className={styles.logs}>{logs.length ? logs.join("\n") : "暂无日志"}</pre>
        </Card>

      <Dialog open={!!project} onOpenChange={(_, data) => { if (!data.open) setProject(null); }}>
        <DialogSurface style={{ maxWidth: 620 }}>
          <DialogBody>
            <DialogTitle>项目设置</DialogTitle>
            <DialogContent style={{ display: "grid", gap: "12px" }}>
              <Field label="项目名称"><Input value={projectName} onChange={(_, data) => setProjectName(data.value)} /></Field>
              <Field label="对端写入权限" hint="关闭后对端只能浏览和下载；开启后对端可修改本项目文件，请只对可信设备启用。">
                <Switch checked={projectWrite} onChange={(_, data) => setProjectWrite(data.checked)} label={projectWrite ? "允许写入、重命名和删除" : "只读" } />
              </Field>
              <Text weight="semibold">排除规则</Text>
              <div className={styles.chips}>
                {PRESETS.map((preset) => (
                  <Button key={preset.label} size="small" appearance={preset.rules.every((rule) => rules.includes(rule)) ? "primary" : "outline"}
                    onClick={() => togglePreset(preset)}>{preset.label}</Button>
                ))}
              </div>
              <div style={{ display: "flex", gap: 8 }}>
                <Input value={customRule} placeholder="例如 *.bak 或 cache" onChange={(_, data) => setCustomRule(data.value)}
                  onKeyDown={(event) => { if (event.key === "Enter") addRule(); }} />
                <Button onClick={addRule}>添加</Button>
              </div>
              <div className={styles.chips}>
                {rules.map((rule) => (
                  <Badge key={rule} appearance="outline" shape="rounded" size="medium">
                    {rule}
                    <Button appearance="transparent" size="small" aria-label={"删除规则 " + rule} onClick={() => setRules((current) => current.filter((value) => value !== rule))}>×</Button>
                  </Badge>
                ))}
              </div>
              <details>
                <summary>高级：直接编辑规则</summary>
                <Textarea rows={5} value={rules.join("\n")} onChange={(_, data) => setRules(data.value.split(/\r?\n/).map((value) => value.trim()).filter(Boolean))} style={{ marginTop: 8 }} />
              </details>
              {projectError ? <MessageBar intent="error">{projectError}</MessageBar> : null}
            </DialogContent>
            <DialogActions>
              <Button appearance="secondary" onClick={() => setProject(null)}>取消</Button>
              <Button appearance="primary" onClick={() => void saveProject()}>保存</Button>
            </DialogActions>
          </DialogBody>
        </DialogSurface>
      </Dialog>
    </PageShell>
  );
}