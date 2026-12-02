import { forwardRef, useEffect, useImperativeHandle, useRef, useState } from "react";
import { Terminal } from "@xterm/xterm";
import { FitAddon } from "@xterm/addon-fit";
import { SearchAddon } from "@xterm/addon-search";
import "@xterm/xterm/css/xterm.css";
import { Button, Input, makeStyles, tokens } from "@/ui/fluent";
import { Dismiss24Regular, Search24Regular } from "@fluentui/react-icons";
import * as api from "@/api";
import { useShell } from "@/app/AppProvider";
import { xtermTheme } from "./themes";
import type { TerminalSettings } from "./settings";
import { TERMINAL_SCROLLBACK, TERMINAL_RETRY_BASE_MS, TERMINAL_RETRY_MAX_MS } from "@/lib/constants";

const useStyles = makeStyles({
  root: { position: "relative", display: "flex", flexDirection: "column", minHeight: 0, minWidth: 0, height: "100%" },
  host: { flex: 1, minHeight: 0, padding: "6px 0 0 8px" },
  search: {
    position: "absolute",
    top: "8px",
    right: "14px",
    display: "flex",
    gap: "6px",
    alignItems: "center",
    padding: "6px",
    backgroundColor: tokens.colorNeutralBackground1,
    border: "1px solid " + tokens.colorNeutralStroke2,
    borderRadius: "10px",
    boxShadow: "var(--gs-dialog-shadow, " + tokens.shadow8 + ")",
    zIndex: 5,
  },
  error: {
    position: "absolute",
    left: "10px",
    bottom: "8px",
    display: "flex",
    alignItems: "center",
    gap: "8px",
    color: tokens.colorPaletteRedForeground1,
    fontSize: tokens.fontSizeBase200,
    backgroundColor: tokens.colorNeutralBackground1,
    border: "1px solid " + tokens.colorNeutralStroke2,
    padding: "5px 10px",
    borderRadius: "10px",
    boxShadow: "var(--gs-dialog-shadow, " + tokens.shadow8 + ")",
  },
});

export interface TerminalPaneHandle {
  copy: () => Promise<void>;
  paste: () => Promise<void>;
  selectAll: () => void;
  clear: () => void;
  focus: () => void;
  search: () => void;
}

interface Props {
  hostKey: string;
  sessionId: string;
  readOnly?: boolean;
  settings: TerminalSettings;
  onExit: (code: number, state?: string) => void;
  onContextMenu: (event: { x: number; y: number; hasSelection: boolean }) => void;
}

function decode(value: string): Uint8Array {
  const binary = atob(value);
  const bytes = new Uint8Array(binary.length);
  for (let index = 0; index < binary.length; index += 1) bytes[index] = binary.charCodeAt(index);
  return bytes;
}
function encode(value: Uint8Array): string {
  let text = "";
  for (let index = 0; index < value.length; index += 8192) text += String.fromCharCode(...value.subarray(index, index + 8192));
  return btoa(text);
}

