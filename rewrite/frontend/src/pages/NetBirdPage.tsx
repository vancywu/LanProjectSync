import { useEffect, useState } from "react";
import * as api from "@/api";
import { useAppState } from "@/app/state";
import PageShell from "@/app/PageShell";
import Panel from "@/ui/Panel";
import { Badge, Button, Field, Input, Text, makeStyles, tokens } from "@/ui/fluent";
import { ArrowSync24Regular, Globe24Regular, PlugConnected24Regular } from "@fluentui/react-icons";
import { useShell } from "@/app/AppProvider";
import { DEFAULT_PORT } from "@/lib/constants";

const useStyles = makeStyles({
  fields: { display: "grid", gridTemplateColumns: "repeat(2, minmax(0, 1fr))", gap: "12px", "@media (max-width: 760px)": { gridTemplateColumns: "1fr" } },
  hint: { color: tokens.colorNeutralForeground3, fontSize: tokens.fontSizeBase200, lineHeight: tokens.lineHeightBase200 },
  statusGrid: { display: "grid", gridTemplateColumns: "repeat(3, minmax(0, 1fr))", gap: "12px", "@media (max-width: 760px)": { gridTemplateColumns: "1fr" } },
  statusItem: { display: "grid", gap: "4px", padding: "12px", border: "1px solid " + tokens.colorNeutralStroke2, borderRadius: "8px" },
  label: { color: tokens.colorNeutralForeground3, fontSize: tokens.fontSizeBase200 },
  value: { fontWeight: tokens.fontWeightSemibold, overflowWrap: "anywhere" },
  actions: { display: "flex", gap: "8px", alignItems: "center", flexWrap: "wrap" },
  peerList: { display: "grid", gap: "8px" },
  peer: { display: "flex", justifyContent: "space-between", alignItems: "center", gap: "12px", padding: "12px", border: "1px solid " + tokens.colorNeutralStroke2, borderRadius: "8px", "@media (max-width: 640px)": { alignItems: "flex-start", flexDirection: "column" } },
  peerInfo: { display: "grid", gap: "4px", minWidth: 0 },
  peerName: { fontWeight: tokens.fontWeightSemibold, overflowWrap: "anywhere" },
  peerAddress: { color: tokens.colorNeutralForeground3, fontFamily: "monospace" },
  error: { color: tokens.colorPaletteRedForeground1, overflowWrap: "anywhere" },
  spacer: { flex: 1 },
});

