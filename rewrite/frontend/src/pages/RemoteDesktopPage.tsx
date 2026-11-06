import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import type { KeyboardEvent as ReactKeyboardEvent, MouseEvent as ReactMouseEvent } from "react";
import { Badge, Button, Checkbox, MessageBar, Text, makeStyles, tokens } from "@/ui/fluent";
import {
  ArrowClockwise24Regular, Desktop24Regular, PlugConnected24Regular,
  Stop24Regular, VideoClip24Regular,
} from "@fluentui/react-icons";
import { useShell } from "@/app/AppProvider";
import { useAppState } from "@/app/state";
import PageShell from "@/app/PageShell";
import { PageColumns, PageStack } from "@/app/PageLayout";
import Panel from "@/ui/Panel";
import EmptyState from "@/ui/EmptyState";
import type { Peer, RemoteDesktopSession, RemoteDesktopState } from "@/api";
import { DEVICE_ONLINE_SECONDS, REMOTE_DESKTOP_CONNECT_TIMEOUT_MS } from "@/lib/constants";

const useStyles = makeStyles({
  row: { display: "flex", alignItems: "center", gap: "8px", minWidth: 0, flexWrap: "wrap" },
  peer: { display: "grid", gridTemplateColumns: "minmax(0, 1fr) auto", alignItems: "center", gap: "8px", padding: "10px 0", borderBottom: "1px solid " + tokens.colorNeutralStroke2, "&:last-child": { borderBottom: 0 } },
  peerText: { display: "grid", gap: "3px", minWidth: 0 },
  address: { overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap", color: tokens.colorNeutralForeground3, fontFamily: tokens.fontFamilyMonospace, fontSize: tokens.fontSizeBase200 },
  viewer: { minWidth: 0 },
  canvasWrap: { display: "grid", width: "100%", minWidth: 0, height: "min(62vh, 700px)", minHeight: "280px", maxHeight: "calc(100vh - 220px)", boxSizing: "border-box", padding: "8px", placeItems: "center", overflow: "hidden", borderRadius: tokens.borderRadiusLarge, backgroundColor: tokens.colorNeutralBackgroundInverted },
  canvas: { display: "block", width: "auto", height: "auto", maxWidth: "100%", maxHeight: "100%", objectFit: "contain", outline: "none", "&:focus-visible": { boxShadow: "0 0 0 2px " + tokens.colorStrokeFocus2 } },
  empty: { minHeight: "220px" },
  sessions: { display: "flex", gap: "6px", flexWrap: "wrap" },
  sessionButton: { maxWidth: "100%", minWidth: 0, overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" },
  note: { minWidth: 0, color: tokens.colorNeutralForeground3, fontSize: tokens.fontSizeBase200, overflowWrap: "anywhere" },
  errorMessage: { minWidth: 0, overflowWrap: "anywhere", "& *": { overflowWrap: "anywhere", minWidth: 0 } },
});

type ActiveSession = RemoteDesktopSession & { label: string; connected: boolean };

export default function RemoteDesktopPage() {
  const styles = useStyles();
  const { notify } = useShell();
  const appState = useAppState();
  const canvasRef = useRef<HTMLCanvasElement>(null);
  const socketRef = useRef<WebSocket | null>(null);
  const sessionsRef = useRef<ActiveSession[]>([]);
  const dimensionsRef = useRef({ width: 0, height: 0 });
  const lastMouseRef = useRef(0);
  const connectTimersRef = useRef<Set<number>>(new Set());
  const [state, setState] = useState<RemoteDesktopState | null>(null);
  const [busy, setBusy] = useState(false);
  const [sessions, setSessions] = useState<ActiveSession[]>([]);
  const [activeID, setActiveID] = useState("");
  const [streamState, setStreamState] = useState("未连接桌面");
  const [error, setError] = useState("");
  const active = useMemo(() => sessions.find((item) => item.id === activeID) ?? null, [sessions, activeID]);
  const devices = useMemo(() => {
    const now = Date.now() / 1000;
    return appState.devices.filter((device) => device.id && device.address && device.seen > 0 && now - device.seen < DEVICE_ONLINE_SECONDS);
  }, [appState.devices]);

  useEffect(() => { sessionsRef.current = sessions; }, [sessions]);

  const refresh = useCallback(async () => {
    const api = window.go?.main?.App;
    if (!api) { setError("请在 GeneralStore 桌面版中使用远程桌面"); return; }
    setBusy(true);
    setError("");
    try {
      const next = await api.RemoteDesktopStatus();
      setState(next);
      if (next.error) setError(next.error);
    } catch (cause) {
      setError(String(cause));
    } finally {
      setBusy(false);
    }
  }, []);

  useEffect(() => { void refresh(); }, [refresh]);

  useEffect(() => {
    const off = window.runtime?.EventsOn("remote-desktop", (event: any) => {
      const id = String(event?.session_id ?? "");
      if (!id) return;
      if (event?.connected) setSessions((current) => current.some((item) => item.id === id && !item.connected) ? current.map((item) => item.id === id ? { ...item, connected: true } : item) : current);
      if (event?.name === "error" && event?.message) setError(String(event.message));
      else if (event?.name === "msgbox" && event?.type === "error") setError([event.title, event.text].filter(Boolean).join("："));
      else if (event?.data === "close") setSessions((current) => current.filter((item) => item.id !== id || item.connected));
    });
    return () => {
      off?.();
      socketRef.current?.close();
      for (const id of connectTimersRef.current) window.clearTimeout(id);
      connectTimersRef.current.clear();
      for (const item of sessionsRef.current) void window.go?.main?.App.RemoteDesktopCloseSession(item.id);
    };
  }, [refresh]);

  useEffect(() => {
    socketRef.current?.close();
    socketRef.current = null;
    dimensionsRef.current = { width: 0, height: 0 };
    const canvas = canvasRef.current;
    const ctx = canvas?.getContext("2d", { alpha: false });
    if (canvas && ctx) { canvas.width = 0; canvas.height = 0; }
    if (!active) { setStreamState("未连接桌面"); return; }
    setStreamState("正在连接画面…");
    let socket: WebSocket;
    try { socket = new WebSocket(active.stream_url); }
    catch (cause) { setStreamState("画面连接失败"); setError(String(cause)); return; }
    socket.binaryType = "arraybuffer";
    socketRef.current = socket;
    socket.onopen = () => setStreamState("画面已连接");
    socket.onmessage = (message) => {
      if (!(message.data instanceof ArrayBuffer) || message.data.byteLength < 16) return;
      const bytes = new Uint8Array(message.data);
      const view = new DataView(message.data);
      const width = view.getUint32(0, false);
      const height = view.getUint32(4, false);
      const stride = view.getUint32(8, false);
      const length = view.getUint32(12, false);
      if (!width || !height || width > 32768 || height > 32768 || stride < width * 4 || length > bytes.byteLength - 16 || stride * height > length) return;
      const target = canvasRef.current;
      const context = target?.getContext("2d", { alpha: false });
      if (!target || !context) return;
      if (target.width !== width || target.height !== height) {
        target.width = width;
        target.height = height;
        dimensionsRef.current = { width, height };
      }
      const rgba = new Uint8ClampedArray(new ArrayBuffer(width * height * 4));
      if (stride === width * 4) {
        rgba.set(bytes.subarray(16, 16 + width * height * 4));
      } else {
        for (let row = 0; row < height; row++) rgba.set(bytes.subarray(16 + row * stride, 16 + row * stride + width * 4), row * width * 4);
      }
      context.putImageData(new ImageData(rgba, width, height), 0, 0);
      setSessions((current) => current.some((item) => item.id === active.id && !item.connected) ? current.map((item) => item.id === active.id ? { ...item, connected: true } : item) : current);
      setStreamState((current) => current === "画面已连接" ? current : "画面已连接");
    };
    socket.onerror = () => setStreamState("画面连接失败");
    socket.onclose = () => { if (socketRef.current === socket) setStreamState("画面已断开"); };
    return () => { socket.close(); if (socketRef.current === socket) socketRef.current = null; };
  }, [activeID, active?.id, active?.stream_url]);

  async function toggleHost(checked: boolean) {
    const api = window.go?.main?.App;
    if (!api) return;
    setBusy(true);
    setError("");
    try {
      await api.RemoteDesktopSetHostEnabled(checked);
      await refresh();
      notify(checked ? "本机已开启远程控制申请，每次连接都需要你批准" : "本机远程控制接入已关闭", "success");
    } catch (cause) { setError(String(cause)); }
    finally { setBusy(false); }
  }

  async function connect(peer: Peer) {
    const api = window.go?.main?.App;
    if (!api || !peer.id) { setError("请从设备总览中选择一台在线设备"); return; }
    setBusy(true);
    setError("");
    try {
      const created = await api.RemoteDesktopConnectPeer(peer.id);
      const item: ActiveSession = { ...created, label: peer.name || peer.address, connected: false };
      setSessions((current) => [...current, item]);
      setActiveID(item.id);
      setStreamState("正在建立连接");
      notify(`已向 ${peer.name || peer.address} 发起远程控制申请，请等待对端授权`, "info");
      const timer = window.setTimeout(() => {
        connectTimersRef.current.delete(timer);
        const still = sessionsRef.current.find((s) => s.id === item.id && !s.connected);
        if (still) {
          setError(`${item.label} 未在 30 秒内批准：请确认对方已开启“允许其他局域网设备申请控制本机”，或对方应用未运行`);
          void closeSession(item.id);
        }
      }, REMOTE_DESKTOP_CONNECT_TIMEOUT_MS);
      connectTimersRef.current.add(timer);
    } catch (cause) { setError(String(cause)); }
    finally { setBusy(false); }
  }

  async function closeSession(id: string) {
    const api = window.go?.main?.App;
    if (!api) return;
    try { await api.RemoteDesktopCloseSession(id); }
    catch (cause) { setError(String(cause)); }
    setSessions((current) => {
      const next = current.filter((item) => item.id !== id);
      if (id === activeID) setActiveID(next.length ? next[next.length - 1].id : "");
      return next;
    });
  }

  function canvasPoint(event: ReactMouseEvent<HTMLCanvasElement>) {
    const rect = event.currentTarget.getBoundingClientRect();
    const size = dimensionsRef.current;
    return { x: Math.max(0, Math.min(size.width - 1, Math.round((event.clientX - rect.left) * size.width / rect.width))), y: Math.max(0, Math.min(size.height - 1, Math.round((event.clientY - rect.top) * size.height / rect.height))) };
  }

  function sendMouse(event: ReactMouseEvent<HTMLCanvasElement>, type: string, button = "") {
    if (!active) return;
    const now = performance.now();
    if (type === "move" && now - lastMouseRef.current < 16) return;
    lastMouseRef.current = now;
    const point = canvasPoint(event);
    const payload: Record<string, string> = { type, x: String(point.x), y: String(point.y) };
    if (button) payload.buttons = button;
    void window.go?.main?.App.RemoteDesktopSendMouse(active.id, payload).catch((cause) => setError(String(cause)));
  }

  function onKeyDown(event: ReactKeyboardEvent<HTMLCanvasElement>) {
    if (!active) return;
    if (event.key.length === 1 && !event.ctrlKey && !event.altKey && !event.metaKey) {
      event.preventDefault();
      void window.go?.main?.App.RemoteDesktopSendText(active.id, event.key);
      return;
    }
    const key = ({ ArrowLeft: "Left", ArrowRight: "Right", ArrowUp: "Up", ArrowDown: "Down", " ": "Space", Backspace: "Backspace", Delete: "Delete", Escape: "Escape", Enter: "Return", Tab: "Tab", Home: "Home", End: "End", PageUp: "Page_Up", PageDown: "Page_Down" } as Record<string, string>)[event.key] ?? event.key;
    event.preventDefault();
    void window.go?.main?.App.RemoteDesktopSendKey(active.id, key, true, true, event.altKey, event.ctrlKey, event.shiftKey, event.metaKey);
  }

  return (
    <PageShell title="远程桌面" subtitle="局域网内直接查看和控制另一台 Windows 设备" actions={<Button size="small" icon={<ArrowClockwise24Regular />} disabled={busy} onClick={() => void refresh()}>刷新状态</Button>}>
      {!state ? <MessageBar className={styles.errorMessage} intent="info">正在读取远程桌面状态…</MessageBar> : null}
      {error ? <div className={styles.errorMessage}><MessageBar intent="error">{error}</MessageBar></div> : null}
      <PageColumns variant="remote">
        <PageStack>
          <Panel title="本机授权" icon={<Desktop24Regular />}>
            <PageStack>
              <Checkbox disabled={busy || !state?.supported || !state.initialized} checked={!!state?.host?.enabled} onChange={(_, data) => void toggleHost(!!data.checked)} label="允许其他局域网设备申请控制本机" />
              <Text className={styles.note}>每次连接都需要本机确认；同意只对这次会话有效。关闭后，本机不会接受远程控制申请。</Text>
            </PageStack>
          </Panel>

          <Panel title="设备总览中的局域网设备" icon={<PlugConnected24Regular />} actions={<Button size="small" appearance="subtle" icon={<ArrowClockwise24Regular />} disabled={busy} onClick={() => void refresh()} aria-label="刷新设备" />}>
            <PageStack>
              {devices.length ? devices.map((peer) => (
                <div key={peer.id} className={styles.peer}>
                  <div className={styles.peerText}>
                    <Text>{peer.name || "局域网设备"}</Text>
                    <Text className={styles.address}>{peer.address}</Text>
                  </div>
                  <Button size="small" appearance="primary" disabled={busy || !state?.supported || !state.initialized} onClick={() => void connect(peer)}>申请控制</Button>
                </div>
              )) : <EmptyState className={styles.empty} icon={<Desktop24Regular />} title="暂无在线局域网设备" text="先在设备总览中确认对端已出现；对端也需开启远程控制申请。" />}
            </PageStack>
          </Panel>
        </PageStack>

        <Panel title="远程画面" icon={<VideoClip24Regular />} actions={active ? <Button size="small" appearance="subtle" icon={<Stop24Regular />} onClick={() => void closeSession(active.id)}>断开</Button> : null}>
          <PageStack className={styles.viewer}>
            {sessions.length ? <div className={styles.sessions}>{sessions.map((item) => <Button key={item.id} size="small" className={styles.sessionButton} appearance={item.id === activeID ? "primary" : "subtle"} onClick={() => setActiveID(item.id)}>{item.label}{item.connected ? " · 已连接" : " · 连接中"}</Button>)}</div> : null}
            <div className={styles.row}><Badge appearance="tint" color={active?.connected ? "success" : "subtle"}>{active ? streamState : "未连接"}</Badge><Text className={styles.note}>{active ? "点击画面后可使用键盘和鼠标" : "在左侧选择设备开始连接"}</Text></div>
            {active ? <div className={styles.canvasWrap}>
              <canvas ref={canvasRef} className={styles.canvas} tabIndex={0} aria-label="远程桌面画面" onFocus={() => void window.go?.main?.App.RemoteDesktopSetFocus(active.id, true)} onBlur={() => void window.go?.main?.App.RemoteDesktopSetFocus(active.id, false)} onKeyDown={onKeyDown} onContextMenu={(event) => event.preventDefault()} onMouseMove={(event) => sendMouse(event, "move")} onMouseDown={(event) => { event.currentTarget.focus(); sendMouse(event, "down", event.button === 2 ? "right" : event.button === 1 ? "wheel" : "left"); }} onMouseUp={(event) => sendMouse(event, "up", event.button === 2 ? "right" : event.button === 1 ? "wheel" : "left")} onWheel={(event) => { const point = canvasPoint(event); void window.go?.main?.App.RemoteDesktopSendMouse(active.id, { type: "wheel", x: String(point.x), y: String(Math.sign(event.deltaY) * 120) }); }} />
            </div> : <EmptyState className={styles.empty} icon={<Desktop24Regular />} title="暂无远程会话" text="在左侧选择设备开始连接" />}
          </PageStack>
        </Panel>
      </PageColumns>
    </PageShell>
  );
}
