<script setup lang="ts">
import { computed, defineAsyncComponent, onMounted, onUnmounted, provide, ref, watch } from "vue";
import { useApp } from "./composables/useApp";
import { useWorkspace } from "./composables/useWorkspace";
import type { Job } from "./api";
import AppHeader from "./shell/AppHeader.vue";
import AppIcon from "./components/AppIcon.vue";
import SideRail from "./shell/SideRail.vue";
import HostSidebar from "./shell/HostSidebar.vue";
import StatusBar from "./shell/StatusBar.vue";
import CommandPalette from "./shell/CommandPalette.vue";
import SettingsSheet from "./shell/SettingsSheet.vue";
import HostedTerminalsDialog from "./shell/HostedTerminalsDialog.vue";
import ConnectionCenter from "./workspace/HostDashboard.vue";
const TerminalWorkspace = defineAsyncComponent(() => import("./workspace/TerminalWorkspace.vue"));
import SyncPage from "./pages/SyncPage.vue";
import SendPage from "./pages/SendPage.vue";
import FilesPage from "./pages/FilesPage.vue";
import HistoryPage from "./pages/HistoryPage.vue";
import ReceivePage from "./pages/ReceivePage.vue";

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
  rowPage,
  loadingRows,
  selection,
  isSelected,
  selectedParent,
  toggle,
  actionNames,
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
provide("workspace", workspace);
const settingsOpen = ref(false);
const hostedOpen = ref(false);
const hostedCount = computed(() => hostedSessions.value.length);
function handleEndHosted(id: string) { void endHostedTerminal(id); }
function handleEndAllHosted() { void endAllHostedTerminals(); }
function handleApproveHosted(id: string) { void decideHostedTerminal(id, true); }
function handleRejectHosted(id: string) { void decideHostedTerminal(id, false); }
function handleRevokeHosted(id: string) { void revokeHostedTerminal(id); }
const paletteOpen = ref(false);
const sidebarVisible = ref(true);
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
const terminalTabs = computed(() => workspace.tabs.value.filter((tab) => tab.kind === "terminal"));
const connectedKey = computed(() => s.peer?.id || "");
const onlineCount = computed(() => s.devices.filter((d) => Date.now() / 1000 - (d.seen || 0) < 14).length);
const pendingCount = computed(
  () => s.jobs.filter((job) => !job.outgoing && ["waiting", "resume-waiting"].includes(job.state) && !job.auto_approved).length,
);

