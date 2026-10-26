import { computed, onMounted, onUnmounted, reactive, ref, shallowReactive, watch } from "vue";
import * as api from "../api";
import { formatBytes, formatDateTime } from "../lib/format";
import type { State, Command, FileRow, FileStatusCounts, Preview, Job } from "../api";

export function useApp() {

// The Go side sends complete state snapshots. Shallow reactivity avoids
// wrapping every nested device/job/project object in a deep proxy.
const s = shallowReactive<State>({
	sync_authorizations: [],
	terminal: {supported:false, requests:[], grants:[], sessions:[]},
  id: "",
  name: "邻同步",
  mappings: {},
  projects: [],
  devices: [],
  connections: [],
  peer: null,
  pairing: null,
  busy: false,
  receiving: false,
  message: "准备就绪",
  error: "",
  progress: { phase: "idle", done: 0, total: 0, path: "", speed: 0 },
  preview: null,
  jobs: [],
  active_job: null,
  backups: [],
  conflicts: [],
  retries: [],
  snapshot: [],
  snapshot_available: false,
  snapshot_storage: { used: 0, allocated: 0, max: 0, volumes: 0, checked: 0 },
  file_transfer: { active: false, op: "", current: "", done: 0, total: 0, bytes: 0, file_done: 0, file_total: 0, speed: 0, remaining: 0 },
  resumes: [],
  auto_sync: [],
  parallel: 32,
  backup_enabled: false, full_check: false,
  code: "",
  port: 47831,
  logs: [],
  version: "",
  update: {
    current_version: "",
    latest_version: "",
    source: "",
    source_name: "",
    gitee_version: "",
    gitee_sequence: 0,
    gitee_available: false,
    downgrade: false,
    available: false,
    status: "正在准备",
    error: "",
    notes: "",
    progress: 0,
    total: 0,
    downloaded: false,
    can_install: false,
    has_key: false,
    last_checked: 0,
    preferences: { auto_check: true, auto_download: false },
  },
  frontend_version: "",
  frontend_reload_required: false,
  frontend_update: {
    current_version: "",
    latest_version: "",
    source: "",
    source_name: "",
    gitee_version: "",
    gitee_sequence: 0,
    gitee_available: false,
    downgrade: false,
    available: false,
    status: "正在准备",
    error: "",
    notes: "",
    progress: 0,
    total: 0,
    downloaded: false,
    can_install: false,
    has_key: false,
    last_checked: 0,
    preferences: { auto_check: true, auto_download: false },
  },
});
const page = ref("center"),
  nav = [
    ["sync", "同步", "folder-sync"],
    ["files", "文件", "folder-open"],
    ["receive", "接收", "inbox"],
	["terminal", "终端", "terminal-square"],
	["network", "网络", "wifi"],
    ["history", "历史", "history"],
    ["settings", "设置", "settings-2"],
  ];
const title = computed(
  () => nav.find((v) => v[0] === page.value)?.[1] || "邻同步",
);
const active = computed(() => s.busy || s.receiving);
const progressCollapsed = ref(false);
watch(active, (isActive, wasActive) => {
  if (isActive && !wasActive) progressCollapsed.value = false;
});
const pending = computed(() =>
  s.jobs.filter((j) => !j.outgoing && ["waiting", "resume-waiting"].includes(j.state) && !j.auto_approved),
);
const activeOutgoing = computed(() =>
  s.active_job ? s.jobs.find((j) => j.id === s.active_job?.id) || null : null,
);
const activeIncoming = computed(() =>
  s.jobs.find(j => !j.outgoing && j.id === s.progress.task_id && ['checking', 'approved', 'transferring', 'applying', 'paused'].includes(j.state)) ||
  s.jobs.find(
    (j) =>
      !j.outgoing &&
      ["checking", "approved", "transferring", "applying", "paused"].includes(j.state),
  ) || null,
);
const jobs = computed(() =>
  s.jobs.filter(
    (j) =>
      !j.outgoing &&
      !["complete", "failed", "cancelled", "rejected", "expired"].includes(
        j.state,
      ),
  ),
);
const terminal = computed(() =>
  s.jobs.filter((j) =>
    ["complete", "failed", "cancelled", "rejected", "expired"].includes(
      j.state,
    ),
  ),
);
const local = ref(""),
  remote = ref(""),
  direction = ref("push"),
  mirror = ref(false),
  snapshotSync = ref(true);
const terminalApproval = ref<api.TerminalPermission | null>(null);
const seenTerminalRequests = new Set<string>();
watch(
  () => (s.terminal?.requests || []).map((request) => `${request.id}:${request.state}`).join("|"),
  () => {
    const requests = s.terminal?.requests || [];
    if (terminalApproval.value && !requests.some((request) => request.id === terminalApproval.value?.id)) {
      terminalApproval.value = null;
    }
    const currentIds = new Set(requests.map((request) => request.id));
    for (const id of seenTerminalRequests) if (!currentIds.has(id)) seenTerminalRequests.delete(id);
    for (const request of requests) {
      if (seenTerminalRequests.has(request.id)) continue;
      seenTerminalRequests.add(request.id);
      notify(`收到来自${request.name}的终端访问申请`);
      if (!terminalApproval.value) terminalApproval.value = request;
    }
  },
);
async function decideTerminal(approve:boolean) {
 if(!terminalApproval.value)return;
 try {await api.terminal('', {op:approve?'approve':'reject',id:terminalApproval.value.id});terminalApproval.value=null;notify(approve?'已允许终端访问':'已拒绝终端访问')}
 catch(e){notify(String(e))}
}

const hostedSessions = computed(() => (s.terminal?.sessions || []).filter((session) => session.state === "running"));
const hostedRequests = computed(() => s.terminal?.requests || []);
const hostedGrants = computed(() => s.terminal?.grants || []);
async function endHostedTerminal(id: string) {
 try { await api.endHostedTerminal(id); notify("已结束本机托管的终端"); }
 catch (e) { notify(String(e).replace(/^Error: /, "")); }
}
async function endAllHostedTerminals() {
 try {
  const count = await api.endHostedTerminals();
  notify(count > 0 ? "已结束 " + count + " 个本机托管终端" : "没有正在运行的托管终端");
 } catch (e) { notify(String(e).replace(/^Error: /, "")); }
}
async function decideHostedTerminal(id: string, approve: boolean) {
 try { await api.terminal("", { op: approve ? "approve" : "reject", id }); notify(approve ? "已允许终端访问" : "已拒绝终端访问"); }
 catch (e) { notify(String(e).replace(/^Error: /, "")); }
}
async function revokeHostedTerminal(id: string) {
 try { await api.terminal("", { op: "revoke", id }); notify("已撤销终端授权"); }
 catch (e) { notify(String(e).replace(/^Error: /, "")); }
}
const ready = computed(
  () =>
    !!s.peer &&
    s.projects.some((p) => p.id === local.value) &&
    s.peer.projects.some((p) => p.id === remote.value) &&
    !active.value,
);
const modal = ref(""),
  toast = ref(""),
  address = ref("");
let toastTimer: ReturnType<typeof setTimeout>;
let seenJobStates: Map<string, string> | null = null;
let previousError = "";
let unsubscribe: () => void = () => {};
const rowPage = ref(0),
  rows = ref<FileRow[]>([]),
  totalRows = ref(0),
  allRows = ref(0),
  rowSearch = ref(""),
  rowStatus = ref(""),
  rowKind = ref(""),
  rowDir = ref(""),
  rowCounts = reactive<FileStatusCounts>({ new: 0, overwrite: 0, delete: 0 }),
  rowDirs = ref<string[]>([]),
  selection = ref(new Set<string>()),
  selectionHistory = ref<Set<string>[]>([]),
  canUndoSelection = computed(() => selectionHistory.value.length > 0),
  review = ref<Preview | Job | null>(null),
  deleteOK = ref(false),
  incoming = ref(false);
const authorizeSync=ref(false);
const reviewSummary = computed(
  () => review.value?.summary || { copy: 0, mkdir: 0, delete: 0, bytes: 0 },
);
const confirmText = ref(""),
  confirmTitle = ref("");
let confirmAction = () => {};
const settings = reactive({ name: "", code: "", parallel: 32, backup_enabled: false, full_check: false, port: 47831 });
const autoForm = reactive({
  enabled: false,
  watch: false,
  schedule: "off",
  time: "09:00",
  direction: "push",
  conflict_keep: true,
});
const autoForLocal = computed(() =>
  (s.auto_sync || []).find((p) => p.project === local.value) || null,
);
const autoNextText = computed(() => {
  const p = autoForLocal.value;
  if (!p?.next_run) return "";
  return formatDateTime(p.next_run);
});
function loadAutoForm() {
  const p = autoForLocal.value;
  if (p) {
    autoForm.enabled = p.enabled;
    autoForm.watch = p.watch;
    autoForm.schedule = p.schedule || "off";
    autoForm.time = p.time || "09:00";
    autoForm.direction = p.direction || "push";
    autoForm.conflict_keep = p.conflict_keep !== false;
    return;
  }
  autoForm.enabled = false;
  autoForm.watch = false;
  autoForm.schedule = "off";
  autoForm.time = "09:00";
  autoForm.direction = direction.value === "pull" ? "pull" : "push";
  autoForm.conflict_keep = true;
}
watch([local, () => s.peer?.id, () => s.auto_sync.map((p) => p.project).join(",")], loadAutoForm, { immediate: true });
watch(direction, (value) => {
  if (!autoForLocal.value) autoForm.direction = value === "pull" ? "pull" : "push";
});
function saveAuto() {
  command({
    action: "auto-sync-settings",
    project: local.value,
    remote: remote.value,
    direction: direction.value,
    mirror: mirror.value,
    auto_enabled: autoForm.enabled,
    auto_watch: autoForm.watch,
    auto_schedule: autoForm.schedule,
    auto_time: autoForm.time,
    auto_direction: autoForm.direction,
    auto_conflict_keep: autoForm.conflict_keep,
  });
}
function runAuto() {
  command({ action: "auto-sync-run", project: local.value });
}
function removeAuto() {
  command({ action: "auto-sync-remove", project: local.value });
}

const settingsDirty = ref(false),
  showCode = ref(false),
  backupProject = ref("");
const updatePreferences = reactive({ autoCheck: true, autoDownload: false });
const projectEditor = ref(""),
  projectName = ref(""),
  rulesText = ref("");
const excludePresets = [
  { label: "临时文件", rules: ["*.tmp", "*.temp", "~$*"] },
  { label: "日志", rules: ["*.log"] },
  { label: "构建与依赖", rules: ["node_modules", "dist", "build", ".next", "target"] },
  { label: "系统杂项", rules: ["Thumbs.db", ".DS_Store"] },
  { label: "Python 缓存", rules: ["__pycache__", ".venv"] },
];
const customRule = ref("");
const ruleList = computed(() =>
  rulesText.value.split(/\r?\n/).map((v) => v.trim()).filter(Boolean),
);
function hasPreset(preset: { rules: string[] }) {
  return preset.rules.every((rule) => ruleList.value.includes(rule));
}
function togglePreset(preset: { rules: string[] }) {
  const set = new Set(ruleList.value);
  const active = hasPreset(preset);
  for (const rule of preset.rules) {
    if (active) set.delete(rule);
    else set.add(rule);
  }
  rulesText.value = [...set].join("\n");
}
function addRule() {
  const rule = customRule.value.trim();
  if (!rule || /[\r\n]/.test(rule)) return;
  if (!ruleList.value.includes(rule)) {
    const next = [...ruleList.value, rule];
    rulesText.value = next.join("\n");
  }
  customRule.value = "";
}
function removeRule(rule: string) {
  rulesText.value = ruleList.value.filter((v) => v !== rule).join("\n");
}

const loadingRows = ref(false);
const pairCode = ref(""),
  revealPairCode = ref(false);
watch(
  () => s.pairing?.id,
  (id) => {
    pairCode.value = "";
    revealPairCode.value = false;
    if (id) modal.value = "pairing";
    else if (modal.value === "pairing") modal.value = "";
  },
);
function closeModal() {
  if (modal.value === "pairing") {
    if (s.busy) return;
    pairCode.value = "";
    command({ action: "cancel-pairing" });
  }
  modal.value = "";
}
function pairConnect() {
  if (!s.pairing) return;
  command({
    action: "pair-connect",
    id: s.pairing.id,
    address: s.pairing.address,
    code: pairCode.value,
  });
}
const phases: Record<string, string> = {
 connect: "连接设备", pair: "配对设备", walk: "扫描目录", plan: "整理文件清单",
 "peer-wait": "等待对端检查", files: "检查文件", request: "提交申请", approval: "等待对端批准",
 backup: "备份旧文件", transfer: "传输与校验", verify: "校验文件", apply: "应用变更",
 "apply-wait": "等待对端应用", complete: "已完成", idle: "准备就绪",
};
const displayProgress = computed(() => !s.busy && activeIncoming.value?.progress?.phase ? activeIncoming.value.progress : s.progress);
const phase = computed(() => phases[displayProgress.value.phase] || s.message);
const percent = computed(() =>
  displayProgress.value.total > 0
    ? Math.min(100, Math.max(0, (displayProgress.value.done / displayProgress.value.total) * 100))
    : null,
);
const remaining = computed(() => {
  const p = displayProgress.value;
  if (p.phase !== "transfer" || !p.speed || !Number.isFinite(p.speed) || p.speed <= 0 || p.total <= 0 || p.done >= p.total) {
    return "";
  }
  const seconds = Math.ceil((p.total - p.done) / p.speed);
  if (seconds < 1) return "<1秒";
  if (seconds < 60) return `${seconds}秒`;
  const minutes = Math.floor(seconds / 60);
  const rest = seconds % 60;
  if (minutes < 60) return rest ? `${minutes}分${rest}秒` : `${minutes}分`;
  const hours = Math.floor(minutes / 60);
  const minuteRest = minutes % 60;
  return minuteRest ? `${hours}时${minuteRest}分` : `${hours}时`;
});
function human(n: number) {
  return formatBytes(n, 1, true);
}
const updatePercent = computed(() =>
  s.update.total > 0
    ? Math.min(100, Math.max(0, (s.update.progress / s.update.total) * 100))
    : 0,
);
function saveUpdatePreferences() {
  command({
    action: "update-preferences",
    auto_check: updatePreferences.autoCheck,
    auto_download: updatePreferences.autoDownload,
  });
}
function notify(text: string) {
  toast.value = text;
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => (toast.value = ""), 4500);
}
async function command(c: Command) {
  try {
    await api.action(c);
  } catch (e) {
    notify(String(e).replace(/^Error: /, ""));
  }
}
function ask(title: string, text: string, fn: () => void) {
  confirmTitle.value = title;
  confirmText.value = text;
  confirmAction = fn;
  modal.value = "confirm";
}
function confirm() {
  modal.value = "";
  confirmAction();
}
function match() {
  const ps = s.peer?.projects || [];
  const saved = s.mappings?.[local.value];
  if (saved && ps.some((p) => p.id === saved)) {
    remote.value = saved;
    return;
  }
  const project = s.projects.find((p) => p.id === local.value);
  const candidates = ps.filter((p) => p.name === project?.name);
  remote.value =
    candidates.length === 1
      ? candidates[0].id
      : ps.length === 1
        ? ps[0].id
        : "";
}
watch(
  () => s.projects.map((p) => p.id).join(","),
  () => {
    if (!s.projects.some((p) => p.id === local.value))
      local.value = s.projects[0]?.id || "";
    match();
  },
);
watch(() => s.peer?.id, match);
watch(
  () => s.peer?.projects.map((p) => p.id).join(","),
  () => {
    if (!s.peer?.projects.some((p) => p.id === remote.value)) match();
  },
);
watch(local, match);
watch(
  () => s.preview?.id,
  async (id) => {
    if (!id && !incoming.value && modal.value === "review") {
      modal.value = "";
      review.value = null;
    }
    if (id && s.preview) {
      review.value = s.preview;
      incoming.value = false;
      resetReviewFilters();
      await loadRows();
      modal.value = "review";
    }
  },
);
watch(page, () => {
  if (page.value === "settings" && !settingsDirty.value) {
    Object.assign(settings, {
      name: s.name,
      code: s.code,
      parallel: s.parallel,
      full_check: s.full_check,
      backup_enabled: s.backup_enabled,
      port: s.port,
    });
  }
});
// Snapshots are complete, but most arrays/objects are unchanged between two
// ticks. Keeping the previous reference when the JSON payload is identical
// prevents idle cards, headers and terminal watchers from re-rendering 4x/s.
const STABLE_STATE_KEYS = [
  "terminal",
  "devices",
  "connections",
  "projects",
  "sync_authorizations",
  "auto_sync",
  "snapshot",
  "snapshot_storage",
  "resumes",
  "file_transfer",
  "progress",
  "update",
  "frontend_update",
  "network_auth",
  "pairing",
  "peer",
  "active_job",
  "preview",
  "mappings",
] as const;

