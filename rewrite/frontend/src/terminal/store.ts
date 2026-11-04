import { useSyncExternalStore } from "react";
import * as api from "@/api";
import { getTerminalSettings } from "./settings";

export type TermPane = {
  id: string;
  sessionId: string;
  name: string;
  shell: string;
  project: string;
  dir: string;
  state: "running" | "exited";
  exit: number;
  viewOnly?: boolean;
};
export type TermTab = {
  id: string;
  hostKey: string;
  hostName: string;
  address: string;
  title: string;
  project: string;
  projectName: string;
  dir: string;
  panes: TermPane[];
  activePane: string;
  layout: "row" | "column";
  ratio: number;
  status: "requesting" | "waiting" | "ready" | "rejected" | "error";
  message: string;
  createdAt: number;
};

type Snapshot = { tabs: TermTab[]; active: string | null };

const STORAGE_KEY = "lps.terminals.v1";

function loadPersisted(): Snapshot {
  try {
    const raw = localStorage.getItem(STORAGE_KEY);
    if (!raw) return { tabs: [], active: null };
    const parsed = JSON.parse(raw) as Snapshot;
    if (!Array.isArray(parsed.tabs)) return { tabs: [], active: null };
    // Restored tabs keep their layout (host/project/dir/split) but drop
    // persisted panes: a pane saved as "running" has no live connection after
    // an app restart, so showing it would look active while typing does nothing.
    // Clearing panes makes openTerminal → addPane run the full ensureAccess →
    // create flow, which re-authenticates with the remote peer and starts a
    // fresh session. The user sees "正在申请终端授权" briefly, then a working terminal.
    for (const tab of parsed.tabs) { tab.panes = []; tab.activePane = ""; tab.status = "requesting"; tab.message = ""; }
    const active = parsed.active && parsed.tabs.some((item) => item.id === parsed.active) ? parsed.active : (parsed.tabs[0]?.id || null);
    return { tabs: parsed.tabs, active };
  } catch {
    return { tabs: [], active: null };
  }
}

let state: Snapshot = loadPersisted();
const listeners = new Set<() => void>();
const approved = new Set<string>();
const busy = new Set<string>();
let counter = 0;

function persist() {
  try { localStorage.setItem(STORAGE_KEY, JSON.stringify(state)); } catch { /* ignore quota */ }
}
function emit() {
  state = { ...state, tabs: state.tabs.map((tab) => ({ ...tab, panes: [...tab.panes] })) };
  persist();
  for (const listener of listeners) listener();
}
function uid(prefix: string) { counter += 1; return prefix + "-" + Date.now().toString(36) + "-" + counter; }
function update(id: string, patch: Partial<TermTab>) {
  state = { ...state, tabs: state.tabs.map((tab) => tab.id === id ? { ...tab, ...patch } : tab) };
  emit();
}
function updatePane(tabId: string, paneId: string, patch: Partial<TermPane>) {
  state = { ...state, tabs: state.tabs.map((tab) => tab.id === tabId ? { ...tab, panes: tab.panes.map((pane) => pane.id === paneId ? { ...pane, ...patch } : pane) } : tab) };
  emit();
}
function errorText(error: unknown) { return String(error).replace(/^Error: /, ""); }

function uniqueName(base: string, used: string[]): string {
  const clean = (base || "终端").replace(/\s+/g, " ").trim().slice(0, 80) || "终端";
  if (!used.some((name) => name.toLowerCase() === clean.toLowerCase())) return clean;
  for (let index = 2; index < 999; index += 1) {
    const candidate = clean + " · " + index;
    if (!used.some((name) => name.toLowerCase() === candidate.toLowerCase())) return candidate;
  }
  return clean;
}

