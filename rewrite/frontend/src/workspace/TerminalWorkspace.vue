<script setup lang="ts">
import { computed, nextTick, onUnmounted, ref } from "vue";
import TerminalPane from "./TerminalPane.vue";
import QuickCommands from "./QuickCommands.vue";
import MonitorDock from "./MonitorDock.vue";
import AppIcon from "../components/AppIcon.vue";
import Button from "../components/ui/Button.vue";
import EmptyState from "../components/ui/EmptyState.vue";
import ContextMenu from "../components/ContextMenu.vue";
import type { MenuItem } from "../components/ContextMenu.vue";
import * as api from "../api";
import type { TerminalPaneApi, WorkspaceTab, Workspace } from "../composables/useWorkspace";

const props = defineProps<{ workspace: Workspace; tab: WorkspaceTab; online: boolean; hostedCount?: number }>();
const emit = defineEmits<{ "manage-hosted": [] }>();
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

function newTerminal() {
  if (!props.tab.host) return;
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

async function reconnect(paneId: string) {
  closeMenu();
  const pane = props.tab.panes.find((p) => p.id === paneId);
  if (!pane || !props.tab.host) return;
  // Reattach to the shell that is still mounted on the peer: keep its state,
  // scrollback and running commands. Never end/create here, otherwise a brief
  // network drop would destroy the user's session.
  const apiRef = props.workspace.paneApi(props.tab, paneId);
  if (apiRef) {
    apiRef.reconnect();
    return;
  }
}

async function restartPane(paneId: string) {
  const pane = props.tab.panes.find((p) => p.id === paneId);
  if (!pane || !props.tab.host) return;
  try {
    await api.terminal(props.tab.host.key, { op: "end", id: pane.sessionId });
  } catch {}
  try {
    const reply = await api.terminal(props.tab.host.key, {
      op: "create",
      shell: props.workspace.settings.shell,
      cols: 100,
      rows: 30,
    });
    if (!reply.id) return;
    const sessionId = reply.id;
    props.tab.panes = props.tab.panes.map((p) =>
      p.id === paneId ? { ...p, id: "pane-" + sessionId, sessionId, state: "running", exit: 0 } : p,
    );
    props.tab.activePane = "pane-" + sessionId;
    await nextTick();
  } catch {
    // keep the ended pane visible; the user can retry
  }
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
    default:
      return "";
  }
});

const menuItems = computed<MenuItem[]>(() => {
  const paneId = menu.value?.paneId || props.tab.activePane;
  return [
    { label: "复制", icon: "copy", shortcut: "Ctrl+C", disabled: !menu.value?.hasSelection, action: () => void copy() },
    { label: "粘贴", icon: "paste", shortcut: "Ctrl+V", action: () => void paste() },
    { label: "全选", icon: "list", shortcut: "Ctrl+Shift+A", action: () => { activePaneApi.value?.selectAll(); closeMenu(); } },
    { label: "清屏", icon: "terminal", shortcut: "Ctrl+L", action: () => activePaneApi.value?.clear() },
    { label: "查找", icon: "search", shortcut: "Ctrl+F", action: () => activePaneApi.value?.search() },
    { separator: true },
    { label: "水平切分", icon: "split-h", shortcut: "Ctrl+2", action: () => split("row") },
    { label: "垂直切分", icon: "split-v", shortcut: "Ctrl+3", action: () => split("column") },
    { separator: true },
    { label: "重新连接终端", icon: "refresh", action: () => void reconnect(paneId) },
    { label: "关闭窗格", icon: "x", danger: true, action: () => void props.workspace.closePane(props.tab.id, paneId) },
  ];
});

onUnmounted(() => {
  window.removeEventListener("pointerup", () => {});
});
</script>

