<script setup lang="ts">
import { computed, nextTick, ref } from "vue";
import type { SuspendedTerminal, Workspace, WorkspaceTab } from "../composables/useWorkspace";
import {
  MAX_TAB_PANES,
  allPanesEnded,
  suspendedContextText,
  terminalContextText,
  terminalFlagText,
  terminalStateText,
  terminalTone,
} from "../lib/terminal";
import AppIcon from "../components/AppIcon.vue";
import Button from "../components/ui/Button.vue";
import StatusDot from "../components/ui/StatusDot.vue";
import ContextMenu from "../components/ContextMenu.vue";
import type { MenuItem } from "../components/ContextMenu.vue";

const props = defineProps<{ workspace: Workspace; hostedCount?: number }>();
const emit = defineEmits<{ new: []; recover: []; "manage-hosted": [] }>();

const query = ref("");
const menu = ref<{ x: number; y: number; tab: WorkspaceTab } | null>(null);
const renameId = ref("");
const renameValue = ref("");
const renameRefs = new Map<string, HTMLInputElement>();

const terminalTabs = computed(() => props.workspace.terminalTabs.value);
const attachedSessions = computed(() => {
  const sessions = new Set<string>();
  for (const tab of terminalTabs.value) {
    for (const pane of tab.panes) sessions.add(pane.sessionId);
  }
  return sessions;
});
const orphanEntries = computed(() =>
  props.workspace.suspended.value.filter(
    (entry) => !entry.panes.some((pane) => attachedSessions.value.has(pane.sessionId)),
  ),
);
const total = computed(() => terminalTabs.value.length + orphanEntries.value.length);
const searchVisible = computed(() => total.value > 3 || !!query.value.trim());
const normalizedQuery = computed(() => query.value.trim().toLocaleLowerCase());

function matches(values: (string | undefined)[]): boolean {
  const needle = normalizedQuery.value;
  if (!needle) return true;
  return values
    .filter(Boolean)
    .join(" ")
    .toLocaleLowerCase()
    .includes(needle);
}

const filteredTabs = computed(() =>
  terminalTabs.value.filter((tab) =>
    matches([
      tab.title,
      tab.host?.name,
      tab.host?.address,
      tab.projectName,
      tab.dir,
      ...tab.panes.map((pane) => pane.name),
    ]),
  ),
);
const liveTabs = computed(() => filteredTabs.value.filter((tab) => tab.status !== "suspended"));
const sleepingTabs = computed(() => filteredTabs.value.filter((tab) => tab.status === "suspended"));
const visibleOrphans = computed(() =>
  orphanEntries.value.filter((entry) =>
    matches([
      entry.title,
      entry.host.name,
      entry.host.address,
      entry.projectName,
      entry.dir,
      ...entry.panes.map((pane) => pane.name),
    ]),
  ),
);
const hasVisible = computed(
  () => liveTabs.value.length > 0 || sleepingTabs.value.length > 0 || visibleOrphans.value.length > 0,
);

function rowMeta(tab: WorkspaceTab): string {
  return `${terminalContextText(tab)} · ${terminalStateText(tab)}`;
}

function entryMeta(entry: SuspendedTerminal): string {
  return `${suspendedContextText(entry)} · 已挂起`;
}

function select(tab: WorkspaceTab) {
  if (renameId.value === tab.id) return;
  if (tab.status === "suspended") props.workspace.resumeTab(tab.id);
  else props.workspace.activate(tab.id);
}

function selectEntry(entry: SuspendedTerminal) {
  props.workspace.resumeTerminal(entry);
}

function onRowKey(event: KeyboardEvent, tab: WorkspaceTab) {
  if (event.key === "Enter" || event.key === " ") {
    event.preventDefault();
    select(tab);
    return;
  }
  if (event.key === "F2") {
    event.preventDefault();
    startRename(tab);
  }
}

function setRenameRef(id: string, value: unknown) {
  if (value instanceof HTMLInputElement) renameRefs.set(id, value);
  else renameRefs.delete(id);
}

function startRename(tab: WorkspaceTab) {
  renameId.value = tab.id;
  renameValue.value = tab.title;
  void nextTick(() => {
    const input = renameRefs.get(tab.id);
    input?.focus();
    input?.select();
  });
}

function commitRename(tab: WorkspaceTab) {
  if (renameId.value !== tab.id) return;
  const value = renameValue.value.trim();
  renameId.value = "";
  if (value && value !== tab.title) props.workspace.renameTab(tab.id, value);
}

