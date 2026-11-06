import { useEffect, useState } from "react";
import type { NetworkProfile } from "@/api";
import * as api from "@/api";
import {
  Badge, Button, Field, Input, Radio, RadioGroup, Switch, Text, makeStyles, tokens,
} from "@/ui/fluent";
import { Globe24Regular, Open24Regular } from "@fluentui/react-icons";
import { useAppState } from "@/app/state";
import PageShell from "@/app/PageShell";
import { useShell } from "@/app/AppProvider";
import { formatDateTime } from "@/lib/format";
import Panel from "@/ui/Panel";
import { DEFAULT_NETWORK_SSID, DEFAULT_NETWORK_URL } from "@/lib/constants";

const EMPTY: NetworkProfile = { enabled: false, mode: "wifi", ssid: DEFAULT_NETWORK_SSID, url: DEFAULT_NETWORK_URL, username: "", service: "", user_selector: "", password_selector: "", submit_selector: "", allow_insecure: false };

const useStyles = makeStyles({
  fields: { display: "grid", gridTemplateColumns: "repeat(2, minmax(0, 1fr))", gap: "12px", "@media (max-width: 760px)": { gridTemplateColumns: "1fr" } },
  status: { display: "flex", alignItems: "baseline", gap: "10px", flexWrap: "wrap" },
  message: { fontWeight: tokens.fontWeightSemibold, fontSize: tokens.fontSizeBase400, lineHeight: tokens.lineHeightBase400 },
  hint: { color: tokens.colorNeutralForeground3, fontSize: tokens.fontSizeBase200 },
  advanced: { borderTop: "1px solid " + tokens.colorNeutralStroke3, paddingTop: "12px" },
  spacer: { flex: 1 },
  danger: { color: tokens.colorPaletteRedForeground1 },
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
  const result = current?.result;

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
      if (op === "save") { setPassword(""); setDirty(false); notify(form.enabled ? "已保存，每天 06:05 断开重连并认证" : "网络设置已保存", "success"); }
      if (op === "clear") { setDirty(false); setPassword(""); notify("网络配置已清除", "success"); }
      if (op === "check" || op === "open") notify(op === "open" ? "正在打开认证页" : "正在检查网络");
    } catch (error) {
      notify(String(error), "error");
    } finally {
      setBusy(false);
    }
  }

  const tone = result?.state === "online" ? "success" : result?.state === "failed" ? "danger" : "subtle";

  return (
    <PageShell title="网络">
      <Panel
        title="连接状态"
        icon={<Globe24Regular />}
        badge={<Badge appearance="tint" color={tone}>{result?.state === "online" ? "在线" : result?.state === "failed" ? "异常" : "未检查"}</Badge>}
        actions={<>
          <Button size="small" disabled={busy} onClick={() => void action("check")}>检查并认证</Button>
          <Button size="small" icon={<Open24Regular />} disabled={busy} onClick={() => void action("open")}>认证页</Button>
        </>}
      >
        <div className={styles.status}>
          <Text className={styles.message}>{result?.message || "尚未检查网络状态"}</Text>
          {result?.checked ? <Text className={styles.hint}>{formatDateTime(result.checked)}</Text> : null}
        </div>
      </Panel>

      <Panel
        title="认证设置"
        description="登录后自动运行，密码由系统加密保存"
        footer={<>
          <span className={styles.spacer} />
          {current ? <Button appearance="subtle" className={styles.danger} disabled={busy} onClick={() => void action("clear")}>清除配置</Button> : null}
          <Button appearance="primary" disabled={busy} onClick={() => void action("save")}>{busy ? "处理中…" : "保存设置"}</Button>
        </>}
      >
        <Switch checked={!!form.enabled} disabled={busy} onChange={(_, data) => patch({ enabled: data.checked })} label="启用每日自动认证" />
        <RadioGroup value={form.mode || "wifi"} onChange={(_, data) => patch({ mode: data.value as "wifi" | "wired" })} layout="horizontal">
          <Radio value="wifi" label="Wi-Fi" disabled={busy} />
          <Radio value="wired" label="有线网络" disabled={busy} />
        </RadioGroup>
        <div className={styles.fields}>
          {form.mode !== "wired" ? <Field label="Wi-Fi 名称" required><Input value={form.ssid} maxLength={32} placeholder="校园 Wi-Fi 名称" disabled={busy} onChange={(_, data) => patch({ ssid: data.value })} /></Field> : null}
          <Field label="认证地址" required><Input value={form.url} type="url" placeholder={DEFAULT_NETWORK_URL} disabled={busy} onChange={(_, data) => patch({ url: data.value })} /></Field>
          <Field label="校园账号"><Input value={form.username} autoComplete="username" disabled={busy} onChange={(_, data) => patch({ username: data.value })} /></Field>
          <Field label="密码"><Input value={password} type="password" autoComplete="new-password" disabled={busy} placeholder={current?.has_password ? "已保存，留空保留" : "输入校园网密码"} onChange={(_, data) => { setPassword(data.value); setDirty(true); }} /></Field>
        </div>
        {form.url.toLowerCase().startsWith("http://") ? (
          <div style={{ display: "grid", gap: 4 }}>
            <Switch checked={!!form.allow_insecure} disabled={busy} onChange={(_, data) => patch({ allow_insecure: data.checked })} label="允许不安全 HTTP" />
            <Text className={styles.hint}>HTTP 会明文传输密码，仅在认证页不支持 HTTPS 时开启</Text>
          </div>
        ) : null}
        <details className={styles.advanced}>
          <summary className={styles.hint} style={{ cursor: "pointer" }}>高级选项</summary>
          <div className={styles.fields} style={{ marginTop: 10 }}>
            <Field label="服务选项"><Input value={form.service} placeholder="运营商或服务名称，可留空" onChange={(_, data) => patch({ service: data.value })} /></Field>
            <Field label="账号选择器"><Input value={form.user_selector} placeholder="自动识别" onChange={(_, data) => patch({ user_selector: data.value })} /></Field>
            <Field label="密码选择器"><Input value={form.password_selector} placeholder="自动识别" onChange={(_, data) => patch({ password_selector: data.value })} /></Field>
            <Field label="登录按钮选择器"><Input value={form.submit_selector} placeholder="自动识别" onChange={(_, data) => patch({ submit_selector: data.value })} /></Field>
          </div>
        </details>
      </Panel>
    </PageShell>
  );
}
