import { useEffect, useMemo, useRef, useState } from "react";
import {
  Badge, Button, Card, Dialog, DialogActions, DialogBody, DialogContent, DialogSurface, DialogTitle,
  Field, Input, MessageBar, Select, Spinner, Tab, TabList, Text, Textarea, makeStyles, tokens,
} from "@fluentui/react-components";
import {
  Add24Regular, ArrowClockwise24Regular, Checkmark24Regular, Dismiss24Regular, Folder24Regular,
  Send24Regular, Settings24Regular, Stop24Regular, Warning24Regular,
} from "@fluentui/react-icons";
import * as api from "@/api";
import { useShell } from "@/app/AppProvider";
import { renderAssistantMarkdown } from "@/lib/assistantMarkdown";
import { formatRelativeTime } from "@/lib/format";

const useStyles = makeStyles({
  root: { display: "grid", gridTemplateColumns: "292px minmax(0, 1fr)", height: "100%", minHeight: 0 },
  side: { display: "flex", flexDirection: "column", borderRight: "1px solid " + tokens.colorNeutralStroke2, backgroundColor: tokens.colorNeutralBackground2, minHeight: 0 },
  sideHead: { display: "flex", alignItems: "center", gap: "6px", padding: "14px 14px 10px" },
  sideBody: { flex: 1, overflow: "auto", padding: "0 10px 14px", display: "grid", gap: "2px", alignContent: "start" },
  ws: { display: "flex", alignItems: "center", gap: "6px", padding: "7px 8px", borderRadius: tokens.borderRadiusMedium, cursor: "pointer", color: tokens.colorNeutralForeground2, fontWeight: tokens.fontWeightSemibold, border: "1px solid transparent", backgroundColor: "transparent", textAlign: "left", width: "100%" },
  wsActive: { backgroundColor: tokens.colorNeutralBackground1, border: "1px solid " + tokens.colorNeutralStroke2, color: tokens.colorNeutralForeground1 },
  convRow: { display: "grid", gridTemplateColumns: "minmax(0, 1fr) 24px", alignItems: "center", borderRadius: tokens.borderRadiusMedium, border: "1px solid transparent", color: tokens.colorNeutralForeground2 },
  convActive: { backgroundColor: tokens.colorBrandBackground2, border: "1px solid " + tokens.colorBrandStroke2, color: tokens.colorBrandForeground1 },
  convMain: { display: "grid", gridTemplateColumns: "minmax(0, 1fr) auto", alignItems: "center", gap: "8px", minWidth: 0, padding: "9px 2px 9px 28px", border: 0, background: "transparent", color: "inherit", textAlign: "left", cursor: "pointer", fontWeight: tokens.fontWeightSemibold },
  convTitle: { overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" },
  convTime: { color: tokens.colorNeutralForeground3, whiteSpace: "nowrap" },
  convDelete: { opacity: 0, minWidth: "24px", transitionProperty: "opacity", transitionDuration: tokens.durationFaster },
  main: { display: "flex", flexDirection: "column", minWidth: 0, minHeight: 0 },
  head: { display: "flex", alignItems: "center", gap: "8px", padding: "12px 18px", borderBottom: "1px solid " + tokens.colorNeutralStroke2, flexWrap: "wrap" },
  scroll: { flex: 1, overflow: "auto", padding: "22px 26px", display: "flex", flexDirection: "column", gap: "18px" },
  user: { alignSelf: "flex-end", maxWidth: "76%", backgroundColor: tokens.colorBrandBackground2, borderRadius: tokens.borderRadiusXLarge, padding: "8px 12px", whiteSpace: "pre-wrap", wordBreak: "break-word" },
  assistant: { maxWidth: "88%", display: "grid", gap: "6px" },
  meta: { fontSize: tokens.fontSizeBase200, lineHeight: tokens.lineHeightBase200, color: tokens.colorNeutralForeground3, display: "flex", gap: "8px", alignItems: "center" },
  bubble: { lineHeight: 1.65, fontSize: tokens.fontSizeBase300, wordBreak: "break-word" },
  tool: { border: "1px solid " + tokens.colorNeutralStroke3, borderRadius: tokens.borderRadiusMedium, padding: "10px 12px", backgroundColor: tokens.colorNeutralBackground2, fontSize: tokens.fontSizeBase200, display: "grid", gap: "4px" },
  pre: { margin: 0, whiteSpace: "pre-wrap", wordBreak: "break-word", fontFamily: tokens.fontFamilyMonospace, fontSize: tokens.fontSizeBase200, maxHeight: "220px", overflow: "auto" },
  notice: { display: "flex", gap: "6px", alignItems: "flex-start", color: tokens.colorNeutralForeground3, fontSize: tokens.fontSizeBase200, padding: "6px 10px", border: "1px dashed " + tokens.colorNeutralStroke2, borderRadius: tokens.borderRadiusMedium },
  noticeError: { color: tokens.colorPaletteRedForeground1, border: "1px dashed " + tokens.colorPaletteRedBorder1 },
  composer: { borderTop: "1px solid " + tokens.colorNeutralStroke2, padding: "14px 18px", display: "grid", gap: "10px", backgroundColor: tokens.colorNeutralBackground1 },
  composerRow: { display: "flex", gap: "10px", alignItems: "flex-end" },
  empty: { margin: "auto", maxWidth: "540px", display: "grid", gap: "10px", textAlign: "center", justifyItems: "center", padding: "20px" },
  examples: { display: "flex", flexWrap: "wrap", gap: "6px", justifyContent: "center" },
  approval: { border: "1px solid " + tokens.colorPaletteYellowBorder1, backgroundColor: tokens.colorPaletteYellowBackground1, borderRadius: tokens.borderRadiusMedium, padding: "10px", display: "grid", gap: "6px" },
  settings: { display: "grid", gap: "12px", maxHeight: "60vh", overflow: "auto", paddingRight: "4px" },
  grid2: { display: "grid", gridTemplateColumns: "1fr 1fr", gap: "10px" },
  web: { border: "1px solid " + tokens.colorNeutralStroke3, borderRadius: tokens.borderRadiusMedium, padding: "10px", display: "grid", gap: "6px", backgroundColor: tokens.colorNeutralBackground2 },
  markdown: { display: "grid", gap: "6px" },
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
  const { notify } = useShell();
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
  const [query, setQuery] = useState("");
  const [expanded, setExpanded] = useState(false);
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

  const workspaces = useMemo(() => {
    const list = state?.workspaces || [];
    const needle = query.trim().toLowerCase();
    return needle ? list.filter((workspace) => workspace.name.toLowerCase().includes(needle) || workspace.path.toLowerCase().includes(needle)) : list;
  }, [state?.workspaces, query]);
  const conversations = useMemo(() => {
    const list = (state?.conversations || []).filter((item) => item.workspace_id === state?.active_workspace);
    return expanded ? list : list.slice(0, 12);
  }, [state?.conversations, state?.active_workspace, expanded]);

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
    }, 1200);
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
    if (webMode && !webReady) { openSettings(); notify("请先打开网页登录窗口并登录 DeepSeek", "warning"); return; }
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

  async function removeConversation(id: string) {
    if (running || !window.confirm("删除这段助手对话？删除后无法恢复。")) return;
    try {
      const next = await api.assistantDelete(id);
      setState(next); stateRef.current = next;
      await loadConversation(next.active_id);
    } catch (cause) { setError(String(cause).replace(/^Error: /, "")); }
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

  return (
    <div className={styles.root}>
      <aside className={styles.side}>
        <div className={styles.sideHead}>
          <Text weight="semibold" style={{ flex: 1 }}>智能助手</Text>
          <Button size="small" appearance="subtle" icon={<Settings24Regular />} onClick={() => openSettings()} aria-label="助手设置" />
        </div>
        <div style={{ padding: "0 8px 8px" }}><Input size="small" value={query} placeholder="搜索工作区" onChange={(_, data) => setQuery(data.value)} /></div>
        <div className={styles.sideBody}>
          {workspaces.map((workspace) => (
            <div key={workspace.id}>
              <button type="button" className={workspace.id === state?.active_workspace ? styles.ws + " " + styles.wsActive : styles.ws} disabled={running && workspace.id !== state?.active_workspace} onClick={() => void chooseWorkspace(workspace.id)} title={workspace.path}>
                <Folder24Regular style={{ fontSize: 18 }} /><span style={{ flex: 1, overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" }}>{workspace.name}</span>
              </button>
              {workspace.id === state?.active_workspace ? (
                <div style={{ display: "grid", gap: "2px" }}>
                  {conversations.map((item) => (
                    <div key={item.id} className={"assistant-conv-row " + (item.id === state?.active_id ? styles.convRow + " " + styles.convActive : styles.convRow)}>
                      <button type="button" className={styles.convMain} disabled={running && item.id !== state?.active_id} onClick={() => void chooseConversation(item.id)}>
                        <span className={styles.convTitle}>{item.title || "新对话"}</span>
                        <Text size={200} className={styles.convTime}>{formatRelativeTime(item.updated)}</Text>
                      </button>
                      {item.id !== state?.active_id || !running ? <Button className={"assistant-conv-delete " + styles.convDelete} size="small" appearance="subtle" icon={<Dismiss24Regular />} aria-label="删除对话" onClick={(event) => { event.stopPropagation(); void removeConversation(item.id); }} /> : null}
                    </div>
                  ))}
                  {(state?.conversations || []).filter((item) => item.workspace_id === state?.active_workspace).length > conversations.length ? <Button size="small" appearance="subtle" onClick={() => setExpanded(true)}>展开其余会话</Button> : null}
                  {!conversations.length ? <Text size={200} style={{ color: tokens.colorNeutralForeground3, padding: "4px 8px 4px 26px" }}>这个工作区还没有对话</Text> : null}
                </div>
              ) : null}
            </div>
          ))}
          {!workspaces.length ? <Text size={200} style={{ color: tokens.colorNeutralForeground3, padding: 8 }}>没有匹配的工作区</Text> : null}
          <Button size="small" appearance="subtle" icon={<Add24Regular />} disabled={running} onClick={() => { setWorkspaceName(""); setWorkspacePath(""); setWorkspaceOpen(true); }}>新建工作区</Button>
        </div>
      </aside>

      <main className={styles.main}>
        <div className={styles.head}>
          <Text weight="semibold" size={400}>{activeWorkspace?.name || "智能助手"}</Text>
          <Text size={200} style={{ color: tokens.colorNeutralForeground3, flex: 1, overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" }}>{activeWorkspace?.path || "先创建或选择工作区"}</Text>
          {state ? <Badge appearance="tint" color={webMode ? (webReady ? "success" : "warning") : configured ? "success" : "warning"}>{webMode ? (webReady ? "网页版已登录" : "等待网页登录") : configured ? state.config.model || "已配置" : "未配置模型"}</Badge> : null}
          <Button size="small" appearance="subtle" style={{ flexShrink: 0 }} icon={<ArrowClockwise24Regular />} onClick={() => void refresh(true)} aria-label="刷新" />
          <Button size="small" appearance="subtle" style={{ flexShrink: 0 }} icon={<Add24Regular />} disabled={running} onClick={() => void newConversation()}>新对话</Button>
          <Button size="small" appearance="subtle" style={{ flexShrink: 0 }} icon={<Settings24Regular />} onClick={() => openSettings()}>设置</Button>
        </div>

        <div className={styles.scroll} ref={scroller}>
          {loading ? <Spinner label="加载助手状态" /> : !configured && !messages.length ? (
            <div className={styles.empty}>
              <Text weight="semibold" size={500}>{activeWorkspace ? "配置助手通道" : "先创建一个工作区"}</Text>
              <Text size={200} style={{ color: tokens.colorNeutralForeground3 }}>{activeWorkspace ? "网页版可直接使用 DeepSeek 账号登录；API 模式需要兼容 OpenAI 的接口地址和 Key。" : "工作区决定助手可以读写哪个本地目录。创建后，所有命令和写入都需要你的确认。"}</Text>
              <Button appearance="primary" onClick={() => activeWorkspace ? openSettings() : setWorkspaceOpen(true)}>{activeWorkspace ? "打开设置" : "新建工作区"}</Button>
            </div>
          ) : !messages.length ? (
            <div className={styles.empty}>
              <Text weight="semibold" size={500}>今天想处理什么？</Text>
              <Text size={200} style={{ color: tokens.colorNeutralForeground3 }}>工作区：{activeWorkspace?.path || "未选择"}。助手先读后改，命令与写入会暂停等你确认。</Text>
              <div className={styles.examples}>{EXAMPLES.map((text) => <Button key={text} size="small" appearance="outline" onClick={() => setDraft(text)}>{text}</Button>)}</div>
            </div>
          ) : messages.map((message) => {
            if (message.role === "user") return (
              <div key={message.id} style={{ display: "grid", gap: 2, justifyItems: "end" }}>
                <div className={styles.meta}><Text size={200}>你</Text><Text size={200}>{new Date(message.created).toLocaleTimeString("zh-CN", { hour: "2-digit", minute: "2-digit" })}</Text></div>
                <div className={styles.user}>{message.content}</div>
              </div>
            );
            if (message.role === "notice") return <div key={message.id} className={message.error ? styles.notice + " " + styles.noticeError : styles.notice}><Warning24Regular style={{ fontSize: 15, flexShrink: 0 }} /><span>{message.content}</span></div>;
            if (message.role === "tool") return (
              <div key={message.id} className={styles.tool} style={{ maxWidth: "88%" }}>
                <div className={styles.meta}><Text weight="semibold">{message.name || "工具结果"}</Text><Badge size="small" appearance="tint" color={message.error ? "danger" : "success"}>{message.error ? "失败" : "完成"}</Badge></div>
                <pre className={styles.pre}>{message.content || ""}</pre>
              </div>
            );
            return (
              <div key={message.id} className={styles.assistant}>
                <div className={styles.meta}><Text size={200}>助手</Text><Text size={200}>{new Date(message.created).toLocaleTimeString("zh-CN", { hour: "2-digit", minute: "2-digit" })}</Text>{message.reasoning ? <Badge size="small" appearance="tint">已推理</Badge> : null}</div>
                {message.content ? <div className={styles.bubble} dangerouslySetInnerHTML={{ __html: renderAssistantMarkdown(message.content) }} /> : null}
                {(message.tool_calls || []).map((call) => (
                  <div key={call.id} className={styles.tool}>
                    <Text weight="semibold">{call.name}</Text>
                    <pre className={styles.pre}>{call.arguments}</pre>
                  </div>
                ))}
              </div>
            );
          })}
          {approval ? (
            <div className={styles.approval}>
              <div style={{ display: "flex", alignItems: "center", gap: 6 }}><Warning24Regular /><Text weight="semibold">需要确认：{approval.tool}</Text><Badge size="small" appearance="tint" color={approval.risk === "high" ? "danger" : "warning"}>{approval.risk}</Badge></div>
              <Text size={200}>{approval.summary}</Text>
              {approval.reason ? <Text size={200} style={{ color: tokens.colorNeutralForeground3 }}>{approval.reason}</Text> : null}
              <pre className={styles.pre}>{approval.arguments}</pre>
              <div style={{ display: "flex", gap: 6, flexWrap: "wrap" }}>
                <Button size="small" appearance="primary" icon={<Checkmark24Regular />} onClick={() => void decide(true, false)}>允许一次</Button>
                <Button size="small" appearance="outline" onClick={() => void decide(true, true)}>本次运行都允许</Button>
                <Button size="small" appearance="secondary" icon={<Dismiss24Regular />} onClick={() => void decide(false)}>拒绝</Button>
              </div>
            </div>
          ) : null}
          {state?.run.running ? <Text size={200} style={{ color: tokens.colorNeutralForeground3 }}>{state.run.phase || "处理中"} · 第 {state.run.step}/{state.run.max_steps} 步</Text> : null}
        </div>

        <div className={styles.composer}>
          {error ? <div style={{ display: "flex", gap: 8, alignItems: "center" }}><MessageBar intent="error" style={{ flex: 1 }}>{error}</MessageBar><Button size="small" appearance="transparent" onClick={() => setError("")}>关闭</Button></div> : null}
          {webMode && !webReady ? <div style={{ display: "flex", gap: 8, alignItems: "center" }}><MessageBar intent="warning" style={{ flex: 1 }}>网页版尚未登录。登录 DeepSeek 后即可发送消息。</MessageBar><Button size="small" onClick={() => void openWeb()}>{webBusy ? "处理中…" : "打开登录窗口"}</Button></div> : null}
          <div className={styles.composerRow}>
            <Textarea style={{ flex: 1 }} resize="vertical" rows={3} value={draft} placeholder={running ? "助手正在处理…" : "描述要完成的任务，Enter 发送，Shift+Enter 换行"} onChange={(_, data) => setDraft(data.value)}
              onKeyDown={(event) => { if (event.key === "Enter" && !event.shiftKey && !event.nativeEvent.isComposing) { event.preventDefault(); void send(); } }} />
            <div style={{ display: "grid", gap: 4 }}>
              <Button appearance="primary" icon={<Send24Regular />} disabled={!draft.trim() || busy || running} onClick={() => void send()}>发送</Button>
              {running ? <Button appearance="outline" icon={<Stop24Regular />} onClick={() => void stop()}>停止</Button> : null}
            </div>
          </div>
          <Text size={200} style={{ color: tokens.colorNeutralForeground3 }}>助手会读取工作区文件并调用工具；写入、删除和命令默认需要确认。检查结果后再点击允许。</Text>
        </div>
      </main>

      <Dialog open={workspaceOpen} onOpenChange={(_, data) => setWorkspaceOpen(data.open)}>
        <DialogSurface style={{ maxWidth: 520 }}>
          <DialogBody>
            <DialogTitle>新建工作区</DialogTitle>
            <DialogContent>
              <div style={{ display: "grid", gap: 10 }}>
                <Field label="名称"><Input value={workspaceName} placeholder="例如 LanProjectSync" onChange={(_, data) => setWorkspaceName(data.value)} /></Field>
                <Field label="本地目录"><div style={{ display: "flex", gap: 6 }}><Input style={{ flex: 1 }} value={workspacePath} placeholder="D:\code\LanProjectSync" onChange={(_, data) => setWorkspacePath(data.value)} /><Button onClick={() => void pickPath()}>选择…</Button></div></Field>
                <Text size={200} style={{ color: tokens.colorNeutralForeground3 }}>助手只能访问该目录及其子目录。路径保存在本机，不会上传。</Text>
              </div>
            </DialogContent>
            <DialogActions><Button appearance="secondary" onClick={() => setWorkspaceOpen(false)}>取消</Button><Button appearance="primary" disabled={workspaceSaving} onClick={() => void createWorkspace()}>{workspaceSaving ? "创建中…" : "创建"}</Button></DialogActions>
          </DialogBody>
        </DialogSurface>
      </Dialog>

      <Dialog open={settingsOpen} onOpenChange={(_, data) => setSettingsOpen(data.open)}>
        <DialogSurface style={{ maxWidth: 680 }}>
          <DialogBody>
            <DialogTitle>智能助手设置</DialogTitle>
            <DialogContent>
              <TabList selectedValue={settingsTab} onTabSelect={(_, data) => setSettingsTab(data.value as typeof settingsTab)} style={{ marginBottom: 10 }}>
                <Tab value="model">模型</Tab><Tab value="safety">安全</Tab><Tab value="tools">工具与技能</Tab>
              </TabList>
              {!config ? null : settingsTab === "model" ? (
                <div className={styles.settings}>
                  <Field label="对话通道"><Select value={config.mode} onChange={(event) => setConfig({ ...config, mode: event.target.value as api.AssistantMode })}><option value="web">网页版会话（默认，需登录 DeepSeek）</option><option value="api">API 接口（需 API Key）</option></Select></Field>
                  {config.mode === "web" ? (
                    <div className={styles.web}>
                      <div style={{ display: "flex", alignItems: "center", gap: 6 }}><Badge appearance="tint" color={state?.web.ready ? "success" : "warning"}>{state?.web.ready ? "网页版已登录" : "等待登录"}</Badge>{state?.web.browser ? <Text size={200}>{state.web.browser}</Text> : null}</div>
                      <Text size={200}>{state?.web.message || "点击“打开登录窗口”，在弹出的浏览器中登录 DeepSeek，然后回到这里检查状态。"}</Text>
                      {state?.web.thread_title || state?.web.thread_id ? <Text size={200}>当前网页对话：{state.web.thread_title || ("#" + (state.web.thread_id || "").slice(0, 8))}{state.web.page_state ? " · " + state.web.page_state : ""}</Text> : null}
                      <div style={{ display: "flex", gap: 6 }}><Button size="small" appearance="outline" disabled={webBusy} onClick={() => void openWeb()}>{webBusy ? "处理中…" : "打开登录窗口"}</Button><Button size="small" appearance="subtle" disabled={webBusy} onClick={() => void checkWeb()}>检查状态</Button></div>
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
                      <Field label="API Key" hint={state?.config.has_key ? "已保存（" + state.config.key_hint + "），留空不修改" : "sk-…"}><Input type="password" value={apiKey} placeholder={state?.config.has_key ? "已保存，留空不修改" : "sk-…"} onChange={(_, data) => setApiKey(data.value)} /></Field>
                      {state?.config.has_key ? <Button size="small" appearance="subtle" onClick={() => setClearKey(!clearKey)}>{clearKey ? "将清除已保存的 Key（点击撤销）" : "清除已保存的 Key"}</Button> : null}
                    </>
                  )}
                  <Field label="单次回复上限（token）"><Input type="number" value={String(config.max_tokens)} onChange={(_, data) => setConfig({ ...config, max_tokens: Number(data.value) })} /></Field>
                  <div style={{ display: "flex", gap: 8, alignItems: "center", flexWrap: "wrap" }}><Button size="small" appearance="outline" disabled={testing || webBusy} onClick={() => void testConnection()}>{testing ? "检查中…" : config.mode === "web" ? "打开 / 检查网页" : "测试连接"}</Button>{testText ? <Text size={200}>{testText}</Text> : null}</div>
                </div>
              ) : settingsTab === "safety" ? (
                <div className={styles.settings}>
                  <Field label="审批模式"><Select value={config.approval_mode} onChange={(event) => setConfig({ ...config, approval_mode: event.target.value as api.AssistantConfig["approval_mode"] })}><option value="ask">逐次确认（推荐）</option><option value="readonly">只读模式</option><option value="auto">自动执行（高风险命令仍需确认）</option></Select></Field>
                  <SwitchRow label="允许读取公网网页（每次仍需确认）" checked={config.allow_network} onChange={(value) => setConfig({ ...config, allow_network: value })} />
                  <SwitchRow label="允许高风险命令（删除、覆盖等）" checked={config.allow_dangerous} onChange={(value) => setConfig({ ...config, allow_dangerous: value })} />
                  <div className={styles.grid2}>
                    <Field label="最大步数"><Input type="number" value={String(config.max_steps)} onChange={(_, data) => setConfig({ ...config, max_steps: Number(data.value) })} /></Field>
                    <Field label="上下文字符（token）"><Input type="number" value={String(config.context_tokens)} onChange={(_, data) => setConfig({ ...config, context_tokens: Number(data.value) })} /></Field>
                    <Field label="命令超时（秒）"><Input type="number" value={String(config.command_timeout)} onChange={(_, data) => setConfig({ ...config, command_timeout: Number(data.value) })} /></Field>
                    <Field label="工具输出上限"><Input type="number" value={String(config.max_output)} onChange={(_, data) => setConfig({ ...config, max_output: Number(data.value) })} /></Field>
                    <Field label="温度"><Input type="number" value={String(config.temperature)} onChange={(_, data) => setConfig({ ...config, temperature: Number(data.value) })} /></Field>
                  </div>
                  <Field label="系统提示词"><Textarea rows={4} value={config.system_prompt} onChange={(_, data) => setConfig({ ...config, system_prompt: data.value })} /></Field>
                </div>
              ) : (
                <div className={styles.settings}>
                  <Text weight="semibold">可用根目录</Text>
                  {(state?.roots || []).map((root) => <Text key={root.path} size={200} className={styles.tool}>{root.name} · {root.path}</Text>)}
                  <Text weight="semibold">技能</Text>
                  {(state?.skills || []).length ? (state?.skills || []).map((skill) => <Text key={skill.name} size={200}>{skill.name} · {skill.description}</Text>) : <Text size={200} style={{ color: tokens.colorNeutralForeground3 }}>没有加载技能</Text>}
                  <Text weight="semibold">工具</Text>
                  <div style={{ display: "grid", gap: 4 }}>{(state?.tools || []).map((tool) => <div key={tool.name} className={styles.tool}><div style={{ display: "flex", gap: 6, alignItems: "center" }}><Text weight="semibold">{tool.name}</Text><Badge size="small" appearance="tint" color={tool.risk === "high" ? "danger" : tool.risk === "medium" ? "warning" : "subtle"}>{tool.risk}</Badge></div><Text size={200}>{tool.description}</Text></div>)}</div>
                </div>
              )}
            </DialogContent>
            <DialogActions><Button appearance="secondary" onClick={() => setSettingsOpen(false)}>取消</Button><Button appearance="primary" disabled={saving || !config} onClick={() => void saveSettings()}>{saving ? "保存中…" : "保存"}</Button></DialogActions>
          </DialogBody>
        </DialogSurface>
      </Dialog>
    </div>
  );
}

function SwitchRow({ label, checked, onChange }: { label: string; checked: boolean; onChange: (value: boolean) => void }) {
  const styles = useStyles();
  return (
    <button type="button" className={styles.tool} style={{ display: "flex", justifyContent: "space-between", alignItems: "center", cursor: "pointer", textAlign: "left" }} onClick={() => onChange(!checked)}>
      <Text size={200}>{label}</Text>
      <Badge appearance="tint" color={checked ? "success" : "subtle"}>{checked ? "已允许" : "不允许"}</Badge>
    </button>
  );
}