export async function ensureAccess(tab: TermTab): Promise<boolean> {
  if (approved.has(tab.hostKey)) return true;
  update(tab.id, { status: "requesting", message: "正在申请终端授权" });
  let reply: api.TerminalReply;
  try {
    reply = await api.terminal(tab.hostKey, { op: "request" });
  } catch (error) {
    update(tab.id, { status: "error", message: errorText(error) });
    return false;
  }
  if (reply.state === "approved") { approved.add(tab.hostKey); update(tab.id, { status: "ready", message: "" }); return true; }
  if (reply.state === "rejected") { update(tab.id, { status: "rejected", message: "对方拒绝了终端访问申请" }); return false; }
  update(tab.id, { status: "waiting", message: "等待对方在“终端访问申请”中点击允许…" });
  for (let attempt = 0; attempt < 240; attempt += 1) {
    await new Promise((resolve) => setTimeout(resolve, 1500));
    if (!state.tabs.some((item) => item.id === tab.id)) return false;
    try {
      const check = await api.terminal(tab.hostKey, { op: "permission", id: reply.id || "" });
      if (check.state === "approved") { approved.add(tab.hostKey); update(tab.id, { status: "ready", message: "" }); return true; }
      if (check.state === "rejected") { update(tab.id, { status: "rejected", message: "对方拒绝了终端访问申请" }); return false; }
      if (check.state !== "waiting") { update(tab.id, { status: "error", message: "授权申请已失效，请重新打开终端" }); return false; }
    } catch { /* transient network error; keep waiting */ }
  }
  update(tab.id, { status: "error", message: "等待授权超时" });
  return false;
}

export async function addPane(tabId: string): Promise<void> {
  const tab = state.tabs.find((item) => item.id === tabId);
  if (!tab || busy.has(tabId) || tab.panes.length >= 4) return;
  busy.add(tabId);
  try {
    if (tab.status !== "ready" && !(await ensureAccess(tab))) return;
    const shell = getTerminalSettings().shell;
    const reply = await api.terminal(tab.hostKey, { op: "create", shell, project: tab.project, dir: tab.dir || undefined, cols: 100, rows: 30 });
    if (!reply.id) throw new Error("对端没有返回终端会话");
    if (!state.tabs.some((item) => item.id === tabId)) { void api.terminal(tab.hostKey, { op: "end", id: reply.id }).catch(() => undefined); return; }
    const used = tab.panes.map((pane) => pane.name);
    const pane: TermPane = { id: "pane-" + reply.id, sessionId: String(reply.id), name: uniqueName(reply.name || tab.projectName || tab.hostName, used), shell, project: tab.project, dir: tab.dir, state: "running", exit: 0 };
    update(tabId, { panes: [...tab.panes, pane], activePane: pane.id, status: "ready", message: "" });
  } catch (error) {
    update(tabId, { status: "error", message: errorText(error) });
  } finally {
    busy.delete(tabId);
  }
}

export interface OpenTerminalInput {
  hostKey: string; hostName: string; address?: string; project?: string; projectName?: string; dir?: string; name?: string; newTab?: boolean;
}

export async function openTerminal(input: OpenTerminalInput): Promise<string | null> {
  if (!input.hostKey) return null;
  const existing = input.newTab ? undefined : state.tabs.find((tab) => tab.hostKey === input.hostKey);
  if (existing) {
    state = { ...state, active: existing.id };
    if (input.project) update(existing.id, { project: input.project, projectName: input.projectName || existing.projectName });
    if (input.dir) update(existing.id, { dir: input.dir });
    emit();
    if (!existing.panes.length) await addPane(existing.id);
    return existing.id;
  }
  if (state.tabs.length >= 8) return null;
  const tab: TermTab = {
    id: uid("term"), hostKey: input.hostKey, hostName: input.hostName, address: input.address || "",
    title: uniqueName(input.name || input.projectName || input.hostName, state.tabs.map((item) => item.title)),
    project: input.project || "", projectName: input.projectName || "", dir: input.dir || "",
    panes: [], activePane: "", layout: "row", ratio: 0.5, status: "requesting", message: "正在申请终端授权", createdAt: Date.now(),
  };
  state = { tabs: [...state.tabs, tab], active: tab.id };
  emit();
  await addPane(tab.id);
  return tab.id;
}

export function focusTab(id: string) {
  if (!state.tabs.some((tab) => tab.id === id)) return;
  state = { ...state, active: id };
  emit();
  // A restored tab has no panes (loadPersisted clears them). Focus is the
  // moment the user actually wants to use it, so start the ensureAccess →
  // create flow now. Without this the tab would sit empty with no affordance.
  const tab = state.tabs.find((item) => item.id === id);
  if (tab && !tab.panes.length) void addPane(id);
}
export function setActivePane(tabId: string, paneId: string) { update(tabId, { activePane: paneId }); }
export function setPaneState(tabId: string, paneId: string, paneState: "running" | "exited", exit: number) { updatePane(tabId, paneId, { state: paneState, exit }); }
export function setLayout(tabId: string, layout: "row" | "column") { update(tabId, { layout }); }
export function setRatio(tabId: string, ratio: number) { update(tabId, { ratio: Math.min(0.85, Math.max(0.15, ratio)) }); }

