import { useEffect, useState } from "react";
import * as api from "@/api";
import { shallowEqual, useAppSelector } from "@/app/state";
import { copyText } from "@/lib/clipboard";
import PageShell from "@/app/PageShell";
import { PageColumns, PageStack } from "@/app/PageLayout";
import Panel from "@/ui/Panel";
import PresenceDot from "@/ui/PresenceDot";
import EmptyState from "@/ui/EmptyState";
import { Badge, Button, Field, Input, MessageBar, Text, makeStyles, mergeClasses, tokens } from "@/ui/fluent";
import { ArrowSync24Regular, Copy24Regular, Desktop24Regular, Globe24Regular, PlugConnected24Regular } from "@fluentui/react-icons";
import { useShell } from "@/app/AppProvider";
import { DEFAULT_PORT } from "@/lib/constants";

const useStyles = makeStyles({
  fields: {
    display: "grid",
    gridTemplateColumns: "repeat(2, minmax(0, 1fr))",
    gap: "12px",
    alignItems: "start",
    "@media (max-width: 760px)": { gridTemplateColumns: "1fr" },
  },
  hint: { color: tokens.colorNeutralForeground3, fontSize: tokens.fontSizeBase200, lineHeight: tokens.lineHeightBase200 },
  statusGrid: {
    display: "grid",
    gridTemplateColumns: "repeat(3, minmax(0, 1fr))",
    gap: "10px",
    "@media (max-width: 760px)": { gridTemplateColumns: "1fr" },
  },
  statusItem: {
    display: "grid",
    gap: "4px",
    padding: "10px 12px",
    backgroundColor: tokens.colorNeutralBackground2,
    border: "1px solid " + tokens.colorNeutralStroke3,
    borderRadius: "9px",
  },
  statusHead: { display: "flex", alignItems: "center", gap: "6px" },
  label: { color: tokens.colorNeutralForeground3, fontSize: tokens.fontSizeBase200 },
  value: { fontWeight: tokens.fontWeightSemibold, overflowWrap: "anywhere", fontVariantNumeric: "tabular-nums" },
  mono: { fontFamily: tokens.fontFamilyBase, fontVariantNumeric: "tabular-nums" },
  actions: { display: "flex", gap: "8px", alignItems: "center", flexWrap: "wrap" },
  peerList: { display: "grid", gap: "8px" },
  peer: {
    display: "flex",
    justifyContent: "space-between",
    alignItems: "center",
    gap: "10px",
    padding: "10px 12px",
    backgroundColor: tokens.colorNeutralBackground2,
    border: "1px solid " + tokens.colorNeutralStroke3,
    borderRadius: "9px",
    "@media (max-width: 640px)": { alignItems: "flex-start", flexDirection: "column" },
  },
  peerInfo: { display: "grid", gap: "2px", minWidth: 0 },
  peerName: { fontWeight: tokens.fontWeightSemibold, overflowWrap: "anywhere" },
  peerAddress: {
    color: tokens.colorNeutralForeground3,
    fontFamily: tokens.fontFamilyBase,
    fontSize: tokens.fontSizeBase200,
    fontVariantNumeric: "tabular-nums",
  },
  spacer: { flex: 1 },
  localBar: {
    display: "flex",
    alignItems: "center",
    gap: "10px",
    flexWrap: "wrap",
    padding: "9px 12px",
    borderRadius: "9px",
    backgroundColor: tokens.colorNeutralBackground2,
    border: "1px solid " + tokens.colorNeutralStroke3,
  },
});

interface Props {
  onConnectedDevice?: (key: string) => void;
}

