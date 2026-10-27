/**
 * 终端工作区的持久化层：类型定义、localStorage 读写、以及从旧版本数据里
 * 尽力恢复的原样校验。
 *
 * 这些函数原本和 950 行的状态机挤在 useWorkspace.ts 里。它们的共同点是
 * 不依赖 Vue 的响应式对象——输入是 JSON，输出是校验过的结构，所以单独
 * 放在一个文件里，改持久化格式时不必先读懂标签页状态机。
 */

export type HostRef = {
  key: string;
  name: string;
  address: string;
  online: boolean;
  os?: string;
  note?: string;
  projects?: { id: string; name: string }[];
};

export type Pane = {
  id: string;
  sessionId: string;
  shell: string;
  /** Name reported by the remote terminal host, made unique for display. */
  name: string;
  /** Remote project id used as the shell working directory, when known. */
  project: string;
  /** Project-relative directory used as the shell working directory. */
  dir: string;
  title: string;
  state: string;
  exit: number;
};

export type WorkspaceTab = {
  id: string;
  kind: "center" | "terminal" | "files" | "send" | "sync" | "history" | "settings" | "receive" | "assistant";
  title: string;
  /** True when the user typed the terminal name; automatic names still follow the remote. */
  customTitle?: boolean;
  host?: HostRef;
  /** Remote project selected when the terminal was opened. */
  project?: string;
  projectName?: string;
  dir?: string;
  panes: Pane[];
  activePane: string;
  layout: "row" | "column";
  ratio: number;
  status: "idle" | "requesting" | "waiting" | "rejected" | "ready" | "error" | "suspended";
  message: string;
  maximized: boolean;
  createdAt: number;
};

export type TerminalSettings = {
  fontFamily: string;
  fontSize: number;
  lineHeight: number;
  shell: "powershell" | "cmd";
  theme: string;
  cursorBlink: boolean;
};

export const SETTINGS_KEY = "lps.terminal.settings.v1";
export const QUICK_KEY = "lps.quick.commands.v1";
export const SUSPENDED_KEY = "lps.terminal.suspended.v1";
export const TERMINAL_TABS_KEY = "lps.terminal.tabs.v1";
export const TITLE_LIMIT = 80;
export const NAME_LIMIT = 256;

export const monoFontOptions = [
  { value: "Cascadia Mono, Consolas, monospace", label: "Cascadia Mono" },
  { value: "Consolas, monospace", label: "Consolas" },
  { value: "JetBrains Mono, Consolas, monospace", label: "JetBrains Mono" },
  { value: "Sarasa Mono SC, Consolas, monospace", label: "Sarasa Mono SC" },
];

export type QuickCommand = { id: string; name: string; command: string; group: string };

export type SuspendedPane = {
  sessionId: string;
  shell: string;
  name?: string;
  project?: string;
  dir?: string;
};

export type SuspendedTerminal = {
  id: string;
  host: HostRef;
  title: string;
  panes: SuspendedPane[];
  createdAt: number;
  project?: string;
  projectName?: string;
  dir?: string;
};

export type PersistedTerminal = {
  title: string;
  customTitle?: boolean;
  host: HostRef;
  project?: string;
  projectName?: string;
  dir?: string;
  panes: SuspendedPane[];
  activePane?: string;
  layout?: "row" | "column";
  ratio?: number;
  status?: "running" | "suspended";
  createdAt?: number;
};

let uidCounter = 0;
export function uid(prefix: string): string {
  uidCounter += 1;
  return `${prefix}-${Date.now().toString(36)}-${uidCounter.toString(36)}${Math.random().toString(36).slice(2, 5)}`;
}

export function cleanText(value: unknown, limit: number): string {
  if (typeof value !== "string" && typeof value !== "number") return "";
  return String(value).replace(/\s+/g, " ").trim().slice(0, limit);
}

export function errorText(error: unknown): string {
  return String(error).replace(/^Error:\s*/, "") || "终端操作失败";
}

export function asHost(value: unknown): HostRef | null {
  if (!value || typeof value !== "object") return null;
  const source = value as Record<string, unknown>;
  const address = cleanText(source.address, NAME_LIMIT);
  const key = cleanText(source.key, NAME_LIMIT) || address;
  if (!key) return null;
  return {
    key,
    name: cleanText(source.name, NAME_LIMIT) || address || key,
    address,
    online: !!source.online,
    os: cleanText(source.os, 64) || undefined,
    note: cleanText(source.note, NAME_LIMIT) || undefined,
  };
}

