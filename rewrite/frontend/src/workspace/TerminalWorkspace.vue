<script setup lang="ts">
import { computed, ref, watch } from "vue";
import TerminalPane from "./TerminalPane.vue";
import QuickCommands from "./QuickCommands.vue";
import TerminalSidebar from "./TerminalSidebar.vue";
import MonitorDock from "./MonitorDock.vue";
import AppIcon from "../components/AppIcon.vue";
import Button from "../components/ui/Button.vue";
import EmptyState from "../components/ui/EmptyState.vue";
import StatusDot from "../components/ui/StatusDot.vue";
import ContextMenu from "../components/ContextMenu.vue";
import type { MenuItem } from "../components/ContextMenu.vue";
import type { TerminalPaneApi, WorkspaceTab, Workspace } from "../composables/useWorkspace";
import {
  MAX_TAB_PANES,
  allPanesEnded,
  terminalConnectionLabel,
  terminalConnectionTone,
} from "../lib/terminal";

const props = defineProps<{ workspace: Workspace; tab: WorkspaceTab; online: boolean; visible: boolean; hostedCount?: number }>();
const emit = defineEmits<{ "manage-hosted": []; "new-terminal": []; "recover-remote": [] }>();
const menu = ref<{ x: number; y: number; paneId: string; hasSelection: boolean } | null>(null);
const quickOpen = ref(false);
const monitorOpen = ref(false);
const dragging = ref(false);
const paneRefs = new Map<string, TerminalPaneApi>();

function setPaneRef(paneId: string, value: unknown) {
  if (value) {
    paneRefs.set(paneId, value as TerminalPaneApi);
    props.workspace.registerPane(paneId, value as TerminalPaneApi);
  } else {
    paneRefs.delete(paneId);
    props.workspace.registerPane(paneId, null);
  }
}
const activePaneApi = computed(() => paneRefs.get(props.tab.activePane));
const busy = computed(() => props.workspace.paneBusy.has(props.tab.id));
const canAddPane = computed(
  () =>
    !!props.tab.host &&
    props.tab.status !== "suspended" &&
    props.tab.panes.length < MAX_TAB_PANES &&
    !busy.value,
);

function slotStyle(index: number) {
  if (props.tab.panes.length === 1) return { flex: "1 1 auto" };
  if (props.tab.panes.length === 2) {
    if (index === 0) return { flex: `0 0 calc(${props.tab.ratio * 100}% - 3px)` };
    return { flex: "1 1 0" };
  }
  return { flex: "1 1 0", minWidth: 0, minHeight: 0 };
}

const panesStyle = computed(() => ({
  display: "flex",
  flexDirection: props.tab.layout === "row" ? ("row" as const) : ("column" as const),
}));

function startDrag(event: PointerEvent) {
  if (props.tab.panes.length !== 2) return;
  dragging.value = true;
  const container = (event.currentTarget as HTMLElement).parentElement;
  if (!container) return;
  const rect = container.getBoundingClientRect();
  const move = (e: PointerEvent) => {
    const ratio =
      props.tab.layout === "row" ? (e.clientX - rect.left) / rect.width : (e.clientY - rect.top) / rect.height;
    props.tab.ratio = Math.min(0.85, Math.max(0.15, ratio));
  };
  const up = () => {
    dragging.value = false;
    window.removeEventListener("pointermove", move);
    window.removeEventListener("pointerup", up);
  };
  window.addEventListener("pointermove", move);
  window.addEventListener("pointerup", up);
}

function split(direction: "row" | "column") {
  void props.workspace.split(props.tab.id, direction);
}

function suspendTab() {
  props.workspace.suspendTab(props.tab.id);
}
function resumeTab() {
  props.workspace.resumeTab(props.tab.id);
}
function endTab() {
  if (!props.tab.panes.length) {
    void props.workspace.closeTab(props.tab.id);
    return;
  }
  if (window.confirm("结束当前终端？对端进程也会被终止。")) {
    void props.workspace.closeTab(props.tab.id);
  }
}
function newTerminal() {
  void props.workspace.addPane(props.tab);
}

function focusPane(paneId: string) {
  props.tab.activePane = paneId;
  paneRefs.get(paneId)?.focus();
}

function openMenu(event: { x: number; y: number; hasSelection: boolean }) {
  menu.value = { ...event, paneId: props.tab.activePane };
}

function closeMenu() {
  menu.value = null;
}

async function copy() {
  activePaneApi.value?.copy();
  closeMenu();
}

async function paste() {
  activePaneApi.value?.paste();
  closeMenu();
}