export default function NetBirdPage({ onConnectedDevice }: Props) {
  const styles = useStyles();
  const state = useAppSelector((s) => ({ netbird: s.netbird, port: s.port, devices: s.devices }), shallowEqual);
  const { notify, ask } = useShell();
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

  async function connectPeer(ip: string, name: string) {
    const port = Number(peerPort);
    if (!Number.isInteger(port) || port < 1024 || port > 65535) {
      notify("请输入 1024–65535 之间的同步端口", "warning");
      return;
    }
    const host = ip.includes(":") ? `[${ip}]` : ip;
    await run("connect", { address: `${host}:${port}` });
    const matched = state.devices.find((d) => d.name === name || d.address.startsWith(host));
    if (matched && onConnectedDevice) onConnectedDevice(matched.id || matched.address);
  }

  async function copyAddress() {
    if (!current.ip) return;
    const address = current.ip.includes(":") ? `[${current.ip}]:${state.port}` : `${current.ip}:${state.port}`;
    if (await copyText(address)) {
      notify("本机异地同步地址已复制", "success");
    } else {
      notify("复制失败，请手动复制地址", "warning");
    }
  }

  function clearIdentity() {
    ask("清除本机 NetBird 身份", "清除本机密钥并重新加入网络？服务器上的设备记录不会删除", () => {
      void run("netbird-clear-identity");
    });
  }

  const connected = current.active && current.management_connected && current.signal_connected;
  const tone = connected ? "success" : current.active || current.error ? "warning" : "subtle";

  return (
    <PageShell
      title="异地组网"
      subtitle="使用应用内点对点加密隧道连接跨网段设备，不安装系统 VPN 或修改系统路由"
      badge={<Badge appearance="tint" color={tone}>{connected ? "已连接" : current.error && !current.active ? current.status || "连接失败" : current.active ? current.status || "连接中" : "已停止"}</Badge>}
      actions={current.active
        ? <Button disabled={working} onClick={() => void run("netbird-stop")}>停止连接</Button>
        : <Button appearance="primary" icon={<PlugConnected24Regular />} disabled={working || (!current.has_identity && !setupKey.trim())} onClick={() => void run("netbird-start", { netbird_management_url: managementURL, netbird_device_name: deviceName, netbird_setup_key: setupKey })}>{working ? "正在连接…" : "连接 NetBird"}</Button>}
    >
      <PageColumns>
        <PageStack>
          <Panel
            title="连接状态"
            description="仅 GeneralStore 同步流量经由内置 NetBird 隧道传输"
            icon={<Globe24Regular />}
          >
            <div className={styles.statusGrid}>
              <div className={styles.statusItem}>
                <div className={styles.statusHead}>
                  <PresenceDot tone={current.active ? (current.management_connected ? "online" : "warning") : "offline"} size="sm" />
                  <Text className={styles.label}>管理服务</Text>
                </div>
                <Text className={styles.value}>{current.active ? (current.management_connected ? "可用" : "连接中断") : "未启动"}</Text>
              </div>
              <div className={styles.statusItem}>
                <div className={styles.statusHead}>
                  <PresenceDot tone={current.active ? (current.signal_connected ? "online" : "warning") : "offline"} size="sm" />
                  <Text className={styles.label}>Signal 信令</Text>
                </div>
                <Text className={styles.value}>{current.active ? (current.signal_connected ? "可用" : "连接中断") : "未启动"}</Text>
              </div>
              <div className={styles.statusItem}>
                <Text className={styles.label}>本机异地地址</Text>
                <Text className={mergeClasses(styles.value, styles.mono)}>{current.ip || "连接后分配"}</Text>
              </div>
            </div>
            {current.error ? <MessageBar intent="error">{current.error}</MessageBar> : null}
          </Panel>

          <Panel
            title="连接设置"
            description="输入 Setup Key 加入网络；注册密钥不保存，设备密钥由 Windows 加密保存"
            footer={(
              <>
                {current.has_identity && !current.active ? <Button size="small" appearance="subtle" disabled={working} onClick={clearIdentity}>清除本机身份</Button> : null}
                <span className={styles.spacer} />
                {current.active ? <Button size="small" icon={<ArrowSync24Regular />} disabled={working} onClick={() => void run("netbird-stop")}>停止后修改</Button> : null}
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
            {current.has_identity && !current.active ? <Text className={styles.hint}>已保存本机设备身份，可直接点击右上角“连接 NetBird”</Text> : null}
          </Panel>
        </PageStack>

        <PageStack>
          <Panel
            title="NetBird 网络设备"
            icon={<Desktop24Regular />}
            badge={<Badge appearance="tint" color="subtle">{current.peers.length}</Badge>}
            description={current.active ? `${current.peers.length} 台设备可见` : "连接 NetBird 后会显示网络中的设备"}
            actions={current.active ? <Button size="small" icon={<ArrowSync24Regular />} disabled={working} onClick={() => void run("netbird-refresh")}>刷新设备列表</Button> : null}
          >
            {current.active ? (
              <div className={styles.peerList}>
                {current.peers.length === 0 ? <EmptyState compact title="等待设备列表同步" /> : current.peers.map((peer) => (
                  <div className={styles.peer} key={`${peer.ip}-${peer.name}`}>
                    <div className={styles.peerInfo}>
                      <Text className={styles.peerName}>{peer.name}</Text>
                      <Text className={styles.peerAddress}>{peer.ip}{peer.relayed ? " · 中继连接" : ""}</Text>
                    </div>
                    <div className={styles.actions}>
                      <Badge density="compact" appearance="tint" color={peer.connected ? "success" : "subtle"}>{peer.connected ? "在线" : "离线"}</Badge>
                      <Button size="small" appearance="primary" disabled={working || !current.management_connected} onClick={() => void connectPeer(peer.ip, peer.name)}>连接同步服务</Button>
                    </div>
                  </div>
                ))}
              </div>
            ) : <EmptyState compact icon={<Globe24Regular />} title="未连接异地网络" text={`连接后可选择对端设备发起同步；默认同步端口 ${DEFAULT_PORT}`} />}
            {current.active && current.ip ? (
              <div className={styles.localBar}>
                <Text className={styles.hint}>本机同步地址：<span className={styles.mono}>{current.ip.includes(":") ? `[${current.ip}]:${state.port}` : `${current.ip}:${state.port}`}</span></Text>
                <span className={styles.spacer} />
                <Button size="small" icon={<Copy24Regular />} onClick={() => void copyAddress()}>复制地址</Button>
              </div>
            ) : null}
          </Panel>
        </PageStack>
      </PageColumns>
    </PageShell>
  );
}
