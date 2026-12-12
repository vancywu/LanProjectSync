import { useCallback, useEffect, useRef, useState } from "react";
import type { FormEvent } from "react";
import { ArrowDownload24Regular, Send24Regular, Stop24Regular } from "@fluentui/react-icons";
import { assistantCommand, assistantState, onAssistantChanged } from "@/api";
import type { AssistantCommand, AssistantView } from "@/api";
import { useAppSelector } from "@/app/state";
import PageShell from "@/app/PageShell";
import Panel from "@/ui/Panel";
import {
  Button, Checkbox, Field, Input, MessageBar, MessageBarBody, Select, Spinner, Text, Textarea,
  makeStyles, mergeClasses, tokens,
} from "@/ui/fluent";

const useStyles = makeStyles({
  canvas: { maxWidth: "1020px" },
  form: { display: "grid", gap: "12px", maxWidth: "460px" },
  controls: {
    display: "grid",
    gridTemplateColumns: "minmax(160px, 1fr) minmax(160px, 1fr) auto",
    alignItems: "end",
    gap: "12px",
    "@media (max-width: 760px)": { gridTemplateColumns: "minmax(0, 1fr)" },
  },
  row: { display: "flex", alignItems: "center", flexWrap: "wrap", gap: "8px" },
  chat: { display: "grid", gap: "12px", minWidth: 0 },
  transcript: {
    minHeight: "200px",
    maxHeight: "min(56vh, 620px)",
    overflowY: "auto",
    display: "flex",
    flexDirection: "column",
    gap: "16px",
    padding: "4px",
  },
  message: { display: "grid", alignSelf: "start", width: "min(100%, 760px)", gap: "4px" },
  user: { alignSelf: "end", width: "min(85%, 690px)" },
  content: {
    whiteSpace: "pre-wrap",
    overflowWrap: "anywhere",
    backgroundColor: tokens.colorNeutralBackground3,
    padding: "11px 14px",
    borderRadius: tokens.borderRadiusLarge,
  },
  detail: {
    whiteSpace: "pre-wrap", overflowWrap: "anywhere", maxHeight: "160px", overflowY: "auto",
    color: tokens.colorNeutralForeground2,
  },
  hint: { color: tokens.colorNeutralForeground3 },
});

