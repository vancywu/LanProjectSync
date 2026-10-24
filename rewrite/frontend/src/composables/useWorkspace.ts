import { computed, reactive, ref } from "vue";
import * as api from "../api";

export type HostRef = {
  key: string;
  name: string;
  address: string;
  online: boolean;
  os?: string;
  note?: string;
};

export type Pane = {
  id: string;
  sessionId: string;
  shell: string;
  title: string;
  state: string;
  exit: number;
};

export type WorkspaceTab = {
  id: string;
  kind: "center" | "terminal" | "files" | "send" | "sync" | "history" | "settings" | "receive";
  title: string;
  host?: HostRef;
  panes: Pane[];
  activePane: string;
  layout: "row" | "column";
  ratio: number;
  status: "idle" | "requesting" | "waiting" | "rejected" | "ready" | "error";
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

export type QuickCommand = { id: string; name: string; command: string; group: string };

function load<T>(key: string, fallback: T): T {
  try {
    const raw = localStorage.getItem(key);
    return raw ? { ...fallback, ...JSON.parse(raw) } : fallback;
  } catch {
    return fallback;
  }
}

export function useWorkspace(notify: (text: string) => void, setPage: (page: string) => void) {
  const settings = reactive<TerminalSettings>(
    load(SETTINGS_KEY, {
      fontFamily: "Cascadia Mono, Consolas, monospace",
      fontSize: 16,
      lineHeight: 1.25,
      shell: "powershell",
      theme: "github-light",
      cursorBlink: true,
    }),
  );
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
  const activeTab = computed(() => tabs.value.find((t) => t.id === activeId.value) || tabs.value[0]);
  const approved = new Map<string, boolean>();
  const opening = new Set<string>();
  const paneBusy = new Set<string>();
  const paneApis = new Map<string, TerminalPaneApi>();

  function activate(id: string) {
    const tab = tabs.value.find((t) => t.id === id);
    if (!tab) return;
    activeId.value = id;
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

  async function openTerminal(host: HostRef, opts: { project?: string; splitOf?: WorkspaceTab } = {}) {
    const hostKey = hostKeyOf(host);
    if (!opts.splitOf && opening.has(hostKey)) return;
    if (!opts.splitOf) opening.add(hostKey);
    try {
      let tab = tabs.value.find((t) => t.kind === "terminal" && t.host && hostKeyOf(t.host) === hostKey);
      if (opts.splitOf) tab = opts.splitOf;
      if (!tab) {
        if (tabs.value.filter((t) => t.kind === "terminal").length >= 8) {
          notify("终端标签最多 8 个，请关闭不用的标签");
          return;
        }
        tab = {
          id: "term-" + Date.now() + "-" + Math.random().toString(36).slice(2, 6),
          kind: "terminal",
          title: host.name || host.address,
          host,
          panes: [],
          activePane: "",
          layout: "row",
          ratio: 0.5,
          status: "requesting",
          message: "正在申请终端授权",
          maximized: false,
          createdAt: Date.now(),
        };
        tabs.value.push(tab);
      }
      activate(tab.id);
      // Clicking a host that already has a live workspace focuses it instead of
      // silently creating another ConPTY process.
      if (!tab.panes.length) await addPane(tab, opts.project);
      return tab;
    } finally {
      if (!opts.splitOf) opening.delete(hostKey);
    }
  }

  async function ensureAccess(tab: WorkspaceTab): Promise<boolean> {
    const key = hostKeyOf(tab.host!);
    if (tab.panes.length || approved.get(key)) return true;
    tab.status = "requesting";
    tab.message = "正在申请终端授权";
    let reply: api.TerminalReply;
    try {
      reply = await api.terminal(key, { op: "request" });
    } catch (e) {
      tab.status = "error";
      tab.message = String(e).replace(/^Error: /, "");
      notify(tab.message);
      return false;
    }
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
      await new Promise((r) => setTimeout(r, 1500));
      if (tab.status === "rejected" || !tabs.value.includes(tab)) return false;
      try {
        const check = await api.terminal(key, { op: "permission", id });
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
    tab.status = "error";
    tab.message = "等待授权超时";
    return false;
  }

  async function addPane(tab: WorkspaceTab, project?: string) {
    if (!tab.host) return;
    if (paneBusy.has(tab.id)) return;
    paneBusy.add(tab.id);
    try {
      if (tab.status !== "ready" && !(await ensureAccess(tab))) return;
      const key = hostKeyOf(tab.host);
      const reply = await api.terminal(key, {
        op: "create",
        shell: settings.shell,
        project: project || "",
        cols: 100,
        rows: 30,
      });
      if (!reply.id) throw new Error("对方没有返回终端会话");
      const pane: Pane = {
        id: "pane-" + reply.id,
        sessionId: reply.id,
        shell: settings.shell,
        title: tab.host.name,
        state: "running",
        exit: 0,
      };
      tab.panes.push(pane);
      tab.activePane = pane.id;
      tab.status = "ready";
      tab.message = "";
      if (!tab.title || tab.title === tab.host.address) tab.title = tab.host.name;
    } catch (e) {
      tab.status = "error";
      tab.message = String(e).replace(/^Error: /, "");
      notify(tab.message);
    } finally {
      paneBusy.delete(tab.id);
    }
  }

  async function split(tabId: string, direction: "row" | "column") {
    const tab = tabs.value.find((t) => t.id === tabId);
    if (!tab || tab.kind !== "terminal") return;
    if (tab.panes.length >= 4) {
      notify("一个标签页最多 4 个终端窗格");
      return;
    }
    tab.layout = direction;
    await addPane(tab);
  }

  async function closePane(tabId: string, paneId: string) {
    const tab = tabs.value.find((t) => t.id === tabId);
    if (!tab) return;
    const pane = tab.panes.find((p) => p.id === paneId);
    if (pane && tab.host) {
      try {
        await api.terminal(hostKeyOf(tab.host), { op: "end", id: pane.sessionId });
      } catch {}
    }
    tab.panes = tab.panes.filter((p) => p.id !== paneId);
    if (tab.activePane === paneId) tab.activePane = tab.panes[0]?.id || "";
    if (!tab.panes.length) closeTab(tab.id);
  }

  async function closeTab(id: string) {
    const index = tabs.value.findIndex((t) => t.id === id);
    if (index < 0) return;
    const tab = tabs.value[index];
    if (tab.kind === "center") return;
    if (tab.kind === "terminal" && tab.host) {
      await Promise.all(
        tab.panes.map((pane) =>
          api.terminal(hostKeyOf(tab.host!), { op: "end", id: pane.sessionId }).catch(() => undefined),
        ),
      );
    }
    tabs.value.splice(index, 1);
    if (activeId.value === id) activate(tabs.value[Math.max(0, index - 1)]?.id || "center");
  }

  function setPaneState(tabId: string, paneId: string, state: string, exit: number) {
    const tab = tabs.value.find((t) => t.id === tabId);
    const pane = tab?.panes.find((p) => p.id === paneId);
    if (pane) {
      pane.state = state;
      pane.exit = exit;
    }
  }

  function setActivePane(tabId: string, paneId: string) {
    const tab = tabs.value.find((t) => t.id === tabId);
    if (tab) tab.activePane = paneId;
  }

  function registerPane(sessionId: string, apiRef: TerminalPaneApi | null) {
    if (apiRef) paneApis.set(sessionId, apiRef);
    else paneApis.delete(sessionId);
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
    const index = list.findIndex((t) => t.id === activeId.value);
    const next = (index + delta + list.length) % list.length;
    activate(list[next].id);
  }

  return {
    tabs,
    activeId,
    activeTab,
    settings,
    quickCommands,
    saveSettings,
    saveQuick,
    activate,
    openUtility,
    openTerminal,
    split,
    closePane,
    closeTab,
    addPane,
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



