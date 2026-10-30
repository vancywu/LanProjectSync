import { createContext, useCallback, useContext, useEffect, useId, useMemo, useState } from "react";
import type { ReactNode } from "react";
import {
  Button,
  Dialog,
  DialogActions,
  DialogBody,
  DialogContent,
  DialogSurface,
  DialogTitle,
  FluentProvider,
  Toaster,
  useToastController,
} from "@fluentui/react-components";
import { darkTheme, lightTheme } from "@/theme";
import { setNotifier, startAppState, type NoticeIntent } from "./state";

type ColorMode = "light" | "dark";
type ConfirmRequest = { title: string; text: string; action: () => void };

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
    document.documentElement.dataset.theme = mode;
    document.documentElement.style.colorScheme = mode;
    localStorage.setItem("lps.theme", mode);
  }, [mode]);

  const toggleMode = useCallback(() => setMode((value) => (value === "dark" ? "light" : "dark")), []);
  const ask = useCallback((title: string, text: string, action: () => void) => {
    setConfirm({ title, text, action });
  }, []);

  const value = useMemo(() => ({ mode, toggleMode, ask, notify }), [mode, toggleMode, ask, notify]);

  return (
    <FluentProvider theme={mode === "dark" ? darkTheme : lightTheme} style={{ height: "100%" }}>
      <ShellContext.Provider value={value}>
        {children}
        <Toaster toasterId={toasterId} position="bottom-end" />
        <Dialog open={!!confirm} onOpenChange={(_, data) => { if (!data.open) setConfirm(null); }}>
          <DialogSurface>
            <DialogBody>
              <DialogTitle>{confirm?.title}</DialogTitle>
              <DialogContent>{confirm?.text}</DialogContent>
              <DialogActions>
                <Button appearance="secondary" onClick={() => setConfirm(null)}>取消</Button>
                <Button appearance="primary" onClick={() => { const action = confirm?.action; setConfirm(null); action?.(); }}>确认</Button>
              </DialogActions>
            </DialogBody>
          </DialogSurface>
        </Dialog>
      </ShellContext.Provider>
    </FluentProvider>
  );
}

export function useShell(): AppShellContext {
  const value = useContext(ShellContext);
  if (!value) throw new Error("useShell must be used inside AppProvider");
  return value;
}