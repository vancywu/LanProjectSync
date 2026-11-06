import { useEffect, useRef, useState } from "react";
import {
  Badge, Button, Field, Input, MessageBar, Select, Spinner, Switch, Tab, TabList, Text, Textarea,
  makeStyles, mergeClasses, tokens,
} from "@/ui/fluent";
import {
  Add24Regular, ArrowClockwise24Regular, Bot24Regular, Checkmark24Regular, Dismiss24Regular,
  ChevronLeft20Regular, ChevronRight20Regular, Folder24Regular, Send24Regular, Settings24Regular, Stop24Regular, Warning24Regular,
} from "@fluentui/react-icons";
import * as api from "@/api";
import { useShell } from "@/app/AppProvider";
import { renderAssistantMarkdown } from "@/lib/assistantMarkdown";
import { formatRelativeTime } from "@/lib/format";
import AppDialog from "@/ui/AppDialog";
import { ASSISTANT_POLL_MS, COLLAPSED_CONVERSATION_LIMIT, STORAGE_KEYS } from "@/lib/constants";

const useStyles = makeStyles({
  root: {
    position: "relative", display: "grid", gridTemplateColumns: "264px minmax(0, 1fr)", height: "100%", minHeight: 0, backgroundColor: tokens.colorNeutralBackground2,
    "@media (max-width: 980px)": { gridTemplateColumns: "224px minmax(0, 1fr)" },
    "@media (max-width: 680px)": { gridTemplateColumns: "minmax(0, 1fr)" },
  },
  rootCollapsed: { gridTemplateColumns: "0 minmax(0, 1fr)" },
  side: {
    display: "flex", flexDirection: "column", borderRight: "1px solid " + tokens.colorNeutralStroke3, backgroundColor: tokens.colorNeutralBackground1, minHeight: 0, overflow: "hidden",
    "@media (max-width: 680px)": { position: "absolute", inset: "0 auto 0 0", width: "min(80vw, 280px)", zIndex: 5 },
  },
  sideHidden: { display: "none" },
  sideHead: { display: "flex", alignItems: "center", gap: "8px", padding: "16px 12px 12px" },
  sideToggle: { width: "30px", minWidth: "30px", height: "30px", minHeight: "30px", paddingInline: 0, flexShrink: 0 },
  sideBody: { flex: 1, overflow: "auto", scrollbarGutter: "stable", padding: "4px 10px 16px", display: "grid", gap: "4px", alignContent: "start" },
  newConversation: { justifyContent: "flex-start", width: "100%", minHeight: "38px", margin: "4px 0 10px", paddingInline: "12px", borderRadius: tokens.borderRadiusMedium },
  sectionLabel: { padding: "8px 10px 4px", color: tokens.colorNeutralForeground3, fontSize: tokens.fontSizeBase200, fontWeight: tokens.fontWeightSemibold },
  ws: {
    display: "flex", alignItems: "center", gap: "8px", padding: "8px 10px", borderRadius: tokens.borderRadiusMedium,
    cursor: "pointer", color: tokens.colorNeutralForeground2, fontWeight: tokens.fontWeightSemibold,
    border: "1px solid transparent", backgroundColor: "transparent", textAlign: "left", width: "100%",
    ":hover": { backgroundColor: tokens.colorNeutralBackground1Hover, color: tokens.colorNeutralForeground2 },
  },
  wsActive: { backgroundColor: tokens.colorNeutralBackground1Hover, border: "1px solid " + tokens.colorNeutralStroke3, color: tokens.colorNeutralForeground1, ":hover": { backgroundColor: tokens.colorNeutralBackground1Hover, color: tokens.colorNeutralForeground1 } },
  convRow: { display: "grid", gridTemplateColumns: "minmax(0, 1fr) 30px", alignItems: "center", borderRadius: tokens.borderRadiusMedium, border: "1px solid transparent", color: tokens.colorNeutralForeground2, minWidth: 0 },
  convActive: { backgroundColor: tokens.colorNeutralBackground1Hover, border: "1px solid " + tokens.colorNeutralStroke3, color: tokens.colorNeutralForeground1 },
  convMain: { display: "grid", gridTemplateColumns: "minmax(0, 1fr) auto", alignItems: "center", gap: "8px", minWidth: 0, minHeight: "36px", padding: "6px 8px 6px 14px", border: 0, background: "transparent", color: "inherit", textAlign: "left", cursor: "pointer", fontWeight: tokens.fontWeightRegular, ":hover": { backgroundColor: tokens.colorNeutralBackground1Hover, color: "inherit" } },
  convTitle: { overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" },
  convTime: { color: tokens.colorNeutralForeground3, whiteSpace: "nowrap" },
  convDelete: { width: "30px", minWidth: "30px", maxWidth: "30px", minHeight: "30px", height: "30px", paddingInline: 0 },
  main: { display: "flex", flexDirection: "column", minWidth: 0, minHeight: 0, backgroundColor: tokens.colorNeutralBackground2 },
  mainCollapsed: { gridColumn: "2" },
  topbar: { display: "flex", alignItems: "center", gap: "12px", minHeight: "58px", padding: "8px 20px", borderBottom: "1px solid " + tokens.colorNeutralStroke3, backgroundColor: tokens.colorNeutralBackground1 },
  topbarTitle: { display: "grid", minWidth: 0, flex: 1, gap: "1px" },
  topbarActions: { display: "flex", alignItems: "center", gap: "6px", flexShrink: 0 },
  workspacePath: { overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap", maxWidth: "min(54vw, 680px)", color: tokens.colorNeutralForeground3 },
  scroll: {
    flex: 1, minHeight: 0, overflow: "auto", scrollbarGutter: "stable", padding: "24px 28px 28px",
    "@media (max-width: 700px)": { padding: "18px 14px 20px" },
  },
  thread: { display: "flex", flexDirection: "column", gap: "22px", width: "100%", maxWidth: "900px", minHeight: "100%", margin: "0 auto" },
  userRow: { display: "grid", justifyItems: "end", gap: "6px" },
  user: { alignSelf: "flex-end", maxWidth: "78%", backgroundColor: tokens.colorBrandBackground2, borderRadius: "18px 18px 5px 18px", padding: "11px 16px", whiteSpace: "pre-wrap", wordBreak: "break-word", lineHeight: 1.6, fontSize: tokens.fontSizeBase300, color: tokens.colorNeutralForeground1 },
  assistant: { width: "100%", display: "grid", gap: "8px" },
  assistantMeta: { display: "flex", gap: "8px", alignItems: "center", minHeight: "26px", color: tokens.colorNeutralForeground2 },
  assistantMark: { width: "26px", height: "26px", display: "grid", placeItems: "center", flex: "0 0 26px", color: tokens.colorBrandForeground1, borderRadius: "9px", backgroundColor: tokens.colorBrandBackground2 },
  meta: { fontSize: tokens.fontSizeBase200, lineHeight: tokens.lineHeightBase200, color: tokens.colorNeutralForeground3, display: "flex", gap: "8px", alignItems: "center" },
  bubble: { lineHeight: 1.72, fontSize: tokens.fontSizeBase300, wordBreak: "break-word", paddingLeft: "34px", color: tokens.colorNeutralForeground1 },
  tool: { border: "1px solid " + tokens.colorNeutralStroke3, borderRadius: tokens.borderRadiusLarge, padding: "0 12px", backgroundColor: tokens.colorNeutralBackground1, fontSize: tokens.fontSizeBase200, display: "grid", gap: "8px", width: "100%", overflow: "hidden" },
  toolSummary: { display: "flex", alignItems: "center", gap: "8px", minHeight: "42px", cursor: "pointer", color: tokens.colorNeutralForeground2, listStyle: "none" },
  toolContent: { borderTop: "1px solid " + tokens.colorNeutralStroke3, padding: "10px 0 12px", display: "grid", gap: "8px", minWidth: 0 },
  reasoning: { marginLeft: "34px", borderRadius: tokens.borderRadiusLarge, padding: "0 12px", backgroundColor: tokens.colorNeutralBackground1, color: tokens.colorNeutralForeground2 },
  reasoningSummary: { display: "flex", alignItems: "center", gap: "8px", minHeight: "38px", cursor: "pointer", listStyle: "none", fontSize: tokens.fontSizeBase200 },
  reasoningBody: { borderTop: "1px solid " + tokens.colorNeutralStroke3, padding: "10px 0 12px", lineHeight: 1.65, fontSize: tokens.fontSizeBase200 },
  pre: { margin: 0, whiteSpace: "pre-wrap", wordBreak: "break-word", fontFamily: tokens.fontFamilyMonospace, fontSize: tokens.fontSizeBase200, lineHeight: 1.55, maxHeight: "260px", overflow: "auto", scrollbarGutter: "stable", color: tokens.colorNeutralForeground2 },
  notice: { display: "flex", gap: "8px", alignItems: "flex-start", color: tokens.colorNeutralForeground2, fontSize: tokens.fontSizeBase200, padding: "10px 12px", border: "1px solid " + tokens.colorNeutralStroke2, borderRadius: tokens.borderRadiusLarge, backgroundColor: tokens.colorNeutralBackground1 },
  noticeError: { color: tokens.colorPaletteRedForeground1, border: "1px dashed " + tokens.colorPaletteRedBorder1 },
  composer: {
    flexShrink: 0, padding: "10px 24px 16px", backgroundColor: tokens.colorNeutralBackground2,
    "@media (max-width: 700px)": { padding: "8px 12px 12px" },
  },
  composerCard: { width: "100%", maxWidth: "940px", margin: "0 auto", border: "1px solid " + tokens.colorNeutralStroke2, borderRadius: "18px", padding: "10px 12px 8px", display: "grid", gap: "6px", backgroundColor: tokens.colorNeutralBackground1 },
  composerRow: { display: "flex", gap: "10px", alignItems: "flex-end" },
  composerInput: { flex: 1, minWidth: 0, border: 0, backgroundColor: "transparent", boxShadow: "none", "&::after": { borderBottom: "0 !important" }, "&:focus-within": { boxShadow: "none" } },
  composerFooter: { display: "flex", alignItems: "center", justifyContent: "space-between", gap: "10px", padding: "2px 2px 0" },
  empty: { margin: "auto", maxWidth: "600px", display: "grid", gap: "14px", textAlign: "center", justifyItems: "center", padding: "24px 20px" },
  welcomeIcon: { width: "54px", height: "54px", display: "grid", placeItems: "center", color: tokens.colorBrandForeground1, borderRadius: "18px", backgroundColor: tokens.colorBrandBackground2 },
  examples: { display: "grid", gridTemplateColumns: "repeat(2, minmax(0, 1fr))", gap: "8px", width: "100%", marginTop: "6px" },
  example: { justifyContent: "flex-start", minHeight: "40px", padding: "8px 12px", whiteSpace: "normal", textAlign: "left", borderRadius: tokens.borderRadiusLarge },
  approval: { marginLeft: "34px", border: "1px solid " + tokens.colorPaletteYellowBorder1, backgroundColor: tokens.colorPaletteYellowBackground1, borderRadius: tokens.borderRadiusLarge, padding: "14px 16px", display: "grid", gap: "10px" },
  settings: { display: "grid", gap: "12px", maxHeight: "62vh", overflow: "auto", scrollbarGutter: "stable", paddingRight: "8px" },
  grid2: { display: "grid", gridTemplateColumns: "1fr 1fr", gap: "10px" },
  web: { border: "1px solid " + tokens.colorNeutralStroke3, borderRadius: tokens.borderRadiusLarge, padding: "12px 14px", display: "grid", gap: "8px", backgroundColor: tokens.colorNeutralBackground2 },
  hint: { color: tokens.colorNeutralForeground3, fontSize: tokens.fontSizeBase200 },
  runStatus: { marginLeft: "34px", display: "flex", alignItems: "center", gap: "8px", color: tokens.colorBrandForeground1, fontSize: tokens.fontSizeBase200 },
  footerHint: { color: tokens.colorNeutralForeground3, fontSize: tokens.fontSizeBase200 },
});

const EXAMPLES = [
  "梳理这个项目的目录结构，指出最需要先读的文件",
  "运行测试并修复失败用例",
  "检查未提交的改动，给出提交前的检查清单",
  "找出前端里重复或难以维护的组件",
];

function asConfig(config: api.AssistantPublicConfig): api.AssistantConfig {
  const { has_key: _hasKey, key_hint: _keyHint, ...rest } = config;
  return { ...rest };
}

export default function AssistantPage() {
  const styles = useStyles();
  const { notify, ask } = useShell();
  const [state, setState] = useState<api.AssistantState | null>(null);
  const [conversation, setConversation] = useState<api.AssistantConversation | null>(null);
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [draft, setDraft] = useState("");
  const [settingsOpen, setSettingsOpen] = useState(false);
  const [settingsTab, setSettingsTab] = useState<"model" | "safety" | "tools">("model");
  const [config, setConfig] = useState<api.AssistantConfig | null>(null);
  const [apiKey, setApiKey] = useState("");
  const [clearKey, setClearKey] = useState(false);
  const [saving, setSaving] = useState(false);
  const [testing, setTesting] = useState(false);
  const [webBusy, setWebBusy] = useState(false);
  const [testText, setTestText] = useState("");
  const [workspaceOpen, setWorkspaceOpen] = useState(false);
  const [workspaceName, setWorkspaceName] = useState("");
  const [workspacePath, setWorkspacePath] = useState("");
  const [workspaceSaving, setWorkspaceSaving] = useState(false);
  const [expanded, setExpanded] = useState(false);
  const [sideHidden, setSideHidden] = useState(() => {
    try { return localStorage.getItem(STORAGE_KEYS.assistantSidebarHidden) === "true"; } catch { return false; }
  });
  const scroller = useRef<HTMLDivElement>(null);
  const stateRef = useRef<api.AssistantState | null>(null);
  const conversationId = useRef("");

  const messages = conversation?.messages || [];
  const running = Boolean(state?.run.running);
  const approval = state?.run.approval || null;
  const activeWorkspace = state?.workspaces.find((workspace) => workspace.id === state.active_workspace) || null;
  const configured = Boolean(state?.configured);
  const webMode = state?.config.mode === "web";
  const webReady = Boolean(state?.web.ready);
  const workspaces = state?.workspaces || [];
  const allConversations = (state?.conversations || []).filter((item) => item.workspace_id === state?.active_workspace);
  const conversations = expanded ? allConversations : allConversations.slice(0, COLLAPSED_CONVERSATION_LIMIT);

  function toggleSidebar() {
    setSideHidden((current) => {
      const next = !current;
      try { localStorage.setItem(STORAGE_KEYS.assistantSidebarHidden, String(next)); } catch { /* optional preference */ }
      return next;
    });
  }

  useEffect(() => {
    let cancelled = false;
    void (async () => {
      try {
        const next = await api.assistantState();
        if (cancelled) return;
        stateRef.current = next;
        setState(next);
        if (next.active_id) {
          conversationId.current = next.active_id;
          const active = await api.assistantConversation(next.active_id);
          if (!cancelled) setConversation(active);
        }
        if (next.config.mode === "web") void api.assistantWebStatus().then((web) => { if (!cancelled) setState((current) => current ? { ...current, web } : current); }).catch(() => undefined);
      } catch (cause) {
        if (!cancelled) setError(String(cause).replace(/^Error: /, ""));
      } finally {
        if (!cancelled) setLoading(false);
      }
    })();
    return () => { cancelled = true; };
  }, []);

  useEffect(() => {
    const timer = setInterval(() => {
      if (document.hidden) return;
      void (async () => {
        try {
          const next = await api.assistantState();
          const previous = stateRef.current;
          setState(next);
          stateRef.current = next;
          if (next.active_id && next.active_id !== conversationId.current) {
            conversationId.current = next.active_id;
            setConversation(await api.assistantConversation(next.active_id));
          } else if (next.active_id && previous && next.revision !== previous.revision) {
            setConversation(await api.assistantConversation(next.active_id));
          }
        } catch { /* transient polling error */ }
      })();
    }, ASSISTANT_POLL_MS);
    return () => clearInterval(timer);
  }, []);

  useEffect(() => {
    const element = scroller.current;
    if (element) element.scrollTop = element.scrollHeight;
  }, [messages.length, state?.run.phase, approval?.id]);

  async function loadConversation(id: string) {
    conversationId.current = id;
    setConversation(await api.assistantConversation(id));
  }

  async function refresh(force = false) {
    const next = await api.assistantState();
    setState(next);
    stateRef.current = next;
    if (force || (next.active_id && next.active_id !== conversationId.current)) await loadConversation(next.active_id);
  }

  async function send() {
    const text = draft.trim();
    if (!text || busy || running) return;
    if (!activeWorkspace) { setWorkspaceOpen(true); return; }
    if (!configured) { openSettings(); return; }
    if (webMode && !webReady) { openSettings(); return; }
    setBusy(true); setError("");
    try {
      const next = await api.assistantSend(text);
      setState(next); stateRef.current = next;
      setDraft("");
      await loadConversation(next.active_id);
    } catch (cause) {
      setError(String(cause).replace(/^Error: /, ""));
      await refresh(true);
    } finally { setBusy(false); }
  }

  async function stop() {
    try { await api.assistantStop(); await refresh(true); } catch (cause) { setError(String(cause).replace(/^Error: /, "")); }
  }

  async function decide(allow: boolean, remember = false) {
    if (!approval) return;
    try { await api.assistantApprove(approval.id, allow, remember); await refresh(true); } catch (cause) { setError(String(cause).replace(/^Error: /, "")); }
  }

  async function newConversation() {
    if (running) return;
    if (!activeWorkspace) { setWorkspaceOpen(true); return; }
    try {
      const next = await api.assistantNew();
      setState(next); stateRef.current = next;
      await loadConversation(next.active_id);
      setDraft("");
    } catch (cause) { setError(String(cause).replace(/^Error: /, "")); }
  }

  async function chooseWorkspace(id: string) {
    if (running || id === state?.active_workspace) return;
    try {
      const next = await api.assistantWorkspaceSelect(id);
      setState(next); stateRef.current = next; setExpanded(false);
      await loadConversation(next.active_id);
      setDraft("");
    } catch (cause) { setError(String(cause).replace(/^Error: /, "")); }
  }

  async function chooseConversation(id: string) {
    if (running || id === state?.active_id) return;
    try {
      const next = await api.assistantSelect(id);
      setState(next); stateRef.current = next;
      await loadConversation(id);
    } catch (cause) { setError(String(cause).replace(/^Error: /, "")); }
  }

  function removeConversation(id: string) {
    if (running) return;
    ask("删除对话", "删除后无法恢复", () => {
      void (async () => {
        try {
          const next = await api.assistantDelete(id);
          setState(next); stateRef.current = next;
          await loadConversation(next.active_id);
        } catch (cause) { setError(String(cause).replace(/^Error: /, "")); }
      })();
    });
  }

  function openSettings(tab: "model" | "safety" | "tools" = "model") {
    if (!state) return;
    setConfig(asConfig(state.config));
    setApiKey(""); setClearKey(false); setTestText(""); setSettingsTab(tab); setSettingsOpen(true);
  }

  async function saveSettings() {
    if (!config) return;
    setSaving(true); setError("");
    try {
      const next = await api.assistantSaveConfig(config, apiKey, clearKey);
      setState(next); stateRef.current = next;
      setSettingsOpen(false); setApiKey(""); setClearKey(false);
      notify("智能助手设置已保存");
    } catch (cause) { setError(String(cause).replace(/^Error: /, "")); } finally { setSaving(false); }
  }

  async function testConnection() {
    if (!config) return;
    setTesting(true); setTestText("");
    try {
      const result = await api.assistantTest(config, apiKey);
      if (result.web) setState((current) => current ? { ...current, web: result.web! } : current);
      setTestText(config.mode === "web" ? (result.reply || "网页版已就绪") + " · " + result.model : "连通正常 · " + result.model + " · " + result.latency_ms + " ms");
    } catch (cause) { setTestText(String(cause).replace(/^Error: /, "")); } finally { setTesting(false); }
  }

  async function openWeb() {
    setWebBusy(true); setTestText("");
    try {
      const web = await api.assistantWebOpen();
      setState((current) => current ? { ...current, web } : current);
      setTestText(web.message);
      if (web.ready) notify("DeepSeek 网页版已就绪");
    } catch (cause) { setTestText(String(cause).replace(/^Error: /, "")); } finally { setWebBusy(false); }
  }

  async function checkWeb() {
    setWebBusy(true);
    try {
      const web = await api.assistantWebStatus();
      setState((current) => current ? { ...current, web } : current);
      setTestText(web.message);
    } catch (cause) { setTestText(String(cause).replace(/^Error: /, "")); } finally { setWebBusy(false); }
  }

  async function createWorkspace() {
    if (workspaceSaving) return;
    if (!workspacePath.trim()) { notify("请选择或填写本地目录", "warning"); return; }
    setWorkspaceSaving(true);
    try {
      const next = await api.assistantWorkspaceCreate(workspaceName.trim(), workspacePath.trim());
      setState(next); stateRef.current = next; setWorkspaceOpen(false); setExpanded(false);
      await loadConversation(next.active_id);
      notify("工作区已创建");
    } catch (cause) { notify(String(cause), "error"); } finally { setWorkspaceSaving(false); }
  }

  async function pickPath() {
    if (!window.go?.main?.App?.Pick) { notify("浏览器版请直接填写绝对路径", "warning"); return; }
    try { const value = await window.go.main.App.Pick("folder"); if (value) setWorkspacePath(value); } catch (cause) { notify(String(cause), "error"); }
  }

  const configuredBadge = state ? (
    <Badge appearance="tint" color={webMode ? (webReady ? "success" : "warning") : configured ? "success" : "warning"}>
      {webMode ? (webReady ? "网页版已登录" : "等待登录") : configured ? state.config.model || "已配置" : "未配置模型"}
    </Badge>
  ) : null;

  return (
    <div className={mergeClasses(styles.root, sideHidden && styles.rootCollapsed)}>
      <aside className={mergeClasses(styles.side, sideHidden && styles.sideHidden)}>
        <div className={styles.sideHead}>
          <span className={styles.assistantMark}><Bot24Regular /></span>
          <Text weight="semibold" style={{ flex: 1 }}>智能助手</Text>
          <Button size="small" appearance="subtle" icon={<Add24Regular />} disabled={running} onClick={() => { setWorkspaceName(""); setWorkspacePath(""); setWorkspaceOpen(true); }} aria-label="新建工作区" title="新建工作区" />
        </div>
        <div className={styles.sideBody}>
          <Button className={styles.newConversation} appearance="outline" icon={<Add24Regular />} disabled={running} onClick={() => void newConversation()}>新建对话</Button>
          <Text className={styles.sectionLabel}>工作区</Text>
          {workspaces.map((workspace) => (
            <div key={workspace.id}>
              <Button type="button" appearance="transparent" className={workspace.id === state?.active_workspace ? styles.ws + " " + styles.wsActive : styles.ws} disabled={running && workspace.id !== state?.active_workspace} onClick={() => void chooseWorkspace(workspace.id)} title={workspace.path}>
                <Folder24Regular style={{ fontSize: 18 }} /><span style={{ flex: 1, overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" }}>{workspace.name}</span>
              </Button>
              {workspace.id === state?.active_workspace ? (
                <div style={{ display: "grid", gap: "2px" }}>
                  <Text className={styles.sectionLabel}>最近对话</Text>
                  {conversations.map((item) => (
                    <div key={item.id} className={styles.convRow + " assistant-conv-row " + (item.id === state?.active_id ? styles.convActive : "")}>
                      <Button type="button" size="small" appearance="transparent" className={styles.convMain} disabled={running && item.id !== state?.active_id} onClick={() => void chooseConversation(item.id)}>
                        <span className={styles.convTitle}>{item.title || "新对话"}</span>
                        <Text size={200} className={styles.convTime}>{formatRelativeTime(item.updated)}</Text>
                      </Button>
                      {item.id !== state?.active_id || !running ? <Button className={"assistant-conv-delete " + styles.convDelete} size="small" appearance="subtle" icon={<Dismiss24Regular />} aria-label="删除对话" onClick={(event) => { event.stopPropagation(); removeConversation(item.id); }} /> : null}
                    </div>
                  ))}
                  {allConversations.length > conversations.length ? <Button size="small" appearance="subtle" onClick={() => setExpanded(true)}>显示更多</Button> : null}
                  {!conversations.length ? <Text size={200} style={{ color: tokens.colorNeutralForeground3, padding: "4px 10px 4px 14px" }}>还没有对话</Text> : null}
                </div>
              ) : null}
            </div>
          ))}
          {!workspaces.length ? <Text size={200} style={{ color: tokens.colorNeutralForeground3, padding: "4px 10px" }}>先添加一个工作区</Text> : null}
        </div>
      </aside>

      <main className={mergeClasses(styles.main, sideHidden && styles.mainCollapsed)}>
        <header className={styles.topbar}>
          <Button className={styles.sideToggle} size="small" appearance="subtle" icon={sideHidden ? <ChevronRight20Regular /> : <ChevronLeft20Regular />} onClick={toggleSidebar} aria-label={sideHidden ? "展开工作区侧栏" : "收起工作区侧栏"} title={sideHidden ? "展开工作区侧栏" : "收起工作区侧栏"} />
          <div className={styles.topbarTitle}>
            <Text size={400} weight="semibold" title={conversation?.title || activeWorkspace?.name || "智能助手"} style={{ overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" }}>{conversation?.title || activeWorkspace?.name || "智能助手"}</Text>
            <Text size={200} className={styles.workspacePath} title={activeWorkspace?.path || "未选择工作区"}>{activeWorkspace?.path || "未选择工作区"}</Text>
          </div>
          <div className={styles.topbarActions}>
            {configuredBadge}
            <Button size="small" appearance="subtle" icon={<ArrowClockwise24Regular />} onClick={() => void refresh(true)} aria-label="刷新" />
            <Button size="small" appearance="subtle" icon={<Settings24Regular />} onClick={() => openSettings()} aria-label="助手设置" />
          </div>
        </header>

        <div className={styles.scroll} ref={scroller}>
          <div className={styles.thread}>
          {loading ? <Spinner label="加载助手状态" /> : !configured && !messages.length ? (
            <div className={styles.empty}>
              <span className={styles.welcomeIcon}><Bot24Regular style={{ fontSize: 28 }} /></span>
              <Text size={500} weight="semibold">{activeWorkspace ? "配置助手后开始工作" : "先添加一个工作区"}</Text>
              <Text className={styles.hint}>{activeWorkspace ? "连接模型或登录 DeepSeek 网页版" : "选择助手可以访问的本地项目目录"}</Text>
              <Button appearance="primary" onClick={() => activeWorkspace ? openSettings() : setWorkspaceOpen(true)}>{activeWorkspace ? "配置助手" : "添加工作区"}</Button>
            </div>
          ) : !messages.length ? (
            <div className={styles.empty}>
              <span className={styles.welcomeIcon}><Bot24Regular style={{ fontSize: 28 }} /></span>
              <Text weight="semibold" size={500}>今天想处理什么？</Text>
              <Text className={styles.hint}>描述任务，助手会在需要时请求确认</Text>
              <div className={styles.examples}>{EXAMPLES.map((text) => <Button className={styles.example} key={text} size="small" appearance="outline" onClick={() => setDraft(text)}>{text}</Button>)}</div>
            </div>
          ) : messages.map((message) => {
            if (message.role === "user") return (
              <div key={message.id} className={styles.userRow}>
                <div className={styles.meta}><Text size={200}>{new Date(message.created).toLocaleTimeString("zh-CN", { hour: "2-digit", minute: "2-digit" })}</Text></div>
                <div className={styles.user}>{message.content}</div>
              </div>
            );
            if (message.role === "notice") return <div key={message.id} className={message.error ? styles.notice + " " + styles.noticeError : styles.notice}><Warning24Regular style={{ fontSize: 15, flexShrink: 0 }} /><span>{message.content}</span></div>;
            if (message.role === "tool") return (
              <details key={message.id} className={styles.tool} open={Boolean(message.error)}>
                <summary className={styles.toolSummary}><Text weight="semibold">{message.name || "工具结果"}</Text><Badge size="small" appearance="tint" color={message.error ? "danger" : "success"}>{message.error ? "失败" : "完成"}</Badge><Text size={200} style={{ marginLeft: "auto", color: tokens.colorNeutralForeground3 }}>查看结果</Text></summary>
                <div className={styles.toolContent}><pre className={styles.pre}>{message.content || ""}</pre></div>
              </details>
            );
            return (
              <div key={message.id} className={styles.assistant}>
                <div className={styles.assistantMeta}><span className={styles.assistantMark}><Bot24Regular /></span><Text weight="semibold">助手</Text><Text size={200} style={{ color: tokens.colorNeutralForeground3 }}>{new Date(message.created).toLocaleTimeString("zh-CN", { hour: "2-digit", minute: "2-digit" })}</Text>{message.reasoning ? <Badge size="small" appearance="tint">已推理</Badge> : null}</div>
                {message.content ? <div className={styles.bubble} dangerouslySetInnerHTML={{ __html: renderAssistantMarkdown(message.content) }} /> : null}
                {message.reasoning ? <details className={styles.reasoning}><summary className={styles.reasoningSummary}>查看思考过程</summary><div className={styles.reasoningBody} dangerouslySetInnerHTML={{ __html: renderAssistantMarkdown(message.reasoning) }} /></details> : null}
                {(message.tool_calls || []).map((call) => (
                  <details key={call.id} className={styles.tool}>
                    <summary className={styles.toolSummary}><Text weight="semibold">{call.name}</Text><Text size={200} style={{ marginLeft: "auto", color: tokens.colorNeutralForeground3 }}>查看调用</Text></summary>
                    <div className={styles.toolContent}><pre className={styles.pre}>{call.arguments}</pre></div>
                  </details>
                ))}
              </div>
            );
          })}
          {approval ? (
            <div className={styles.approval}>
              <div style={{ display: "flex", alignItems: "center", gap: 6 }}><Warning24Regular /><Text weight="semibold">需要确认：{approval.tool}</Text><Badge size="small" appearance="tint" color={approval.risk === "high" ? "danger" : "warning"}>{approval.risk}</Badge></div>
              <Text size={200}>{approval.summary}</Text>
              {approval.reason ? <Text size={200} className={styles.hint}>{approval.reason}</Text> : null}
              <pre className={styles.pre}>{approval.arguments}</pre>
              <div style={{ display: "flex", gap: 6, flexWrap: "wrap" }}>
                <Button size="small" appearance="primary" icon={<Checkmark24Regular />} onClick={() => void decide(true, false)}>允许一次</Button>
                <Button size="small" appearance="outline" onClick={() => void decide(true, true)}>本次运行都允许</Button>
                <Button size="small" appearance="secondary" icon={<Dismiss24Regular />} onClick={() => void decide(false)}>拒绝</Button>
              </div>
            </div>
          ) : null}
          {state?.run.running ? <div className={styles.runStatus}><Spinner size="tiny" /><Text>{state.run.phase || "处理中"}</Text><Text size={200}>{state.run.step}/{state.run.max_steps}</Text></div> : null}
          </div>
        </div>

        <div className={styles.composer}>
          <div className={styles.composerCard}>
            {error ? <div style={{ display: "flex", gap: 8, alignItems: "center" }}><MessageBar intent="error" style={{ flex: 1 }}>{error}</MessageBar><Button size="small" appearance="transparent" onClick={() => setError("")}>关闭</Button></div> : null}
            <div className={styles.composerRow}>
              <Textarea className={styles.composerInput} resize="vertical" rows={3} value={draft} placeholder={running ? "助手正在处理…" : "给智能助手发送消息…"} onChange={(_, data) => setDraft(data.value)}
                onKeyDown={(event) => { if (event.key === "Enter" && !event.shiftKey && !event.nativeEvent.isComposing) { event.preventDefault(); void send(); } }} />
            </div>
            <div className={styles.composerFooter}>
              <Text size={200} className={styles.footerHint}>{activeWorkspace?.name || "选择工作区"}{state?.config.model ? " · " + state.config.model : ""}</Text>
              <div style={{ display: "flex", alignItems: "center", gap: 6 }}>
                {running ? <Button size="small" appearance="outline" icon={<Stop24Regular />} onClick={() => void stop()}>停止</Button> : null}
                <Button size="small" appearance="primary" icon={<Send24Regular />} disabled={!draft.trim() || busy || running} onClick={() => void send()}>发送</Button>
              </div>
            </div>
          </div>
        </div>
      </main>

      <AppDialog
        open={workspaceOpen}
        onClose={() => setWorkspaceOpen(false)}
        title="新建工作区"
        size="small"
        footer={<>
          <Button appearance="secondary" onClick={() => setWorkspaceOpen(false)}>取消</Button>
          <Button appearance="primary" disabled={workspaceSaving} onClick={() => void createWorkspace()}>{workspaceSaving ? "创建中…" : "创建"}</Button>
        </>}
      >
        <Field label="名称"><Input value={workspaceName} placeholder="例如 GeneralStore" onChange={(_, data) => setWorkspaceName(data.value)} /></Field>
        <Field label="本地目录">
          <div style={{ display: "flex", gap: 6 }}>
            <Input style={{ flex: 1 }} value={workspacePath} placeholder="D:\code\GeneralStore" onChange={(_, data) => setWorkspacePath(data.value)} />
            <Button onClick={() => void pickPath()}>选择…</Button>
          </div>
        </Field>
      </AppDialog>

      <AppDialog
        open={settingsOpen}
        onClose={() => setSettingsOpen(false)}
        title="智能助手设置"
        size="large"
        footer={<>
          <Button appearance="secondary" onClick={() => setSettingsOpen(false)}>取消</Button>
          <Button appearance="primary" disabled={saving || !config} onClick={() => void saveSettings()}>{saving ? "保存中…" : "保存"}</Button>
        </>}
      >
        <TabList selectedValue={settingsTab} onTabSelect={(_, data) => setSettingsTab(data.value as typeof settingsTab)}>
          <Tab value="model">模型</Tab><Tab value="safety">安全</Tab><Tab value="tools">工具与技能</Tab>
        </TabList>
        {!config ? null : settingsTab === "model" ? (
          <div className={styles.settings}>
            <Field label="对话通道"><Select value={config.mode} onChange={(event) => setConfig({ ...config, mode: event.target.value as api.AssistantMode })}><option value="web">网页版会话（需登录 DeepSeek）</option><option value="api">API 接口（需 API Key）</option></Select></Field>
            {config.mode === "web" ? (
              <div className={styles.web}>
                <div style={{ display: "flex", alignItems: "center", gap: 6 }}><Badge appearance="tint" color={state?.web.ready ? "success" : "warning"}>{state?.web.ready ? "网页版已登录" : "等待登录"}</Badge>{state?.web.browser ? <Text size={200}>{state.web.browser}</Text> : null}</div>
                <Text size={200}>{(state?.web.message || "打开登录窗口并登录 DeepSeek，再检查状态").replace(/[。]+$/u, "")}</Text>
                {state?.web.thread_title || state?.web.thread_id ? <Text size={200}>当前网页对话：{state.web.thread_title || ("#" + (state.web.thread_id || "").slice(0, 8))}{state.web.page_state ? " · " + state.web.page_state : ""}</Text> : null}
                <div style={{ display: "flex", gap: 6 }}><Button size="small" appearance="outline" disabled={webBusy} onClick={() => void openWeb()}>{webBusy ? "处理中…" : "打开登录窗口"}</Button><Button size="small" appearance="subtle" disabled={webBusy} onClick={() => void checkWeb()}>检查状态</Button></div>
                {testText ? <Text size={200}>{testText}</Text> : null}
                <div className={styles.grid2}>
                  <Field label="最小间隔（秒）"><Input type="number" value={String(config.web_min_delay_seconds)} onChange={(_, data) => setConfig({ ...config, web_min_delay_seconds: Number(data.value) })} /></Field>
                  <Field label="最大间隔（秒）"><Input type="number" value={String(config.web_max_delay_seconds)} onChange={(_, data) => setConfig({ ...config, web_max_delay_seconds: Number(data.value) })} /></Field>
                  <Field label="每小时上限"><Input type="number" value={String(config.web_hourly_limit)} onChange={(_, data) => setConfig({ ...config, web_hourly_limit: Number(data.value) })} /></Field>
                  <Field label="每天上限"><Input type="number" value={String(config.web_daily_limit)} onChange={(_, data) => setConfig({ ...config, web_daily_limit: Number(data.value) })} /></Field>
                  <Field label="自动交接（轮）"><Input type="number" value={String(config.web_auto_handoff_turns)} onChange={(_, data) => setConfig({ ...config, web_auto_handoff_turns: Number(data.value) })} /></Field>
                  <Field label="附件阈值（字符）"><Input type="number" value={String(config.web_long_output_runes)} onChange={(_, data) => setConfig({ ...config, web_long_output_runes: Number(data.value) })} /></Field>
                </div>
              </div>
            ) : (
              <>
                <Field label="接口地址"><Input value={config.endpoint} placeholder="https://api.deepseek.com" onChange={(_, data) => setConfig({ ...config, endpoint: data.value })} /></Field>
                <Field label="模型"><Input value={config.model} placeholder="deepseek-chat" onChange={(_, data) => setConfig({ ...config, model: data.value })} /></Field>
                <Field label="API Key" hint={state?.config.has_key ? "已保存（" + state.config.key_hint + "）" : "sk-…"}><Input type="password" value={apiKey} placeholder={state?.config.has_key ? "留空不修改" : "sk-…"} onChange={(_, data) => setApiKey(data.value)} /></Field>
                {state?.config.has_key ? <Button size="small" appearance="subtle" style={{ justifySelf: "start" }} onClick={() => setClearKey(!clearKey)}>{clearKey ? "将清除已保存的 Key（点击撤销）" : "清除已保存的 Key"}</Button> : null}
              </>
            )}
            <Field label="单次回复上限（token）"><Input type="number" value={String(config.max_tokens)} onChange={(_, data) => setConfig({ ...config, max_tokens: Number(data.value) })} /></Field>
            {config.mode === "api" ? <div style={{ display: "flex", gap: 8, alignItems: "center", flexWrap: "wrap" }}><Button size="small" appearance="outline" disabled={testing} onClick={() => void testConnection()}>{testing ? "检查中…" : "测试连接"}</Button>{testText ? <Text size={200}>{testText}</Text> : null}</div> : null}
          </div>
        ) : settingsTab === "safety" ? (
          <div className={styles.settings}>
            <Field label="审批模式"><Select value={config.approval_mode} onChange={(event) => setConfig({ ...config, approval_mode: event.target.value as api.AssistantConfig["approval_mode"] })}><option value="ask">逐次确认（推荐）</option><option value="readonly">只读模式</option><option value="auto">自动执行（高风险仍需确认）</option></Select></Field>
            <Switch checked={config.allow_network} label="允许读取公网网页（每次仍需确认）" onChange={(_, data) => setConfig({ ...config, allow_network: data.checked })} />
            <Switch checked={config.allow_dangerous} label="允许高风险命令（删除、覆盖等）" onChange={(_, data) => setConfig({ ...config, allow_dangerous: data.checked })} />
            <div className={styles.grid2}>
              <Field label="最大步数"><Input type="number" value={String(config.max_steps)} onChange={(_, data) => setConfig({ ...config, max_steps: Number(data.value) })} /></Field>
              <Field label="上下文上限（token）"><Input type="number" value={String(config.context_tokens)} onChange={(_, data) => setConfig({ ...config, context_tokens: Number(data.value) })} /></Field>
              <Field label="命令超时（秒）"><Input type="number" value={String(config.command_timeout)} onChange={(_, data) => setConfig({ ...config, command_timeout: Number(data.value) })} /></Field>
              <Field label="工具输出上限（字符）"><Input type="number" value={String(config.max_output)} onChange={(_, data) => setConfig({ ...config, max_output: Number(data.value) })} /></Field>
              <Field label="温度"><Input type="number" value={String(config.temperature)} onChange={(_, data) => setConfig({ ...config, temperature: Number(data.value) })} /></Field>
            </div>
            <Field label="系统提示词"><Textarea rows={4} value={config.system_prompt} onChange={(_, data) => setConfig({ ...config, system_prompt: data.value })} /></Field>
          </div>
        ) : (
          <div className={styles.settings}>
            <Text weight="semibold">可用根目录</Text>
            {(state?.roots || []).map((root) => <Text key={root.path} size={200} className={styles.tool}>{root.name} · {root.path}</Text>)}
            <Text weight="semibold">技能</Text>
            {(state?.skills || []).length ? (state?.skills || []).map((skill) => <Text key={skill.name} size={200}>{skill.name} · {skill.description}</Text>) : <Text size={200} className={styles.hint}>没有加载技能</Text>}
            <Text weight="semibold">工具</Text>
            <div style={{ display: "grid", gap: 4 }}>{(state?.tools || []).map((tool) => <div key={tool.name} className={styles.tool}><div style={{ display: "flex", gap: 6, alignItems: "center" }}><Text weight="semibold">{tool.name}</Text><Badge size="small" appearance="tint" color={tool.risk === "high" ? "danger" : tool.risk === "medium" ? "warning" : "subtle"}>{tool.risk === "high" ? "高风险" : tool.risk === "medium" ? "中风险" : "低风险"}</Badge></div><Text size={200}>{tool.description}</Text></div>)}</div>
          </div>
        )}
      </AppDialog>
    </div>
  );
}