function cancelRename() {
  renameId.value = "";
}

function openContext(event: MouseEvent, tab: WorkspaceTab) {
  event.preventDefault();
  event.stopPropagation();
  menu.value = { x: event.clientX, y: event.clientY, tab };
}

function openMore(event: MouseEvent, tab: WorkspaceTab) {
  event.stopPropagation();
  const rect = (event.currentTarget as HTMLElement).getBoundingClientRect();
  menu.value = { x: Math.round(rect.right - 4), y: Math.round(rect.bottom + 4), tab };
}

function closeMenu() {
  menu.value = null;
}

function endTerminal(tab: WorkspaceTab) {
  if (!window.confirm(`结束“${tab.title}”？远端终端进程也会被终止。`)) return;
  void props.workspace.closeTab(tab.id);
}

const menuItems = computed<MenuItem[]>(() => {
  const tab = menu.value?.tab;
  if (!tab) return [];
  const sleeping = tab.status === "suspended";
  const busy = props.workspace.paneBusy.has(tab.id);
  return [
    { label: "重命名", icon: "edit", action: () => startRename(tab) },
    { separator: true },
    {
      label: "水平分栏",
      icon: "split-h",
      disabled: sleeping || !tab.host || tab.panes.length >= MAX_TAB_PANES || busy,
      action: () => {
        props.workspace.activate(tab.id);
        void props.workspace.split(tab.id, "row");
      },
    },
    {
      label: "垂直分栏",
      icon: "split-v",
      disabled: sleeping || !tab.host || tab.panes.length >= MAX_TAB_PANES || busy,
      action: () => {
        props.workspace.activate(tab.id);
        void props.workspace.split(tab.id, "column");
      },
    },
    { separator: true },
    sleeping
      ? { label: "恢复终端", icon: "refresh", action: () => props.workspace.resumeTab(tab.id) }
      : {
          label: "挂起终端",
          icon: "moon",
          disabled: !tab.host || !tab.panes.length || busy || allPanesEnded(tab),
          action: () => props.workspace.suspendTab(tab.id),
        },
    { label: "结束终端", icon: "x", danger: true, action: () => endTerminal(tab) },
  ];
});
</script>

