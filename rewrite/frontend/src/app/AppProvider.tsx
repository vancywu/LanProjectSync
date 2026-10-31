import { createContext, useCallback, useContext, useEffect, useId, useMemo, useState } from "react";
import type { ReactNode } from "react";
import { Button, FluentProvider, Text, Toaster, useToastController } from "@/ui/fluent";
import { darkTheme, lightTheme } from "@/theme";
import AppDialog from "@/ui/AppDialog";
import { setNotifier, startAppState, type NoticeIntent } from "./state";

type ColorMode = "light" | "dark";
type ConfirmRequest = { title: string; text: string; action: () => void };
type RemoteApprovalPrompt = { request_id: string; peer_id: string; peer_name: string; address: string; expires_in_secs: number };

interface AppShellContext {
  mode: ColorMode;
  toggleMode: () => void;
  ask: (title: string, text: string, action: () => void) => void;
  notify: (text: string, intent?: NoticeIntent) => void;
}

const ShellContext = createContext<AppShellContext | null>(null);

function readMode(): ColorMode {
  return localStorage.getItem("lps.theme") === "dark" ? "dark" : "light";
}

export function AppProvider({ children }: { children: ReactNode }) {
  const [mode, setMode] = useState<ColorMode>(readMode);
  const [confirm, setConfirm] = useState<ConfirmRequest | null>(null);
  const [remoteApprovals, setRemoteApprovals] = useState<RemoteApprovalPrompt[]>([]);
  const [respondingToRemoteApproval, setRespondingToRemoteApproval] = useState(false);
  const toasterId = useId();
  const { dispatchToast } = useToastController(toasterId);

  const notify = useCallback((text: string, intent: NoticeIntent = "info") => {
    dispatchToast(text, { intent, timeout: 4200 });
  }, [dispatchToast]);

  useEffect(() => {
    setNotifier(notify);
    startAppState();
    return () => setNotifier(null);
  }, [notify]);

  useEffect(() => {
    const off = window.runtime?.EventsOn("remote-desktop", (event: any) => {
      if (event?.type !== "authorization_request" || !event?.request_id) return;
      const request: RemoteApprovalPrompt = {
        request_id: String(event.request_id),
        peer_id: String(event.peer_id ?? ""),
        peer_name: String(event.peer_name ?? "未知设备"),
        address: String(event.address ?? "未知地址"),
        expires_in_secs: Number(event.expires_in_secs) || 60,
      };
      setRemoteApprovals((current) => current.some((item) => item.request_id === request.request_id) ? current : [...current, request]);
    });
    return () => off?.();
  }, []);

  useEffect(() => {
    document.documentElement.dataset.theme = mode;
    document.documentElement.style.colorScheme = mode;
    localStorage.setItem("lps.theme", mode);
  }, [mode]);

  const toggleMode = useCallback(() => setMode((value) => (value === "dark" ? "light" : "dark")), []);
  const ask = useCallback((title: string, text: string, action: () => void) => {
    setConfirm({ title, text, action });
  }, []);

  async function respondToRemoteApproval(approved: boolean) {
    const request = remoteApprovals[0];
    if (!request || respondingToRemoteApproval) return;
    setRespondingToRemoteApproval(true);
    try {
      const api = window.go?.main?.App;
      if (!api) throw new Error("授权服务不可用，请在 GeneralStore 桌面版中处理");
      await api.RemoteDesktopDecideAuthorization(request.request_id, approved);
      notify(approved ? `已允许 ${request.peer_name} 控制本机一次` : `已拒绝 ${request.peer_name} 的远程控制申请`, approved ? "success" : "info");
    } catch (error) {
      notify(String(error), "warning");
    } finally {
      setRemoteApprovals((current) => current.filter((item) => item.request_id !== request.request_id));
      setRespondingToRemoteApproval(false);
    }
  }

  const value = useMemo(() => ({ mode, toggleMode, ask, notify }), [mode, toggleMode, ask, notify]);

  return (
    <FluentProvider theme={mode === "dark" ? darkTheme : lightTheme} style={{ height: "100%" }}>
      <ShellContext.Provider value={value}>
        {children}
        <Toaster toasterId={toasterId} position="bottom-end" />
        <AppDialog
          open={!!confirm}
          onClose={() => setConfirm(null)}
          title={confirm?.title || ""}
          size="small"
          closable={false}
          footer={<>
            <Button appearance="secondary" onClick={() => setConfirm(null)}>取消</Button>
            <Button appearance="primary" onClick={() => { const action = confirm?.action; setConfirm(null); action?.(); }}>确认</Button>
          </>}
        >
          {confirm?.text}
        </AppDialog>
        <AppDialog
          open={remoteApprovals.length > 0 && !confirm}
          onClose={() => void respondToRemoteApproval(false)}
          title="远程控制申请"
          size="small"
          closable={false}
          footer={<>
            <Button appearance="secondary" disabled={respondingToRemoteApproval} onClick={() => void respondToRemoteApproval(false)}>拒绝</Button>
            <Button appearance="primary" disabled={respondingToRemoteApproval} onClick={() => void respondToRemoteApproval(true)}>允许一次</Button>
          </>}
        >
          {remoteApprovals[0] ? <>
            <Text>{remoteApprovals[0].peer_name} 请求控制本机。</Text>
            <Text>来源地址：{remoteApprovals[0].address}</Text>
            {remoteApprovals[0].peer_id ? <Text>设备标识：{remoteApprovals[0].peer_id}</Text> : null}
            <Text>允许后，对方可在本次会话中使用鼠标和键盘。此授权不会记住，下次连接仍需重新批准。请求将在约 {remoteApprovals[0].expires_in_secs} 秒后失效。</Text>
          </> : null}
        </AppDialog>
      </ShellContext.Provider>
    </FluentProvider>
  );
}

export function useShell(): AppShellContext {
  const value = useContext(ShellContext);
  if (!value) throw new Error("useShell must be used inside AppProvider");
  return value;
}