const TerminalPane = forwardRef<TerminalPaneHandle, Props>(function TerminalPane({ hostKey, sessionId, settings, onExit, onContextMenu, readOnly }, ref) {
  const styles = useStyles();
  const { ask } = useShell();
  const host = useRef<HTMLDivElement>(null);
  const termRef = useRef<Terminal | null>(null);
  const fitRef = useRef<FitAddon | null>(null);
  const searchRef = useRef<SearchAddon | null>(null);
  const queue = useRef<Uint8Array[]>([]);
  const writing = useRef(false);
  const timer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const resizeTimer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const onExitRef = useRef(onExit);
  onExitRef.current = onExit;
  const initialSettingsRef = useRef(settings);
  initialSettingsRef.current = settings;
  const [error, setError] = useState("");
  const [retryAvailable, setRetryAvailable] = useState(false);
  const [retryCount, setRetryCount] = useState(0);
  const [searchOpen, setSearchOpen] = useState(false);
  const [searchText, setSearchText] = useState("");

  function sendInput(bytes: Uint8Array) {
    if (queue.current.reduce((total, chunk) => total + chunk.length, 0) + bytes.length > 512 * 1024) { setError("输入过多，请分批粘贴"); return; }
    for (let index = 0; index < bytes.length; index += 8192) queue.current.push(bytes.slice(index, index + 8192));
    if (!timer.current) {
      timer.current = setTimeout(() => { timer.current = undefined; void flush(); }, 16);
    }
  }

  async function flush() {
    if (writing.current) return;
    writing.current = true;
    try {
      while (queue.current.length) {
        let merged = queue.current.shift()!;
        while (queue.current.length && merged.length + queue.current[0].length <= 16 * 1024) {
          const next = queue.current.shift()!;
          const combined = new Uint8Array(merged.length + next.length);
          combined.set(merged); combined.set(next, merged.length); merged = combined;
        }
        await api.terminal(hostKey, { op: "input", id: sessionId, data: encode(merged) });
      }
    } catch (cause) {
      setError(String(cause).replace(/^Error: /, ""));
    } finally {
      writing.current = false;
      if (queue.current.length) void flush();
    }
  }

  async function resizeRemote() {
    clearTimeout(resizeTimer.current);
    resizeTimer.current = setTimeout(() => {
      const term = termRef.current;
      if (!term) return;
      void api.terminal(hostKey, { op: "resize", id: sessionId, cols: term.cols, rows: term.rows }).catch(() => undefined);
    }, 120);
  }

  function fit() {
    const term = termRef.current;
    const element = host.current;
    const addon = fitRef.current;
    if (!term || !element || !addon || !element.clientWidth || !element.clientHeight) return;
    try {
      const dims = addon.proposeDimensions();
      if (!dims || !Number.isFinite(dims.cols) || !Number.isFinite(dims.rows)) return;
      const cols = Math.max(20, Math.min(400, dims.cols));
      const rows = Math.max(5, Math.min(200, dims.rows));
      if (!readOnly && (cols !== term.cols || rows !== term.rows)) { term.resize(cols, rows); void resizeRemote(); }
    } catch { /* hidden pane has no measurable size */ }
  }

  useEffect(() => {
    if (!host.current) return;
    const initial = initialSettingsRef.current;
    const term = new Terminal({
      fontFamily: initial.fontFamily,
      fontSize: initial.fontSize,
      lineHeight: initial.lineHeight,
      cursorBlink: initial.cursorBlink,
      theme: xtermTheme(initial.theme) as never,
      allowProposedApi: true,
      scrollback: TERMINAL_SCROLLBACK,
      convertEol: false,
    });
    const fitAddon = new FitAddon();
    const searchAddon = new SearchAddon();
    term.loadAddon(fitAddon);
    term.loadAddon(searchAddon);
    term.open(host.current);
    term.options.theme = xtermTheme(initial.theme) as never;
    termRef.current = term; fitRef.current = fitAddon; searchRef.current = searchAddon;
    fit();
    if (!readOnly) term.focus();
    const subscription = readOnly ? undefined : term.onData((data) => sendInput(new TextEncoder().encode(data)));
    term.attachCustomKeyEventHandler((event) => {
      if (event.type !== "keydown") return true;
      if (event.metaKey && !event.ctrlKey && !event.altKey && !event.shiftKey && event.key.toLowerCase() === "c" && term.hasSelection()) { void copySelection(); return false; }
      if (!readOnly && event.metaKey && !event.ctrlKey && !event.altKey && !event.shiftKey && event.key.toLowerCase() === "v") { void pasteClipboard(); return false; }
      if ((event.ctrlKey || event.metaKey) && event.shiftKey && event.key.toLowerCase() === "c") { void copySelection(); return false; }
      if (!readOnly && (event.ctrlKey || event.metaKey) && event.shiftKey && event.key.toLowerCase() === "v") { void pasteClipboard(); return false; }
      if ((event.ctrlKey || event.metaKey) && !event.shiftKey && event.key.toLowerCase() === "f") { setSearchOpen(true); return false; }
      return true;
    });
    const observer = new ResizeObserver(() => fit());
    observer.observe(host.current);
    return () => {
      observer.disconnect();
      subscription?.dispose();
      clearTimeout(timer.current);
      clearTimeout(resizeTimer.current);
      term.dispose();
      termRef.current = null;
      fitRef.current = null;
      searchRef.current = null;
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [sessionId, hostKey, readOnly]);

  useEffect(() => {
    const term = termRef.current;
    if (!term) return;
    term.options.fontFamily = settings.fontFamily;
    term.options.fontSize = settings.fontSize;
    term.options.lineHeight = settings.lineHeight;
    term.options.cursorBlink = settings.cursorBlink;
    term.options.theme = xtermTheme(settings.theme) as never;
    fit();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [settings.fontFamily, settings.fontSize, settings.lineHeight, settings.cursorBlink, settings.theme]);

  useEffect(() => {
    let cancelled = false;
    let offset = 0;
    let snapshot = true;
    let failures = 0;
    const sleep = (ms: number) => new Promise<void>((resolve) => setTimeout(resolve, ms));
    void (async () => {
      while (!cancelled) {
        if (document.visibilityState === "hidden") { await sleep(500); continue; }
        try {
          const reply = await api.terminal(hostKey, { op: readOnly ? "poll-local" : "poll", id: sessionId, offset, snapshot });
          if (cancelled) return;
          failures = 0;
          setError("");
          setRetryAvailable(false);
          snapshot = false;
          const term = termRef.current;
          if (reply.reset) {
            term?.reset();
            if (reply.cols && reply.rows) term?.resize(reply.cols, reply.rows);
          }
          if (reply.data && term) term.write(decode(reply.data));
          offset = reply.offset;
          if (reply.state !== "running") { onExitRef.current(reply.exit || 0, reply.state); return; }
          if (!reply.data) await sleep(host.current?.offsetParent === null ? 400 : 80);
        } catch (cause) {
          if (cancelled) return;
          const message = String(cause).replace(/^Error: /, "");
          if (["终端会话不存在", "终端会话不存在或无权访问", "终端权限未批准", "终端已结束"].some((text) => message.includes(text))) {
            onExitRef.current(0, "ended");
            return;
          }
          failures += 1;
          setError("对端连接中断（可能正在更新重启），正在自动重连…");
          if (failures >= 3) setRetryAvailable(true);
          if (offset === 0) snapshot = true;
          const backoff = Math.min(TERMINAL_RETRY_BASE_MS * 2 ** Math.min(failures - 1, 6), TERMINAL_RETRY_MAX_MS);
          await sleep(backoff * (0.9 + Math.random() * 0.2));
        }
      }
    })();
    return () => { cancelled = true; };
  }, [hostKey, sessionId, readOnly, retryCount]);

  async function copySelection() {
    const text = termRef.current?.getSelection() || "";
    if (!text) return;
    try { await api.writeLocalClipboard(text); } catch { /* clipboard unavailable */ }
  }
  async function pasteClipboard() {
    try {
      const text = await api.readLocalClipboard();
      if (!text) return;
      if ((text.match(/\n/g) || []).length > 1) {
        ask("发送多行内容", "将多行内容发送到对端终端，继续？", () => {
          sendInput(new TextEncoder().encode(text));
          termRef.current?.focus();
        });
        return;
      }
      sendInput(new TextEncoder().encode(text));
      termRef.current?.focus();
    } catch (cause) { setError(String(cause).replace(/^Error: /, "")); }
  }

  useImperativeHandle(ref, () => ({
    copy: copySelection,
    paste: pasteClipboard,
    selectAll: () => termRef.current?.selectAll(),
    clear: () => { termRef.current?.clear(); termRef.current?.focus(); },
    focus: () => termRef.current?.focus(),
    search: () => setSearchOpen(true),
  }));

  return (
    <div
      className={styles.root}
      style={{ backgroundColor: xtermTheme(settings.theme).background }}
      onContextMenu={(event) => {
        event.preventDefault();
        onContextMenu({ x: event.clientX, y: event.clientY, hasSelection: !!termRef.current?.getSelection() });
      }}
    >
      <div ref={host} className={styles.host} />
      {searchOpen ? (
        <div className={styles.search}>
          <Input
            size="small"
            autoFocus
            value={searchText}
            placeholder="查找"
            style={{ width: 150 }}
            onChange={(_, data) => { setSearchText(data.value); if (data.value) searchRef.current?.findNext(data.value); }}
            onKeyDown={(event) => {
              if (event.key === "Enter") { if (event.shiftKey) searchRef.current?.findPrevious(searchText); else searchRef.current?.findNext(searchText); }
              if (event.key === "Escape") setSearchOpen(false);
            }}
          />
          <Button size="small" icon={<Search24Regular />} onClick={() => searchRef.current?.findNext(searchText)} aria-label="下一个" />
          <Button size="small" icon={<Dismiss24Regular />} onClick={() => setSearchOpen(false)} aria-label="关闭查找" />
        </div>
      ) : null}
      {error ? (
        <div className={styles.error}>
          <span>{error}</span>
          {retryAvailable ? (
            <Button size="small" onClick={() => { setError(""); setRetryAvailable(false); setRetryCount((value) => value + 1); }}>
              立即重连
            </Button>
          ) : null}
        </div>
      ) : null}
    </div>
  );
});

export default TerminalPane;