function openNewHost() {
  workspace.openUtility("center");
  centerRef.value?.openHostDialog();
}function connect(address: string) {
  command({ action: "connect", address });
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
function openTerminalForConnected() {
  const device = s.devices.find((d) => d.id === s.peer?.id) || s.devices[0];
  if (!device) {
    notify("暂无可连接的局域网主机");
    workspace.openUtility("center");
    return;
  }
  void workspace.openTerminal({
    key: device.id || device.address,
    name: device.name || device.address,
    address: device.address,
    online: true,
  });
}
function hostOnline(key: string) {
  return s.devices.some((d) => (d.id || d.address) === key && Date.now() / 1000 - (d.seen || 0) < 14);
}

function isTyping(event: KeyboardEvent) {
  const target = event.target as HTMLElement | null;
  return !!target && (target.tagName === "INPUT" || target.tagName === "TEXTAREA" || target.isContentEditable);
}
function onKey(event: KeyboardEvent) {
  const ctrl = event.ctrlKey || event.metaKey;
  if (ctrl && !event.shiftKey && event.key.toLowerCase() === "k") {
    event.preventDefault();
    paletteOpen.value = true;
    return;
  }
  if (ctrl && event.key === ",") {
    event.preventDefault();
    settingsOpen.value = true;
    return;
  }
  if (ctrl && event.shiftKey && event.key.toLowerCase() === "f") {
    event.preventDefault();
    paletteOpen.value = true;
    return;
  }
  if (isTyping(event)) return;
  if (ctrl && event.key.toLowerCase() === "w") {
    event.preventDefault();
    if (activeTab.value && activeTab.value.kind !== "center") void workspace.closeTab(activeTab.value.id);
    return;
  }
  if (ctrl && event.key === "Tab") {
    event.preventDefault();
    workspace.cycle(event.shiftKey ? -1 : 1);
    return;
  }
  if (ctrl && (event.key === "2" || event.key === "3") && activeTab.value?.kind === "terminal") {
    event.preventDefault();
    void workspace.split(activeTab.value.id, event.key === "2" ? "row" : "column");
    return;
  }
  if (ctrl && event.key.toLowerCase() === "t") {
    event.preventDefault();
    openTerminalForConnected();
  }
}
watch(
  () => s.pairing?.id,
  (id) => {
    if (id) modal.value = "pairing";
  },
);
watch(page, (target) => {
  if (target === "terminal" && activeKind.value !== "terminal") openTerminalForConnected();
});
onMounted(() => {
  window.addEventListener("keydown", onKey);
  if (theme.value === "dark" && workspace.settings.theme === "github-light") {
    workspace.settings.theme = "one-dark";
    workspace.saveSettings();
  }
});onUnmounted(() => window.removeEventListener("keydown", onKey));
</script>

<template>
  <div class="app-root">
    <AppHeader
      :workspace="workspace"
      :active-kind="activeKind"
      :peer-name="s.peer?.name || ''"
      :pending-count="pendingCount"
      :theme="theme"
      @palette="paletteOpen = true"
      @settings="settingsOpen = true"
      @theme="toggleTheme"
      @toggle-sidebar="sidebarVisible = !sidebarVisible"
      @pending="workspace.openUtility('receive')"
    />
    <div class="app-body">
      <aside class="app-sidebar" :class="{ 'hosts-collapsed': !sidebarVisible }">
        <SideRail
          :workspace="workspace"
          :active-kind="activeKind"
          :pending-count="pendingCount"
          :settings-active="settingsOpen"
          @terminal="openTerminalForConnected"
          @settings="settingsOpen = true"
        />
        <div class="sidebar-divider"></div>
        <HostSidebar
          :workspace="workspace"
          :devices="s.devices"
          :connected-key="connectedKey"
          :collapsed="!sidebarVisible"
          @notify="notify"
          @connect="connect"
          @sync="openSync"
          @send="sendToHost"
          @new-host="openNewHost"
        />
        <div class="sidebar-footer">
          <span class="sidebar-user-mark"><AppIcon name="laptop" :size="15" /></span>
          <span class="sidebar-user-copy"><strong>{{ s.name || '本机' }}</strong><small>局域网设备</small></span>
          <i class="sidebar-online-dot"></i>
        </div>
      </aside>
      <main class="work-area">
        <ConnectionCenter
          v-show="activeKind === 'center'"
          ref="centerRef"
          :workspace="workspace"
          :devices="s.devices"
          :connected-key="connectedKey"
          @notify="notify"
          @connect="connect"
          @sync="openSync"
          @send="sendToHost"
          @files="openFiles"
        />
        <TerminalWorkspace
          v-for="tab in terminalTabs"
          v-show="tab.id === activeId"
          :key="tab.id"
          :workspace="workspace"
          :tab="tab"
          :online="tab.host ? hostOnline(tab.host.key) : false"
          :hosted-count="hostedCount"
          @manage-hosted="hostedOpen = true"
        />
        <div class="sync-host" v-show="activeKind === 'sync'">
          <SyncPage />
        </div>
        <div class="send-host" v-show="activeKind === 'send'">
          <SendPage :state="s" :connected-key="connectedKey" @send="sendToHost" @new-host="openNewHost" @history="workspace.openUtility('history')" />
        </div>
        <div class="legacy-pages" v-show="['history', 'receive'].includes(activeKind)">
          <div v-if="activeKind === 'history'" class="page-bar">
            <AppIcon :name="activeKind === 'history' ? 'clock' : 'inbox'" :size="15" />
            <strong>{{ activeTab?.title }}</strong>
            <span>{{ activeKind === "history" ? "传输记录、冲突副本、备份与重试" : "来自局域网设备的同步与文件发送申请" }}</span>
          </div>
          <HistoryPage />
          <ReceivePage />
        </div>
        <div class="files-host" v-show="activeKind === 'files'">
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
      </div>
    </div>

    <CommandPalette
      :open="paletteOpen"
      :workspace="workspace"
      :devices="s.devices"
      @close="paletteOpen = false"
      @notify="notify"
      @connect="connect"
      @new-host="openNewHost"
      @settings="settingsOpen = true"
    />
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

    <Teleport to="body">
    <div v-if="terminalApproval" class="overlay" @click.self="terminalApproval = null">
      <div class="dialog terminal-approval" role="dialog" aria-modal="true">
        <h2>{{ terminalApproval.name }} · 申请终端访问</h2>
        <p>允许对方以你的 Windows 用户身份执行命令，授权将被记住。</p>
        <footer>
          <button @click="decideTerminal(false)">拒绝</button>
          <button class="primary" @click="decideTerminal(true)">允许</button>
        </footer>
      </div>
    </div>

    <div v-if="modal" class="overlay" @click.self="closeModal">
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
          <small>已配对设备对本项目拥有完整文件控制权，覆盖/删除同步仍按项目审批设置执行。</small>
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
          <p v-if="!incoming && review.kind === 'project'" class="scope-help">勾选文件夹可包含其中全部变更，也可单独选择文件</p>
          <div class="table-scroll">
            <table class="scope-table">
              <colgroup>
                <col v-if="!incoming && review.kind === 'project'" class="scope-select-col" />
                <col class="scope-path-col" />
                <col class="scope-action-col" />
                <col class="scope-size-col" />
              </colgroup>
              <thead>
                <tr>
                  <th v-if="!incoming && review.kind === 'project'" class="scope-select-cell">选择</th>
                  <th>文件夹 / 文件</th>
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
                      <img :src="r.kind === 'dir' ? '/icons/folder-open.svg' : '/icons/file-text.svg'" alt="" />
                      <span :title="r.path">{{ r.path }}</span>
                      <small v-if="r.kind === 'dir' && r.count">{{ r.count }} 项变更</small>
                    </div>
                  </td>
                  <td class="scope-action-cell">{{ r.op === 'scope' ? '整个文件夹' : actionNames[r.op] }}</td>
                  <td class="scope-size-cell">{{ r.op === "copy" ? human(r.size) : "" }}</td>
                </tr>
              </tbody>
            </table>
          </div>
          <div class="pagination">
            <button :disabled="rowPage === 0 || loadingRows" @click="rowPage--; loadRows()">上一页</button>
            <span>{{ rowPage + 1 }} / {{ Math.max(1, Math.ceil(totalRows / 100)) }}</span>
            <button :disabled="(rowPage + 1) * 100 >= totalRows || loadingRows" @click="rowPage++; loadRows()">下一页</button>
          </div>
          <div v-if="!incoming && review.kind === 'project'" class="row">
            <span>已勾选 {{ selection.size }} 项</span>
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