export async function closePane(tabId: string, paneId: string) {
  const tab = state.tabs.find((item) => item.id === tabId);
  const pane = tab?.panes.find((item) => item.id === paneId);
  if (!tab || !pane) return;
  if (!pane.viewOnly) void api.terminal(tab.hostKey, { op: "end", id: pane.sessionId }).catch(() => undefined);
  const panes = tab.panes.filter((item) => item.id !== paneId);
  if (!panes.length) { await closeTab(tabId); return; }
  update(tabId, { panes, activePane: tab.activePane === paneId ? panes[panes.length - 1].id : tab.activePane });
}

export async function closeTab(tabId: string) {
  const tab = state.tabs.find((item) => item.id === tabId);
  if (!tab) return;
  for (const pane of tab.panes) if (pane.state === "running" && !pane.viewOnly) void api.terminal(tab.hostKey, { op: "end", id: pane.sessionId }).catch(() => undefined);
  const tabs = state.tabs.filter((item) => item.id !== tabId);
  const index = state.tabs.findIndex((item) => item.id === tabId);
  const active = state.active === tabId ? (tabs[Math.max(0, index - 1)]?.id || null) : state.active;
  state = { tabs, active };
  emit();
}

export async function restartPane(tabId: string, paneId: string) {
  const tab = state.tabs.find((item) => item.id === tabId);
  const pane = tab?.panes.find((item) => item.id === paneId);
  if (!tab || !pane) return;
  if (pane.viewOnly) {
    update(tabId, { panes: tab.panes.filter((item) => item.id !== paneId), activePane: tab.panes.find((item) => item.id !== paneId)?.id || "" });
    return;
  }
  void api.terminal(tab.hostKey, { op: "end", id: pane.sessionId }).catch(() => undefined);
  update(tabId, { panes: tab.panes.filter((item) => item.id !== paneId), activePane: tab.panes.find((item) => item.id !== paneId)?.id || "" });
  await addPane(tabId);
}

export async function openHostedView(session: { id: string; name?: string; shell?: string; project?: string; dir?: string }): Promise<string | null> {
  let tab = state.tabs.find((item) => item.hostKey === "");
  if (!tab) {
    const newTab: TermTab = {
      id: uid("term"), hostKey: "", hostName: "本机", address: "",
      title: uniqueName("本机托管终端", state.tabs.map((item) => item.title)),
      project: "", projectName: "", dir: "", panes: [], activePane: "", layout: "row", ratio: 0.5, status: "ready", message: "", createdAt: Date.now(),
    };
    tab = newTab;
    state = { tabs: [...state.tabs, tab], active: tab.id };
    emit();
  }
  const existingPane = tab.panes.find((pane) => pane.sessionId === String(session.id));
  if (existingPane) {
    state = { ...state, active: tab.id };
    update(tab.id, { activePane: existingPane.id });
    return tab.id;
  }
  const used = tab.panes.map((pane) => pane.name);
  const pane: TermPane = { id: "view-" + session.id, sessionId: String(session.id), name: uniqueName(session.name || "托管终端", used), shell: session.shell || "", project: session.project || "", dir: session.dir || "", state: "running", exit: 0, viewOnly: true };
  update(tab.id, { panes: [...tab.panes, pane], activePane: pane.id });
  return tab.id;
}

export async function sendToActive(text: string): Promise<boolean> {
  const tab = state.tabs.find((item) => item.id === state.active);
  const pane = tab?.panes.find((item) => item.id === tab.activePane) || tab?.panes[0];
  if (!tab || !pane || pane.state !== "running") return false;
  const bytes = new TextEncoder().encode(text + "\r");
  let binary = "";
  for (const byte of bytes) binary += String.fromCharCode(byte);
  await api.terminal(tab.hostKey, { op: "input", id: pane.sessionId, data: btoa(binary) });
  return true;
}

export function useTerminalStore(): Snapshot {
  return useSyncExternalStore((listener) => { listeners.add(listener); return () => { listeners.delete(listener); }; }, () => state, () => state);
}