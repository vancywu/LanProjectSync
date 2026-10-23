<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from "vue";
import AppIcon from "../components/AppIcon.vue";
import type { Workspace, WorkspaceTab } from "../composables/useWorkspace";
import { Quit, WindowIsMaximised, WindowMinimise, WindowToggleMaximise } from "../../wailsjs/runtime/runtime";

const props = defineProps<{
  workspace: Workspace;
  peerName: string;
  pendingCount: number;
  theme: "light" | "dark";
}>();
const emit = defineEmits<{ palette: []; settings: []; toggleSidebar: []; pending: []; theme: [] }>();

const desktop = typeof window !== "undefined" && !!(window as any).runtime?.WindowMinimise;
const maximised = ref(false);

async function syncMaximised() {
  if (!desktop) return;
  try {
    maximised.value = await WindowIsMaximised();
  } catch {}
}
function minimise() {
  if (desktop) WindowMinimise();
}
function toggleMaximise() {
  if (!desktop) return;
  WindowToggleMaximise();
  setTimeout(syncMaximised, 80);
}
function closeWindow() {
  if (desktop) Quit();
}
function onHeaderDoubleClick(event: MouseEvent) {
  if ((event.target as HTMLElement | null)?.closest("button, input, a")) return;
  void toggleMaximise();
}
onMounted(() => {
  void syncMaximised();
  window.addEventListener("resize", syncMaximised);
});
onUnmounted(() => window.removeEventListener("resize", syncMaximised));

const tabs = computed(() => props.workspace.tabs.value);
const activeId = computed(() => props.workspace.activeId.value);

function iconFor(tab: WorkspaceTab) {
  if (tab.kind === "center") return "server";
  if (tab.kind === "terminal") return "terminal";
  if (tab.kind === "files") return "folder-open";
  if (tab.kind === "sync") return "sync";
  if (tab.kind === "history") return "clock";
  return "settings";
}

function close(event: MouseEvent, tab: WorkspaceTab) {
  event.stopPropagation();
  void props.workspace.closeTab(tab.id);
}
</script>

<template>
  <header class="app-header" @dblclick="onHeaderDoubleClick">
    <button class="global-search" @click="emit('palette')">
      <AppIcon name="search" :size="14" />
      <span>搜索主机、命令或操作</span>
      <kbd>Ctrl K</kbd>
    </button>
    <div class="header-right">
      <span class="link-state" :class="{ on: !!peerName }">
        <i></i>{{ peerName ? "已连接 " + peerName : "等待连接" }}
      </span>
      <button class="header-icon" :title="theme === 'dark' ? '浅色主题' : '深色主题'" @click="emit('theme')">
        <AppIcon :name="theme === 'dark' ? 'sun' : 'moon'" :size="16" />
      </button>
      <button class="header-icon" title="设置 (Ctrl+,)" @click="emit('settings')"><AppIcon name="settings" :size="16" /></button>
      <div v-if="desktop" class="window-controls">
        <button class="win-btn" title="最小化" @click="minimise"><AppIcon name="minimize" :size="14" /></button>
        <button class="win-btn" :title="maximised ? '还原' : '最大化'" @click="toggleMaximise"><AppIcon :name="maximised ? 'restore' : 'maximize'" :size="12" /></button>
        <button class="win-btn close" title="关闭" @click="closeWindow"><AppIcon name="x" :size="14" /></button>
      </div>
    </div>
  </header>
  <div class="tab-strip">
    <div class="tab-list">
      <button
        v-for="tab in tabs"
        :key="tab.id"
        class="work-tab"
        :class="{ active: tab.id === activeId, terminal: tab.kind === 'terminal', pinned: tab.kind === 'center' }"
        :title="tab.host ? tab.host.address : tab.title"
        @click="workspace.activate(tab.id)"
        @mousedown.middle.prevent="tab.kind !== 'center' && workspace.closeTab(tab.id)"
      >
        <AppIcon :name="iconFor(tab)" :size="13" />
        <span class="tab-title">{{ tab.title }}</span>
        <span v-if="tab.kind === 'terminal' && tab.status === 'waiting'" class="tab-dot waiting"></span>
        <span v-else-if="tab.kind === 'terminal' && tab.panes.length" class="tab-dot"></span>
        <span v-if="tab.kind !== 'center'" class="tab-close" role="button" tabindex="-1" title="关闭" @click="close($event, tab)">×</span>
      </button>
    </div>
    <div class="tab-strip-right">
      <button v-if="pendingCount" class="pending-badge" title="查看待审批的接收申请" @click="emit('pending')">{{ pendingCount }} 个待审批</button>
      <button class="strip-icon" title="折叠/展开主机栏" @click="emit('toggleSidebar')"><AppIcon name="panel-left" :size="15" /></button>
    </div>
  </div>
</template>