function stabilizeSnapshot(previous: State, next: State) {
  for (const key of STABLE_STATE_KEYS) {
    const before = previous[key];
    const after = next[key];
    if (before === after) continue;
    try {
      if (JSON.stringify(before) === JSON.stringify(after)) {
        (next as unknown as Record<string, unknown>)[key] = before;
      }
    } catch {
      // Keep the new value if an unexpected shape cannot be compared.
    }
  }
}

function applyState(value: State) {
  for (const key of [
    "projects",
    "devices",
    "jobs",
    "backups",
    "conflicts",
    "auto_sync",
    "connections",
  ] as const) {
    if (!value[key]) value[key] = [] as never;
  }
  if (value.id) value.devices = value.devices.filter((device) => device.id !== value.id);
  stabilizeSnapshot(s, value);
  const currentJobs = value.jobs || [];
  let terminalFailureNotified = false;
  if (seenJobStates === null) {
    seenJobStates = new Map(currentJobs.map((job) => [job.id, job.state]));
    previousError = value.error || "";
  } else {
    const nextStates = new Map<string, string>();
    for (const job of currentJobs) {
      const previous = seenJobStates.get(job.id);
      nextStates.set(job.id, job.state);
      if (!previous && !job.outgoing && job.state === "waiting" && !job.auto_approved) {
        notify(`收到来自${job.requester || "对端设备"}的审批申请：${job.name}`);
        continue;
      }
      if (!previous || previous === job.state) continue;
      if (job.state === "approved") {
        notify(job.outgoing ? `对方已批准：${job.name}` : `已批准，开始传输：${job.name}`);
      } else if (job.state === "complete") {
        notify(job.message?.includes("未应用") ? `同步完成，但有文件未应用：${job.name}` : `传输完成：${job.name}`);
      } else if (job.state === "failed") {
        notify(`传输失败：${job.message || job.name}`);
        terminalFailureNotified = true;
      } else if (job.state === "cancelled") {
        notify(`传输已取消：${job.name}`);
      }
    }
    seenJobStates = nextStates;
    const nextError = value.error || "";
    if (nextError && nextError !== previousError && !terminalFailureNotified)
      notify(`操作未完成：${nextError}`);
    previousError = nextError;
  }
  Object.assign(s, value);
  if (s.update?.preferences)
    Object.assign(updatePreferences, {
      autoCheck: s.update.preferences.auto_check,
      autoDownload: s.update.preferences.auto_download,
    });
  if (!settingsDirty.value)
    Object.assign(settings, {
      name: s.name,
      code: s.code,
      parallel: s.parallel,
      full_check: s.full_check,
      backup_enabled: s.backup_enabled,
      port: s.port,
    });
}

