<script setup lang="ts">
import { computed, ref } from "vue";
import AppIcon from "../components/AppIcon.vue";
import ContextMenu from "../components/ContextMenu.vue";
import type { MenuItem } from "../components/ContextMenu.vue";
import type { Workspace, QuickCommand } from "../composables/useWorkspace";

const props = defineProps<{ workspace: Workspace }>();
const emit = defineEmits<{ close: [] }>();
const search = ref("");
const menu = ref<{ x: number; y: number; id: string } | null>(null);
const editing = ref<QuickCommand | null>(null);
const vars = ref<{ key: string; value: string }[]>([]);
const pending = ref<{ command: string; enter: boolean } | null>(null);

const groups = computed(() => {
  const map = new Map<string, QuickCommand[]>();
  for (const item of props.workspace.quickCommands.value) {
    if (search.value && !(item.name + item.command).toLowerCase().includes(search.value.toLowerCase())) continue;
    const key = item.group || "默认";
    if (!map.has(key)) map.set(key, []);
    map.get(key)!.push(item);
  }
  return [...map.entries()];
});

function blank(): QuickCommand {
  return { id: "qc-" + Date.now().toString(36), name: "", command: "", group: "日常" };
}

function openNew() {
  editing.value = blank();
}
function openEdit(item: QuickCommand) {
  editing.value = { ...item };
  menu.value = null;
}
function save() {
  const item = editing.value;
  if (!item) return;
  if (!item.name.trim() || !item.command.trim()) return;
  const list = props.workspace.quickCommands.value;
  const index = list.findIndex((v) => v.id === item.id);
  if (index >= 0) list[index] = { ...item, name: item.name.trim() };
  else list.push({ ...item, name: item.name.trim() });
  props.workspace.saveQuick();
  editing.value = null;
}
function remove(id: string) {
  props.workspace.quickCommands.value = props.workspace.quickCommands.value.filter((v) => v.id !== id);
  props.workspace.saveQuick();
  menu.value = null;
}

function placeholders(command: string) {
  return [...command.matchAll(/\{\{\s*([\w.-]+)\s*\}\}/g)].map((m) => m[1]);
}

function execute(item: QuickCommand, enter = true) {
  const names = [...new Set(placeholders(item.command))];
  if (names.length) {
    vars.value = names.map((key) => ({ key, value: "" }));
    pending.value = { command: item.command, enter };
    return;
  }
  props.workspace.sendToActive(item.command, enter);
}
function applyVars() {
  if (!pending.value) return;
  let command = pending.value.command;
  for (const item of vars.value) command = command.replace(new RegExp(`\\{\\{\\s*${item.key}\\s*\\}\\}`, "g"), item.value);
  props.workspace.sendToActive(command, pending.value.enter);
  vars.value = [];
  pending.value = null;
}

function openMenu(event: MouseEvent, id: string) {
  event.preventDefault();
  menu.value = { x: event.clientX, y: event.clientY, id };
}
function copy(item: QuickCommand) {
  navigator.clipboard?.writeText(item.command).catch(() => {});
  menu.value = null;
}

const menuItems = computed<MenuItem[]>(() => {
  const item = props.workspace.quickCommands.value.find((value) => value.id === menu.value?.id);
  if (!item) return [];
  return [
    { label: "立即执行", icon: "play", action: () => execute(item, true) },
    { label: "粘贴到终端", icon: "paste", action: () => execute(item, false) },
    { label: "复制命令", icon: "copy", action: () => copy(item) },
    { label: "编辑", icon: "settings", action: () => openEdit(item) },
    { separator: true },
    { label: "删除", icon: "trash", danger: true, action: () => remove(item.id) },
  ];
});
</script>