export default function NetBirdPage() {
  const styles = useStyles();
  const state = useAppState();
  const { notify } = useShell();
  const current = state.netbird;
  const [managementURL, setManagementURL] = useState("");
  const [deviceName, setDeviceName] = useState("");
  const [setupKey, setSetupKey] = useState("");
  const [peerPort, setPeerPort] = useState(String(DEFAULT_PORT));
  const [busy, setBusy] = useState(false);
  const [dirty, setDirty] = useState(false);
  const working = busy || current.busy;

  useEffect(() => {
    if (dirty) return;
    setManagementURL(current.management_url || "");
    setDeviceName(current.device_name || "");
  }, [current.management_url, current.device_name, dirty]);

  useEffect(() => {
    if (current.has_identity) setSetupKey("");
  }, [current.has_identity]);

  async function run(action: string, payload: Record<string, unknown> = {}) {
    if (working) return;
    setBusy(true);
    try {
      await api.action({ action, ...payload });
      if (action === "netbird-start") {
        setDirty(false);
        setSetupKey("");
      }
    } catch (error) {
      notify(String(error), "error");
    } finally {
      setBusy(false);
    }
  }

  async function connectPeer(ip: string) {
    const port = Number(peerPort);
    if (!Number.isInteger(port) || port < 1024 || port > 65535) {
      notify("请输入 1024–65535 之间的同步端口", "warning");
      return;
    }
    const host = ip.includes(":") ? `[${ip}]` : ip;
    await run("connect", { address: `${host}:${port}` });
  }

  async function copyAddress() {
    if (!current.ip) return;
    const address = current.ip.includes(":") ? `[${current.ip}]:${state.port}` : `${current.ip}:${state.port}`;
    try {
      await navigator.clipboard.writeText(address);
      notify("本机异地同步地址已复制", "success");
    } catch {
      notify("复制失败，请手动复制地址", "warning");
    }
  }

  async function clearIdentity() {
    if (!window.confirm("清除本机保存的 NetBird 身份密钥？本机将需要重新加入网络；NetBird 管理服务中的设备记录不会自动删除。")) return;
    await run("netbird-clear-identity");
  }

  const connected = current.active && current.management_connected && current.signal_connected;
  const tone = connected ? "success" : current.active || current.error ? "warning" : "subtle";

  return (
    <PageShell title="异地组网">
      <Panel
        title="NetBird 连接"
        description="按需启停的应用内连接；仅 GeneralStore 的同步连接走 NetBird。"
        icon={<Globe24Regular />}
        badge={<Badge appearance="tint" color={tone}>{connected ? "已连接" : current.error && !current.active ? current.status || "连接失败" : current.active ? current.status || "连接中" : "已停止"}</Badge>}
        actions={current.active
          ? <Button size="small" disabled={working} onClick={() => void run("netbird-stop")}>停止连接</Button>
          : <Button size="small" appearance="primary" icon={<PlugConnected24Regular />} disabled={working || (!current.has_identity && !setupKey.trim())} onClick={() => void run("netbird-start", { netbird_management_url: managementURL, netbird_device_name: deviceName, netbird_setup_key: setupKey })}>{working ? "正在连接…" : "连接 NetBird"}</Button>}
      >
        <div className={styles.statusGrid}>
          <div className={styles.statusItem}><Text className={styles.label}>管理服务</Text><Text className={styles.value}>{current.active ? (current.management_connected ? "可用" : "连接中断") : "未启动"}</Text></div>
          <div className={styles.statusItem}><Text className={styles.label}>Signal 信令</Text><Text className={styles.value}>{current.active ? (current.signal_connected ? "可用" : "连接中断") : "未启动"}</Text></div>
          <div className={styles.statusItem}><Text className={styles.label}>本机异地地址</Text><Text className={styles.value}>{current.ip || "连接后分配"}</Text></div>
        </div>
        {current.error ? <Text className={styles.error}>{current.error}</Text> : null}
      </Panel>

      <Panel
        title="连接设置"
        description="首次加入时输入 Setup Key。密钥只用于注册，不会保存；本机身份密钥由 Windows 加密后保存在 GeneralStore 数据目录。"
        footer={(
          <>
            {current.has_identity && !current.active ? <Button appearance="subtle" disabled={working} onClick={() => void clearIdentity()}>清除本机身份</Button> : null}
            <span className={styles.spacer} />
            {current.active ? <Button icon={<ArrowSync24Regular />} disabled={working} onClick={() => void run("netbird-stop")}>停止后修改</Button> : null}
          </>
        )}
      >
        <div className={styles.fields}>
          <Field label="NetBird 管理地址" required>
            <Input value={managementURL} type="url" placeholder="https://net.xier.fun" disabled={working || current.active} onChange={(_, data) => { setManagementURL(data.value); setDirty(true); }} />
          </Field>
          <Field label="设备名称">
            <Input value={deviceName} maxLength={128} placeholder="留空则使用 GeneralStore 和电脑名" disabled={working || current.active} onChange={(_, data) => { setDeviceName(data.value); setDirty(true); }} />
          </Field>
          {!current.has_identity ? <Field label="Setup Key（建议单次使用）" required>
            <Input value={setupKey} type="password" autoComplete="new-password" placeholder="从 NetBird 管理后台生成" disabled={working || current.active} onChange={(_, data) => setSetupKey(data.value)} />
          </Field> : null}
          <Field label="对端同步端口">
            <Input value={peerPort} type="number" min={1024} max={65535} disabled={working} onChange={(_, data) => setPeerPort(data.value)} />
          </Field>
        </div>
        <Text className={styles.hint}>
          采用 NetBird 用户态网络，不安装系统 VPN、不接管系统路由。局域网发现和其他应用的网络连接保持原样。首次注册建议使用 NetBird 管理后台的单次 Setup Key。
        </Text>
        {current.has_identity && !current.active ? <Text className={styles.hint}>清除本机身份只删除此电脑保存的加密密钥；服务器上的 peer 记录需要在 NetBird Dashboard 单独删除。</Text> : null}
      </Panel>

      <Panel
        title="NetBird 设备"
        description={current.active ? `${current.peers.length} 台设备可见` : "连接 NetBird 后会显示网络中的设备"}
        actions={current.active ? <Button size="small" icon={<ArrowSync24Regular />} disabled={working} onClick={() => void run("netbird-refresh")}>刷新设备列表</Button> : null}
      >
        {current.active ? (
          <div className={styles.peerList}>
            {current.peers.length === 0 ? <Text className={styles.hint}>管理服务尚未下发设备列表，正在等待同步。</Text> : current.peers.map((peer) => (
              <div className={styles.peer} key={`${peer.ip}-${peer.name}`}>
                <div className={styles.peerInfo}>
                  <Text className={styles.peerName}>{peer.name}</Text>
                  <Text className={styles.peerAddress}>{peer.ip}{peer.relayed ? " · 中继连接" : ""}</Text>
                </div>
                <div className={styles.actions}>
                  <Badge appearance="tint" color={peer.connected ? "success" : "subtle"}>{peer.connected ? "在线" : "离线"}</Badge>
                  <Button size="small" disabled={working || !current.management_connected} onClick={() => void connectPeer(peer.ip)}>连接同步服务</Button>
                </div>
              </div>
            ))}
          </div>
        ) : <Text className={styles.hint}>连接后可以直接选择 NetBird 设备并连接其同步服务。当前版本默认同步端口为 {DEFAULT_PORT}，可在上方修改。</Text>}
        {current.active && current.ip ? <div className={styles.actions}>
          <Text className={styles.hint}>本机同步地址：{current.ip.includes(":") ? `[${current.ip}]:${state.port}` : `${current.ip}:${state.port}`}</Text>
          <Button size="small" onClick={() => void copyAddress()}>复制地址</Button>
        </div> : null}
      </Panel>
    </PageShell>
  );
}
