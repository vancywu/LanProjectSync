<script setup lang="ts">
import { computed, defineAsyncComponent, onMounted, provide, ref, watch } from "vue";
import { useApp } from "./composables/useApp";
import { useWorkspace } from "./composables/useWorkspace";
import { localQueue } from "./composables/useTransferQueue";
import { jobInFlight } from "./lib/jobs";
import type { Job, SchedulingPath } from "./api";
import type { HostRef } from "./composables/useWorkspace";
import AppHeader from "./shell/AppHeader.vue";
import AppIcon from "./components/AppIcon.vue";
import SideRail from "./shell/SideRail.vue";
import StatusBar from "./shell/StatusBar.vue";
import SettingsSheet from "./shell/SettingsSheet.vue";
import HostedTerminalsDialog from "./shell/HostedTerminalsDialog.vue";
import TransferQueueDialog from "./shell/TransferQueueDialog.vue";
import ConnectionCenter from "./workspace/HostDashboard.vue";
import TerminalPicker from "./shell/TerminalPicker.vue";
const TerminalWorkspace = defineAsyncComponent(() => import("./workspace/TerminalWorkspace.vue"));
const SyncPage = defineAsyncComponent(() => import("./pages/SyncPage.vue"));
const FilesPage = defineAsyncComponent(() => import("./pages/FilesPage.vue"));
const HistoryPage = defineAsyncComponent(() => import("./pages/HistoryPage.vue"));
const ReceivePage = defineAsyncComponent(() => import("./pages/ReceivePage.vue"));
const AssistantPage = defineAsyncComponent(() => import("./pages/AssistantPage.vue"));

const app = useApp();
provide("app", app);
const {
  s,
  page,
  active,
  progressCollapsed,
  activeOutgoing,
  activeIncoming,
  command,
  notify,
  modal,
  toast,
  address,
  pairCode,
  revealPairCode,
  closeModal,
  pairConnect,
  confirmText,
  confirmTitle,
  confirm,
  projectName,
  remoteWrite,
  excludePresets,
  hasPreset,
  togglePreset,
  customRule,
  addRule,
  removeRule,
  ruleList,
  rulesText,
  editSave,
  loadRows,
  selected,
  review,
  incoming,
  reviewSummary,
  deleteOK,
  rows,
  totalRows,
  allRows,
  rowPage,
  rowSearch,
  rowStatus,
  rowKind,
  rowDir,
  rowCounts,
  rowDirs,
  loadingRows,
  selection,
  canUndoSelection,
  isSelected,
  selectedParent,
  toggle,
  undoSelection,
  clearSelection,
  applyRowFilters,
  jumpToDirectory,
  parentDirectory,
  clearRowFilters,
  actionNames,
  statusNames,
  submit,
  authorizeSync,
  terminalApproval,
  decideTerminal,
  hostedSessions,
  endHostedTerminal,
  endAllHostedTerminals,
  decideHostedTerminal,
  revokeHostedTerminal,
  displayProgress,
  phase,
  percent,
  remaining,
  human,
} = app;

const workspace = useWorkspace(notify, (target) => {
  page.value = target;
});