export function loadSuspended(): SuspendedTerminal[] {
  try {
    const raw = localStorage.getItem(SUSPENDED_KEY);
    if (!raw) return [];
    const parsed = JSON.parse(raw);
    if (!Array.isArray(parsed)) return [];
    const result: SuspendedTerminal[] = [];
    const usedIds = new Set<string>();
    const usedSessions = new Set<string>();
    for (const item of parsed) {
      if (!item || typeof item !== "object") continue;
      const source = item as Record<string, unknown>;
      const host = asHost(source.host);
      if (!host) continue;
      const rawPanes = Array.isArray(source.panes) ? source.panes : [];
      const panes: SuspendedPane[] = [];
      for (const pane of rawPanes) {
        if (!pane || typeof pane !== "object") continue;
        const paneSource = pane as Record<string, unknown>;
        const sessionId = cleanText(paneSource.sessionId, NAME_LIMIT);
        if (!sessionId || usedSessions.has(sessionId)) continue;
        usedSessions.add(sessionId);
        panes.push({
          sessionId,
          shell: paneSource.shell === "cmd" ? "cmd" : "powershell",
          name: cleanText(paneSource.name, NAME_LIMIT) || undefined,
          project: cleanText(paneSource.project, NAME_LIMIT) || undefined,
          dir: cleanText(paneSource.dir, NAME_LIMIT) || undefined,
        });
      }
      if (!panes.length) continue;
      let id = cleanText(source.id, 128) || uid("susp");
      if (usedIds.has(id)) id = uid("susp");
      usedIds.add(id);
      result.push({
        id,
        host,
        title: cleanText(source.title, TITLE_LIMIT) || host.name,
        panes,
        createdAt: Number(source.createdAt) || Date.now(),
        project: cleanText(source.project, NAME_LIMIT) || undefined,
        projectName: cleanText(source.projectName, TITLE_LIMIT) || undefined,
        dir: cleanText(source.dir, NAME_LIMIT) || undefined,
      });
      if (result.length >= 40) break;
    }
    return result;
  } catch {
    return [];
  }
}

export function loadPersistedTabs(): PersistedTerminal[] {
  try {
    const raw = localStorage.getItem(TERMINAL_TABS_KEY);
    if (!raw) return [];
    const parsed = JSON.parse(raw);
    if (!Array.isArray(parsed)) return [];
    const result: PersistedTerminal[] = [];
    const usedSessions = new Set<string>();
    for (const item of parsed) {
      if (!item || typeof item !== "object") continue;
      const source = item as Record<string, unknown>;
      const host = asHost(source.host);
      if (!host) continue;
      const rawPanes = Array.isArray(source.panes) ? source.panes : [];
      const panes: SuspendedPane[] = [];
      for (const pane of rawPanes) {
        if (!pane || typeof pane !== "object") continue;
        const paneSource = pane as Record<string, unknown>;
        const sessionId = cleanText(paneSource.sessionId, NAME_LIMIT);
        if (!sessionId || usedSessions.has(sessionId)) continue;
        usedSessions.add(sessionId);
        panes.push({
          sessionId,
          shell: paneSource.shell === "cmd" ? "cmd" : "powershell",
          name: cleanText(paneSource.name, NAME_LIMIT) || undefined,
          project: cleanText(paneSource.project, NAME_LIMIT) || undefined,
          dir: cleanText(paneSource.dir, NAME_LIMIT) || undefined,
        });
      }
      if (!panes.length) continue;
      const ratio = Number(source.ratio);
      result.push({
        title: cleanText(source.title, TITLE_LIMIT) || host.name,
        customTitle: !!source.customTitle,
        host,
        project: cleanText(source.project, NAME_LIMIT) || undefined,
        projectName: cleanText(source.projectName, TITLE_LIMIT) || undefined,
        dir: cleanText(source.dir, NAME_LIMIT) || undefined,
        panes,
        activePane: cleanText(source.activePane, NAME_LIMIT) || undefined,
        layout: source.layout === "column" ? "column" : "row",
        ratio: Number.isFinite(ratio) ? Math.min(0.85, Math.max(0.15, ratio)) : 0.5,
        status: source.status === "suspended" ? "suspended" : "running",
        createdAt: Number(source.createdAt) || Date.now(),
      });
      if (result.length >= 40) break;
    }
    return result;
  } catch {
    return [];
  }
}

export function load<T>(key: string, fallback: T): T {
  try {
    const raw = localStorage.getItem(key);
    return raw ? { ...fallback, ...JSON.parse(raw) } : fallback;
  } catch {
    return fallback;
  }
}
