import { computed, onScopeDispose, reactive, ref, watch } from "vue";
import * as api from "../api";
import { MAX_TAB_PANES, MAX_TERMINAL_TABS, uniqueTerminalName } from "../lib/terminal";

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
  kind: "center" | "terminal" | "files" | "send" | "sync" | "history" | "settings" | "receive";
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

const SETTINGS_KEY = "lps.terminal.settings.v1";
const QUICK_KEY = "lps.quick.commands.v1";
const SUSPENDED_KEY = "lps.terminal.suspended.v1";
const TERMINAL_TABS_KEY = "lps.terminal.tabs.v1";
const TITLE_LIMIT = 80;
const NAME_LIMIT = 256;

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

type PersistedTerminal = {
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
function uid(prefix: string): string {
  uidCounter += 1;
  return `${prefix}-${Date.now().toString(36)}-${uidCounter.toString(36)}${Math.random().toString(36).slice(2, 5)}`;
}

function cleanText(value: unknown, limit: number): string {
  if (typeof value !== "string" && typeof value !== "number") return "";
  return String(value).replace(/\s+/g, " ").trim().slice(0, limit);
}

function errorText(error: unknown): string {
  return String(error).replace(/^Error:\s*/, "") || "终端操作失败";
}

function asHost(value: unknown): HostRef | null {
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

function loadSuspended(): SuspendedTerminal[] {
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

function loadPersistedTabs(): PersistedTerminal[] {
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

function load<T>(key: string, fallback: T): T {
  try {
    const raw = localStorage.getItem(key);
    return raw ? { ...fallback, ...JSON.parse(raw) } : fallback;
  } catch {
    return fallback;
  }
}

export function useWorkspace(notify: (text: string) => void, setPage: (page: string) => void) {
  const loadedSettings = load(SETTINGS_KEY, {
    fontFamily: monoFontOptions[0].value,
    fontSize: 16,
    lineHeight: 1.25,
    shell: "powershell" as const,
    theme: "github-light",
    cursorBlink: true,
  });
  if (!monoFontOptions.some((font) => font.value === loadedSettings.fontFamily)) {
    loadedSettings.fontFamily = monoFontOptions[0].value;
  }
  const settings = reactive<TerminalSettings>(loadedSettings);
  const quickCommands = ref<QuickCommand[]>(
    (() => {
      try {
        const raw = localStorage.getItem(QUICK_KEY);
        if (raw) return JSON.parse(raw) as QuickCommand[];
      } catch {}
      return [
        { id: "qc-1", name: "查看磁盘", command: "df -h", group: "日常" },
        { id: "qc-2", name: "当前目录", command: "pwd", group: "日常" },
        { id: "qc-3", name: "查看进程", command: "ps aux | head -20", group: "日常" },
      ];
    })(),
  );
  function saveSettings() {
    localStorage.setItem(SETTINGS_KEY, JSON.stringify(settings));
  }
  function saveQuick() {
    localStorage.setItem(QUICK_KEY, JSON.stringify(quickCommands.value));
  }

  const tabs = ref<WorkspaceTab[]>([
    {
      id: "center",
      kind: "center",
      title: "连接中心",
      panes: [],
      activePane: "",
      layout: "row",
      ratio: 0.5,
      status: "idle",
      message: "",
      maximized: false,
      createdAt: Date.now(),
    },
  ]);
  const activeId = ref("center");
  const suspended = ref<SuspendedTerminal[]>(loadSuspended());
  const paneBusy = reactive(new Set<string>());
  let lastTerminalId = "";

  function persistSuspended() {
    try {
      localStorage.setItem(SUSPENDED_KEY, JSON.stringify(suspended.value));
    } catch {}
  }
  function addSuspended(entry: SuspendedTerminal) {
    const sessions = new Set(entry.panes.map((pane) => pane.sessionId));
    const duplicate = suspended.value.some((item) =>
      item.panes.some((pane) => sessions.has(pane.sessionId)),
    );
    if (duplicate) return;
    suspended.value.unshift(entry);
    if (suspended.value.length > 40) suspended.value = suspended.value.slice(0, 40);
    persistSuspended();
  }
  function removeSuspended(entry: SuspendedTerminal) {
    suspended.value = suspended.value.filter((item) => item.id !== entry.id);
    persistSuspended();
  }

  function restoreTabEntry(
    entry: PersistedTerminal,
    titleUsed: string[],
    sessionUsed: Set<string>,
  ): WorkspaceTab | null {
    const paneNames: string[] = [];
    const panes: Pane[] = [];
    for (const [index, pane] of entry.panes.entries()) {
      if (sessionUsed.has(pane.sessionId)) continue;
      const fallback = entry.title || entry.host.name;
      const base = pane.name || (entry.panes.length > 1 ? `${fallback} · ${index + 1}` : fallback);
      const name = uniqueTerminalName(base, paneNames);
      paneNames.push(name);
      sessionUsed.add(pane.sessionId);
      panes.push({
        id: "pane-" + pane.sessionId,
        sessionId: pane.sessionId,
        shell: pane.shell || settings.shell,
        name,
        project: pane.project || entry.project || "",
        dir: pane.dir || entry.dir || "",
        title: entry.host.name,
        state: entry.status === "suspended" ? "suspended" : "running",
        exit: 0,
      });
    }
    if (!panes.length) return null;
    const title = uniqueTerminalName(entry.title || entry.host.name, titleUsed);
    titleUsed.push(title);
    const activePane =
      panes.find((pane) => pane.id === entry.activePane)?.id || panes[0].id;
    return {
      id: uid("term"),
      kind: "terminal",
      title,
      customTitle: entry.customTitle,
      host: entry.host,
      project: entry.project,
      projectName: entry.projectName,
      dir: entry.dir,
      panes,
      activePane,
      layout: entry.layout === "column" ? "column" : "row",
      ratio: entry.ratio ?? 0.5,
      status: entry.status === "suspended" ? "suspended" : "ready",
      message: "",
      maximized: false,
      createdAt: entry.createdAt || Date.now(),
    };
  }

  // Restore persisted terminal tabs first (running and suspended). This is what
  // makes a normal app restart reattach to the remote sessions instead of
  // silently dropping the whole terminal workspace.
  const restoredTitles: string[] = [];
  const restoredSessions = new Set<string>();
  let restoredCount = 0;
  for (const entry of loadPersistedTabs()) {
    if (restoredCount >= MAX_TERMINAL_TABS) break;
    const tab = restoreTabEntry(entry, restoredTitles, restoredSessions);
    if (!tab) continue;
    tabs.value.push(tab);
    lastTerminalId = tab.id;
    restoredCount += 1;
  }

  // Migration path for older versions that only persisted suspended entries.
  for (const entry of suspended.value) {
    if (restoredCount >= MAX_TERMINAL_TABS) break;
    const tab = restoreTabEntry(
      {
        title: entry.title,
        host: entry.host,
        project: entry.project,
        projectName: entry.projectName,
        dir: entry.dir,
        panes: entry.panes,
        status: "suspended",
        createdAt: entry.createdAt,
      },
      restoredTitles,
      restoredSessions,
    );
    if (!tab) continue;
    tabs.value.push(tab);
    lastTerminalId = tab.id;
    restoredCount += 1;
  }

  function persistTerminalTabs() {
    try {
      const entries: PersistedTerminal[] = [];
      for (const tab of tabs.value) {
        if (tab.kind !== "terminal" || !tab.host || !tab.panes.length) continue;
        entries.push({
          title: tab.title,
          customTitle: tab.customTitle,
          host: { ...tab.host, key: hostKeyOf(tab.host) },
          project: tab.project,
          projectName: tab.projectName,
          dir: tab.dir,
          panes: tab.panes.map((pane) => ({
            sessionId: pane.sessionId,
            shell: pane.shell,
            name: pane.name,
            project: pane.project,
            dir: pane.dir,
          })),
          activePane: tab.activePane,
          layout: tab.layout,
          ratio: tab.ratio,
          status: tab.status === "suspended" ? "suspended" : "running",
          createdAt: tab.createdAt,
        });
      }
      localStorage.setItem(TERMINAL_TABS_KEY, JSON.stringify(entries));
    } catch {}
  }
  persistTerminalTabs();

  let persistTimer: ReturnType<typeof setTimeout> | undefined;
  const stopPersistWatch = watch(
    tabs,
    () => {
      clearTimeout(persistTimer);
      persistTimer = setTimeout(persistTerminalTabs, 150);
    },
    { deep: true },
  );
  const persistOnPageHide = () => {
    clearTimeout(persistTimer);
    persistTerminalTabs();
  };
  if (typeof window !== "undefined") window.addEventListener("pagehide", persistOnPageHide);
  onScopeDispose(() => {
    stopPersistWatch();
    clearTimeout(persistTimer);
    if (typeof window !== "undefined") window.removeEventListener("pagehide", persistOnPageHide);
    persistTerminalTabs();
  });

  const activeTab = computed(() => tabs.value.find((t) => t.id === activeId.value) || tabs.value[0]);
  const terminalTabs = computed(() => tabs.value.filter((tab) => tab.kind === "terminal"));
  const approved = new Map<string, boolean>();
  const paneApis = new Map<string, TerminalPaneApi>();

  function activate(id: string) {
    const tab = tabs.value.find((t) => t.id === id);
    if (!tab) return;
    activeId.value = id;
    if (tab.kind === "terminal") lastTerminalId = tab.id;
    setPage(tab.kind === "center" ? "center" : tab.kind);
    if (tab.kind === "terminal" && tab.panes.length) {
      requestAnimationFrame(() => paneApis.get(tab.activePane)?.focus());
    }
  }

  function openUtility(kind: "center" | "files" | "send" | "sync" | "history" | "settings" | "receive", title?: string): WorkspaceTab {
    const existing = tabs.value.find((t) => t.kind === kind);
    if (existing) {
      activate(existing.id);
      return existing;
    }
    const tab: WorkspaceTab = {
      id: kind + "-" + Date.now(),
      kind,
      title: title || ({ files: "文件管理", send: "发送文件", sync: "项目同步", history: "传输历史", settings: "设置", center: "连接中心", receive: "接收申请" } as const)[kind],
      panes: [],
      activePane: "",
      layout: "row",
      ratio: 0.5,
      status: "idle",
      message: "",
      maximized: false,
      createdAt: Date.now(),
    };
    tabs.value.push(tab);
    activate(tab.id);
    return tab;
  }

  function hostKeyOf(host: HostRef) {
    return host.key || host.address;
  }

  function terminalTitles(exceptId?: string): string[] {
    return tabs.value
      .filter((tab) => tab.kind === "terminal" && tab.id !== exceptId)
      .map((tab) => tab.title);
  }

  function focusTerminal(): boolean {
    const list = tabs.value.filter((tab) => tab.kind === "terminal");
    if (!list.length) {
      const orphan = suspended.value[0];
      if (!orphan) return false;
      resumeTerminal(orphan);
      return true;
    }
    const target = list.find((tab) => tab.id === lastTerminalId) || list[list.length - 1];
    activate(target.id);
    return true;
  }

  let recoveryPromise: Promise<number> | null = null;
  async function recoverRemoteSessions(hosts: HostRef[]): Promise<number> {
    if (recoveryPromise) return recoveryPromise;
    recoveryPromise = (async () => {
      const uniqueHosts = new Map<string, HostRef>();
      for (const host of hosts) {
        const key = hostKeyOf(host);
        if (key) uniqueHosts.set(key, { ...host, key });
      }
      if (!uniqueHosts.size) return 0;
      const known = new Set<string>();
      for (const tab of tabs.value) {
        if (tab.kind === "terminal") for (const pane of tab.panes) known.add(pane.sessionId);
      }
      for (const entry of suspended.value) {
        for (const pane of entry.panes) known.add(pane.sessionId);
      }
      let added = 0;
      for (const host of uniqueHosts.values()) {
        if (tabs.value.filter((tab) => tab.kind === "terminal").length >= MAX_TERMINAL_TABS) break;
        let sessions: api.TerminalSession[] = [];
        try {
          const reply = await api.terminal(hostKeyOf(host), { op: "list" });
          sessions = reply.sessions || [];
        } catch {
          continue;
        }
        for (const session of sessions) {
          if (!session.id || session.state !== "running" || known.has(session.id)) continue;
          if (tabs.value.filter((tab) => tab.kind === "terminal").length >= MAX_TERMINAL_TABS) break;
          const projectName = host.projects?.find((project) => project.id === session.project)?.name || "";
          const base = session.name || projectName || host.name || "终端";
          const title = uniqueTerminalName(base, terminalTitles());
          const pane: Pane = {
            id: "pane-" + session.id,
            sessionId: session.id,
            shell: session.shell === "cmd" ? "cmd" : "powershell",
            name: base,
            project: session.project || "",
            dir: session.dir || "",
            title: host.name,
            state: "running",
            exit: 0,
          };
          const tab: WorkspaceTab = {
            id: uid("term"),
            kind: "terminal",
            title,
            customTitle: false,
            host: { ...host, key: hostKeyOf(host) },
            project: session.project || "",
            projectName,
            dir: session.dir || "",
            panes: [pane],
            activePane: pane.id,
            layout: "row",
            ratio: 0.5,
            status: "ready",
            message: "",
            maximized: false,
            createdAt: (session.created || 0) * 1000 || Date.now(),
          };
          tabs.value.push(tab);
          known.add(session.id);
          lastTerminalId = tab.id;
          added += 1;
        }
      }
      if (added) persistTerminalTabs();
      return added;
    })().finally(() => {
      recoveryPromise = null;
    });
    return recoveryPromise;
  }

  function createTerminalTab(host: HostRef, opts: { project?: string; projectName?: string; dir?: string; name?: string }): WorkspaceTab {
    const requested = cleanText(opts.name, TITLE_LIMIT);
    const base = requested || opts.projectName || host.name || host.address || "终端";
    return {
      id: uid("term"),
      kind: "terminal",
      title: uniqueTerminalName(base, terminalTitles()),
      customTitle: !!requested,
      host: { ...host, key: hostKeyOf(host) },
      project: opts.project || "",
      projectName: opts.projectName || "",
      dir: opts.dir || "",
      panes: [],
      activePane: "",
      layout: "row",
      ratio: 0.5,
      status: "requesting",
      message: "正在申请终端授权",
      maximized: false,
      createdAt: Date.now(),
    };
  }

  async function openTerminal(
    host: HostRef,
    opts: { project?: string; projectName?: string; dir?: string; name?: string; splitOf?: WorkspaceTab; newTab?: boolean } = {},
  ) {
    if (opts.splitOf) {
      return addPane(opts.splitOf, {
        project: opts.project,
        projectName: opts.projectName,
        dir: opts.dir,
        name: opts.name,
      });
    }
    const hostKey = hostKeyOf(host);
    if (!hostKey) {
      notify("主机地址无效，请重新连接设备");
      return undefined;
    }
    let tab = opts.newTab
      ? undefined
      : tabs.value.find((item) => item.kind === "terminal" && item.host && hostKeyOf(item.host) === hostKey);
    if (tab?.status === "suspended") {
      resumeTab(tab.id);
      return tab;
    }
    if (!tab) {
      if (tabs.value.filter((item) => item.kind === "terminal").length >= MAX_TERMINAL_TABS) {
        notify(`最多同时打开 ${MAX_TERMINAL_TABS} 个终端，请先结束不用的终端`);
        focusTerminal();
        return undefined;
      }
      tab = createTerminalTab(host, opts);
      tabs.value.push(tab);
    } else {
      if (opts.project) {
        tab.project = opts.project;
        tab.projectName = opts.projectName || tab.projectName;
      }
      if (opts.dir) tab.dir = opts.dir;
      if (opts.name && !tab.panes.length) {
        tab.title = uniqueTerminalName(opts.name, terminalTitles(tab.id));
        tab.customTitle = true;
      }
    }
    activate(tab.id);
    if (!tab.panes.length) {
      await addPane(tab, { project: opts.project, projectName: opts.projectName, dir: opts.dir, name: opts.name });
    }
    return tab;
  }

  async function ensureAccess(tab: WorkspaceTab): Promise<boolean> {
    if (!tab.host) return false;
    const key = hostKeyOf(tab.host);
    if (!key) {
      tab.status = "error";
      tab.message = "主机地址无效，请重新连接设备";
      return false;
    }
    if (tab.panes.length || approved.get(key)) return true;
    if (!tabs.value.includes(tab)) return false;
    tab.status = "requesting";
    tab.message = "正在申请终端授权";
    let reply: api.TerminalReply;
    try {
      reply = await api.terminal(key, { op: "request" });
    } catch (e) {
      if (!tabs.value.includes(tab)) return false;
      tab.status = "error";
      tab.message = errorText(e);
      notify(tab.message);
      return false;
    }
    if (!tabs.value.includes(tab)) return false;
    if (reply.state === "approved") {
      approved.set(key, true);
      tab.status = "ready";
      tab.message = "";
      return true;
    }
    if (reply.state === "rejected") {
      tab.status = "rejected";
      tab.message = "对方拒绝了终端访问申请";
      notify(tab.message);
      return false;
    }
    tab.status = "waiting";
    tab.message = "等待对方批准终端访问…";
    const id = reply.id || "";
    for (let i = 0; i < 240; i++) {
      await new Promise((resolve) => setTimeout(resolve, 1500));
      if (!tabs.value.includes(tab) || tab.status === "rejected") return false;
      try {
        const check = await api.terminal(key, { op: "permission", id });
        if (!tabs.value.includes(tab)) return false;
        if (check.state === "approved") {
          approved.set(key, true);
          tab.status = "ready";
          tab.message = "";
          notify("对方已批准终端访问");
          return true;
        }
        if (check.state === "rejected") {
          tab.status = "rejected";
          tab.message = "对方拒绝了终端访问申请";
          notify(tab.message);
          return false;
        }
        if (check.state !== "waiting") {
          tab.status = "error";
          tab.message = "授权申请已失效，请重新打开终端";
          return false;
        }
      } catch {
        // transient network error; keep waiting until the attempt budget is spent
      }
    }
    if (tabs.value.includes(tab)) {
      tab.status = "error";
      tab.message = "等待授权超时";
    }
    return false;
  }

  function makePane(
    tab: WorkspaceTab,
    reply: api.TerminalReply,
    opts: { project?: string; projectName?: string; dir?: string; requestedName?: string; excludePaneId?: string; shell?: string },
  ): Pane {
    const used = tab.panes
      .filter((pane) => pane.id !== opts.excludePaneId)
      .map((pane) => pane.name)
      .filter(Boolean);
    const base = reply.name || opts.requestedName || opts.projectName || tab.host?.name || "终端";
    return {
      id: "pane-" + reply.id,
      sessionId: String(reply.id || ""),
      shell: opts.shell || settings.shell,
      name: uniqueTerminalName(base, used),
      project: opts.project || tab.project || "",
      dir: opts.dir || tab.dir || "",
      title: tab.host?.name || "",
      state: "running",
      exit: 0,
    };
  }

  async function addPane(
    tab: WorkspaceTab,
    opts: { project?: string; projectName?: string; dir?: string; name?: string } = {},
  ): Promise<Pane | null> {
    if (!tab.host) {
      notify("请选择一台主机后再新建终端");
      return null;
    }
    const hostKey = hostKeyOf(tab.host);
    if (!hostKey) {
      notify("主机地址无效，请重新连接设备");
      return null;
    }
    if (tab.status === "suspended") {
      notify("请先恢复终端");
      return null;
    }
    if (tab.panes.length >= MAX_TAB_PANES) {
      notify(`一个终端标签最多 ${MAX_TAB_PANES} 个窗格`);
      return null;
    }
    if (paneBusy.has(tab.id)) {
      notify("正在创建终端，请稍候");
      return null;
    }
    paneBusy.add(tab.id);
    const project = opts.project || tab.project || "";
    const projectName = opts.projectName || tab.projectName || "";
    const dir = opts.dir || tab.dir || "";
    const requestedName = cleanText(opts.name, NAME_LIMIT);
    try {
      if (!tabs.value.includes(tab)) return null;
      if (tab.status !== "ready" && !(await ensureAccess(tab))) return null;
      if (!tabs.value.includes(tab)) return null;
      const command: api.TerminalCommand = {
        op: "create",
        shell: settings.shell,
        project,
        cols: 100,
        rows: 30,
      };
      if (dir) command.dir = dir;
      if (requestedName) command.name = requestedName;
      const reply = await api.terminal(hostKey, command);
      if (!reply.id) throw new Error("对端没有返回终端会话");
      if (!tabs.value.includes(tab)) {
        void api.terminal(hostKey, { op: "end", id: reply.id }).catch(() => undefined);
        return null;
      }
      const pane = makePane(tab, reply, { project, projectName, dir, requestedName });
      if (!tab.panes.some((item) => item.sessionId === pane.sessionId)) tab.panes.push(pane);
      tab.activePane = pane.id;
      tab.status = "ready";
      tab.message = "";
      if (project) {
        tab.project = project;
        tab.projectName = projectName || tab.projectName;
      }
      if (dir) tab.dir = dir;
      if (!tab.customTitle && tab.panes.length === 1) {
        tab.title = uniqueTerminalName(
          reply.name || requestedName || projectName || tab.host.name,
          terminalTitles(tab.id),
        );
      }
      return pane;
    } catch (e) {
      const message = errorText(e);
      if (/授权|权限/.test(message)) approved.delete(hostKey);
      if (tabs.value.includes(tab)) {
        if (!tab.panes.length) {
          tab.status = "error";
          tab.message = message;
        } else {
          tab.status = "ready";
          tab.message = "";
        }
      }
      notify(message);
      return null;
    } finally {
      paneBusy.delete(tab.id);
    }
  }

  async function split(tabId: string, direction: "row" | "column") {
    const tab = tabs.value.find((t) => t.id === tabId);
    if (!tab || tab.kind !== "terminal") return;
    if (tab.status === "suspended") {
      notify("请先恢复终端再分屏");
      return;
    }
    if (paneBusy.has(tab.id)) {
      notify("正在创建终端，请稍候");
      return;
    }
    if (tab.panes.length >= MAX_TAB_PANES) {
      notify(`一个终端标签最多 ${MAX_TAB_PANES} 个窗格`);
      return;
    }
    tab.layout = direction;
    await addPane(tab);
  }

  async function restartPane(tabId: string, paneId: string) {
    const tab = tabs.value.find((t) => t.id === tabId);
    if (!tab || tab.kind !== "terminal" || !tab.host) return;
    const hostKey = hostKeyOf(tab.host);
    if (!hostKey) {
      notify("主机地址无效，请重新连接设备");
      return;
    }
    const old = tab.panes.find((pane) => pane.id === paneId);
    if (!old) return;
    if (tab.status === "suspended") {
      notify("请先恢复终端");
      return;
    }
    if (paneBusy.has(tab.id)) {
      notify("正在创建终端，请稍候");
      return;
    }
    paneBusy.add(tab.id);
    try {
      try {
        await api.terminal(hostKey, { op: "end", id: old.sessionId });
      } catch {}
      if (!tabs.value.includes(tab)) return;
      const project = old.project || tab.project || "";
      const dir = old.dir || tab.dir || "";
      const shell = old.shell === "cmd" ? "cmd" : "powershell";
      const command: api.TerminalCommand = {
        op: "create",
        shell,
        project,
        cols: 100,
        rows: 30,
      };
      if (dir) command.dir = dir;
      const requestedName = cleanText(old.name, NAME_LIMIT);
      if (requestedName) command.name = requestedName;
      const reply = await api.terminal(hostKey, command);
      if (!reply.id) throw new Error("对端没有返回终端会话");
      if (!tabs.value.includes(tab)) {
        void api.terminal(hostKey, { op: "end", id: reply.id }).catch(() => undefined);
        return;
      }
      const index = tab.panes.findIndex((pane) => pane.id === paneId);
      if (index < 0) {
        void api.terminal(hostKey, { op: "end", id: reply.id }).catch(() => undefined);
        return;
      }
      const fresh = makePane(tab, reply, {
        project,
        projectName: tab.projectName,
        dir,
        requestedName,
        excludePaneId: paneId,
        shell,
      });
      tab.panes.splice(index, 1, fresh);
      tab.activePane = fresh.id;
      tab.status = "ready";
      tab.message = "";
    } catch (e) {
      const message = errorText(e);
      if (/授权|权限/.test(message)) approved.delete(hostKey);
      notify(message);
    } finally {
      paneBusy.delete(tab.id);
    }
  }

  async function closePane(tabId: string, paneId: string) {
    const tab = tabs.value.find((t) => t.id === tabId);
    if (!tab || tab.kind !== "terminal") return;
    const pane = tab.panes.find((item) => item.id === paneId);
    if (!pane) return;
    if (tab.panes.length <= 1) {
      await closeTab(tab.id);
      return;
    }
    const index = tab.panes.findIndex((item) => item.id === paneId);
    tab.panes = tab.panes.filter((item) => item.id !== paneId);
    if (tab.activePane === paneId) {
      tab.activePane = tab.panes[Math.min(index, tab.panes.length - 1)]?.id || "";
    }
    tab.message = "";
    if (tab.host) {
      const key = hostKeyOf(tab.host);
      if (key) void api.terminal(key, { op: "end", id: pane.sessionId }).catch(() => undefined);
    }
  }

  function renameTab(id: string, value: string): boolean {
    const tab = tabs.value.find((item) => item.id === id);
    if (!tab || tab.kind !== "terminal") return false;
    const clean = cleanText(value, TITLE_LIMIT);
    if (!clean) return false;
    tab.title = uniqueTerminalName(clean, terminalTitles(tab.id));
    tab.customTitle = true;
    if (tab.status === "suspended") {
      const sessions = new Set(tab.panes.map((pane) => pane.sessionId));
      const entry = suspended.value.find((item) => item.panes.some((pane) => sessions.has(pane.sessionId)));
      if (entry) {
        entry.title = tab.title;
        persistSuspended();
      }
    }
    return true;
  }

  function suspendTab(id: string) {
    const tab = tabs.value.find((item) => item.id === id);
    if (!tab || tab.kind !== "terminal" || tab.status === "suspended") return;
    if (!tab.host || !tab.panes.length) return;
    if (tab.panes.every((pane) => pane.state !== "running" && pane.state !== "suspended")) return;
    if (paneBusy.has(tab.id)) {
      notify("正在创建终端，请稍候");
      return;
    }
    addSuspended({
      id: uid("susp"),
      host: { ...tab.host, key: hostKeyOf(tab.host) },
      title: tab.title,
      panes: tab.panes.map((pane) => ({
        sessionId: pane.sessionId,
        shell: pane.shell,
        name: pane.name,
        project: pane.project,
        dir: pane.dir,
      })),
      createdAt: Date.now(),
      project: tab.project,
      projectName: tab.projectName,
      dir: tab.dir,
    });
    tab.status = "suspended";
    tab.message = "";
    activate(tab.id);
  }

  function resumeTab(id: string) {
    const tab = tabs.value.find((item) => item.id === id);
    if (!tab || tab.kind !== "terminal" || tab.status !== "suspended") return;
    const sessions = new Set(tab.panes.map((pane) => pane.sessionId));
    suspended.value = suspended.value.filter((entry) => !entry.panes.some((pane) => sessions.has(pane.sessionId)));
    persistSuspended();
    tab.status = tab.panes.length ? "ready" : "idle";
    tab.message = "";
    for (const pane of tab.panes) {
      if (pane.state === "suspended") pane.state = "running";
    }
    activate(tab.id);
  }

  function resumeTerminal(entry: SuspendedTerminal) {
    const live = tabs.value.find(
      (tab) =>
        tab.kind === "terminal" &&
        tab.panes.some((pane) => entry.panes.some((item) => item.sessionId === pane.sessionId)),
    );
    if (live) {
      removeSuspended(entry);
      if (live.status === "suspended") resumeTab(live.id);
      else activate(live.id);
      return;
    }
    if (tabs.value.filter((tab) => tab.kind === "terminal").length >= MAX_TERMINAL_TABS) {
      notify(`最多同时打开 ${MAX_TERMINAL_TABS} 个终端，请先结束不用的终端`);
      return;
    }
    const paneNames: string[] = [];
    const panes: Pane[] = entry.panes.map((pane, index) => {
      const fallback = entry.title || entry.host.name;
      const base = pane.name || (entry.panes.length > 1 ? `${fallback} · ${index + 1}` : fallback);
      const name = uniqueTerminalName(base, paneNames);
      paneNames.push(name);
      return {
        id: "pane-" + pane.sessionId,
        sessionId: pane.sessionId,
        shell: pane.shell || settings.shell,
        name,
        project: pane.project || entry.project || "",
        dir: pane.dir || entry.dir || "",
        title: entry.host.name,
        state: "running",
        exit: 0,
      };
    });
    const tab: WorkspaceTab = {
      id: uid("term"),
      kind: "terminal",
      title: uniqueTerminalName(entry.title || entry.host.name, terminalTitles()),
      host: entry.host,
      project: entry.project,
      projectName: entry.projectName,
      dir: entry.dir,
      panes,
      activePane: panes[0]?.id || "",
      layout: "row",
      ratio: 0.5,
      status: "ready",
      message: "",
      maximized: false,
      createdAt: Date.now(),
    };
    tabs.value.push(tab);
    removeSuspended(entry);
    activate(tab.id);
    notify("已恢复挂起的终端");
  }

  async function closeTab(id: string) {
    const index = tabs.value.findIndex((tab) => tab.id === id);
    if (index < 0) return;
    const tab = tabs.value[index];
    if (tab.kind === "center") return;
    const panes = tab.panes.slice();
    const host = tab.host;
    tabs.value.splice(index, 1);
    if (lastTerminalId === id) {
      const remaining = tabs.value.filter((item) => item.kind === "terminal");
      lastTerminalId = remaining.length ? remaining[remaining.length - 1].id : "";
    }
    if (activeId.value === id) {
      const next = tabs.value[Math.min(index, tabs.value.length - 1)] || tabs.value[0];
      if (next) activate(next.id);
      else {
        activeId.value = "center";
        setPage("center");
      }
    }
    if (tab.kind === "terminal" && panes.length) {
      const sessions = new Set(panes.map((pane) => pane.sessionId));
      suspended.value = suspended.value.filter(
        (entry) => !entry.panes.some((pane) => sessions.has(pane.sessionId)),
      );
      persistSuspended();
    }
    if (host) {
      const key = hostKeyOf(host);
      if (key) {
        await Promise.all(
          panes.map((pane) =>
            api.terminal(key, { op: "end", id: pane.sessionId }).catch(() => undefined),
          ),
        );
      }
    }
  }

  function setPaneState(tabId: string, paneId: string, state: string, exit: number) {
    const tab = tabs.value.find((item) => item.id === tabId);
    const pane = tab?.panes.find((item) => item.id === paneId);
    if (pane) {
      pane.state = state;
      pane.exit = exit;
    }
  }

  function setActivePane(tabId: string, paneId: string) {
    const tab = tabs.value.find((item) => item.id === tabId);
    if (tab) tab.activePane = paneId;
  }

  function registerPane(paneId: string, apiRef: TerminalPaneApi | null) {
    if (apiRef) paneApis.set(paneId, apiRef);
    else paneApis.delete(paneId);
  }

  function paneApi(tab: WorkspaceTab | undefined, paneId?: string): TerminalPaneApi | undefined {
    if (!tab) return undefined;
    return paneApis.get(paneId || tab.activePane);
  }

  function sendToActive(text: string, enter = true) {
    const apiRef = paneApi(activeTab.value);
    if (!apiRef) {
      notify("请先打开一个终端");
      return;
    }
    apiRef.send(text, enter);
  }

  function cycle(delta: number) {
    const list = tabs.value;
    const index = list.findIndex((tab) => tab.id === activeId.value);
    const next = (index + delta + list.length) % list.length;
    activate(list[next].id);
  }

  return {
    tabs,
    activeId,
    activeTab,
    terminalTabs,
    settings,
    quickCommands,
    saveSettings,
    saveQuick,
    activate,
    openUtility,
    openTerminal,
    focusTerminal,
    recoverRemoteSessions,
    split,
    closePane,
    closeTab,
    restartPane,
    renameTab,
    suspendTab,
    resumeTab,
    suspended,
    resumeTerminal,
    addPane,
    paneBusy,
    setPaneState,
    setActivePane,
    registerPane,
    paneApi,
    sendToActive,
    cycle,
  };
}

export type TerminalPaneApi = {
  focus(): void;
  send(text: string, enter?: boolean): void;
  clear(): void;
  search(): void;
  fit(): void;
  copy(): void;
  paste(): void;
  selectAll(): void;
  reconnect(): void;
};

export type Workspace = ReturnType<typeof useWorkspace>;