// Multipath telemetry is advisory: it is only rendered while a transfer runs
// with two or more measured routes.
const scheduling = computed(() => displayProgress.value.scheduling ?? null);
const schedulingLabel = computed(() => {
  const state = scheduling.value?.state;
  if (state === "cooling") return "链路冷却中";
  if (state === "exploring") return "正在探测新链路";
  return "多链路聚合";
});
function sharePercent(share: number) {
  return Math.round((share || 0) * 100);
}
function pathTitle(path: SchedulingPath) {
  const parts = [`${path.local || "?"} → ${path.remote || "?"}`];
  if (path.rtt_ms > 0) parts.push(`RTT ${Math.round(path.rtt_ms)} ms`);
  if (path.age_ms > 0) parts.push(`采样于 ${(path.age_ms / 1000).toFixed(1)} 秒前`);
  parts.push(`在途 ${human(path.in_flight_bytes)}`);
  return parts.join(" · ");
}
provide("workspace", workspace);
const settingsOpen = ref(false);
const hostedOpen = ref(false);
const hostedCount = computed(() => hostedSessions.value.length);
function handleEndHosted(id: string) { void endHostedTerminal(id); }
function handleEndAllHosted() { void endAllHostedTerminals(); }
function handleApproveHosted(id: string) { void decideHostedTerminal(id, true); }
function handleRejectHosted(id: string) { void decideHostedTerminal(id, false); }
function handleRevokeHosted(id: string) { void revokeHostedTerminal(id); }
const theme = ref<"light" | "dark">(document.documentElement.dataset.theme === "dark" ? "dark" : "light");
function toggleTheme() {
  theme.value = theme.value === "dark" ? "light" : "dark";
  document.documentElement.dataset.theme = theme.value;
  document.documentElement.classList.toggle("dark", theme.value === "dark");
  localStorage.setItem("lps.theme", theme.value);
  if (theme.value === "dark" && workspace.settings.theme === "github-light") {
    workspace.settings.theme = "one-dark";
    workspace.saveSettings();
  } else if (theme.value === "light" && workspace.settings.theme === "one-dark") {
    workspace.settings.theme = "github-light";
    workspace.saveSettings();
  }
}
const centerRef = ref<InstanceType<typeof ConnectionCenter>>();

const tabs = computed(() => workspace.tabs.value);
const activeId = computed(() => workspace.activeId.value);
const activeTab = computed(() => workspace.activeTab.value);
const activeKind = computed(() => activeTab.value?.kind || "center");
const terminalTabs = computed(() => workspace.terminalTabs.value);
const connectedKey = computed(() => s.peer?.id || "");
const onlineCount = computed(() => s.devices.filter((d) => Date.now() / 1000 - (d.seen || 0) < 14).length);
const pendingCount = computed(
  () => s.jobs.filter((job) => !job.outgoing && ["waiting", "resume-waiting"].includes(job.state) && !job.auto_approved).length,
);
const queueCount = computed(
  () =>
    (s.file_transfer.active ? 1 : 0) +
    localQueue.value.filter((task) => task.status === "pending" || task.status === "running").length +
    s.jobs.filter(jobInFlight).length,
);

function openNewHost() {
  workspace.openUtility("center");
  centerRef.value?.openHostDialog();
}function connect(address: string) {
  command({ action: "connect", address });
}
function disconnect(address: string) {
  command({ action: "disconnect", address });
}
function forgetPeer(address: string) {
  if (!window.confirm("移除该设备并清除已保存的证书信任？下次连接需要重新配对。")) return;
  command({ action: "forget-peer", address });
}
function openSync(host: { key: string; address: string }) {
  if (!s.peer || s.peer.id !== host.key) connect(host.address);
  workspace.openUtility("sync");
}
function openFiles(host: { key: string; address: string }) {
  if (!s.peer || s.peer.id !== host.key) connect(host.address);
  workspace.openUtility("files");
}
let pendingSend: { key: string; kind: "file" | "directory" } | null = null;
function sendToHost(host: { key: string; address: string }, kind: "file" | "directory") {
  if (s.peer?.id === host.key) {
    command({ action: "prepare", kind });
    return;
  }
  pendingSend = { key: host.key, kind };
  connect(host.address);
}
watch(
  () => s.peer?.id,
  (id) => {
    if (!pendingSend || id !== pendingSend.key) return;
    const kind = pendingSend.kind;
    pendingSend = null;
    command({ action: "prepare", kind });
  },
);
const terminalPickerOpen = ref(false);
const terminalPickerHost = ref("");
const queueOpen = ref(false);
function terminalHosts(): HostRef[] {
  const hosts = new Map<string, HostRef>();
  for (const connection of s.connections) {
    const key = connection.id || connection.address;
    if (!key) continue;
    hosts.set(key, {
      key,
      name: connection.name || connection.address,
      address: connection.address,
      online: true,
      projects: connection.projects,
    });
  }
  if (s.peer) {
    const key = s.peer.id;
    if (key && !hosts.has(key)) {
      const device = s.devices.find((item) => item.id === key);
      hosts.set(key, {
        key,
        name: s.peer.name,
        address: device?.address || "",
        online: true,
        projects: s.peer.projects.map((project) => ({ id: project.id, name: project.name })),
      });
    }
  }
  return [...hosts.values()];
}
async function recoverTerminals(silent = false) {
  const hosts = terminalHosts();
  if (!hosts.length) {
    if (!silent) notify("请先连接一台设备");
    return 0;
  }
  const count = await workspace.recoverRemoteSessions(hosts);
  if (count > 0) {
    notify(`已找回 ${count} 个远端终端`);
    workspace.focusTerminal();
  } else if (!silent) {
    notify("没有发现可恢复的远端终端");
  }
  return count;
}
async function openTerminalHub() {
  if (workspace.focusTerminal()) return;
  if ((await recoverTerminals(true)) > 0) return;
  openTerminalPicker();
}
function openTerminalPicker(host?: HostRef) {
  terminalPickerHost.value = host?.key || "";
  terminalPickerOpen.value = true;
}
function hostOnline(key: string) {
  return s.devices.some((d) => (d.id || d.address) === key && Date.now() / 1000 - (d.seen || 0) < 14);
}

