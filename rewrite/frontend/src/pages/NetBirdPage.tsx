import { useEffect, useState } from "react";
import * as api from "@/api";
import { useAppState } from "@/app/state";
import PageShell from "@/app/PageShell";
import Panel from "@/ui/Panel";
import { Badge, Button, Field, Input, Text, makeStyles, mergeClasses, tokens } from "@/ui/fluent";
import { ArrowSync24Regular, Copy24Regular, Globe24Regular, PlugConnected24Regular } from "@fluentui/react-icons";
import { useShell } from "@/app/AppProvider";
import { DEFAULT_PORT } from "@/lib/constants";

const useStyles = makeStyles({
  fields: {
    display: "grid",
    gridTemplateColumns: "repeat(2, minmax(0, 1fr))",
    gap: "12px",
    "@media (max-width: 760px)": { gridTemplateColumns: "1fr" },
  },
  hint: { color: tokens.colorNeutralForeground3, fontSize: tokens.fontSizeBase200, lineHeight: tokens.lineHeightBase200 },
  statusGrid: {
    display: "grid",
    gridTemplateColumns: "repeat(3, minmax(0, 1fr))",
    gap: "12px",
    "@media (max-width: 760px)": { gridTemplateColumns: "1fr" },
  },
  statusItem: {
    display: "grid",
    gap: "5px",
    padding: "12px 14px",
    backgroundColor: tokens.colorNeutralBackground2,
    border: "1px solid " + tokens.colorNeutralStroke3,
    borderRadius: "10px",
  },
  statusHead: { display: "flex", alignItems: "center", gap: "6px" },
  dot: { width: "7px", height: "7px", borderRadius: "50%", backgroundColor: tokens.colorNeutralForeground4, flexShrink: 0 },
  dotOn: { backgroundColor: tokens.colorPaletteGreenForeground1 },
  dotWarn: { backgroundColor: tokens.colorPaletteYellowForeground1 },
  label: { color: tokens.colorNeutralForeground3, fontSize: tokens.fontSizeBase200 },
  value: { fontWeight: tokens.fontWeightSemibold, overflowWrap: "anywhere", fontVariantNumeric: "tabular-nums" },
  mono: { fontFamily: tokens.fontFamilyMonospace },
  actions: { display: "flex", gap: "8px", alignItems: "center", flexWrap: "wrap" },
  peerList: { display: "grid", gap: "8px" },
  peer: {
    display: "flex",
    justifyContent: "space-between",
    alignItems: "center",
    gap: "12px",
    padding: "12px 14px",
    backgroundColor: tokens.colorNeutralBackground2,
    border: "1px solid " + tokens.colorNeutralStroke3,
    borderRadius: "10px",
    "@media (max-width: 640px)": { alignItems: "flex-start", flexDirection: "column" },
  },
  peerInfo: { display: "grid", gap: "4px", minWidth: 0 },
  peerName: { fontWeight: tokens.fontWeightSemibold, overflowWrap: "anywhere" },
  peerAddress: {
    color: tokens.colorNeutralForeground3,
    fontFamily: tokens.fontFamilyMonospace,
    fontSize: tokens.fontSizeBase200,
    fontVariantNumeric: "tabular-nums",
  },
  error: { color: tokens.colorPaletteRedForeground1, overflowWrap: "anywhere" },
  spacer: { flex: 1 },
  localBar: {
    display: "flex",
    alignItems: "center",
    gap: "10px",
    flexWrap: "wrap",
    padding: "10px 12px",
    borderRadius: "10px",
    backgroundColor: tokens.colorNeutralBackground2,
    border: "1px solid " + tokens.colorNeutralStroke3,
  },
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
    if (!window.confirm("清除本机密钥并重新加入网络？服务器上的设备记录不会删除")) return;
    await run("netbird-clear-identity");
  }

  const connected = current.active && current.management_connected && current.signal_connected;
  const tone = connected ? "success" : current.active || current.error ? "warning" : "subtle";

  return (
    <PageShell title="异地组网" subtitle="使用应用内点对点加密隧道连接跨网段设备">
      <Panel
        title="NetBird 连接"
        description="仅 GeneralStore 同步流量使用 NetBird"
        icon={<Globe24Regular />}
        badge={<Badge appearance="tint" color={tone}>{connected ? "已连接" : current.error && !current.active ? current.status || "连接失败" : current.active ? current.status || "连接中" : "已停止"}</Badge>}
        actions={current.active
          ? <Button size="small" disabled={working} onClick={() => void run("netbird-stop")}>停止连接</Button>
          : <Button size="small" appearance="primary" icon={<PlugConnected24Regular />} disabled={working || (!current.has_identity && !setupKey.trim())} onClick={() => void run("netbird-start", { netbird_management_url: managementURL, netbird_device_name: deviceName, netbird_setup_key: setupKey })}>{working ? "正在连接…" : "连接 NetBird"}</Button>}
      >
        <div className={styles.statusGrid}>
          <div className={styles.statusItem}>
            <div className={styles.statusHead}>
              <span className={mergeClasses(styles.dot, current.active ? (current.management_connected ? styles.dotOn : styles.dotWarn) : undefined)} />
              <Text className={styles.label}>管理服务</Text>
            </div>
            <Text className={styles.value}>{current.active ? (current.management_connected ? "可用" : "连接中断") : "未启动"}</Text>
          </div>
          <div className={styles.statusItem}>
            <div className={styles.statusHead}>
              <span className={mergeClasses(styles.dot, current.active ? (current.signal_connected ? styles.dotOn : styles.dotWarn) : undefined)} />
              <Text className={styles.label}>Signal 信令</Text>
            </div>
            <Text className={styles.value}>{current.active ? (current.signal_connected ? "可用" : "连接中断") : "未启动"}</Text>
          </div>
          <div className={styles.statusItem}>
            <Text className={styles.label}>本机异地地址</Text>
            <Text className={mergeClasses(styles.value, styles.mono)}>{current.ip || "连接后分配"}</Text>
          </div>
        </div>
        {current.error ? <Text className={styles.error}>{current.error}</Text> : null}
      </Panel>

      <Panel
        title="连接设置"
        description="输入 Setup Key 加入网络；注册密钥不保存，设备密钥由 Windows 加密保存"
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
          {!current.has_identity ? (
            <Field label="Setup Key（建议单次使用）" required>
              <Input value={setupKey} type="password" autoComplete="new-password" placeholder="从 NetBird 管理后台生成" disabled={working || current.active} onChange={(_, data) => setSetupKey(data.value)} />
            </Field>
          ) : null}
          <Field label="对端同步端口">
            <Input value={peerPort} type="number" min={1024} max={65535} disabled={working} onChange={(_, data) => setPeerPort(data.value)} />
          </Field>
        </div>
        <Text className={styles.hint}>使用应用内网络，不安装系统 VPN，也不修改系统路由</Text>
        {current.has_identity && !current.active ? <Text className={styles.hint}>清除本机密钥不会删除服务器设备记录</Text> : null}
      </Panel>

      <Panel
        title="NetBird 设备"
        description={current.active ? `${current.peers.length} 台设备可见` : "连接 NetBird 后会显示网络中的设备"}
        actions={current.active ? <Button size="small" icon={<ArrowSync24Regular />} disabled={working} onClick={() => void run("netbird-refresh")}>刷新设备列表</Button> : null}
      >
        {current.active ? (
          <div className={styles.peerList}>
            {current.peers.length === 0 ? <Text className={styles.hint}>等待设备列表同步</Text> : current.peers.map((peer) => (
              <div className={styles.peer} key={`${peer.ip}-${peer.name}`}>
                <div className={styles.peerInfo}>
                  <Text className={styles.peerName}>{peer.name}</Text>
                  <Text className={styles.peerAddress}>{peer.ip}{peer.relayed ? " · 中继连接" : ""}</Text>
                </div>
                <div className={styles.actions}>
                  <Badge appearance="tint" color={peer.connected ? "success" : "subtle"}>{peer.connected ? "在线" : "离线"}</Badge>
                  <Button size="small" appearance="primary" disabled={working || !current.management_connected} onClick={() => void connectPeer(peer.ip)}>连接同步服务</Button>
                </div>
              </div>
            ))}
          </div>
        ) : <Text className={styles.hint}>连接后可选择设备；默认端口 {DEFAULT_PORT}，可在上方修改</Text>}
        {current.active && current.ip ? (
          <div className={styles.localBar}>
            <Text className={styles.hint}>本机同步地址：<span className={styles.mono}>{current.ip.includes(":") ? `[${current.ip}]:${state.port}` : `${current.ip}:${state.port}`}</span></Text>
            <span className={styles.spacer} />
            <Button size="small" icon={<Copy24Regular />} onClick={() => void copyAddress()}>复制地址</Button>
          </div>
        ) : null}
      </Panel>
    </PageShell>
  );
}