function errorText(error: unknown): string {
  return error instanceof Error ? error.message : String(error);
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
    if (scrolling && scrolling.scrollHeight - scrolling.clientHeight - scrolling.scrollTop < 180) {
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

  async function send(event?: FormEvent) {
    event?.preventDefault();
    if (busy || !draft.trim()) return;
    if (await command({ action: "send", text: draft })) setDraft("");
  }

  const busy = pending || !!view?.operation;
  const modelList = view?.models || [];
  const selectedModel = modelList.some((item) => item.value === model) ? model : view?.model || view?.defaultModel || "";
  const canSwitch = !!view?.model && !!selectedModel && view.model !== selectedModel;
  const needsRuntime = !!project && (!view?.runtime.installed || !view.runtime.node);
  const operations = { send: "正在生成…", model: "正在切换模型…" };
  const status = view?.approval ? "等待操作确认" : view?.status ||
    (view?.operation === "send" || view?.operation === "model" ? operations[view.operation] : "");

  return (
    <PageShell title="AI 工作台" subtitle="太极AI 网页对话" className={styles.canvas}
      actions={view?.signedIn ? <Button disabled={busy} onClick={() => void command({ action: "logout" })}>退出网页登录</Button> : null}>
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
      {view?.signedIn ? (
        <>
          <Panel title="对话设置">
            <div className={styles.chat}>
              <div className={styles.controls}>
                <Field label="网页模型">
                  <Select value={selectedModel} disabled={busy} onChange={(_, data) => setModel(data.value)}>
                    {!modelList.some((item) => item.value === selectedModel) && selectedModel
                      ? <option value={selectedModel}>{selectedModel}</option> : null}
                    {modelList.map((item) => <option key={item.value} value={item.value}>{item.label || item.value}</option>)}
                  </Select>
                </Field>
                <Field label="工作范围">
                  <Select value={project} disabled={busy} onChange={(_, data) => setProject(data.value)}>
                    <option value="">网页对话</option>
                    {projects.map((item) => <option key={item.id} value={item.id}>项目助手 · {item.name}</option>)}
                  </Select>
                </Field>
                <div className={styles.row}>
                  {canSwitch ? <Button appearance="primary" disabled={busy}
                    onClick={() => void command({ action: "switch-model", model: selectedModel })}>切换当前模型</Button> : null}
                  <Button appearance={canSwitch ? "secondary" : "primary"} disabled={busy || needsRuntime || !selectedModel}
                    onClick={() => void command({ action: "open", model: selectedModel, project })}>新对话</Button>
                </div>
              </div>
              {needsRuntime ? (
                <div className={styles.row}>
                  {view.runtime.node ? (
                    <Button icon={<ArrowDownload24Regular />} disabled={busy} onClick={() => void command({ action: "install" })}>
                      {view.operation === "install" ? "正在安装…" : "安装 DeepSeek Harness"}
                    </Button>
                  ) : <Text className={styles.hint}>项目助手需要 Node.js 24.9 或更新版本。</Text>}
                  {view.operation === "install" ? <Button onClick={() => void command({ action: "stop" })}>取消安装</Button> : null}
                </div>
              ) : null}
              {!!project ? <Text size={200} className={styles.hint}>项目助手可发送当前项目的文件内容给网页模型。文件修改需要确认，设备操作沿用 AI 接入权限。</Text> : null}
            </div>
          </Panel>
          {view.model ? (
            <Panel title={view.project || "网页对话"} badge={<Text size={200} className={styles.hint}>
              当前模型 · {modelList.find((item) => item.value === view.model)?.label || view.model}
            </Text>}>
              <div className={styles.chat}>
                <div className={styles.transcript} aria-label="对话记录" ref={transcript}>
                  {view.messages.length === 0 ? <Text className={styles.hint}>输入消息开始对话。</Text> : null}
                  {view.messages.map((message, index) => (
                    <div key={index} className={mergeClasses(styles.message, message.role === "user" && styles.user)}>
                      <Text size={200} className={styles.hint}>{message.role === "user" ? "你" : "助手"}</Text>
                      <div className={styles.content}>{message.text || "…"}</div>
                    </div>
                  ))}
                </div>
                {view.approval ? (
                  <Panel title="确认工具操作">
                    <div className={styles.chat}>
                      <Text>{view.approval.tool} · {view.approval.target}</Text>
                      {view.approval.detail ? <pre className={styles.detail}>{view.approval.detail}</pre> : null}
                      <div className={styles.row}>
                        <Button appearance="primary" disabled={pending} onClick={() => view.approval && void command({ action: "approve", approvalId: view.approval.id, allow: true })}>允许一次</Button>
                        <Button disabled={pending} onClick={() => view.approval && void command({ action: "approve", approvalId: view.approval.id, allow: false })}>拒绝</Button>
                      </div>
                    </div>
                  </Panel>
                ) : null}
                {status ? <Text role="status" size={200} className={styles.hint}>{status}</Text> : null}
                <form className={styles.chat} onSubmit={(event) => void send(event)}>
                  <Field label="消息">
                    <Textarea value={draft} resize="vertical" rows={3} disabled={busy} onChange={(_, data) => setDraft(data.value)}
                      onKeyDown={(event) => {
                        if (event.key === "Enter" && !event.shiftKey && !event.nativeEvent.isComposing) {
                          event.preventDefault();
                          void send();
                        }
                      }} />
                  </Field>
                  <div className={styles.row}>
                    <Button type="submit" appearance="primary" icon={<Send24Regular />} disabled={busy || !draft.trim()}>发送</Button>
                    {view.operation === "send" ? <Button icon={<Stop24Regular />} onClick={() => void command({ action: "stop" })}>停止</Button> : null}
                  </div>
                </form>
              </div>
            </Panel>
          ) : null}
        </>
      ) : null}
    </PageShell>
  );
}