<template>
  <aside class="terminal-sidebar" aria-label="终端列表">
    <header class="term-side-head">
      <div class="term-side-heading">
        <span>终端</span>
        <span v-if="total" class="term-side-count">{{ total }}</span>
      </div>
      <div class="term-side-actions">
        <button type="button" class="term-side-add" title="找回远端终端" aria-label="找回远端终端" @click="emit('recover')">
          <AppIcon name="refresh" :size="14" />
        </button>
        <button type="button" class="term-side-add" title="新建远程终端" aria-label="新建远程终端" @click="emit('new')">
          <AppIcon name="plus" :size="15" />
        </button>
      </div>
    </header>

    <label v-if="searchVisible" class="term-side-search">
      <AppIcon name="search" :size="13" />
      <input
        v-model="query"
        type="search"
        placeholder="搜索终端、主机或项目"
        aria-label="搜索终端"
        spellcheck="false"
      />
      <button
        v-if="query"
        type="button"
        class="term-side-clear"
        title="清除搜索"
        @click.prevent="query = ''"
      >
        <AppIcon name="x" :size="12" />
      </button>
    </label>

    <div class="term-side-body">
      <section v-if="liveTabs.length" class="term-side-group">
        <h3><span>终端会话</span><span>{{ liveTabs.length }}</span></h3>
        <div
          v-for="tab in liveTabs"
          :key="tab.id"
          class="term-row"
          :class="{ active: workspace.activeId.value === tab.id, editing: renameId === tab.id }"
        >
          <template v-if="renameId === tab.id">
            <StatusDot :tone="terminalTone(tab)" :size="8" />
            <input
              :ref="(value: unknown) => setRenameRef(tab.id, value)"
              v-model="renameValue"
              class="term-rename"
              maxlength="80"
              spellcheck="false"
              aria-label="终端名称"
              @keydown.enter.prevent="commitRename(tab)"
              @keydown.esc.prevent="cancelRename"
              @blur="commitRename(tab)"
            />
          </template>
          <template v-else>
            <button
              type="button"
              class="term-row-main"
              :aria-current="workspace.activeId.value === tab.id ? 'true' : undefined"
              :title="`${tab.title}\n${rowMeta(tab)}\n双击或按 F2 重命名`"
              @click="select(tab)"
              @dblclick.stop="startRename(tab)"
              @keydown="onRowKey($event, tab)"
              @contextmenu="openContext($event, tab)"
            >
              <StatusDot :tone="terminalTone(tab)" :size="8" />
              <span class="term-row-copy">
                <span class="term-row-title-line">
                  <strong class="term-row-title">{{ tab.title }}</strong>
                  <span v-if="terminalFlagText(tab)" class="term-row-flag" :class="terminalTone(tab)">{{ terminalFlagText(tab) }}</span>
                </span>
                <small class="term-row-meta">
                  <span class="term-row-context">{{ terminalContextText(tab) }}</span>
                  <span v-if="!terminalFlagText(tab)" class="term-row-state" :class="terminalTone(tab)">{{ terminalStateText(tab) }}</span>
                </small>
              </span>
            </button>
            <button
              type="button"
              class="term-row-more"
              title="终端操作"
              aria-label="终端操作"
              @click="openMore($event, tab)"
            >
              <AppIcon name="more" :size="14" />
            </button>
          </template>
        </div>
      </section>

      <section v-if="sleepingTabs.length" class="term-side-group">
        <h3><span>已挂起</span><span>{{ sleepingTabs.length }}</span></h3>
        <div
          v-for="tab in sleepingTabs"
          :key="tab.id"
          class="term-row sleeping"
          :class="{ active: workspace.activeId.value === tab.id, editing: renameId === tab.id }"
        >
          <template v-if="renameId === tab.id">
            <StatusDot :tone="terminalTone(tab)" :size="8" />
            <input
              :ref="(value: unknown) => setRenameRef(tab.id, value)"
              v-model="renameValue"
              class="term-rename"
              maxlength="80"
              spellcheck="false"
              aria-label="终端名称"
              @keydown.enter.prevent="commitRename(tab)"
              @keydown.esc.prevent="cancelRename"
              @blur="commitRename(tab)"
            />
          </template>
          <template v-else>
            <button
              type="button"
              class="term-row-main"
              :aria-current="workspace.activeId.value === tab.id ? 'true' : undefined"
              :title="`${tab.title}\n${rowMeta(tab)}`"
              @click="select(tab)"
              @keydown="onRowKey($event, tab)"
              @contextmenu="openContext($event, tab)"
            >
              <StatusDot :tone="terminalTone(tab)" :size="8" />
              <span class="term-row-copy">
                <span class="term-row-title-line">
                  <strong class="term-row-title">{{ tab.title }}</strong>
                </span>
                <small class="term-row-meta">
                  <span class="term-row-context">{{ terminalContextText(tab) }}</span>
                  <span class="term-row-state" :class="terminalTone(tab)">{{ terminalStateText(tab) }}</span>
                </small>
              </span>
            </button>
            <button
              type="button"
              class="term-row-more"
              title="终端操作"
              aria-label="终端操作"
              @click="openMore($event, tab)"
            >
              <AppIcon name="more" :size="14" />
            </button>
          </template>
        </div>
      </section>

      <section v-if="visibleOrphans.length" class="term-side-group">
        <h3><span>可恢复会话</span><span>{{ visibleOrphans.length }}</span></h3>
        <button
          v-for="entry in visibleOrphans"
          :key="entry.id"
          type="button"
          class="term-row-main orphan"
          :title="`${entry.title}\n${entryMeta(entry)}`"
          @click="selectEntry(entry)"
        >
          <StatusDot tone="sleeping" :size="8" />
          <span class="term-row-copy">
            <span class="term-row-title-line">
              <strong class="term-row-title">{{ entry.title }}</strong>
            </span>
            <small class="term-row-meta">
              <span class="term-row-context">{{ suspendedContextText(entry) }}</span>
              <span class="term-row-state sleeping">已挂起</span>
            </small>
          </span>
        </button>
      </section>

      <div v-if="!hasVisible" class="term-side-empty">
        <span class="term-side-empty-icon"><AppIcon name="terminal" :size="20" /></span>
        <template v-if="query.trim()">
          <strong>没有匹配的终端</strong>
          <p>试试终端名称、主机或项目名。</p>
          <Button variant="outline" size="sm" @click="query = ''">清除搜索</Button>
        </template>
        <template v-else>
          <strong>还没有终端</strong>
          <p>新建一个远程终端，它会以远端项目或主机命名。</p>
          <Button size="sm" @click="emit('new')">
            <AppIcon name="plus" :size="13" />新建终端
          </Button>
        </template>
      </div>
    </div>

    <footer class="term-side-foot">
      <button type="button" class="term-side-hosted" @click="emit('manage-hosted')">
        <AppIcon name="server" :size="13" />
        <span>本机托管终端</span>
        <b v-if="hostedCount">{{ hostedCount }}</b>
      </button>
    </footer>

    <ContextMenu
      :open="!!menu"
      :x="menu?.x || 0"
      :y="menu?.y || 0"
      :items="menuItems"
      @close="closeMenu"
    />
  </aside>