<template>
  <div class="term-workspace" @click="closeMenu">
    <div class="term-toolbar">
      <div class="term-ident">
        <span class="term-status" :class="{ online }"><i></i>{{ online ? "已连接" : "已断开" }}</span>
        <strong>{{ tab.host?.name || tab.title }}</strong>
        <span class="term-addr">{{ tab.host?.address }}</span>
        <span v-if="tab.panes.length" class="term-chip">{{ tab.panes.length }} 个窗格</span>
      </div>
      <div class="term-actions">
        <Button v-if="hostedCount" variant="ghost" size="sm" title="管理本机托管终端" @click="emit('manage-hosted')">
          <AppIcon name="terminal" :size="13" />托管 {{ hostedCount }}
        </Button>
        <span class="term-sep"></span>
        <Button variant="ghost" size="sm" title="新建终端" @click="newTerminal">
          <AppIcon name="plus" :size="13" />终端
        </Button>
        <Button variant="ghost" size="icon" class="size-8" title="水平分屏 (Ctrl+2)" @click="split('row')">
          <AppIcon name="split-h" :size="14" />
        </Button>
        <Button variant="ghost" size="icon" class="size-8" title="垂直分屏 (Ctrl+3)" @click="split('column')">
          <AppIcon name="split-v" :size="14" />
        </Button>
        <span class="term-sep"></span>
        <Button variant="ghost" size="sm" :class="quickOpen ? 'bg-secondary text-foreground' : ''" title="快捷命令" @click="toggleQuick">
          <AppIcon name="command" :size="13" />命令
        </Button>
        <Button variant="ghost" size="sm" :class="monitorOpen ? 'bg-secondary text-foreground' : ''" title="主机监控" @click="toggleMonitor">
          <AppIcon name="activity" :size="13" />监控
        </Button>
      </div>
    </div>
    <div class="term-body">
      <div class="term-main">
        <div v-if="gateText && !tab.panes.length" class="term-gate">
          <div class="term-gate-card">
            <div class="spinner" v-if="tab.status === 'requesting' || tab.status === 'waiting'"></div>
            <strong>{{ gateText }}</strong>
            <p v-if="tab.status === 'waiting'">首次连接需要对方确认；授权后会记住该设备。</p>
            <p v-if="tab.status === 'error' || tab.status === 'rejected'">{{ tab.message }}</p>
            <footer>
              <Button variant="outline" @click="workspace.closeTab(tab.id)">关闭标签</Button>
              <Button @click="newTerminal">重试</Button>
            </footer>
          </div>
        </div>
        <div class="term-panes" :style="panesStyle">
          <template v-for="(pane, index) in tab.panes" :key="pane.id">
            <div class="term-slot" :class="{ active: tab.activePane === pane.id }" :style="slotStyle(index)" @mousedown="focusPane(pane.id)">
              <div v-if="tab.panes.length > 1" class="term-pane-head">
                <span class="term-pane-title">窗格 {{ index + 1 }}</span>
                <span class="term-pane-state" :class="{ on: tab.activePane === pane.id }"></span>
                <button class="term-pane-close inline" title="关闭窗格" @click.stop="workspace.closePane(tab.id, pane.id)">×</button>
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
                @focus="tab.activePane = pane.id"
                @font-size="onFontSize"
                @context="openMenu"
                @restart="restartPane(pane.id)"
                @error="workspace.paneApi(tab)?.fit()"
              />
              <button v-if="tab.panes.length === 1" class="term-pane-close" title="关闭窗格" @click.stop="workspace.closePane(tab.id, pane.id)">×</button>
            </div>
            <div
              v-if="tab.panes.length === 2 && index === 0"
              class="term-divider"
              :class="{ dragging }"
              @pointerdown.prevent="startDrag"
            ></div>
          </template>
          <div v-if="!tab.panes.length && !gateText" class="term-empty">
            <EmptyState icon="terminal" title="还没有终端" description="新建一个终端，或从左侧主机双击进入。">
              <Button size="sm" @click="newTerminal">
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
  color: var(--muted-foreground);
  font-family: "Cascadia Mono", Consolas, monospace;
  font-size: var(--text-xs);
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
.term-status i {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: currentColor;
}
.term-status.online {
  background: color-mix(in srgb, var(--primary) 12%, transparent);
  color: var(--primary-text);
}
.term-chip {
  padding: 1px 7px;
  border: 1px solid var(--border);
  border-radius: 999px;
  color: var(--muted-foreground);
  font-size: var(--text-2xs);
  white-space: nowrap;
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
.term-pane-title {
  font-weight: 500;
}
.term-pane-state {
  width: 6px;
  height: 6px;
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
  transition: opacity 120ms ease, background-color 120ms ease;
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
  box-shadow: 0 1px 3px rgb(0 0 0 / 0.08);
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
</style>

