import type { SuspendedTerminal, WorkspaceTab } from "../composables/useWorkspace";

export const MAX_TERMINAL_TABS = 8;
export const MAX_TAB_PANES = 4;
/** Upper bound for xterm WebGL contexts; the rest fall back to the DOM renderer. */
export const MAX_WEBGL_PANES = 6;

export type TerminalTone = "running" | "waiting" | "error" | "sleeping" | "idle";
export type TerminalConnectionTone = "online" | "waiting" | "error" | "muted";

const TITLE_LIMIT = 80;

function normalize(value: string): string {
  return value.replace(/\s+/g, " ").trim();
}

/**
 * Appends " · 2", " · 3", ... until the name is free. A name that already ends
 * with an auto suffix keeps increasing that suffix instead of nesting it.
 */
export function uniqueTerminalName(base: string, used: Iterable<string>): string {
  const clean = normalize(base).slice(0, TITLE_LIMIT) || "终端";
  const taken = new Set<string>();
  for (const value of used) {
    const key = normalize(String(value ?? "")).toLocaleLowerCase();
    if (key) taken.add(key);
  }
  if (!taken.has(clean.toLocaleLowerCase())) return clean;
  let stem = clean;
  let next = 2;
  const suffix = clean.match(/^(.*?)\s*·\s*(\d+)\s*$/);
  if (suffix && suffix[1].trim()) {
    stem = suffix[1].trim();
    const parsed = Number(suffix[2]);
    next = Number.isFinite(parsed) && parsed >= 1 ? parsed + 1 : 2;
  }
  for (let guard = 0; guard < 10000; guard += 1) {
    const candidate = `${stem} · ${next}`;
    if (!taken.has(candidate.toLocaleLowerCase())) return candidate;
    next += 1;
  }
  return `${stem} · ${next}`;
}

export function allPanesEnded(tab: Pick<WorkspaceTab, "panes">): boolean {
  return (
    tab.panes.length > 0 &&
    tab.panes.every((pane) => pane.state !== "running" && pane.state !== "suspended")
  );
}

export function terminalTone(tab: WorkspaceTab): TerminalTone {
  if (tab.status === "suspended") return "sleeping";
  if (tab.status === "waiting" || tab.status === "requesting") return "waiting";
  if (tab.status === "rejected" || tab.status === "error") return "error";
  if (allPanesEnded(tab)) return "idle";
  return tab.panes.length ? "running" : "idle";
}

export function terminalStateText(tab: WorkspaceTab): string {
  if (tab.status === "suspended") return "已挂起";
  if (tab.status === "requesting") return "申请授权";
  if (tab.status === "waiting") return "等待授权";
  if (tab.status === "rejected") return "授权被拒绝";
  if (tab.status === "error") return "连接异常";
  if (allPanesEnded(tab)) return "已结束";
  if (tab.panes.length) return "运行中";
  return "待启动";
}

export function terminalFlagText(tab: WorkspaceTab): string {
  if (tab.status === "requesting") return "申请中";
  if (tab.status === "waiting") return "待授权";
  if (tab.status === "rejected") return "被拒绝";
  if (tab.status === "error") return "异常";
  if (allPanesEnded(tab)) return "已结束";
  return "";
}

export function terminalContextText(tab: WorkspaceTab): string {
  const parts: string[] = [];
  if (tab.host?.name && tab.host.name !== tab.title) parts.push(tab.host.name);
  if (tab.projectName && tab.projectName !== tab.title && !tab.title.startsWith(tab.projectName + " · ")) {
    parts.push(tab.projectName);
  }
  if (tab.dir) parts.push(tab.dir);
  parts.push(tab.panes.length ? `${tab.panes.length} 个会话` : "未创建会话");
  return parts.join(" · ");
}

export function suspendedContextText(entry: SuspendedTerminal): string {
  const parts: string[] = [];
  if (entry.host.name && entry.host.name !== entry.title) parts.push(entry.host.name);
  if (entry.projectName && entry.projectName !== entry.title && !entry.title.startsWith(entry.projectName + " · ")) {
    parts.push(entry.projectName);
  }
  if (entry.dir) parts.push(entry.dir);
  parts.push(`${entry.panes.length} 个会话`);
  return parts.join(" · ");
}

export function terminalConnectionLabel(tab: WorkspaceTab, online: boolean): string {
  if (tab.status === "suspended") return "已挂起";
  if (tab.status === "requesting" || tab.status === "waiting") return "等待授权";
  if (tab.status === "rejected" || tab.status === "error") return "连接异常";
  if (!tab.panes.length) return "待启动";
  if (allPanesEnded(tab)) return "会话已结束";
  return online ? "已连接" : "终端运行中";
}

export function terminalConnectionTone(tab: WorkspaceTab, online: boolean): TerminalConnectionTone {
  if (tab.status === "suspended") return "muted";
  if (tab.status === "requesting" || tab.status === "waiting") return "waiting";
  if (tab.status === "rejected" || tab.status === "error") return "error";
  if (!tab.panes.length || allPanesEnded(tab)) return "muted";
  return online ? "online" : "muted";
}
