<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from "vue";
import AppIcon from "../components/AppIcon.vue";
import Button from "../components/ui/Button.vue";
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
const draggingId = ref<string | null>(null);
let suppressClick = false;

function activateTab(tab: WorkspaceTab) {
  if (suppressClick) {
    suppressClick = false;
    return;
  }
  props.workspace.activate(tab.id);
}

function reorderTab(id: string, targetId: string, after: boolean) {
  const list = props.workspace.tabs.value;
  const from = list.findIndex((tab) => tab.id === id);
  if (from < 0) return;
  const [moved] = list.splice(from, 1);
  const targetIndex = list.findIndex((tab) => tab.id === targetId);
  if (targetIndex < 0) {
    list.splice(from, 0, moved);
    return;
  }
  const target = list[targetIndex];
  const insertAt = target.kind === "center" ? targetIndex + 1 : targetIndex + (after ? 1 : 0);
  list.splice(insertAt, 0, moved);
}

function pointerDown(event: PointerEvent, tab: WorkspaceTab) {
  if (tab.kind === "center" || event.button !== 0) return;
  if ((event.target as HTMLElement | null)?.closest(".tab-close")) return;
  const startX = event.clientX;
  const id = tab.id;
  let moved = false;
  const move = (moveEvent: PointerEvent) => {
    if (!moved && Math.abs(moveEvent.clientX - startX) < 6) return;
    moved = true;
    draggingId.value = id;
    const element = (document.elementFromPoint(moveEvent.clientX, moveEvent.clientY) as HTMLElement | null)?.closest<HTMLElement>(".work-tab");
    const targetId = element?.dataset.tabId;
    if (!element || !targetId || targetId === id) return;
    const rect = element.getBoundingClientRect();
    reorderTab(id, targetId, moveEvent.clientX > rect.left + rect.width / 2);
  };
  const up = () => {
    window.removeEventListener("pointermove", move);
    window.removeEventListener("pointerup", up);
    draggingId.value = null;
    if (moved) {
      suppressClick = true;
      window.setTimeout(() => {
        suppressClick = false;
      }, 0);
    }
  };
  window.addEventListener("pointermove", move);
  window.addEventListener("pointerup", up);
}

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
    <Button
      variant="outline"
      class="h-8 w-full max-w-[340px] justify-start gap-2 px-3 text-[12.5px] font-normal text-muted-foreground"
      @click="emit('palette')"
    >
      <AppIcon name="search" :size="14" />
      <span class="flex-1 text-left">搜索主机、命令或操作</span>
      <kbd>Ctrl K</kbd>
    </Button>
    <div class="header-right">
      <span class="link-state" :class="{ on: !!peerName }">
        <i></i>{{ peerName ? "已连接 " + peerName : "等待连接" }}
      </span>
      <Button variant="ghost" size="icon" class="size-8" :title="theme === 'dark' ? '浅色主题' : '深色主题'" @click="emit('theme')">
        <AppIcon :name="theme === 'dark' ? 'sun' : 'moon'" :size="16" />
      </Button>
      <Button variant="ghost" size="icon" class="size-8" title="设置 (Ctrl+,)" @click="emit('settings')">
        <AppIcon name="settings" :size="16" />
      </Button>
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
        :class="{
          active: tab.id === activeId,
          terminal: tab.kind === 'terminal',
          pinned: tab.kind === 'center',
          dragging: draggingId === tab.id,
        }"
        :title="tab.host ? tab.host.address : tab.title"
        :data-tab-id="tab.id"
        @click="activateTab(tab)"
        @mousedown.middle.prevent="tab.kind !== 'center' && workspace.closeTab(tab.id)"
        @pointerdown="pointerDown($event, tab)"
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
  height: 44px;
  flex: 0 0 44px;
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 0 0 0 12px;
  background: var(--card);
  border-bottom: 1px solid var(--border);
  --wails-draggable: drag;
  user-select: none;
}
.app-header button,
.app-header input,
.header-right,
.window-controls {
  --wails-draggable: no-drag;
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
  border-left: 1px solid var(--border);
}
.win-btn {
  width: 46px;
  height: 100%;
  min-height: 0;
  padding: 0;
  border-radius: 0;
  background: transparent;
  color: var(--muted-foreground);
}
.win-btn:hover {
  background: var(--secondary);
  color: var(--foreground);
}
.win-btn.close:hover {
  background: #c42b1c;
  color: #ffffff;
}
.link-state {
  display: flex;
  align-items: center;
  gap: 5px;
  height: 24px;
  padding: 0 9px;
  border-radius: 999px;
  background: var(--secondary);
  border: 1px solid var(--border);
  color: var(--muted-foreground);
  font-size: var(--text-2xs);
  white-space: nowrap;
}
.link-state i {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: var(--muted);
}
.link-state.on {
  color: var(--primary-text);
  border-color: color-mix(in srgb, var(--primary) 26%, var(--border));
  background: color-mix(in srgb, var(--primary) 10%, transparent);
}
.link-state.on i {
  background: var(--primary);
  box-shadow: 0 0 0 2px color-mix(in srgb, var(--primary) 18%, transparent);
}
.tab-strip {
  height: 34px;
  flex: 0 0 34px;
  display: flex;
  align-items: stretch;
  background: var(--background);
  border-bottom: 1px solid var(--border);
}
.tab-list {
  flex: 1;
  display: flex;
  align-items: stretch;
  gap: 2px;
  overflow-x: auto;
  overflow-y: hidden;
  scrollbar-width: none;
  padding: 0 8px;
}
.tab-list::-webkit-scrollbar {
  display: none;
}
.work-tab {
  position: relative;
  height: 34px;
  min-height: 0;
  padding: 0 10px;
  gap: 7px;
  border: 1px solid transparent;
  border-bottom: 0;
  border-radius: 7px 7px 0 0;
  background: transparent;
  color: var(--muted-foreground);
  font-size: var(--text-sm);
  max-width: 220px;
  flex: 0 0 auto;
}
.work-tab:hover {
  background: color-mix(in srgb, var(--card) 60%, transparent);
  color: var(--foreground);
}
.work-tab.dragging {
  opacity: 0.45;
}
.work-tab.active {
  background: var(--card);
  border-color: var(--border);
  color: var(--foreground);
  box-shadow: 0 -1px 0 color-mix(in srgb, var(--primary) 55%, transparent) inset;
}
.work-tab.terminal.active {
  background: var(--card);
}
.tab-title {
  max-width: 150px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.tab-dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: var(--accent);
  flex: 0 0 auto;
}
.tab-dot.waiting {
  background: var(--warn);
}
.tab-close {
  width: 18px;
  height: 18px;
  min-height: 0;
  padding: 0;
  margin-left: 1px;
  border-radius: 4px;
  background: transparent;
  color: var(--muted-foreground);
  font-size: 14px;
  display: grid;
  place-items: center;
  line-height: 1;
  opacity: 0;
}
.work-tab:hover .tab-close,
.work-tab.active .tab-close {
  opacity: 1;
}
.tab-close:hover {
  background: var(--border);
  color: var(--foreground);
}
.tab-strip-right {
  display: flex;
  align-items: center;
  gap: 6px;
  padding: 0 8px;
  border-left: 1px solid var(--border);
}
.pending-badge {
  padding: 0 8px;
  border-radius: 999px;
  background: var(--warn-soft);
  border: 1px solid color-mix(in srgb, var(--warn) 30%, transparent);
  color: var(--warn);
  font-size: var(--text-2xs);
  height: 22px;
  min-height: 0;
}
.pending-badge:hover {
  background: var(--warn-soft);
  color: var(--warn);
}
.strip-icon {
  width: 28px;
  height: 28px;
  min-height: 0;
  padding: 0;
  border-radius: 6px;
  background: transparent;
  color: var(--muted-foreground);
}
.strip-icon:hover {
  background: var(--secondary);
  color: var(--foreground);
}
</style>