// State snapshots keep arriving while the window is minimized/hidden. Applying
// them there only burns CPU and schedules renders nobody sees, so keep the most
// recent snapshot and merge it once the window is visible again.
let pendingState: State | null = null;
function ingest(value: State) {
  if (typeof document !== "undefined" && document.visibilityState === "hidden") {
    pendingState = value;
    return;
  }
  pendingState = null;
  applyState(value);
}
function flushPendingState() {
  if (!pendingState) return;
  const value = pendingState;
  pendingState = null;
  applyState(value);
}
function onDocumentVisibility() {
  if (typeof document !== "undefined" && document.visibilityState === "visible") flushPendingState();
}
onMounted(async () => {
  document.addEventListener("visibilitychange", onDocumentVisibility);
  window.addEventListener("focus", onDocumentVisibility);
  try {
    const initial = await api.state();
    ingest(initial);
    if (initial.frontend_reload_required) await api.action({ action: "frontend-reloaded" });
    unsubscribe = api.subscribe(ingest);
  } catch (e) {
    notify(String(e));
  }
});
onUnmounted(() => {
  document.removeEventListener("visibilitychange", onDocumentVisibility);
  window.removeEventListener("focus", onDocumentVisibility);
  unsubscribe();
  clearTimeout(toastTimer);
});
let rowRequest = 0;
let rowTimer: ReturnType<typeof setTimeout> | undefined;
function resetReviewFilters() {
  rowPage.value = 0;
  rowSearch.value = "";
  rowStatus.value = "";
  rowKind.value = "";
  rowDir.value = "";
  rowCounts.new = 0;
  rowCounts.overwrite = 0;
  rowCounts.delete = 0;
  rowDirs.value = [];
  selection.value = new Set();
  selectionHistory.value = [];
  deleteOK.value = false;
  allRows.value = 0;
  totalRows.value = 0;
  rows.value = [];
}
function scheduleRows() {
  if (rowTimer) clearTimeout(rowTimer);
  rowTimer = setTimeout(() => {
    rowTimer = undefined;
    void loadRows();
  }, 180);
}
async function loadRows() {
  if (!review.value) return;
  const request = ++rowRequest;
  loadingRows.value = true;
  try {
    const result = await api.previewFiles(
      review.value.id,
      rowPage.value,
      rowSearch.value,
      rowStatus.value,
      rowKind.value,
      rowDir.value,
    );
    if (request !== rowRequest) return;
    rows.value = result.rows || [];
    totalRows.value = result.total;
    allRows.value = result.all ?? result.total;
    rowCounts.new = result.counts?.new || 0;
    rowCounts.overwrite = result.counts?.overwrite || 0;
    rowCounts.delete = result.counts?.delete || 0;
    if (result.dirs?.length) rowDirs.value = result.dirs;
  } catch (e) {
    if (request === rowRequest) notify(String(e));
  } finally {
    if (request === rowRequest) loadingRows.value = false;
  }
}
function applyRowFilters() {
  if (rowTimer) {
    clearTimeout(rowTimer);
    rowTimer = undefined;
  }
  rowPage.value = 0;
  void loadRows();
}
function jumpToDirectory(dir = rowDir.value) {
  rowDir.value = String(dir || "").replace(/\\/g, "/").replace(/\/+$/, "");
  applyRowFilters();
}
function parentDirectory() {
  const dir = rowDir.value.replace(/\\/g, "/").replace(/\/+$/, "");
  if (!dir) return;
  const index = dir.lastIndexOf("/");
  jumpToDirectory(index < 0 ? "" : dir.slice(0, index));
}
function clearRowFilters() {
  rowSearch.value = "";
  rowStatus.value = "";
  rowKind.value = "";
  rowDir.value = "";
  applyRowFilters();
}
watch([rowSearch, rowStatus, rowKind, rowDir], () => {
  if (!review.value) return;
  rowPage.value = 0;
  scheduleRows();
});
async function reviewJob(job: Job) {
  authorizeSync.value = false;
  review.value = job;
  incoming.value = true;
  resetReviewFilters();
  await loadRows();
  modal.value = "review";
}
function selectedParent(path: string) {
  let parent = path;
  while (parent.includes("/")) {
    parent = parent.slice(0, parent.lastIndexOf("/"));
    if (selection.value.has(parent)) return parent;
  }
  return "";
}
function isSelected(path: string) {
  return selection.value.has(path) || !!selectedParent(path);
}
function rememberSelection() {
  selectionHistory.value = [
    ...selectionHistory.value.slice(-49),
    new Set(selection.value),
  ];
}
function toggle(path: string, folder = false) {
  if (selectedParent(path)) return;
  const copy = new Set(selection.value);
  if (copy.has(path)) copy.delete(path);
  else {
    copy.add(path);
    if (folder) {
      for (const selectedPath of copy) {
        if (selectedPath !== path && selectedPath.startsWith(path + "/"))
          copy.delete(selectedPath);
      }
    }
  }
  rememberSelection();
  selection.value = copy;
}
function undoSelection() {
  const previous = selectionHistory.value[selectionHistory.value.length - 1];
  if (!previous) return;
  selectionHistory.value = selectionHistory.value.slice(0, -1);
  selection.value = new Set(previous);
}
function clearSelection() {
  if (!selection.value.size) return;
  rememberSelection();
  selection.value = new Set();
}
function localLabel(p: { name: string; path: string }) {
  return s.projects.filter((v) => v.name === p.name).length > 1
    ? p.name + " · " + p.path
    : p.name;
}
function remoteLabel(p: { id: string; name: string }) {
  const peers = (s.peer?.projects || []).filter((v) => v.name === p.name);
  return peers.length > 1
    ? p.name + " · 项目 " + (peers.findIndex((v) => v.id === p.id) + 1)
    : p.name;
}
function prepare() {
  command({
    action: "prepare",
    kind: "project",
    project: local.value,
    remote: remote.value,
    direction: direction.value,
    mirror: mirror.value,
    snapshot: snapshotSync.value && (direction.value === "pull" || s.snapshot_available),
  });
}
function selected() {
  modal.value = "";
  command({
    action: "prepare",
    kind: "project",
    project: local.value,
    remote: remote.value,
    direction: direction.value,
    mirror: mirror.value,
    snapshot: snapshotSync.value && (direction.value === "pull" || s.snapshot_available),
    selections: [...selection.value],
    reuse: true,
  });
}
function submit() {
  const id = review.value?.id;
  if (!id) return;
  modal.value = "";
  command({ action: incoming.value ? "approve" : "send", id, authorize_sync: incoming.value && authorizeSync.value });
}
function editor(id: string) {
  const p = s.projects.find((p) => p.id === id);
  if (!p) return;
  projectEditor.value = id;
  projectName.value = p.name;
  rulesText.value = p.excludes?.join("\n") || "";
  modal.value = "project";
}
function editSave() {
  modal.value = "";
  command({
    action: "project-settings",
    id: projectEditor.value,
    name: projectName.value,
    rules: rulesText.value
      .split(/\r?\n/)
      .map((v) => v.trim())
      .filter(Boolean),
  });
}
function copyCode() {
  if (!navigator.clipboard?.writeText) {
    command({ action: "copy-code" });
    return;
  }
  navigator.clipboard.writeText(s.code).then(
    () => notify("已复制"),
    () => command({ action: "copy-code" }),
  );
}
function saveSettings() {
  settingsDirty.value = false;
  command({ action: "settings", ...settings });
}
async function clearLogs() {
  try {
    await api.action({ action: "clear-logs" });
    s.logs = [];
    notify("日志已清空");
  } catch (e) {
    notify(String(e).replace(/^Error: /, ""));
  }
}
const actionNames: Record<string, string> = {
  copy: "写入",
  mkdir: "新建文件夹",
  delete: "移除",
  scope: "文件夹",
};
const statusNames: Record<string, string> = {
  new: "新增",
  overwrite: "覆盖",
  delete: "删除",
};
const states: Record<string, string> = {
  waiting: "待批准",
  checking: "检查中",
  approved: "已批准",
  transferring: "传输中",
  paused: "已暂停",
  applying: "应用中",
  complete: "已完成",
  failed: "失败",
  cancelled: "已取消",
  "resume-waiting": "等待同意续传",
  interrupted: "传输已中断",
  rejected: "已拒绝",
  expired: "已过期",
  restored: "已恢复",
  rolled_back: "已回滚",
  recovery_required: "需恢复",
};

  return {
    s,
    page,
    nav,
    title,

    hostedSessions,
    hostedRequests,
    hostedGrants,
    endHostedTerminal,
    endAllHostedTerminals,
    decideHostedTerminal,
    revokeHostedTerminal,

    active,
    progressCollapsed,
    pending,
    activeOutgoing,
    activeIncoming,
    jobs,
    terminal,
    local,
    remote,
    direction,
    mirror,
    snapshotSync,
    terminalApproval,
    decideTerminal,
    ready,
    modal,
    toast,
    address,
    rowPage,
    rows,
    totalRows,
    allRows,
    rowSearch,
    rowStatus,
    rowKind,
    rowDir,
    rowCounts,
    rowDirs,
    selection,
    canUndoSelection,
    review,
    deleteOK,
    incoming,
    authorizeSync,
    reviewSummary,
    confirmText,
    confirmTitle,
    settings,
    settingsDirty,
    autoForm,
    autoForLocal,
    autoNextText,
    saveAuto,
    runAuto,
    removeAuto,
    showCode,
    backupProject,
    updatePreferences,
    projectEditor,
    projectName,
      rulesText,
    excludePresets,
    customRule,
    ruleList,
    hasPreset,
    togglePreset,
    addRule,
    removeRule,
    loadingRows,
    pairCode,
    revealPairCode,
    closeModal,
    pairConnect,
    phases,
    displayProgress,
    phase,
    percent,
    remaining,
    human,
    updatePercent,
    saveUpdatePreferences,
    notify,
    command,
    ask,
    confirm,
    match,
    ingest,
    loadRows,
    applyRowFilters,
    jumpToDirectory,
    parentDirectory,
    clearRowFilters,
    reviewJob,
    selectedParent,
    isSelected,
    toggle,
    undoSelection,
    clearSelection,
    localLabel,
    remoteLabel,
    prepare,
    selected,
    submit,
    editor,
    editSave,
    copyCode,
    saveSettings,
    clearLogs,
    actionNames,
    statusNames,
    states,

  };
}

export type AppContext = ReturnType<typeof useApp>;

