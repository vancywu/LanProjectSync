import { useCallback, useEffect, useRef, useState } from "react";
import type { FormEvent } from "react";
import Markdown from "react-markdown";
import { ArrowDownload24Regular, Attach24Regular, Send24Regular, Stop24Regular } from "@fluentui/react-icons";
import { assistantCommand, assistantState, onAssistantChanged } from "@/api";
import type { AssistantCommand, AssistantFile, AssistantView } from "@/api";
import { copyText } from "@/lib/clipboard";
import { useAppSelector } from "@/app/state";
import PageShell from "@/app/PageShell";
import Panel from "@/ui/Panel";
import "./AssistantWorkbench.css";
import {
  Button, Checkbox, Field, Input, MessageBar, MessageBarBody, Select, Spinner, Text,
  makeStyles, tokens,
} from "@/ui/fluent";

const useStyles = makeStyles({
  canvas: { maxWidth: "1020px" },
  form: { display: "grid", gap: "12px", maxWidth: "460px" },
  row: { display: "flex", alignItems: "center", flexWrap: "wrap", gap: "8px" },
  chat: { display: "grid", gap: "12px", minWidth: 0 },
  detail: {
    whiteSpace: "pre-wrap", overflowWrap: "anywhere", maxHeight: "160px", overflowY: "auto",
    color: tokens.colorNeutralForeground2,
  },
  hint: { color: tokens.colorNeutralForeground3 },
});

function errorText(error: unknown): string {
  return error instanceof Error ? error.message : String(error);
}

const effortLabels: Record<string, string> = { none: "关闭", minimal: "最低", low: "低", medium: "中", high: "高", xhigh: "很高", max: "最高" };

function AssistantReply({ text }: { text: string }) {
  const content = text.replace(/^[\s\u200b]+/, "");
  const hasThought = content.startsWith("<think>");
  const end = hasThought ? content.indexOf("</think>") : -1;
  const answer = !hasThought ? text : end < 0 ? "" : content.slice(end + 8).trimStart();
  return <>
    {hasThought ? <details className="assistant-thought"><summary>思考过程</summary>{content.slice(7, end < 0 ? undefined : end)}</details> : null}
    <div className="assistant-markdown"><Markdown skipHtml components={{ img: ({ alt }) => <span>{alt}</span> }}>{answer || (hasThought ? "" : "…")}</Markdown></div>
  </>;
}

function encodeFile(file: File): Promise<AssistantFile> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => resolve({ name: file.name, data: String(reader.result) });
    reader.onerror = () => reject(new Error(`无法读取附件 ${file.name}`));
    reader.readAsDataURL(file);
  });
}

