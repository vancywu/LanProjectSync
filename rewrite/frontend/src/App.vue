<script setup lang="ts">
import { computed, defineAsyncComponent, onMounted, onUnmounted, reactive, ref, watch } from "vue";
import * as api from "./api";
const TerminalPanel = defineAsyncComponent(() => import('./TerminalPanel.vue'));
const NetworkPanel = defineAsyncComponent(() => import('./NetworkPanel.vue'));
import type {
  State,
  Command,
  FileRow,
  Preview,
  Job,
} from "./api";
const s = reactive<State>({
	sync_authorizations: [],
	terminal: {supported:false, requests:[], grants:[], sessions:[]},
  name: "邻同步",
  mappings: {},
  projects: [],
  devices: [],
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
  parallel: 16,
  backup_enabled: false, full_check: false,
  code: "",
  port: 47831,
  logs: [],
  version: "",
  update: {
    current_version: "",
    latest_version: "",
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
const page = ref("sync"),
  nav = [
    ["sync", "同步", "folder-sync"],
    ["send", "发送", "send"],
    ["receive", "接收", "inbox"],
	["terminal", "终端", "terminal-square"],
	["network", "网络", "wifi"],
    ["history", "历史", "history"],
    ["settings", "设置", "settings-2"],
  ];
const title = computed(
  () => nav.find((v) => v[0] === page.value)?.[1] || "邻同步",
);
const terminalVisited=ref(false);
watch(page,value=>{if(value==='terminal')terminalVisited.value=true});
const active = computed(() => s.busy || s.receiving);
const progressCollapsed = ref(false);
watch(active, (isActive, wasActive) => {
  if (isActive && !wasActive) progressCollapsed.value = false;
});
const pending = computed(() =>
  s.jobs.filter((j) => !j.outgoing && j.state === "waiting" && !j.auto_approved),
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
  mirror = ref(false);
const terminalApproval = ref<api.TerminalPermission | null>(null);
const seenTerminalRequests = new Set<string>();
watch(() => s.terminal?.requests || [], requests => {
 if(terminalApproval.value && !requests.some(r => r.id === terminalApproval.value?.id)) terminalApproval.value = null;
 for(const request of requests) if(!seenTerminalRequests.has(request.id)) {
  seenTerminalRequests.add(request.id);
  notify(`收到来自${request.name}的终端访问申请`);
  if(!terminalApproval.value) terminalApproval.value=request;
 }
}, {deep:true});
async function decideTerminal(approve:boolean) {
 if(!terminalApproval.value)return;
 try {await api.terminal({op:approve?'approve':'reject',id:terminalApproval.value.id});terminalApproval.value=null;notify(approve?'已允许终端访问':'已拒绝终端访问')}
 catch(e){notify(String(e))}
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
  selection = ref(new Set<string>()),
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
const settings = reactive({ name: "", code: "", parallel: 16, backup_enabled: false, full_check: false, port: 47831 });
const settingsDirty = ref(false),
  showCode = ref(false),
  backupProject = ref("");
const updatePreferences = reactive({ autoCheck: true, autoDownload: false });
const projectEditor = ref(""),
  projectName = ref(""),
  rulesText = ref("");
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
function human(n: number) {
  let i = 0;
  const u = ["B", "KB", "MB", "GB", "TB"];
  while (n >= 1024 && i < 4) {
    n /= 1024;
    i++;
  }
  return n.toFixed(1) + " " + u[i];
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
      selection.value = new Set();
      deleteOK.value = false;
      rowPage.value = 0;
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
function ingest(value: State) {
  for (const key of [
    "projects",
    "devices",
    "jobs",
    "backups",
    "logs",
  ] as const) {
    if (!value[key]) value[key] = [] as never;
  }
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
        notify(`传输完成：${job.name}`);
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
onMounted(async () => {
  try {
    ingest(await api.state());
    unsubscribe = api.subscribe(ingest);
  } catch (e) {
    notify(String(e));
  }
});
onUnmounted(() => {
  unsubscribe();
  clearTimeout(toastTimer);
});
async function loadRows() {
  if (!review.value) return;
  loadingRows.value = true;
  try {
    const result = await api.files(review.value.id, rowPage.value);
    rows.value = result.rows || [];
    totalRows.value = result.total;
  } catch (e) {
    notify(String(e));
  } finally {
    loadingRows.value = false;
  }
}
async function reviewJob(job: Job) {
	authorizeSync.value=false;
  review.value = job;
  incoming.value = true;
  rowPage.value = 0;
  deleteOK.value = false;
  selection.value = new Set();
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
  selection.value = copy;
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
  rejected: "已拒绝",
  expired: "已过期",
  restored: "已恢复",
  rolled_back: "已回滚",
  recovery_required: "需恢复",
};
</script>
<template>
  <div class="shell">
    <aside>
      <div class="brand"><img src="/icons/folder-sync.svg" alt="" />邻同步</div>
      <nav>
        <button
          v-for="item in nav"
          :key="item[0]"
          :class="{ selected: page === item[0] }"
          @click="page = item[0]"
        >
          <img :src="'/icons/' + item[2] + '.svg'" alt="" /><span>{{
            item[1]
          }}</span
          ><b v-if="item[0] === 'receive' && pending.length">{{
            pending.length
          }}</b>
		  <b v-if="item[0] === 'terminal' && s.terminal?.requests.length">{{s.terminal.requests.length}}</b>
        </button>
      </nav>
      <div class="identity"><i></i>{{ s.name }}<small>局域网直连</small></div>
    </aside>
    <main>
      <header>
        <h1>{{ title }}</h1>
        <span v-if="page !== 'network'" class="connection">{{
          s.peer ? "已连接 · " + s.peer.name : "尚未连接"
        }}</span>
      </header>
      <section v-show="page === 'sync'">
        <div class="card">
          <div class="card-head">
            <h2>项目</h2>
            <button
              :disabled="active"
              @click="command({ action: 'add-project' })"
            >
              <img src="/icons/folder-plus.svg" alt="" />添加项目
            </button>
          </div>
          <label>本机项目</label
          ><select v-model="local" :disabled="active || !s.projects.length">
            <option v-if="!s.projects.length" value="">先添加项目</option>
            <option v-for="p in s.projects" :key="p.id" :value="p.id">
              {{ localLabel(p) }}
            </option></select
          ><label>另一台设备的项目</label
          ><select
            v-model="remote"
            :disabled="active || !s.peer?.projects.length"
          >
            <option value="" disabled>
              {{ s.peer?.projects.length ? "选择对端项目" : "先连接设备" }}
            </option>
            <option
              v-for="p in s.peer?.projects || []"
              :key="p.id"
              :value="p.id"
            >
              {{ remoteLabel(p) }}
            </option>
          </select>
          <div class="sync-options">
            <div class="segments">
              <button
                :class="{ selected: direction === 'push' }"
                :disabled="active"
                @click="direction = 'push'"
              >
                发送到另一台</button
              ><button
                :class="{ selected: direction === 'pull' }"
                :disabled="active"
                @click="direction = 'pull'"
              >
                从另一台取回
              </button>
            </div>
            <label class="check"
              ><input
                v-model="mirror"
                type="checkbox"
                :disabled="active"
              />移除目标端多余内容</label
            >
          </div>
          <button class="primary wide" :disabled="!ready" @click="prepare">
            检查并同步
          </button>
		  <button v-if="s.peer" class="wide" @click="page='terminal'">打开远程终端</button>
        </div>
      </section>
      <section v-show="page === 'send'">
        <div class="card send-actions">
          <button
            :disabled="!s.peer || active"
            @click="command({ action: 'prepare', kind: 'file' })"
          >
            <img src="/icons/file-text.svg" alt="" /><strong
              >发送文件</strong
            ></button
          ><button
            :disabled="!s.peer || active"
            @click="command({ action: 'prepare', kind: 'directory' })"
          >
            <img src="/icons/folder-open.svg" alt="" /><strong
              >发送文件夹</strong
            >
          </button>
        </div>
      </section>
	  <section v-show="page === 'terminal'">
		<TerminalPanel v-if="terminalVisited" :state="s" :visible="page === 'terminal'" :project="remote" @notice="notify" @connect="modal='connect'" />
	  </section>
	  <section v-if="page === 'network'"><NetworkPanel :state="s" @notice="notify" /></section>
      <div v-show="page === 'sync' || page === 'send'">
        <div class="card-head">
          <h2>附近设备</h2>
          <button @click="modal = 'connect'">
            <img src="/icons/link.svg" alt="" />连接设备
          </button>
        </div>
        <div v-if="!s.devices.length" class="empty">正在寻找设备</div>
        <article
          v-for="d in s.devices"
          :key="d.id || d.address"
          class="device"
          :class="{ connected: d.connected }"
        >
          <img class="device-icon" src="/icons/laptop-minimal.svg" alt="" />
          <div class="grow">
            <strong>{{ d.name }}</strong
            ><small>{{
              d.connected
                ? "已连接"
                : Date.now() / 1000 - d.seen < 12
                  ? d.verified
                    ? "可连接"
                    : "未配对"
                  : "暂时离线"
            }}</small>
          </div>
          <button
            :class="{ primary: d.connected }"
            :disabled="active"
            @click="
              command({
                action: d.connected ? 'disconnect' : 'connect',
                address: d.address,
              })
            "
          >
            {{ d.connected ? "断开" : "连接" }}</button
          ><button @click="command({ action: 'favorite', address: d.address })">
            <img src="/icons/star.svg" alt="" />{{
              d.favorite ? "已收藏" : "收藏"
            }}
          </button>
        </article>
      </div>
      <section v-show="page === 'receive'">
        <div v-if="!jobs.length" class="empty">暂无接收申请</div>
        <div v-for="j in jobs" :key="j.id" class="card">
          <div class="card-head">
            <h2>{{ j.name }} · {{ j.requester }}</h2>
            <span>{{ states[j.state] }}</span>
          </div>
          <p>
            {{
              j.kind === "project"
                ? j.direction === "push"
                  ? "对端内容将覆盖本机"
                  : "对端申请取回本机内容"
                : "对端申请发送" +
                  (j.kind === "single-file" ? "文件" : "文件夹")
            }}
          </p>
          <p>
            {{ j.summary.copy }} 个文件 · {{ human(j.summary.bytes)
            }}<span v-if="j.summary.delete">
              · 移除 {{ j.summary.delete }} 项</span
            >
          </p>
          <div v-if="j.progress && !['waiting', 'paused'].includes(j.state)" class="job-progress">
            <progress :value="j.progress.total > 0 ? Math.min(100, 100 * j.progress.done / j.progress.total) : undefined" max="100"></progress>
            <small>{{ phases[j.progress.phase] || states[j.state] }}<span v-if="j.progress.phase === 'transfer'"> · {{ human(j.progress.done) }} / {{ human(j.progress.total) }}<span v-if="j.progress.speed"> · {{ human(j.progress.speed) }}/s</span></span></small>
          </div>
          <footer>
            <button
              @click="
                command({
                  action: j.state === 'waiting' ? 'reject' : 'cancel-job',
                  id: j.id,
                })
              "
            >
              {{ j.state === "waiting" ? "拒绝" : "取消" }}</button
            ><button class="primary" @click="reviewJob(j)">
              查看{{ j.state === "waiting" ? "并确认" : "详情" }}
            </button>
            <button
              v-if="['approved', 'transferring'].includes(j.state)"
              @click="command({ action: 'pause-job', id: j.id })"
            >
              暂停
            </button>
            <button
              v-if="j.state === 'paused' && j.can_resume"
              class="primary"
              @click="command({ action: 'resume-job', id: j.id })"
            >
              继续
            </button>
            <small v-if="j.state === 'paused' && !j.can_resume">
              对方暂停，等待对方继续
            </small>
          </footer>
        </div>
      </section>
      <section v-show="page === 'history'">
        <div class="card">
          <h2>传输记录</h2>
          <div v-if="!terminal.length" class="empty">暂无记录</div>
          <div v-for="j in terminal" :key="j.id" class="row">
            <div class="grow">
              <strong>{{ j.name }} · {{ states[j.state] }}</strong
              ><small>{{ j.message }}</small>
            </div>
          </div>
        </div>
        <div class="card">
          <h2>可恢复备份</h2>
          <div v-if="!s.backups.length" class="empty">暂无备份</div>
          <div v-for="b in s.backups" :key="b.id" class="row">
            <div class="grow">
              <strong>{{ b.root }}</strong
              ><small
                >{{ new Date(b.time * 1000).toLocaleString() }} ·
                {{ states[b.state] || b.state }}
                {{ b.legacy ? "· 旧版备份" : "" }}</small
              >
            </div>
            <button
              :disabled="
                active || ['restored', 'rolled_back'].includes(b.state)
              "
              @click="
                ask('恢复备份', '恢复到本次传输之前的状态', () =>
                  command({ action: 'restore', id: b.id }),
                )
              "
            >
              恢复
            </button>
          </div>
        </div>
      </section>
      <section v-show="page === 'settings'">
		<div class="card" v-if="s.sync_authorizations?.length">
		 <h2>项目自动批准</h2>
		 <div v-for="grant in s.sync_authorizations" :key="grant.id" class="card-head">
		  <div><strong>{{grant.name}}</strong><small class="path">{{grant.project}}</small></div>
		  <button @click="ask('撤销自动批准','该设备后续同步此项目需手动批准',()=>command({action:'revoke-sync-authorization',id:grant.id}))">撤销授权</button>
		 </div>
		</div>
        <div class="card">
          <div class="card-head">
            <div>
              <h2>软件更新</h2>
              <small>当前版本 {{ s.version || "读取中" }}</small>
            </div>
            <span>{{ s.update.status }}</span>
          </div>
          <p v-if="s.update.available">
            发现版本 {{ s.update.latest_version }}
          </p>
          <p v-if="s.update.notes">{{ s.update.notes }}</p>
          <p v-if="s.update.error" class="error-text">{{ s.update.error }}</p>
          <div v-if="s.update.available && s.update.total > 0" class="update-progress">
            <progress :value="updatePercent" max="100"></progress>
            <small>{{ human(s.update.progress) }} / {{ human(s.update.total) }}</small>
          </div>
          <div class="update-options">
            <label><input v-model="updatePreferences.autoCheck" type="checkbox" @change="saveUpdatePreferences" />自动检查</label>
            <label><input v-model="updatePreferences.autoDownload" type="checkbox" @change="saveUpdatePreferences" />发现后自动下载</label>
          </div>
          <footer>
            <button :disabled="s.update.status.includes('正在检查')" @click="command({ action: 'check-updates' })">检查更新</button>
            <button v-if="s.update.available && !s.update.can_install" class="primary" :disabled="s.update.status.includes('正在下载')" @click="command({ action: 'download-update' })">{{ s.update.downloaded ? "已下载" : "下载更新" }}</button>
            <button v-if="s.update.can_install" class="primary" :disabled="active" @click="command({ action: 'install-update' })">安装并重启</button>
            <button v-if="s.update.status.includes('正在下载') || s.update.status.includes('正在检查')" @click="command({ action: 'cancel-update' })">取消</button>
          </footer>
        </div>
        <div class="card">
          <h2>设备设置</h2>
          <label>设备名称</label
          ><input v-model="settings.name" @input="settingsDirty = true" /><label
            >配对码</label
          >
          <div class="input-row">
            <input
              v-model="settings.code"
              :type="showCode ? 'text' : 'password'"
              @input="settingsDirty = true"
            /><button @click="copyCode">复制</button
            ><button @click="showCode = !showCode">
              {{ showCode ? "隐藏" : "显示" }}
            </button>
          </div>
          <div class="settings-grid">
            <div>
              <label>保留历史备份</label>
              <select v-model="settings.backup_enabled" @change="settingsDirty = true">
                <option :value="false">关闭（默认）</option>
                <option :value="true">开启</option>
              </select>
              <small>关闭后不保留可手动恢复的旧版本</small>
            </div>
            <div>
              <label>同步检查方式</label>
              <select v-model="settings.full_check" @change="settingsDirty = true">
                <option :value="false">快速检查（推荐）</option>
                <option :value="true">完整内容校验</option>
              </select>
              <small>快速检查比较大小和修改时间，传输仍会校验</small>
            </div>
            <div>
              <label>传输并行数</label
              ><select
                v-model="settings.parallel"
                @change="settingsDirty = true"
              >
                <option v-for="n in 16" :key="n" :value="n">{{ n }} 个</option>
              </select>
            </div>
            <div>
              <label>传输端口</label
              ><input
                v-model.number="settings.port"
                type="number"
                @input="settingsDirty = true"
              />
            </div>
          </div>
          <footer>
            <button class="primary" :disabled="active" @click="saveSettings">
              保存设置
            </button>
          </footer>
        </div>
        <div class="card">
          <div class="card-head">
            <h2>我的项目</h2>
            <button
              :disabled="active"
              @click="command({ action: 'add-project' })"
            >
              添加项目
            </button>
          </div>
          <div v-for="p in s.projects" :key="p.id" class="row">
            <div class="grow">
              <strong>{{ p.name }}</strong
              ><small>{{ p.path }}</small>
            </div>
            <button :disabled="active" @click="editor(p.id)">管理</button
            ><button
              :disabled="active"
              @click="
                ask('移除项目', '项目文件会保留', () =>
                  command({ action: 'remove-project', id: p.id }),
                )
              "
            >
              移除
            </button>
          </div>
        </div>
        <div class="card">
          <h2>备份与软件数据</h2>
          <div class="input-row">
            <select v-model="backupProject">
              <option value="">所有项目</option>
              <option v-for="p in s.projects" :key="p.id" :value="p.id">
                {{ localLabel(p) }}
              </option></select
            ><button
              :disabled="active"
              @click="
                ask('清理备份', '清理后无法恢复旧版本', () =>
                  command({ action: 'clear-backups', project: backupProject }),
                )
              "
            >
              清理备份
            </button>
          </div>
          <footer>
            <button
              :disabled="active"
              @click="command({ action: 'open-browser' })"
            >
              <img src="/icons/monitor.svg" alt="" />打开网页版</button
            ><button
              class="danger"
              :disabled="active"
              @click="
                ask(
                  '清空软件数据',
                  s.terminal?.sessions.some(t=>t.state==='running') ? '会结束本机终端并清除设置和历史，保留项目文件' : '清除设置、终端授权和历史，保留项目文件',
                  () => command({ action: 'reset-data' }),
                )
              "
            >
              恢复初始状态
            </button>
          </footer>
        </div>
        <div class="card">
          <div class="card-head">
            <h2>日志</h2>
            <button @click="ask('清空日志', '清除已保存的活动日志', clearLogs)">
              清空日志
            </button>
          </div>
          <pre>{{ s.logs.join("\n") }}</pre>
        </div>
      </section>
    </main>
    <div v-if="active || s.error" class="task-dock">
      <div v-if="progressCollapsed" class="card task task-collapsed">
        <strong>{{ s.error || phase }}</strong>
        <button
          @click="progressCollapsed = false"
          aria-expanded="false"
          aria-label="显示传输进度"
        >
          显示进度
        </button>
      </div>
      <div v-else class="card task">
        <div class="card-head">
          <strong>{{ s.error || phase }}</strong>
          <div class="task-actions">
            <template v-if="activeOutgoing">
              <button
                v-if="['approved', 'transferring'].includes(activeOutgoing.state)"
                @click="command({ action: 'pause-transfer' })"
              >
                暂停
              </button>
              <button
                v-else-if="activeOutgoing.state === 'paused' && s.active_job?.can_resume"
                class="primary"
                @click="command({ action: 'resume-transfer' })"
              >
                继续
              </button>
              <span
                v-else-if="activeOutgoing.state === 'paused'"
                class="task-hint"
                >对方暂停</span
              >
              <button @click="command({ action: 'cancel-transfer' })">
                取消
              </button>
            </template>
            <template v-else-if="activeIncoming">
              <button
                v-if="['approved', 'transferring'].includes(activeIncoming.state)"
                @click="command({ action: 'pause-job', id: activeIncoming.id })"
              >
                暂停
              </button>
              <button
                v-else-if="activeIncoming.state === 'paused' && activeIncoming.can_resume"
                class="primary"
                @click="command({ action: 'resume-job', id: activeIncoming.id })"
              >
                继续
              </button>
              <span
                v-else-if="activeIncoming.state === 'paused'"
                class="task-hint"
                >对方暂停</span
              >
              <button
                @click="command({ action: 'cancel-job', id: activeIncoming.id })"
              >
                取消
              </button>
            </template>
            <button v-else-if="s.busy" @click="command({ action: 'cancel' })">
              取消
            </button>
            <button
              @click="progressCollapsed = true"
              aria-expanded="true"
              aria-label="隐藏传输进度"
            >
              收起
            </button>
          </div>
        </div>
        <progress max="100" :value="percent ?? undefined"></progress>
        <small
          >{{
            displayProgress.phase === "transfer"
              ? human(displayProgress.done) + " / " + human(displayProgress.total)
              : displayProgress.total > 0
                ? displayProgress.done + " / " + displayProgress.total
                : displayProgress.done
                  ? "已检查 " + displayProgress.done + " 项"
                  : ""
          }}<span v-if="displayProgress.speed">
            · {{ human(displayProgress.speed) }}/s</span
          ></small
        >
        <small class="path">{{ displayProgress.path }}</small>
      </div>
    </div>
    <div v-if="toast" class="toast" role="status">{{ toast }}</div>
	<div v-if="terminalApproval" class="overlay" @click.self="terminalApproval=null">
	 <div class="dialog" role="dialog" aria-modal="true">
	  <h2>{{terminalApproval.name}} · 申请终端访问</h2>
	  <p>允许对方以你的 Windows 用户身份执行命令，授权将被记住</p>
	  <footer><button @click="decideTerminal(false)">拒绝</button><button class="primary" @click="decideTerminal(true)">允许</button></footer>
	 </div>
	</div>
    <div v-if="modal" class="overlay" @click.self="closeModal">
      <div class="dialog" role="dialog" aria-modal="true">
        <template v-if="modal === 'connect'"
          ><div class="card-head">
            <h2>连接设备</h2>
            <button class="icon" @click="modal = ''" aria-label="关闭">
              <img src="/icons/x.svg" alt="" />
            </button>
          </div>
          <label>另一台设备的 IP 地址</label
          ><input
            v-model="address"
            placeholder="192.168.1.20:47831"
            @keyup.enter="
              modal = '';
              command({ action: 'connect', address });
            "
          />
          <footer>
            <button @click="modal = ''">取消</button
            ><button
              class="primary"
              @click="
                modal = '';
                command({ action: 'connect', address });
              "
            >
              连接
            </button>
          </footer></template
        >
        <template v-else-if="modal === 'pairing' && s.pairing">
          <h2>配对设备 · {{ s.pairing.name }}</h2>
          <label for="pair-code">输入对方设置中的配对码</label>
          <div class="input-row">
            <input
              id="pair-code"
              v-model="pairCode"
              :type="revealPairCode ? 'text' : 'password'"
              autocomplete="off"
              spellcheck="false"
              :disabled="s.busy"
              @keyup.enter="pairConnect"
            /><button
              :disabled="s.busy"
              @click="revealPairCode = !revealPairCode"
            >
              {{ revealPairCode ? "隐藏" : "显示" }}
            </button>
          </div>
          <small>配对后将使用相同配对码</small>
          <p
            v-if="s.error && s.error !== '配对码不一致，请输入对方设备的配对码'"
            role="alert"
          >
            {{ s.error }}
          </p>
          <footer>
            <button :disabled="s.busy" @click="closeModal">取消</button
            ><button
              class="primary"
              :disabled="s.busy || pairCode.trim().length < 16"
              @click="pairConnect"
            >
              {{ s.busy ? "正在连接" : "配对并连接" }}
            </button>
          </footer>
        </template>
        <template v-else-if="modal === 'confirm'"
          ><h2>{{ confirmTitle }}</h2>
          <p>{{ confirmText }}</p>
          <footer>
            <button @click="modal = ''">取消</button
            ><button class="primary" @click="confirm">确认</button>
          </footer></template
        >
        <template v-else-if="modal === 'project'"
          ><h2>项目设置</h2>
          <label>项目名称</label><input v-model="projectName" /><label
            >排除规则，每行一条</label
          ><textarea
            v-model="rulesText"
            rows="6"
            placeholder="*.tmp"
          ></textarea>
          <footer>
            <button @click="modal = ''">取消</button
            ><button class="primary" @click="editSave">保存</button>
          </footer></template
        >
        <template v-else-if="modal === 'review' && review"
          ><div class="card-head">
            <h2>
              {{ review.name }} · {{ incoming ? "请求详情" : "确认传输" }}
            </h2>
            <button class="icon" @click="modal = ''" aria-label="关闭">
              <img src="/icons/x.svg" alt="" />
            </button>
          </div>
          <p>
            {{ reviewSummary.copy }} 个文件写入 ·
            {{ reviewSummary.mkdir }} 个文件夹 ·
            {{ human(reviewSummary.bytes) }}
            <span v-if="reviewSummary.delete">
              · 移除 {{ reviewSummary.delete }} 项</span
            >
          </p>
          <p v-if="!incoming && review.kind === 'project'" class="scope-help">
            勾选文件夹可包含其中全部变更，也可单独选择文件
          </p>
          <div class="table-scroll">
            <table class="scope-table">
              <colgroup>
                <col
                  v-if="!incoming && review.kind === 'project'"
                  class="scope-select-col"
                />
                <col class="scope-path-col" />
                <col class="scope-action-col" />
                <col class="scope-size-col" />
              </colgroup>
              <thead>
                <tr>
                  <th
                    v-if="!incoming && review.kind === 'project'"
                    class="scope-select-cell"
                  >
                    选择
                  </th>
                  <th>文件夹 / 文件</th>
                  <th class="scope-action-cell">操作</th>
                  <th class="scope-size-cell">大小</th>
                </tr>
              </thead>
              <tbody>
                <tr v-for="r in rows" :key="r.path">
                  <td
                    v-if="!incoming && review.kind === 'project'"
                    class="scope-select-cell"
                  >
                    <input
                      type="checkbox"
                      :checked="isSelected(r.path)"
                      :disabled="!!selectedParent(r.path)"
                      @change="toggle(r.path, r.kind === 'dir')"
                      :aria-label="'选择 ' + r.path"
                    />
                  </td>
                  <td>
                    <div
                      class="scope-row"
                      :class="{ directory: r.kind === 'dir' }"
                      :style="{ paddingLeft: 8 + ((r.depth || 1) - 1) * 16 + 'px' }"
                    >
                      <img
                        :src="
                          r.kind === 'dir'
                            ? '/icons/folder-open.svg'
                            : '/icons/file-text.svg'
                        "
                        alt=""
                      />
                      <span :title="r.path">{{ r.path }}</span>
                      <small v-if="r.kind === 'dir' && r.count">
                        {{ r.count }} 项变更
                      </small>
                    </div>
                  </td>
                  <td class="scope-action-cell">
                    {{ r.op === 'scope' ? '整个文件夹' : actionNames[r.op] }}
                  </td>
                  <td class="scope-size-cell">
                    {{ r.op === "copy" ? human(r.size) : "" }}
                  </td>
                </tr>
              </tbody>
            </table>
          </div>
          <div class="pagination">
            <button
              :disabled="rowPage === 0 || loadingRows"
              @click="
                rowPage--;
                loadRows();
              "
            >
              上一页</button
            ><span
              >{{ rowPage + 1 }} /
              {{ Math.max(1, Math.ceil(totalRows / 100)) }}</span
            ><button
              :disabled="(rowPage + 1) * 100 >= totalRows || loadingRows"
              @click="
                rowPage++;
                loadRows();
              "
            >
              下一页
            </button>
          </div>
          <div v-if="!incoming && review.kind === 'project'" class="row">
            <span>已勾选 {{ selection.size }} 项</span
            ><button :disabled="!selection.size" @click="selected">
              使用所选范围
            </button>
          </div>
          <label v-if="incoming && review.kind === 'project' && (review as Job).state === 'waiting' && (review as Job).can_authorize && !(review as Job).auto_approved" class="check">
			<input v-model="authorizeSync" type="checkbox" />以后自动批准此设备对此项目的同步（含覆盖和移除）
		  </label>
          <label v-if="reviewSummary.delete" class="check"
            ><input
              v-model="deleteOK"
              type="checkbox"
            />确认移除目标端多余内容</label
          >
          <footer>
            <button @click="modal = ''">关闭</button
            ><button
              v-if="!incoming || ((review as Job).state === 'waiting' && !(review as Job).auto_approved)"
              class="primary"
              :disabled="
                (!incoming && active) ||
                (!incoming && selection.size > 0) ||
                (reviewSummary.delete > 0 && !deleteOK) ||
                totalRows === 0
              "
              @click="submit"
            >
              {{ incoming ? "批准并接收" : "申请对端批准" }}
            </button>
          </footer></template
        >
      </div>
    </div>
  </div>
</template>