watch(
  () => s.pairing?.id,
  (id) => {
    if (id) modal.value = "pairing";
  },
);
watch(page, (target) => {
  if (target === "terminal" && activeKind.value !== "terminal") void openTerminalHub();
});
onMounted(() => {
  if (theme.value === "dark" && workspace.settings.theme === "github-light") {
    workspace.settings.theme = "one-dark";
    workspace.saveSettings();
  }
});
</script>

<template>
  <div class="app-root">
    <AppHeader
      :workspace="workspace"
      :active-kind="activeKind"
      :peer-name="s.peer?.name || ''"
      :connections="s.connections"
      :queue-count="queueCount"
      :theme="theme"
      @theme="toggleTheme"
      @queue="queueOpen = true"
    />
    <div class="app-body">
      <aside class="app-sidebar">
        <SideRail
          :workspace="workspace"
          :active-kind="activeKind"
          :pending-count="pendingCount"
          :settings-active="settingsOpen"
          @terminal="openTerminalHub"
          @settings="settingsOpen = true"
        />
      </aside>
      <main class="work-area">
        <AssistantPage v-if="activeKind === 'assistant'" />
        <ConnectionCenter
          v-show="activeKind === 'center'"
          ref="centerRef"
          :workspace="workspace"
          :devices="s.devices"
          :connected-key="connectedKey"
          :visible="activeKind === 'center'"
          @notify="notify"
          @connect="connect"
          @disconnect="disconnect"
          @forget="forgetPeer"
          @sync="openSync"
          @send="sendToHost"
          @files="openFiles"
          @terminal="openTerminalPicker"
        />
        <TerminalWorkspace
          v-for="tab in terminalTabs"
          v-show="activeKind === 'terminal' && tab.id === activeId"
          :key="tab.id"
          :workspace="workspace"
          :tab="tab"
          :visible="activeKind === 'terminal' && tab.id === activeId"
          :online="tab.host ? hostOnline(tab.host.key) : false"
          :hosted-count="hostedCount"
          @manage-hosted="hostedOpen = true"
          @new-terminal="openTerminalPicker"
          @recover-remote="recoverTerminals"
        />
        <div v-if="activeKind === 'sync'" class="sync-host">
          <SyncPage />
        </div>
        <div v-if="activeKind === 'history'" class="legacy-pages">
          <HistoryPage />
        </div>
        <div v-if="activeKind === 'receive'" class="legacy-pages">
          <ReceivePage />
        </div>
        <div v-if="activeKind === 'files'" class="files-host">
          <FilesPage />
        </div>
      </main>
    </div>
    <StatusBar :state="s" :tab="activeTab" :online="onlineCount" :version="s.version" @manage="hostedOpen = true" />

    <div v-if="active || s.error" class="task-dock">
      <div v-if="progressCollapsed" class="task task-collapsed">
        <strong>{{ s.error || phase }}</strong>
        <button @click="progressCollapsed = false">显示进度</button>
      </div>
      <div v-else class="task">
        <div class="task-head">
          <strong>{{ s.error || phase }}</strong>
          <div class="task-actions">
            <template v-if="activeOutgoing">
              <button v-if="['approved', 'transferring'].includes(activeOutgoing.state)" @click="command({ action: 'pause-transfer' })">暂停</button>
              <button v-else-if="activeOutgoing.state === 'paused' && s.active_job?.can_resume" class="primary" @click="command({ action: 'resume-transfer' })">继续</button>
              <span v-else-if="activeOutgoing.state === 'paused'" class="task-hint">对方暂停</span>
              <button @click="command({ action: 'cancel-transfer' })">取消</button>
            </template>
            <template v-else-if="activeIncoming">
              <button v-if="['approved', 'transferring'].includes(activeIncoming.state)" @click="command({ action: 'pause-job', id: activeIncoming.id })">暂停</button>
              <button v-else-if="activeIncoming.state === 'paused' && activeIncoming.can_resume" class="primary" @click="command({ action: 'resume-job', id: activeIncoming.id })">继续</button>
              <span v-else-if="activeIncoming.state === 'paused'" class="task-hint">对方暂停</span>
              <button @click="command({ action: 'cancel-job', id: activeIncoming.id })">取消</button>
            </template>
            <button v-else-if="s.busy" @click="command({ action: 'cancel' })">取消</button>
            <button @click="progressCollapsed = true">收起</button>
          </div>
        </div>
        <progress max="100" :value="percent ?? undefined"></progress>
        <small>
          {{ displayProgress.phase === "transfer" ? human(displayProgress.done) + " / " + human(displayProgress.total) : displayProgress.total > 0 ? displayProgress.done + " / " + displayProgress.total : displayProgress.done ? "已检查 " + displayProgress.done + " 项" : "" }}
          <span v-if="displayProgress.speed"> · {{ human(displayProgress.speed) }}/s</span>
          <span v-if="remaining"> · 剩余 {{ remaining }}</span>
        </small>
        <small class="path">{{ displayProgress.path }}</small>
        <div v-if="scheduling" class="path-strip" role="status" aria-label="多链路调度状态">
          <span class="path-summary">{{ schedulingLabel }}</span>
          <span
            v-for="path in scheduling.paths"
            :key="path.local + '>' + path.remote"
            class="path-chip"
            :class="'is-' + path.status"
            :title="pathTitle(path)"
          >
            <i class="path-dot" aria-hidden="true"></i>
            <b>{{ path.interface || path.local || path.remote }}</b>
            <template v-if="path.rate_bps > 0"> · {{ human(path.rate_bps) }}/s</template>
            <template v-else> · 未测量</template>
            <template v-if="scheduling.paths.length > 1 && path.rate_bps > 0"> · {{ sharePercent(path.share) }}%</template>
          </span>
        </div>
      </div>
    </div>

    <SettingsSheet
      :open="settingsOpen"
      :workspace="workspace"
      :state="s"
      :version="s.version"
      @close="settingsOpen = false"
      @notify="notify"
    />
    <HostedTerminalsDialog
      :open="hostedOpen"
      :state="s"
      @close="hostedOpen = false"
      @end="handleEndHosted"
      @end-all="handleEndAllHosted"
      @approve="handleApproveHosted"
      @reject="handleRejectHosted"
      @revoke="handleRevokeHosted"
    />
    <TerminalPicker
      :open="terminalPickerOpen"
      :state="s"
      :workspace="workspace"
      :initial-host="terminalPickerHost"
      @close="terminalPickerOpen = false"
    />
    <TransferQueueDialog :open="queueOpen" :state="s" @close="queueOpen = false" />

    <Teleport to="body">
    <div v-if="terminalApproval" class="overlay" @pointerdown.stop @mousedown.stop @click.self="terminalApproval = null">
      <div class="dialog terminal-approval" role="dialog" aria-modal="true">
        <h2>{{ terminalApproval.name }} · 申请终端访问</h2>
        <p>允许对方以你的 Windows 用户身份执行命令，授权将被记住。</p>
        <footer>
          <button @click="decideTerminal(false)">拒绝</button>
          <button class="primary" @click="decideTerminal(true)">允许</button>
        </footer>
      </div>
    </div>

    <div v-if="modal" class="overlay" @pointerdown.stop @mousedown.stop @click.self="closeModal">
      <div class="dialog" role="dialog" aria-modal="true">
        <template v-if="modal === 'connect'">
          <div class="dialog-head">
            <h2>连接设备</h2>
            <button class="icon" @click="modal = ''" aria-label="关闭"><AppIcon name="x" :size="15" /></button>
          </div>
          <label>另一台设备的 IP 地址</label>
          <input v-model="address" placeholder="192.168.1.20:47831" @keyup.enter="modal = ''; command({ action: 'connect', address })" />
          <small>同一局域网通常会自动发现；VPN/跨网段请手动输入对端虚拟 IP:47831。</small>
          <div v-if="s.devices.length" class="quick-addresses">
            <span>最近设备</span>
            <button v-for="d in s.devices" :key="d.id || d.address" type="button" @click="address = d.address">{{ d.name }} · {{ d.address }}</button>
          </div>
          <footer>
            <button @click="modal = ''">取消</button>
            <button class="primary" @click="modal = ''; command({ action: 'connect', address })">连接</button>
          </footer>
        </template>
        <template v-else-if="modal === 'pairing' && s.pairing">
          <h2>配对设备 · {{ s.pairing.name }}</h2>
          <label for="pair-code">输入对方设置中的配对码</label>
          <div class="input-row">
            <input id="pair-code" v-model="pairCode" :type="revealPairCode ? 'text' : 'password'" autocomplete="off" spellcheck="false" :disabled="s.busy" @keyup.enter="pairConnect" />
            <button :disabled="s.busy" @click="revealPairCode = !revealPairCode">{{ revealPairCode ? "隐藏" : "显示" }}</button>
          </div>
          <small>配对后将使用相同配对码</small>
          <p v-if="s.error && s.error !== '配对码不一致，请输入对方设备的配对码'" role="alert">{{ s.error }}</p>
          <footer>
            <button :disabled="s.busy" @click="closeModal">取消</button>
            <button class="primary" :disabled="s.busy || pairCode.trim().length < 16" @click="pairConnect">{{ s.busy ? "正在连接" : "配对并连接" }}</button>
          </footer>
        </template>
        <template v-else-if="modal === 'confirm'">
          <h2>{{ confirmTitle }}</h2>
          <p>{{ confirmText }}</p>
          <footer>
            <button @click="modal = ''">取消</button>
            <button class="primary" @click="confirm">确认</button>
          </footer>
        </template>
        <template v-else-if="modal === 'project'">
          <h2>项目设置</h2>
          <label>项目名称</label><input v-model="projectName" />
          <label class="check"><input v-model="remoteWrite" type="checkbox" />允许已配对设备在文件面板中写入、重命名和删除</label>
          <small>默认关闭。关闭后对端仍可浏览和下载；开启后对端可修改本项目文件，请只对可信设备启用。</small>
          <label>常见排除项</label>
          <div class="preset-grid">
            <label v-for="preset in excludePresets" :key="preset.label" class="check">
              <input type="checkbox" :checked="hasPreset(preset)" @change="togglePreset(preset)" />{{ preset.label }}
            </label>
          </div>
          <small>勾选后，这些临时文件、日志或构建目录不会同步。</small>
          <label>额外排除规则</label>
          <div class="input-row">
            <input v-model="customRule" placeholder="例如 *.bak 或 cache" @keyup.enter="addRule" />
            <button type="button" @click="addRule">添加</button>
          </div>
          <div v-if="ruleList.length" class="rule-chips">
            <span v-for="rule in ruleList" :key="rule" class="rule-chip">{{ rule }}<button type="button" aria-label="删除规则" @click="removeRule(rule)">×</button></span>
          </div>
          <details class="advanced-rules">
            <summary>高级：直接编辑规则</summary>
            <textarea v-model="rulesText" rows="5" placeholder="每行一条规则"></textarea>
          </details>
          <footer>
            <button @click="modal = ''">取消</button>
            <button class="primary" @click="editSave">保存</button>
          </footer>
        </template>
        <template v-else-if="modal === 'review' && review">
          <div class="dialog-head">
            <h2>{{ review.name }} · {{ incoming ? "请求详情" : "确认传输" }}</h2>
            <button class="icon" @click="modal = ''" aria-label="关闭"><AppIcon name="x" :size="15" /></button>
          </div>
          <p>{{ reviewSummary.copy }} 个文件写入 · {{ reviewSummary.mkdir }} 个文件夹 · {{ human(reviewSummary.bytes) }}<span v-if="reviewSummary.delete"> · 移除 {{ reviewSummary.delete }} 项</span></p>
          <p class="review-counts">
            新增 {{ rowCounts.new }} · 覆盖 {{ rowCounts.overwrite }} · 删除 {{ rowCounts.delete }}
            <span v-if="totalRows !== allRows">（筛选后 {{ totalRows }} / {{ allRows }} 项）</span>
          </p>
          <p v-if="!incoming && review.kind === 'project'" class="scope-help">勾选文件夹可包含其中全部变更，也可单独选择文件；筛选只影响当前列表，不会改变已勾选范围</p>
          <div class="review-tools">
            <input
              v-model="rowSearch"
              class="review-search"
              type="search"
              placeholder="搜索目录 / 文件，支持 * 通配符"
              aria-label="搜索同步项目"
              @keyup.enter="applyRowFilters"
            />
            <div class="review-status-tabs" role="group" aria-label="按同步状态筛选">
              <button :class="{ active: !rowStatus }" @click="rowStatus = ''">全部</button>
              <button :class="{ active: rowStatus === 'new' }" @click="rowStatus = 'new'">新增</button>
              <button :class="{ active: rowStatus === 'overwrite' }" @click="rowStatus = 'overwrite'">覆盖</button>
              <button :class="{ active: rowStatus === 'delete' }" @click="rowStatus = 'delete'">删除</button>
            </div>
            <select v-model="rowKind" aria-label="按类型筛选">
              <option value="">全部类型</option>
              <option value="file">文件</option>
              <option value="dir">目录</option>
            </select>
            <div class="review-dir-jump">
              <input
                v-model="rowDir"
                type="search"
                list="preview-dirs"
                placeholder="跳转到目录，如 src/components"
                aria-label="跳转目录"
                @keyup.enter="jumpToDirectory()"
              />
              <datalist id="preview-dirs">
                <option v-for="dir in rowDirs" :key="dir" :value="dir" />
              </datalist>
              <button :disabled="!rowDir" @click="parentDirectory">上级</button>
              <button @click="jumpToDirectory()">跳转</button>
              <button v-if="rowSearch || rowStatus || rowKind || rowDir" @click="clearRowFilters">清除筛选</button>
            </div>
          </div>
          <div class="table-scroll">
            <table class="scope-table">
              <colgroup>
                <col v-if="!incoming && review.kind === 'project'" class="scope-select-col" />
                <col class="scope-path-col" />
                <col class="scope-status-col" />
                <col class="scope-action-col" />
                <col class="scope-size-col" />
              </colgroup>
              <thead>
                <tr>
                  <th v-if="!incoming && review.kind === 'project'" class="scope-select-cell" aria-label="选择"></th>
                  <th>文件夹 / 文件</th>
                  <th class="scope-status-cell">状态</th>
                  <th class="scope-action-cell">操作</th>
                  <th class="scope-size-cell">大小</th>
                </tr>
              </thead>
              <tbody>
                <tr v-for="r in rows" :key="r.path">
                  <td v-if="!incoming && review.kind === 'project'" class="scope-select-cell">
                    <input type="checkbox" :checked="isSelected(r.path)" :disabled="!!selectedParent(r.path)" @change="toggle(r.path, r.kind === 'dir')" :aria-label="'选择 ' + r.path" />
                  </td>
                  <td>
                    <div class="scope-row" :class="{ directory: r.kind === 'dir' }" :style="{ paddingLeft: 8 + ((r.depth || 1) - 1) * 16 + 'px' }">
                      <AppIcon :name="r.kind === 'dir' ? 'folder-open' : 'file-text'" :size="13" />
                      <button v-if="r.kind === 'dir'" class="scope-dir-link" :title="'跳转到 ' + r.path" @click="jumpToDirectory(r.path)">{{ r.path }}</button>
                      <span v-else :title="r.path">{{ r.path }}</span>
                      <small v-if="r.kind === 'dir' && r.count">{{ r.count }} 项变更</small>
                    </div>
                  </td>
                  <td class="scope-status-cell">
                    <span v-if="r.status" class="status-badge" :class="'status-' + r.status">{{ statusNames[r.status] }}</span>
                    <span v-else class="status-none">—</span>
                  </td>
                  <td class="scope-action-cell">{{ r.op === 'scope' ? '整个文件夹' : actionNames[r.op] }}</td>
                  <td class="scope-size-cell">{{ r.op === "copy" ? human(r.size) : "" }}</td>
                </tr>
                <tr v-if="!rows.length">
                  <td :colspan="incoming || review.kind !== 'project' ? 4 : 5" class="scope-empty">
                    {{ loadingRows ? "正在加载…" : "没有匹配的同步项" }}
                  </td>
                </tr>
              </tbody>
            </table>
          </div>
          <div class="pagination">
            <button :disabled="rowPage === 0 || loadingRows" @click="rowPage = 0; loadRows()">首页</button>
            <button :disabled="rowPage === 0 || loadingRows" @click="rowPage--; loadRows()">上一页</button>
            <span>
              {{ totalRows ? rowPage * 100 + 1 : 0 }}–{{ Math.min((rowPage + 1) * 100, totalRows) }} / {{ totalRows }}
              · 第 {{ rowPage + 1 }} / {{ Math.max(1, Math.ceil(totalRows / 100)) }} 页
            </span>
            <button :disabled="(rowPage + 1) * 100 >= totalRows || loadingRows" @click="rowPage++; loadRows()">下一页</button>
            <button :disabled="(rowPage + 1) * 100 >= totalRows || loadingRows" @click="rowPage = Math.max(0, Math.ceil(totalRows / 100) - 1); loadRows()">末页</button>
          </div>
          <div v-if="!incoming && review.kind === 'project'" class="row selection-footer">
            <span>已勾选 {{ selection.size }} 项</span>
            <button :disabled="!canUndoSelection" @click="undoSelection">撤销上一步</button>
            <button :disabled="!selection.size" @click="clearSelection">清空选择</button>
            <button :disabled="!selection.size" @click="selected">使用所选范围</button>
          </div>
          <label v-if="incoming && review.kind === 'project' && (review as Job).state === 'waiting' && (review as Job).can_authorize && !(review as Job).auto_approved" class="check">
            <input v-model="authorizeSync" type="checkbox" />以后自动批准此设备对此项目的同步（含覆盖和移除）
          </label>
          <label v-if="reviewSummary.delete" class="check"><input v-model="deleteOK" type="checkbox" />确认移除目标端多余内容</label>
          <footer>
            <button @click="modal = ''">关闭</button>
            <button v-if="!incoming || (['waiting', 'resume-waiting'].includes((review as Job).state) && !(review as Job).auto_approved)" class="primary" :disabled="(!incoming && active) || (!incoming && selection.size > 0) || (reviewSummary.delete > 0 && !deleteOK) || totalRows === 0" @click="submit">
              {{ incoming ? "批准并接收" : "申请对端批准" }}
            </button>
          </footer>
        </template>
      </div>
    </div>

    <div v-if="toast" class="toast" role="status">{{ toast }}</div>
    </Teleport>
  </div>
</template>