function reconnect(paneId: string) {
  closeMenu();
  const pane = props.tab.panes.find((p) => p.id === paneId);
  if (!pane || !props.tab.host) return;
  // Reattach to the shell that is still mounted on the peer: keep its state,
  // scrollback and running commands. Never end/create here, otherwise a brief
  // network drop would destroy the user's session.
  const apiRef = props.workspace.paneApi(props.tab, paneId);
  apiRef?.reconnect();
}

function restartPane(paneId: string) {
  void props.workspace.restartPane(props.tab.id, paneId);
}

function onFontSize(size: number) {
  props.workspace.settings.fontSize = Math.min(28, Math.max(10, size));
  props.workspace.saveSettings();
}

function toggleQuick() {
  quickOpen.value = !quickOpen.value;
  if (quickOpen.value) monitorOpen.value = false;
}
function toggleMonitor() {
  monitorOpen.value = !monitorOpen.value;
  if (monitorOpen.value) quickOpen.value = false;
}

const ended = computed(() => allPanesEnded(props.tab));
const statusLabel = computed(() => terminalConnectionLabel(props.tab, props.online));
const statusTone = computed(() => terminalConnectionTone(props.tab, props.online));

watch(
  () => props.tab.status,
  (status) => {
    if (status === "suspended") {
      quickOpen.value = false;
      monitorOpen.value = false;
    }
  },
);

const gateText = computed(() => {
  switch (props.tab.status) {
    case "requesting":
      return "正在申请终端授权…";
    case "waiting":
      return "等待对方在“终端访问申请”中点击允许…";
    case "rejected":
      return "对方拒绝了终端访问申请";
    case "error":
      return props.tab.message || "终端连接失败";
    case "idle":
      return props.tab.host ? "终端尚未创建" : "";
    default:
      return "";
  }
});

const menuItems = computed<MenuItem[]>(() => {
  const paneId = menu.value?.paneId || props.tab.activePane;
  return [
    { label: "复制", icon: "copy", disabled: !menu.value?.hasSelection, action: () => void copy() },
    { label: "粘贴", icon: "paste", action: () => void paste() },
    { label: "全选", icon: "list", action: () => { activePaneApi.value?.selectAll(); closeMenu(); } },
    { label: "清屏", icon: "terminal", action: () => activePaneApi.value?.clear() },
    { label: "查找", icon: "search", action: () => activePaneApi.value?.search() },
    { separator: true },
    {
      label: "水平切分",
      icon: "split-h",
      disabled: !canAddPane.value,
      action: () => split("row"),
    },
    {
      label: "垂直切分",
      icon: "split-v",
      disabled: !canAddPane.value,
      action: () => split("column"),
    },
    { separator: true },
    { label: "重新连接终端", icon: "refresh", action: () => reconnect(paneId) },
    { label: "重新启动会话", icon: "play", action: () => restartPane(paneId) },
    { label: "结束窗格", icon: "x", danger: true, action: () => void props.workspace.closePane(props.tab.id, paneId) },
  ];
});
</script>