export default function AssistantPage() {
  const styles = useStyles();
  const projects = useAppSelector((state) => state.projects);
  const [view, setView] = useState<AssistantView>();
  const [error, setError] = useState("");
  const [pending, setPending] = useState(false);
  const [account, setAccount] = useState("");
  const [password, setPassword] = useState("");
  const [proxy, setProxy] = useState("");
  const [agree, setAgree] = useState(false);
  const [model, setModel] = useState("");
  const [project, setProject] = useState("");
  const [draft, setDraft] = useState("");
  const [effort, setEffort] = useState("");
  const [thinking, setThinking] = useState(true);
  const [files, setFiles] = useState<File[]>([]);
  const [dragging, setDragging] = useState(false);
  const [encoding, setEncoding] = useState(false);
  const inputFiles = useRef<HTMLInputElement>(null);
  const followTail = useRef(true);
  const sequence = useRef(0);
  const transcript = useRef<HTMLDivElement>(null);

  const reload = useCallback(async () => {
    const call = ++sequence.current;
    try {
      const state = await assistantState();
      if (call === sequence.current) setView(state);
    } catch (e) {
      if (call === sequence.current) setError(errorText(e));
    }
  }, []);

  useEffect(() => {
    const unsubscribe = onAssistantChanged(() => void reload());
    void reload();
    return () => { unsubscribe(); sequence.current++; };
  }, [reload]);

  useEffect(() => {
    const scrolling = transcript.current;
    if (scrolling && followTail.current) {
      scrolling.scrollTop = scrolling.scrollHeight;
    }
  }, [view?.messages]);

  async function command(input: AssistantCommand) {
    setPending(true);
    setError("");
    try {
      await assistantCommand(input);
      await reload();
      return true;
    } catch (e) {
      setError(errorText(e));
      return false;
    } finally {
      setPending(false);
    }
  }

  function signIn(event: FormEvent) {
    event.preventDefault();
    void command({ action: "login", account, password, proxy, agree });
    setPassword("");
  }

  async function changeConversation(action: Extract<AssistantCommand, { action: "open" | "resume" }>) {
    if (!await command(action)) return;
    followTail.current = true;
    setDraft("");
    setFiles([]);
    setEffort("");
    setThinking(true);
    if (action.action === "resume") setModel("");
  }

  async function send(event?: FormEvent) {
    event?.preventDefault();
    if (busy || canSwitch || needsRuntime || !selectedModel || (!draft.trim() && !files.length)) return;
    setEncoding(true);
    try {
      const attachments = await Promise.all(files.map(encodeFile));
      if (!view?.model && !await command({ action: "open", model: selectedModel, project })) return;
      followTail.current = true;
      if (await command({ action: "send", text: draft,
        ...(activeEffort ? { reasoningEffort: activeEffort, thinking: activeEffort !== "none" } : capabilities?.thinking ? { thinking } : {}),
        ...(attachments.length ? { files: attachments } : {}),
      })) {
        setDraft("");
        setFiles([]);
      }
    } catch (e) {
      setError(errorText(e));
    } finally {
      setEncoding(false);
    }
  }

  const busy = pending || encoding || !!view?.operation;
  const modelList = view?.models || [];
  const selectedModel = modelList.some((item) => item.value === model) ? model : view?.model || view?.defaultModel || "";
  const canSwitch = !!view?.model && !!selectedModel && view.model !== selectedModel;
  const needsRuntime = !view?.model && !!project && (!view?.runtime.installed || !view.runtime.node);
  const capabilities = modelList.find((item) => item.value === selectedModel)?.attr?.capabilities;
  const efforts = capabilities?.reasoningEfforts || [];
  const activeEffort = efforts.includes(effort) ? effort : efforts.find((value) => value === capabilities?.defaultReasoningEffort) || efforts[0];
  const acceptsFiles = capabilities?.anyFile || capabilities?.imageInput;
  function addFiles(incoming: FileList | readonly File[]) {
    if (busy || !incoming.length) return;
    const next = [...files, ...Array.from(incoming)];
    if (!acceptsFiles || next.some((file) => !capabilities?.anyFile && !file.type.startsWith("image/"))) {
      setError(acceptsFiles ? "当前模型仅支持图片附件" : "当前模型不支持附件");
      return;
    }
    if (next.length > 5 || next.reduce((size, file) => size + file.size, 0) > 8 * 1024 * 1024 || next.some((file) => !file.size)) {
      setError("每条消息可添加最多 5 个非空文件，合计不超过 8 MiB");
      return;
    }
    setError("");
    setFiles(next);
  }
  const operations = { send: "正在生成…", model: "正在切换模型…" };
  const status = view?.approval ? "等待操作确认" : view?.status ||
    (view?.operation === "send" || view?.operation === "model" ? operations[view.operation] : "");

  if (view?.signedIn) return (
    <section className="assistant-workbench" aria-label="AI 工作台"
      onDragOver={(event) => { if (event.dataTransfer.types.includes("Files")) { event.preventDefault(); setDragging(true); } }}
      onDragLeave={(event) => { if (!(event.relatedTarget instanceof Node) || !event.currentTarget.contains(event.relatedTarget)) setDragging(false); }}
      onDrop={(event) => { event.preventDefault(); setDragging(false); addFiles(event.dataTransfer.files); }}>
      <aside className="assistant-sidebar">
        <h1>AI 工作台</h1>
        <Button appearance="subtle" disabled={busy || !selectedModel || (!!project && !view.runtime.installed)}
          onClick={() => void changeConversation({ action: "open", model: selectedModel, project })}>新对话</Button>
        <Field label="工作范围">
          <Select value={project} disabled={busy} onChange={(_, data) => setProject(data.value)}>
            <option value="">网页对话</option>
            {projects.map((item) => <option key={item.id} value={item.id}>项目助手 · {item.name}</option>)}
          </Select>
        </Field>
        {project && !view.runtime.installed ? <Button disabled={busy || !view.runtime.node} icon={<ArrowDownload24Regular />}
          onClick={() => void command({ action: "install" })}>安装 DeepSeek Harness</Button> : null}
        {project && !view.runtime.node ? <Text size={200}>需要 Node.js 24.9 或更新版本。</Text> : null}
        {view.operation === "install" ? <Button onClick={() => void command({ action: "stop" })}>取消安装</Button> : null}
        {view.conversations?.length ? <nav className="assistant-sessions" aria-label="会话">
          {view.conversations.map((item) => <button type="button" key={item.id} title={item.title} disabled={busy}
            aria-current={view.conversationId === item.id ? "true" : undefined}
            onClick={() => { if (view.conversationId !== item.id) void changeConversation({ action: "resume", conversationId: item.id }); }}>{item.title}</button>)}
        </nav> : null}
        <Button className="assistant-logout" appearance="subtle" disabled={busy} onClick={() => void command({ action: "logout" })}>退出网页登录</Button>
      </aside>
      <div className="assistant-conversation" data-empty={view.messages.length === 0}>
        <header className="assistant-conversation-header">
          <strong>{view.project || "网页对话"}</strong>
          {view.model ? <span>当前模型 · {modelList.find((item) => item.value === view.model)?.label || view.model}</span> : null}
        </header>
        {error || view.error ? <MessageBar intent="error"><MessageBarBody>{error || view.error}</MessageBarBody></MessageBar> : null}
        <div className="assistant-transcript" aria-label="对话记录" ref={transcript} onScroll={(event) => {
          const node = event.currentTarget;
          followTail.current = node.scrollHeight - node.clientHeight - node.scrollTop < 80;
        }}>
          <div className="assistant-column">
            {view.messages.map((message, index) => (
              <article className="assistant-message" data-role={message.role} key={index}>
                <div className="assistant-message-body">
                  {message.files?.map((name, i) => <span key={i} className="assistant-file">{name}</span>)}
                  {message.role === "assistant" ? <AssistantReply text={message.text} /> : <div>{message.text}</div>}
                </div>
                {message.text ? <Button appearance="subtle" size="small" onClick={() => void copyText(message.text).catch((e) => setError(errorText(e)))}>复制</Button> : null}
              </article>
            ))}
          </div>
        </div>
        <div className="assistant-composer-area">
          {view.messages.length === 0 ? <h2>开始对话</h2> : null}
          {view.approval ? <Panel title="确认工具操作">
            <Text>{view.approval.tool} · {view.approval.target}</Text>
            {view.approval.detail ? <pre className={styles.detail}>{view.approval.detail}</pre> : null}
            <div className={styles.row}>
              <Button appearance="primary" disabled={pending} onClick={() => view.approval && void command({ action: "approve", approvalId: view.approval.id, allow: true })}>允许一次</Button>
              <Button disabled={pending} onClick={() => view.approval && void command({ action: "approve", approvalId: view.approval.id, allow: false })}>拒绝</Button>
            </div>
          </Panel> : null}
          {status ? <Text role="status" size={200} className={styles.hint}>{status}</Text> : null}
          <form className="assistant-composer" data-dragging={dragging} onSubmit={(event) => void send(event)}>
            {dragging ? <div className="assistant-drop-hint">将文件拖到这里</div> : null}
            {files.length ? <div className="assistant-files">{files.map((file, index) => (
              <span className="assistant-file" key={index}>{file.name}<Button size="small" appearance="subtle" disabled={busy}
                aria-label={`移除 ${file.name}`} onClick={() => setFiles(files.filter((_, i) => i !== index))}>×</Button></span>
            ))}</div> : null}
            <textarea aria-label="消息" value={draft} rows={3} placeholder="发送消息…" disabled={busy}
              onChange={(event) => setDraft(event.currentTarget.value)} onPaste={(event) => {
                if (event.clipboardData.files.length) addFiles(event.clipboardData.files);
              }} onKeyDown={(event) => {
                if (event.key === "Enter" && !event.shiftKey && !event.nativeEvent.isComposing) { event.preventDefault(); void send(); }
              }} />
            <div className="assistant-toolbar">
              <input hidden type="file" ref={inputFiles} multiple accept={capabilities?.anyFile ? undefined : "image/*"}
                onChange={(event) => { if (event.currentTarget.files) addFiles(event.currentTarget.files); event.currentTarget.value = ""; }} />
              <Button appearance="subtle" size="small" type="button" icon={<Attach24Regular />} aria-label="添加附件" disabled={busy || !acceptsFiles}
                title={!acceptsFiles ? "当前模型不支持附件" : "添加附件"} onClick={() => inputFiles.current?.click()} />
              <Select aria-label="网页模型" value={selectedModel} disabled={busy} onChange={(_, data) => { setModel(data.value); setEffort(""); setThinking(true); }}>
                {!modelList.some((item) => item.value === selectedModel) && selectedModel ? <option value={selectedModel}>{selectedModel}</option> : null}
                {modelList.map((item) => <option key={item.value} value={item.value}>{item.label || item.value}</option>)}
              </Select>
              {efforts.length ? <Select aria-label="思考强度" disabled={busy} value={activeEffort} onChange={(_, data) => setEffort(data.value)}>
                {efforts.map((value) => <option key={value} value={value}>{effortLabels[value] || value}</option>)}
              </Select> : capabilities?.thinking ? <Checkbox label="思考" checked={thinking} disabled={busy} onChange={(_, data) => setThinking(data.checked === true)} /> : null}
              {canSwitch ? <Button disabled={busy} onClick={() => void command({ action: "switch-model", model: selectedModel })}>切换当前模型</Button> : null}
              <span className="assistant-toolbar-spacer" />
              {view.operation === "send" ? <Button icon={<Stop24Regular />} type="button" onClick={() => void command({ action: "stop" })}>停止</Button> :
                <Button appearance="primary" type="submit" icon={<Send24Regular />} disabled={busy || canSwitch || needsRuntime || !selectedModel || (!draft.trim() && !files.length)}>发送</Button>}
            </div>
          </form>
        </div>
      </div>
    </section>
  );

  return (
    <PageShell title="AI 工作台" subtitle="太极AI 网页对话" className={styles.canvas}>
      {error || view?.error ? <MessageBar intent="error"><MessageBarBody>{error || view?.error}</MessageBarBody></MessageBar> : null}
      {!view && !error ? <Spinner label="正在打开工作台…" /> : null}
      {view && !view.signedIn ? (
        <Panel title="登录太极AI">
          <form className={styles.form} onSubmit={signIn} autoComplete="off">
            <Field label="网页账号" required>
              <Input value={account} disabled={busy} onChange={(_, data) => setAccount(data.value)} />
            </Field>
            <Field label="网页密码" required>
              <Input type="password" value={password} disabled={busy} onChange={(_, data) => setPassword(data.value)} />
            </Field>
            <Checkbox label="我已阅读并同意太极AI 网页的用户协议和隐私政策" checked={agree} disabled={busy}
              onChange={(_, data) => setAgree(data.checked === true)} />
            <details>
              <summary>网络设置</summary>
              <Field label="HTTP 代理地址" hint="可选，留空时使用应用的网络环境">
                <Input value={proxy} placeholder="http://127.0.0.1:端口" disabled={busy} onChange={(_, data) => setProxy(data.value)} />
              </Field>
            </details>
            <div className={styles.row}>
              <Button type="submit" appearance="primary" disabled={busy || !account.trim() || !password || !agree}>
                {view.operation === "login" ? "正在登录…" : "登录网页账号"}
              </Button>
              {view.operation === "login" ? <Button onClick={() => void command({ action: "stop" })}>取消</Button> : null}
            </div>
          </form>
        </Panel>
      ) : null}
    </PageShell>
  );
}