<template>
  <aside class="quick-dock" @click="menu = null">
    <header>
      <strong>快捷命令</strong>
      <div>
        <button title="新建命令" @click="openNew"><AppIcon name="plus" :size="14" /></button>
        <button title="关闭" @click="emit('close')"><AppIcon name="x" :size="14" /></button>
      </div>
    </header>
    <div class="quick-search">
      <input v-model="search" placeholder="搜索命令" spellcheck="false" />
    </div>
    <div class="quick-list">
      <div v-for="[group, items] in groups" :key="group" class="quick-group">
        <div class="quick-group-head"><span>{{ group }}</span><small>{{ items.length }}</small></div>
        <button
          v-for="item in items"
          :key="item.id"
          class="quick-item"
          @click="execute(item)"
          @contextmenu="openMenu($event, item.id)"
        >
          <span class="quick-name">{{ item.name }}</span>
          <span class="quick-cmd">{{ item.command }}</span>
        </button>
      </div>
      <div v-if="!groups.length" class="quick-empty">没有匹配的命令</div>
    </div>
    <footer>
      <span>单击执行 · 右键更多</span>
    </footer>

    <ContextMenu :open="!!menu" :x="menu?.x || 0" :y="menu?.y || 0" :items="menuItems" @close="menu = null" />

    <Teleport to="body">
    <div v-if="editing" class="quick-editor-mask" @click.self="editing = null">
      <div class="quick-editor">
        <h4>{{ workspace.quickCommands.value.some((v) => v.id === editing!.id) ? "编辑命令" : "新建命令" }}</h4>
        <label>名称</label>
        <input v-model="editing.name" placeholder="例如：查看日志" />
        <label>分组</label>
        <input v-model="editing.group" placeholder="日常" />
        <label>命令内容（可用 <code>&#123;&#123;name&#125;&#125;</code> 变量）</label>
        <textarea v-model="editing.command" rows="5" placeholder="tail -f /var/log/syslog" spellcheck="false"></textarea>
        <footer>
          <button @click="editing = null">取消</button>
          <button class="primary" @click="save">保存</button>
        </footer>
      </div>
    </div>

    <div v-if="pending" class="quick-editor-mask" @click.self="pending = null">
      <div class="quick-editor">
        <h4>命令变量</h4>
        <label v-for="item in vars" :key="item.key">{{ item.key }}</label>
        <input v-for="item in vars" :key="'i' + item.key" v-model="item.value" />
        <footer>
          <button @click="pending = null">取消</button>
          <button class="primary" @click="applyVars">发送</button>
        </footer>
      </div>
    </div>
    </Teleport>
  </aside>
</template>

<style scoped>
.quick-dock {
  width: 286px;
  flex: 0 0 286px;
  display: flex;
  flex-direction: column;
  min-height: 0;
  background: var(--surface);
  border-left: 1px solid var(--surface-3);
}
.quick-dock > header {
  height: 38px;
  flex: 0 0 38px;
  padding: 0 8px 0 14px;
  display: flex;
  align-items: center;
  justify-content: space-between;
  border-bottom: 1px solid var(--surface-3);
  font-size: 14px;
  color: var(--text);
}
.quick-dock > header div {
  display: flex;
  gap: 2px;
}
.quick-dock > header button {
  width: 24px;
  height: 24px;
  min-height: 0;
  padding: 0;
  background: transparent;
  color: var(--muted-foreground);
  border-radius: 4px;
}
.quick-dock > header button:hover {
  background: var(--line-soft);
}
.quick-search {
  padding: 8px 10px;
}
.quick-search input {
  width: 100%;
  height: 34px;
  border-radius: 6px;
  border: 1px solid var(--line);
  background: var(--surface);
  color: var(--text);
  padding: 0 10px;
  font-size: 14px;
  outline: none;
}
.quick-list {
  flex: 1;
  overflow: auto;
  padding: 0 8px 10px;
}
.quick-group-head {
  display: flex;
  justify-content: space-between;
  padding: 10px 6px 5px;
  color: var(--muted-foreground);
  font-size: 13px;
}
.quick-item {
  width: 100%;
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 3px;
  padding: 7px 8px;
  min-height: 0;
  border-radius: 6px;
  background: transparent;
  text-align: left;
}
.quick-item:hover {
  background: var(--surface-3);
}
.quick-name {
  color: var(--text);
  font-size: 14px;
}
.quick-cmd {
  color: var(--muted-foreground);
  font: 10.5px "Cascadia Mono", Consolas, monospace;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
  max-width: 100%;
}
.quick-empty {
  padding: 24px 0;
  text-align: center;
  color: var(--muted-foreground);
  font-size: 14px;
}
.quick-dock > footer {
  border-top: 1px solid var(--surface-3);
  padding: 7px 12px;
  color: var(--muted-foreground);
  font-size: 13px;
}
.quick-editor-mask {
  position: fixed;
  inset: 0;
  z-index: 300;
  display: grid;
  place-items: center;
  background: #0f172a661a;
}
.quick-editor {
  width: min(460px, 86%);
  padding: 20px;
  border-radius: 11px;
  background: var(--surface-2);
  border: 1px solid var(--line-strong);
  box-shadow: 0 24px 60px #000a;
}
.quick-editor h4 {
  margin: 0 0 14px;
  color: var(--text);
  font-size: 15.5px;
}
.quick-editor label {
  display: block;
  margin: 10px 0 5px;
  color: var(--muted-2);
  font-size: 13px;
}
.quick-editor input,
.quick-editor textarea {
  width: 100%;
  border: 1px solid var(--line-strong);
  border-radius: 6px;
  background: var(--surface);
  color: var(--text);
  padding: 8px 10px;
  font-size: 14px;
  outline: none;
}
.quick-editor textarea {
  font-family: "Cascadia Mono", Consolas, monospace;
  resize: vertical;
}
.quick-editor footer {
  display: flex;
  justify-content: flex-end;
  gap: 8px;
  margin-top: 16px;
}
</style>