<style scoped>
.app-header {
  height: 50px;
  flex: 0 0 50px;
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 0 0 0 10px;
  background: var(--surface-2);
  border-bottom: 1px solid var(--line-soft);
  --wails-draggable: drag;
  user-select: none;
}
.app-header button,
.app-header input,
.header-right,
.window-controls {
  --wails-draggable: no-drag;
}
.global-search {
  flex: 0 1 420px;
  height: 28px;
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 0 9px;
  border-radius: 5px;
  background: var(--surface-2);
  border: 1px solid var(--line-strong);
  color: #7b8188;
  font-size: 13.5px;
  justify-content: flex-start;
}
.global-search:hover {
  border-color: var(--line-strong);
  background: var(--surface-3);
}
.global-search span {
  flex: 1;
  text-align: left;
}
.global-search kbd {
  padding: 1px 5px;
  border-radius: 4px;
  background: var(--line-soft);
  border: 1px solid var(--line-strong);
  color: var(--muted-2);
  font: 10px "Cascadia Mono", Consolas, monospace;
}
.header-right {
  margin-left: auto;
  display: flex;
  align-items: center;
  gap: 7px;
  align-self: stretch;
}
.window-controls {
  display: flex;
  align-items: stretch;
  align-self: stretch;
  height: 100%;
  margin-left: 2px;
  border-left: 1px solid var(--line-soft);
}
.win-btn {
  width: 48px;
  height: 100%;
  min-height: 0;
  padding: 0;
  border-radius: 0;
  background: transparent;
  color: var(--muted);
}
.win-btn:hover {
  background: var(--line-soft);
  color: var(--text);
}
.win-btn.close:hover {
  background: #c42b1c;
  color: #ffffff;
}
.link-state {
  display: flex;
  align-items: center;
  gap: 6px;
  padding: 4px 9px;
  border-radius: 20px;
  background: var(--surface-2);
  border: 1px solid var(--line-strong);
  color: #7d838a;
  font-size: 13px;
  white-space: nowrap;
}
.link-state i {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: var(--muted);
}
.link-state.on {
  color: var(--accent-strong);
  border-color: var(--accent-soft);
  background: var(--accent-soft);
}
.link-state.on i {
  background: var(--accent);
  box-shadow: 0 0 0 2px #3ecf7222;
}
.header-icon {
  width: 28px;
  height: 28px;
  min-height: 0;
  padding: 0;
  border-radius: 6px;  background: transparent;
  color: #8c9299;
  border: 1px solid transparent;
}
.header-icon:hover {
  background: var(--surface-3);
  border-color: var(--line);
  color: var(--text);
}
.tab-strip {
  height: 40px;
  flex: 0 0 40px;
  display: flex;
  align-items: stretch;
  background: var(--bg);
  border-bottom: 1px solid var(--line-soft);
}
.tab-list {
  flex: 1;
  display: flex;
  align-items: stretch;
  overflow-x: auto;
  overflow-y: hidden;
  scrollbar-width: none;
  padding-left: 8px;
}
.tab-list::-webkit-scrollbar {
  display: none;
}
.work-tab {
  position: relative;
  height: 40px;
  min-height: 0;
  padding: 0 12px;
  gap: 8px;
  border-radius: 0;
  background: transparent;
  color: var(--muted);
  font-size: 14px;
  border-right: 0;
  max-width: 240px;
  flex: 0 0 auto;
}
.work-tab:hover {
  background: var(--surface);
  color: var(--text-2);
}
.work-tab.active {
  background: var(--surface);
  color: var(--text);
  box-shadow: inset 0 -2px 0 var(--accent);
}
.work-tab.terminal.active {
  background: var(--surface);
}
.tab-title {
  max-width: 140px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.tab-dot {
  width: 5px;
  height: 5px;
  border-radius: 50%;
  background: var(--accent);
  flex: 0 0 auto;
}
.tab-dot.waiting {
  background: var(--warn);
}
.tab-close {
  width: 17px;
  height: 17px;
  min-height: 0;
  padding: 0;
  margin-left: 2px;
  border-radius: 4px;
  background: transparent;
  color: var(--muted);
  font-size: 15px;
  display: grid;
  place-items: center;
  line-height: 1;
}
.tab-close:hover {
  background: var(--line-strong);
  color: var(--text);
}
.tab-strip-right {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 0 10px;
  border-left: 1px solid var(--line-soft);
}
.pending-badge {
  padding: 2px 8px;
  border-radius: 10px;
  background: var(--warn-soft);
  border: 1px solid #fcd34d;
  color: var(--warn);
  font-size: 13px;
  height: 22px;
  min-height: 0;
}
.pending-badge:hover {
  background: var(--warn-soft);
  color: var(--warn);
}
.strip-icon {
  width: 26px;
  height: 30px;
  min-height: 0;
  padding: 0;
  background: transparent;
  color: var(--muted-2);
  border-radius: 5px;
}
.strip-icon:hover {
  background: var(--surface-3);
  color: #cbd0d6;
}
</style>