<template>
  <div class="term-workspace" @click="closeMenu">
    <div class="term-toolbar">
      <div class="term-ident">
        <span class="term-status" :class="statusTone"><StatusDot :tone="statusTone" :size="6" />{{ statusLabel }}</span>
        <strong :title="tab.title">{{ tab.title }}</strong>
        <span v-if="tab.host" class="term-addr" :title="tab.host.address">
          {{ tab.host.name }}<template v-if="tab.host.address"> · {{ tab.host.address }}</template>
        </span>
        <span v-if="tab.projectName && tab.projectName !== tab.title" class="term-chip term-project" :title="'远端项目：' + tab.projectName">
          {{ tab.projectName }}
        </span>
        <span v-if="tab.dir" class="term-chip term-dir" :title="'终端目录：' + tab.dir">/{{ tab.dir }}</span>
        <span v-if="tab.panes.length" class="term-chip">{{ tab.panes.length }} 窗格</span>
      </div>
      <div class="term-actions">
        <template v-if="tab.status !== 'suspended'">
          <span class="term-sep"></span>
          <Button variant="ghost" size="sm" :disabled="!canAddPane" title="在当前标签内增加一个终端窗格" @click="newTerminal">
            <AppIcon name="plus" :size="13" /><span class="term-action-label">新窗格</span>
          </Button>
          <Button variant="ghost" size="icon" class="size-8" :disabled="!canAddPane" title="水平分屏" @click="split('row')">
            <AppIcon name="split-h" :size="14" />
          </Button>
          <Button variant="ghost" size="icon" class="size-8" :disabled="!canAddPane" title="垂直分屏" @click="split('column')">
            <AppIcon name="split-v" :size="14" />
          </Button>
        </template>
        <span class="term-sep"></span>
        <Button v-if="tab.status === 'suspended'" variant="outline" size="sm" title="恢复远端会话" @click="resumeTab">
          <AppIcon name="refresh" :size="13" /><span class="term-action-label">恢复</span>
        </Button>
        <Button v-else variant="outline" size="sm" :disabled="!tab.host || !tab.panes.length || busy || ended" title="关闭本机窗口，远端继续运行" @click="suspendTab">
          <AppIcon name="minimize" :size="13" /><span class="term-action-label">挂起</span>
        </Button>
        <Button variant="outline" size="sm" class="term-end" title="终止本机与远端进程" @click="endTab">
          <AppIcon name="x" :size="13" /><span class="term-action-label">结束</span>
        </Button>
        <template v-if="tab.status !== 'suspended'">
          <span class="term-sep"></span>
          <Button variant="ghost" size="sm" class="term-aux" :class="quickOpen ? 'bg-secondary text-foreground' : ''" title="快捷命令" @click="toggleQuick">
            <AppIcon name="command" :size="13" /><span class="term-action-label">命令</span>
          </Button>
          <Button variant="ghost" size="sm" class="term-aux" :class="monitorOpen ? 'bg-secondary text-foreground' : ''" title="主机监控" @click="toggleMonitor">
            <AppIcon name="activity" :size="13" /><span class="term-action-label">监控</span>
          </Button>
        </template>
      </div>
    </div>
    <div class="term-body">
      <TerminalSidebar
        v-if="visible"
        :workspace="workspace"
        :hosted-count="hostedCount"
        @new="emit('new-terminal')"
        @recover="emit('recover-remote')"
        @manage-hosted="emit('manage-hosted')"
      />
      <div class="term-main">
        <div v-if="tab.status === 'suspended'" class="term-sleep">
          <div class="term-sleep-card">
            <span class="term-sleep-icon"><AppIcon name="moon" :size="22" /></span>
            <strong>终端已挂起</strong>
            <p>本机窗口已关闭，对端进程仍在运行。恢复后会继续显示原有输出。</p>
            <footer>
              <Button @click="resumeTab">恢复终端</Button>
              <Button variant="outline" @click="endTab">结束进程</Button>
            </footer>
          </div>
        </div>
        <div v-else-if="gateText && !tab.panes.length" class="term-gate">
          <div class="term-gate-card">
            <div class="spinner" v-if="tab.status === 'requesting' || tab.status === 'waiting'"></div>
            <strong>{{ gateText }}</strong>
            <p v-if="tab.status === 'waiting'">首次连接需要对方确认；授权后会记住该设备。</p>
            <p v-else-if="tab.status === 'rejected'">可以在对端“本机托管终端”中重新允许，或点击重试发送新的申请。</p>
            <p v-else-if="tab.status === 'error'">请检查对端终端服务和网络连接后重试。</p>
            <p v-else-if="tab.status === 'idle'">点击重试即可创建终端会话。</p>
            <footer>
              <Button variant="outline" @click="workspace.closeTab(tab.id)">关闭标签</Button>
              <Button @click="newTerminal">重试</Button>
            </footer>
          </div>
        </div>
        <div v-else class="term-panes" :style="panesStyle">
          <template v-for="(pane, index) in tab.panes" :key="pane.id">
            <div class="term-slot" :class="{ active: tab.activePane === pane.id }" :style="slotStyle(index)" @mousedown="focusPane(pane.id)">
              <div v-if="tab.panes.length > 1" class="term-pane-head">
                <span class="term-pane-index">窗格 {{ index + 1 }}</span>
                <span class="term-pane-name" :title="pane.name">{{ pane.name }}</span>
                <span class="term-pane-state" :class="{ on: tab.activePane === pane.id }"></span>
                <button class="term-pane-close inline" title="结束窗格" @click.stop="workspace.closePane(tab.id, pane.id)">×</button>
              </div>
              <TerminalPane
                :ref="(el: any) => setPaneRef(pane.id, el)"
                :host-key="tab.host?.key || ''"
                :session-id="pane.sessionId"
                :font-size="workspace.settings.fontSize"
                :font-family="workspace.settings.fontFamily"
                :line-height="workspace.settings.lineHeight"
                :cursor-blink="workspace.settings.cursorBlink"
                :theme-key="workspace.settings.theme"
                :active="tab.activePane === pane.id"
                :visible="visible"
                @focus="tab.activePane = pane.id"
                @font-size="onFontSize"
                @context="openMenu"
                @restart="restartPane(pane.id)"
                @exit="(code: number) => workspace.setPaneState(tab.id, pane.id, 'ended', code)"
              />
              <button v-if="tab.panes.length === 1" class="term-pane-close" title="结束窗格" @click.stop="workspace.closePane(tab.id, pane.id)">×</button>
            </div>
            <div
              v-if="tab.panes.length === 2 && index === 0"
              class="term-divider"
              :class="{ dragging }"
              @pointerdown.prevent="startDrag"
            ></div>
          </template>
          <div v-if="!tab.panes.length && !gateText" class="term-empty">
            <EmptyState icon="terminal" title="还没有终端" description="从左侧选择主机新建终端，或打开一个已保存的终端会话。">
              <Button size="sm" @click="emit('new-terminal')">
                <AppIcon name="plus" :size="13" />新建终端
              </Button>
            </EmptyState>
          </div>
        </div>
      </div>
      <QuickCommands
        v-if="quickOpen"
        :workspace="workspace"
        @close="quickOpen = false"
      />
      <MonitorDock
        v-if="monitorOpen && tab.host"
        :host="tab.host"
        :visible="visible"
        @close="monitorOpen = false"
      />
    </div>
    <ContextMenu :open="!!menu" :x="menu?.x || 0" :y="menu?.y || 0" :items="menuItems" @close="menu = null" />
  </div>