</template>

<style scoped>
.terminal-sidebar {
  width: 248px;
  flex: 0 0 248px;
  min-height: 0;
  display: flex;
  flex-direction: column;
  border-right: 1px solid var(--border);
  background: color-mix(in srgb, var(--card) 72%, var(--background));
}
.term-side-head {
  flex: 0 0 auto;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding: 10px 10px 8px 14px;
}
.term-side-actions {
  display: flex;
  align-items: center;
  gap: 2px;
}
.term-side-heading {
  display: flex;
  align-items: center;
  gap: 7px;
  color: var(--foreground);
  font-size: 13px;
  font-weight: 650;
}
.term-side-count {
  min-width: 19px;
  height: 18px;
  display: grid;
  place-items: center;
  padding: 0 5px;
  border-radius: 999px;
  background: var(--secondary);
  color: var(--muted-foreground);
  font-size: 10.5px;
  font-weight: 600;
  font-variant-numeric: tabular-nums;
}
.term-side-add {
  width: 26px;
  height: 26px;
  min-height: 0;
  padding: 0;
  border: 1px solid transparent;
  border-radius: 6px;
  background: transparent;
  color: var(--muted-foreground);
}
.term-side-add:hover {
  border-color: var(--border);
  background: var(--card);
  color: var(--foreground);
}
.term-side-search {
  flex: 0 0 auto;
  display: flex;
  align-items: center;
  gap: 7px;
  height: 32px;
  margin: 0 10px 8px;
  padding: 0 8px;
  border: 1px solid var(--border);
  border-radius: 7px;
  background: var(--card);
  color: var(--muted-foreground);
  transition: border-color 120ms ease, box-shadow 120ms ease;
}
.term-side-search:focus-within {
  border-color: var(--ring);
  box-shadow: 0 0 0 3px color-mix(in srgb, var(--ring) 16%, transparent);
}
.term-side-search input {
  flex: 1 1 auto;
  min-width: 0;
  height: 100%;
  padding: 0;
  border: 0;
  background: transparent;
  color: var(--foreground);
  font-size: 12px;
  outline: none;
  box-shadow: none;
}
.term-side-search input::-webkit-search-cancel-button {
  display: none;
}
.term-side-clear {
  width: 18px;
  height: 18px;
  min-height: 0;
  padding: 0;
  border: 0;
  border-radius: 4px;
  background: transparent;
  color: var(--muted-foreground);
}
.term-side-clear:hover {
  background: var(--secondary);
  color: var(--foreground);
}
.term-side-body {
  flex: 1 1 auto;
  min-height: 0;
  overflow-y: auto;
  padding: 2px 8px 12px;
  scrollbar-width: thin;
  scrollbar-color: var(--border) transparent;
}
.term-side-group + .term-side-group {
  margin-top: 12px;
}
.term-side-group h3 {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin: 0 6px 5px;
  color: var(--muted-foreground);
  font-size: 10.5px;
  font-weight: 600;
  letter-spacing: 0.04em;
}
.term-side-group h3 span:last-child {
  font-variant-numeric: tabular-nums;
}
.term-row {
  position: relative;
  display: flex;
  align-items: stretch;
  border: 1px solid transparent;
  border-radius: 7px;
  transition: background-color 110ms ease, border-color 110ms ease;
}
.term-row + .term-row {
  margin-top: 2px;
}
.term-row:hover {
  background: var(--secondary);
}
.term-row.active {
  border-color: color-mix(in srgb, var(--primary) 22%, var(--border));
  background: color-mix(in srgb, var(--primary) 8%, var(--card));
  box-shadow: inset 2px 0 0 var(--primary);
}
.term-row.editing {
  display: grid;
  grid-template-columns: 14px minmax(0, 1fr);
  align-items: center;
  gap: 8px;
  padding: 6px 8px;
}
.term-row-main {
  flex: 1 1 auto;
  width: 100%;
  min-width: 0;
  min-height: 0;
  height: auto;
  display: grid;
  grid-template-columns: 14px minmax(0, 1fr);
  align-items: center;
  gap: 8px;
  padding: 7px 26px 7px 8px;
  border: 0;
  border-radius: 7px;
  background: transparent;
  color: var(--foreground);
  text-align: left;
}
.term-row-main:hover,
.term-row-main:active {
  background: transparent;
  color: var(--foreground);
}
.term-row-main.orphan {
  width: 100%;
}
.term-row-main.orphan:hover {
  background: var(--secondary);
}
.term-row-main.orphan + .term-row-main.orphan {
  margin-top: 2px;
}
.term-row-copy {
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 2px;
}
.term-row-title-line {
  min-width: 0;
  display: flex;
  align-items: center;
  gap: 6px;
}
.term-row-title {
  min-width: 0;
  overflow: hidden;
  color: var(--foreground);
  font-size: 12.5px;
  font-weight: 600;
  line-height: 1.35;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.term-row.sleeping .term-row-title {
  color: var(--muted-foreground);
}
.term-row-flag {
  flex: 0 0 auto;
  padding: 0 5px;
  border-radius: 999px;
  background: var(--secondary);
  color: var(--muted-foreground);
  font-size: 9.5px;
  font-weight: 600;
  line-height: 16px;
}
.term-row-flag.waiting {
  background: var(--warn-soft);
  color: var(--warn);
}
.term-row-flag.error {
  background: color-mix(in srgb, var(--danger) 12%, transparent);
  color: var(--danger);
}
.term-row-meta {
  display: flex;
  align-items: baseline;
  gap: 5px;
  min-width: 0;
  color: var(--muted-foreground);
  font-size: 10.5px;
  line-height: 1.45;
}
.term-row-context {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.term-row-state {
  flex: 0 0 auto;
  padding-left: 2px;
  white-space: nowrap;
}
.term-row-state.waiting {
  color: var(--warn);
}
.term-row-state.error {
  color: var(--danger);
}
.term-row-state.sleeping {
  color: var(--muted-foreground);
}
.term-row-more {
  position: absolute;
  top: 50%;
  right: 3px;
  width: 22px;
  height: 22px;
  min-height: 0;
  padding: 0;
  transform: translateY(-50%);
  border: 0;
  border-radius: 5px;
  background: transparent;
  color: var(--muted-foreground);
  opacity: 0;
  transition: opacity 100ms ease, background-color 100ms ease;
}
.term-row:hover .term-row-more,
.term-row.active .term-row-more,
.term-row-more:focus-visible {
  opacity: 1;
}
.term-row-more:hover {
  background: var(--card);
  color: var(--foreground);
}
.term-rename {
  width: 100%;
  min-width: 0;
  height: 26px;
  padding: 0 6px;
  border: 1px solid var(--ring);
  border-radius: 5px;
  background: var(--card);
  color: var(--foreground);
  font-size: 12.5px;
  font-weight: 600;
  outline: none;
  box-shadow: 0 0 0 3px color-mix(in srgb, var(--ring) 16%, transparent);
}
.term-side-empty {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 7px;
  padding: 38px 16px 24px;
  text-align: center;
}
.term-side-empty-icon {
  display: grid;
  place-items: center;
  width: 42px;
  height: 42px;
  margin-bottom: 2px;
  border: 1px dashed var(--border);
  border-radius: 10px;
  color: var(--muted-foreground);
}
.term-side-empty strong {
  color: var(--foreground);
  font-size: 12.5px;
  font-weight: 600;
}
.term-side-empty p {
  max-width: 20ch;
  margin: 0;
  color: var(--muted-foreground);
  font-size: 11.5px;
  line-height: 1.6;
}
.term-side-empty :deep(button) {
  margin-top: 4px;
}
.term-side-foot {
  flex: 0 0 auto;
  padding: 8px 10px;
  border-top: 1px solid var(--border);
}
.term-side-hosted {
  width: 100%;
  height: 30px;
  min-height: 0;
  gap: 7px;
  padding: 0 8px;
  border: 1px solid var(--border);
  border-radius: 6px;
  background: transparent;
  color: var(--muted-foreground);
  font-size: 11.5px;
}
.term-side-hosted:hover {
  background: var(--secondary);
  color: var(--foreground);
}
.term-side-hosted span {
  flex: 1 1 auto;
  text-align: left;
}
.term-side-hosted b {
  color: var(--primary-text);
  font-variant-numeric: tabular-nums;
}
@media (max-width: 1120px) {
  .terminal-sidebar {
    width: 220px;
    flex-basis: 220px;
  }
}
</style>
