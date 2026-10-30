import { useEffect, useState } from "react";
import type { NetworkProfile } from "@/api";
import * as api from "@/api";
import {
  Button, Card, Field, Input, MessageBar, Radio, RadioGroup, Switch, Text, makeStyles, tokens,
} from "@fluentui/react-components";
import { useAppState } from "@/app/state";
import PageShell from "@/app/PageShell";
import { useShell } from "@/app/AppProvider";
import { formatDateTime } from "@/lib/format";

const EMPTY: NetworkProfile = { enabled: false, mode: "wifi", ssid: "HNPI-STU", url: "http://192.168.0.123", username: "", service: "", user_selector: "", password_selector: "", submit_selector: "", allow_insecure: false };

const useStyles = makeStyles({
  body: { width: "100%" },
  card: { padding: "16px", display: "grid", gap: "14px" },
  status: { display: "flex", alignItems: "center", gap: "10px", flexWrap: "wrap" },
  fields: { display: "grid", gridTemplateColumns: "repeat(2, minmax(0, 1fr))", gap: "12px", "@media (max-width: 760px)": { gridTemplateColumns: "1fr" } },
  modes: { display: "flex", gap: "18px", flexWrap: "wrap" },
  actions: { display: "flex", gap: "8px", flexWrap: "wrap", alignItems: "center", paddingTop: "12px", borderTop: "1px solid " + tokens.colorNeutralStroke3 },
  hint: { color: tokens.colorNeutralForeground3, fontSize: tokens.fontSizeBase200 },
  advanced: { borderTop: "1px solid " + tokens.colorNeutralStroke3, paddingTop: "12px" },
});

export default function NetworkPage() {
  const styles = useStyles();
  const state = useAppState();
  const { notify } = useShell();
  const [form, setForm] = useState<NetworkProfile>(EMPTY);
  const [password, setPassword] = useState("");
  const [busy, setBusy] = useState(false);
  const [dirty, setDirty] = useState(false);
  const current = state.network_auth;

  useEffect(() => {
    if (!current || dirty) return;
    setForm({ ...EMPTY, ...current, mode: current.mode || (current.ssid ? "wifi" : "wired") });
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [current?.result?.message, current?.enabled]);

  function patch(value: Partial<NetworkProfile>) { setForm((currentForm) => ({ ...currentForm, ...value })); setDirty(true); }

  async function action(op: string) {
    if (busy) return;
    if ((op === "check" || op === "open") && dirty) { notify("请先保存网络设置", "warning"); return; }
    setBusy(true);
    try {
      await api.action({ action: "network", campus: { op, profile: { ...form }, password } });
      if (op === "save") { setPassword(""); setDirty(false); notify(form.enabled ? "已保存，每天 06:05 断开重连 Wi-Fi 并认证" : "网络设置已保存", "success"); }
      if (op === "clear") { setDirty(false); setPassword(""); notify("网络配置和定时任务已清除", "success"); }
      if (op === "check" || op === "open") notify(op === "open" ? "正在打开认证页" : "正在检查网络");
    } catch (error) {
      notify(String(error), "error");
    } finally {
      setBusy(false);
    }
  }

  return (
    <PageShell title="校园网" subtitle="每天自动检查并完成网页认证；密码由系统加密保存。" bodyClassName={styles.body}>
        <Card className={styles.card}>
          <div className={styles.status}>
            <Text weight="semibold">{current?.result?.message || "尚未检查网络状态"}</Text>
            {current?.result?.checked ? <Text className={styles.hint}>{formatDateTime(current.result.checked)}</Text> : null}
          </div>
          {current?.result?.state ? <MessageBar intent={current.result.state === "online" ? "success" : current.result.state === "failed" ? "error" : "info"}>{current.result.state}</MessageBar> : null}
        </Card>

        <Card className={styles.card}>
          <Switch checked={!!form.enabled} disabled={busy} onChange={(_, data) => patch({ enabled: data.checked })} label="每天 06:05 自动检查并认证" />
          <RadioGroup value={form.mode || "wifi"} onChange={(_, data) => patch({ mode: data.value as "wifi" | "wired" })} layout="horizontal">
            <Radio value="wifi" label="Wi-Fi 无线网络" disabled={busy} />
            <Radio value="wired" label="有线网络（以太网）" disabled={busy} />
          </RadioGroup>
          <div className={styles.fields}>
            {form.mode !== "wired" ? <Field label="Wi-Fi 名称" required><Input value={form.ssid} maxLength={32} placeholder="校园 Wi-Fi 名称" disabled={busy} onChange={(_, data) => patch({ ssid: data.value })} /></Field>
              : <Text className={styles.hint}>有线网页认证：插好网线即可，无需 Wi-Fi 名称和定位权限。</Text>}
            <Field label="认证地址" required><Input value={form.url} type="url" placeholder="http://192.168.0.123" disabled={busy} onChange={(_, data) => patch({ url: data.value })} /></Field>
            <Field label="校园账号"><Input value={form.username} autoComplete="username" disabled={busy} onChange={(_, data) => patch({ username: data.value })} /></Field>
            <Field label="密码"><Input value={password} type="password" autoComplete="new-password" disabled={busy} placeholder={current?.has_password ? "已保存，留空保留原密码" : "输入校园网密码"} onChange={(_, data) => { setPassword(data.value); setDirty(true); }} /></Field>
          </div>
          {form.url.toLowerCase().startsWith("http://") ? (
            <div style={{ display: "grid", gap: 6 }}>
              <Switch checked={!!form.allow_insecure} disabled={busy} onChange={(_, data) => patch({ allow_insecure: data.checked })} label="允许不安全 HTTP" />
              <Text className={styles.hint}>HTTP 会明文传输校园网密码，仅在学校认证页不支持 HTTPS 时勾选。</Text>
            </div>
          ) : null}
          <details className={styles.advanced}><summary style={{ cursor: "pointer", color: tokens.colorNeutralForeground3 }}>高级设置</summary>
            <div className={styles.fields} style={{ marginTop: 10 }}>
              <Field label="服务选项"><Input value={form.service} placeholder="运营商或服务名称，可留空" onChange={(_, data) => patch({ service: data.value })} /></Field>
              <Field label="账号选择器"><Input value={form.user_selector} placeholder="自动识别" onChange={(_, data) => patch({ user_selector: data.value })} /></Field>
              <Field label="密码选择器"><Input value={form.password_selector} placeholder="自动识别" onChange={(_, data) => patch({ password_selector: data.value })} /></Field>
              <Field label="登录按钮选择器"><Input value={form.submit_selector} placeholder="自动识别" onChange={(_, data) => patch({ submit_selector: data.value })} /></Field>
            </div>
          </details>
          <div className={styles.actions}>
            <Button appearance="primary" disabled={busy} onClick={() => void action("save")}>{busy ? "处理中…" : "保存设置"}</Button>
            <Button disabled={busy} onClick={() => void action("check")}>检查并认证</Button>
            <Button disabled={busy} onClick={() => void action("open")}>打开认证页</Button>
            <span style={{ flex: 1 }} />
            <Button appearance="subtle" disabled={busy} onClick={() => void action("clear")}>清除配置</Button>
          </div>
          <Text className={styles.hint}>{form.mode === "wired" ? "有线模式会先确认网线已连接，再打开学校原有的网页认证页；密码由系统加密保存。" : "登录 Windows 后自动运行；密码由系统加密保存。"}</Text>
        </Card>
    </PageShell>
  );
}