</template>

<style scoped>
.term-workspace {
  flex: 1;
  min-width: 0;
  min-height: 0;
  display: flex;
  flex-direction: column;
  background: var(--surface);
}
.term-toolbar {
  height: 46px;
  flex: 0 0 46px;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 0 12px 0 16px;
  border-bottom: 1px solid var(--border);
  background: var(--card);
}
.term-ident {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
  font-size: var(--text-base);
  color: var(--foreground);
}
.term-ident strong {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-weight: 600;
}
.term-addr {
  max-width: 260px;
  overflow: hidden;
  color: var(--muted-foreground);
  font-family: var(--font-ui);
  font-size: var(--text-xs);
  text-overflow: ellipsis;
  white-space: nowrap;
}
.term-status {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  height: 22px;
  padding: 0 8px;
  border-radius: 999px;
  background: var(--secondary);
  color: var(--muted-foreground);
  font-size: var(--text-2xs);
  white-space: nowrap;
}
.term-status.online {
  background: color-mix(in srgb, var(--primary) 12%, transparent);
  color: var(--primary-text);
}
.term-status.waiting {
  background: var(--warn-soft);
  color: var(--warn);
}
.term-status.error {
  background: color-mix(in srgb, var(--danger) 12%, transparent);
  color: var(--danger);
}
.term-status.muted {
  color: var(--muted-foreground);
}
.term-chip {
  max-width: 180px;
  overflow: hidden;
  padding: 1px 7px;
  border: 1px solid var(--border);
  border-radius: 999px;
  color: var(--muted-foreground);
  font-size: var(--text-2xs);
  text-overflow: ellipsis;
  white-space: nowrap;
}
.term-project {
  border-color: color-mix(in srgb, var(--primary) 24%, var(--border));
  background: color-mix(in srgb, var(--primary) 7%, transparent);
  color: var(--primary-text);
}
.term-dir {
  font-family: var(--font-mono);
}
.term-actions {
  display: flex;
  align-items: center;
  gap: 4px;
}
.term-sep {
  width: 1px;
  height: 16px;
  margin: 0 4px;
  background: var(--border);
}
.term-body {
  flex: 1;
  min-height: 0;
  display: flex;
}
.term-main {
  flex: 1;
  min-width: 0;
  min-height: 0;
  display: flex;
  flex-direction: column;
  position: relative;
}
.term-panes {
  flex: 1;
  min-height: 0;
  width: 100%;
}
.term-slot {
  position: relative;
  min-width: 0;
  min-height: 0;
  display: flex;
  flex-direction: column;
  overflow: hidden;
  background: var(--background);
}
.term-slot :deep(.terminal-pane) {
  flex: 1;
  min-height: 0;
}
.term-pane-head {
  height: 28px;
  flex: 0 0 28px;
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 0 6px 0 10px;
  border-bottom: 1px solid var(--border);
  background: var(--card);
  font-size: var(--text-2xs);
  color: var(--muted-foreground);
}
.term-pane-index {
  flex: 0 0 auto;
  padding: 0 5px;
  border-radius: 4px;
  background: var(--secondary);
  color: var(--muted-foreground);
  font-size: 9.5px;
  line-height: 16px;
}
.term-pane-name {
  min-width: 0;
  overflow: hidden;
  color: var(--foreground);
  font-size: 11px;
  font-weight: 500;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.term-pane-state {
  width: 6px;
  height: 6px;
  flex: 0 0 auto;
  border-radius: 50%;
  background: var(--border);
}
.term-pane-state.on {
  background: var(--primary);
}
.term-pane-head .term-pane-close.inline {
  position: static;
  margin-left: auto;
  opacity: 0.65;
}
.term-pane-head:hover .term-pane-close.inline {
  opacity: 1;
}
.term-pane-close {
  position: absolute;
  right: 10px;
  top: 8px;
  width: 22px;
  height: 22px;
  min-height: 0;
  padding: 0;
  border: 1px solid var(--border);
  border-radius: 6px;
  background: var(--card);
  color: var(--muted-foreground);
  opacity: 0;
  font-size: 14px;
  line-height: 1;
  z-index: 3;
}
.term-pane-close:hover {
  background: var(--secondary);
  color: var(--foreground);
}
.term-slot:hover .term-pane-close {
  opacity: 1;
}
.term-divider {
  flex: 0 0 6px;
  background: var(--card);
  cursor: col-resize;
  position: relative;
}
.term-divider::after {
  content: "";
  position: absolute;
  inset: 45% 2px;
  border-radius: 2px;
  background: var(--line-strong);
}
.term-panes[style*="column"] .term-divider {
  cursor: row-resize;
}
.term-panes[style*="column"] .term-divider::after {
  inset: 2px 45%;
}
.term-divider:hover,
.term-divider.dragging {
  background: var(--accent-soft);
}
.term-empty {
  flex: 1;
  display: grid;
  place-items: center;
  padding: 24px;
  background: var(--background);
  color: var(--muted-foreground);
}
.term-sleep {
  position: absolute;
  inset: 0;
  z-index: 6;
  display: grid;
  place-items: center;
  background: var(--background);
}
.term-sleep-card {
  width: min(440px, 82%);
  padding: 24px;
  text-align: center;
  border: 1px solid var(--border);
  border-radius: 4px;
  background: var(--card);
}
.term-sleep-icon {
  display: inline-grid;
  place-items: center;
  width: 44px;
  height: 44px;
  border: 1px solid var(--border);
  border-radius: 4px;
  color: var(--muted-foreground);
}
.term-sleep-card strong {
  display: block;
  margin-top: 12px;
  color: var(--foreground);
  font-size: 15.5px;
}
.term-sleep-card p {
  margin: 8px 0 0;
  color: var(--muted-foreground);
  font-size: 14px;
  line-height: 1.6;
}
.term-sleep-card footer {
  display: flex;
  justify-content: center;
  gap: 10px;
  margin-top: 20px;
}
.term-gate {
  position: absolute;
  inset: 0;
  z-index: 6;
  display: grid;
  place-items: center;
  background: color-mix(in srgb, var(--background) 88%, transparent);
}
.term-gate-card {
  width: min(440px, 82%);
  padding: 24px;
  text-align: center;
  border-radius: 12px;
  border: 1px solid var(--border);
  background: var(--card);
  box-shadow: var(--shadow-card);
}
.term-gate-card strong {
  display: block;
  margin-top: 12px;
  color: var(--text);
  font-size: 15.5px;
}
.term-gate-card p {
  margin: 8px 0 0;
  color: var(--muted-foreground);
  font-size: 14px;
  line-height: 1.6;
}
.term-gate-card footer {
  display: flex;
  justify-content: center;
  gap: 10px;
  margin-top: 20px;
}
.spinner {
  width: 26px;
  height: 26px;
  margin: 0 auto;
  border-radius: 50%;
  border: 2px solid var(--line);
  border-top-color: var(--accent);
  animation: spin 0.9s linear infinite;
}
@keyframes spin {
  to {
    transform: rotate(360deg);
  }
}
.ctx-menu {
  display: none;
}
@media (max-width: 1240px) {
  .term-addr,
  .term-project {
    display: none;
  }
}
@media (max-width: 1100px) {
  .term-aux .term-action-label {
    display: none;
  }
  .term-aux {
    padding: 0 9px;
  }
}
@media (max-width: 940px) {
  .term-action-label {
    display: none;
  }
  .term-actions {
    gap: 2px;
  }
  .term-actions :deep(button) {
    padding: 0 8px;
  }
  .term-sep {
    margin: 0 2px;
  }
}
</style>

