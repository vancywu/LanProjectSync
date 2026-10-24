<script setup lang="ts">
import { computed, nextTick, ref, watch } from "vue";
import AppIcon from "../components/AppIcon.vue";
import Dialog from "../components/ui/Dialog.vue";
import * as api from "../api";
import type { Workspace } from "../composables/useWorkspace";

const props = defineProps<{ open: boolean; workspace: Workspace; devices: api.Peer[] }>();
const emit = defineEmits<{ close: []; notify: [text: string]; connect: [address: string]; newHost: []; settings: [] }>();
const query = ref("");
const index = ref(0);
const input = ref<HTMLInputElement>();

type Item = { id: string; label: string; hint: string; icon: string; group: string; run: () => void };

const items = computed<Item[]>(() => {
  const list: Item[] = [];
  const seen = new Set<string>();
  for (const device of props.devices) {
    const key = device.id || device.address;
    if (seen.has(key)) continue;
    seen.add(key);
    list.push({
      id: "host-" + key,
      label: device.name || device.address,
      hint: device.address + (device.connected ? " · 已连接" : ""),
      icon: "server",
      group: "主机",
      run: () => {
        emit("close");
        void props.workspace.openTerminal({ key, name: device.name || device.address, address: device.address, online: true });
      },
    });
  }
  const utility = [
    ["连接中心", "server", () => props.workspace.openUtility("center")],
    ["项目同步", "sync", () => props.workspace.openUtility("sync")],
    ["文件工作区", "folder-open", () => props.workspace.openUtility("files")],
    ["接收申请", "inbox", () => props.workspace.openUtility("receive")],
    ["历史记录", "clock", () => props.workspace.openUtility("history")],
  ] as const;
  for (const [label, icon, run] of utility) {
    list.push({ id: "go-" + label, label, hint: "打开工作区", icon, group: "导航", run: () => { emit("close"); run(); } });
  }
  list.push({ id: "new-host", label: "添加局域网主机", hint: "手动输入 IP 地址", icon: "plus", group: "操作", run: () => { emit("close"); emit("newHost"); } });
  list.push({ id: "settings", label: "打开设置", hint: "Ctrl + ,", icon: "settings", group: "操作", run: () => { emit("close"); emit("settings"); } });
  list.push({
    id: "browser",
    label: "在浏览器中打开",
    hint: "与桌面端共用同步能力",
    icon: "network",
    group: "操作",
    run: () => {
      emit("close");
      void api.action({ action: "open-browser" });
    },
  });
  return list;
});

const filtered = computed(() => {
  const keyword = query.value.trim().toLowerCase();
  if (!keyword) return items.value.slice(0, 30);
  return items.value.filter((item) => (item.label + " " + item.hint).toLowerCase().includes(keyword)).slice(0, 30);
});

watch(filtered, () => (index.value = 0));
watch(
  () => props.open,
  async (open) => {
    if (!open) return;
    query.value = "";
    index.value = 0;
    await nextTick();
    input.value?.focus();
  },
);

function move(delta: number) {
  if (!filtered.value.length) return;
  index.value = (index.value + delta + filtered.value.length) % filtered.value.length;
}
function run() {
  filtered.value[index.value]?.run();
}
</script>

<template>
  <Dialog
    :open="open"
    title="命令面板"
    bare
    class="w-[min(640px,90vw)] gap-0 overflow-hidden p-0"
    @update:open="(value: boolean) => { if (!value) emit('close'); }"
  >
    <div class="palette">
      <div class="palette-input">
        <AppIcon name="search" :size="17" />
        <input
          ref="input"
          v-model="query"
          placeholder="搜索主机、工作区或操作…"
          spellcheck="false"
          @keydown.down.prevent="move(1)"
          @keydown.up.prevent="move(-1)"
          @keydown.enter.prevent="run()"
          @keydown.esc.prevent="emit('close')"
        />
        <kbd>ESC</kbd>
      </div>
      <div class="palette-list">
        <template v-for="(item, i) in filtered" :key="item.id">
          <div v-if="i === 0 || filtered[i - 1].group !== item.group" class="palette-group">{{ item.group }}</div>
          <button class="palette-item" :class="{ active: i === index }" @mouseenter="index = i" @click="item.run()">
            <AppIcon :name="item.icon" :size="15" />
            <span class="palette-label">{{ item.label }}</span>
            <span class="palette-hint">{{ item.hint }}</span>
          </button>
        </template>
        <div v-if="!filtered.length" class="palette-empty">没有匹配项</div>
      </div>
      <footer>
        <span><kbd>↑</kbd><kbd>↓</kbd> 选择</span>
        <span><kbd>Enter</kbd> 打开</span>
        <span><kbd>Esc</kbd> 关闭</span>
      </footer>
    </div>
  </Dialog>
</template>

<style scoped>
.palette {
  height: fit-content;
  min-height: 0;
  max-height: 70vh;
  display: flex;
  flex-direction: column;
  overflow: hidden;
}
.palette-input {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 12px 14px;
  border-bottom: 1px solid var(--line);
  color: var(--muted-2);
}
.palette-input input {
  flex: 1;
  height: 26px;
  border: 0;
  background: transparent;
  color: var(--text);
  font-size: 15.5px;
  outline: none;
}
.palette-input kbd,
.palette footer kbd {
  padding: 1px 5px;
  border-radius: 4px;
  background: var(--line-soft);
  border: 1px solid var(--line-strong);
  color: var(--muted-2);
  font: 9.5px "Cascadia Mono", Consolas, monospace;
}
.palette-list {
  overflow: auto;
  padding: 6px;
  min-height: 100px;
}
.palette-group {
  padding: 8px 10px 4px;
  color: var(--muted-foreground);
  font-size: 12.5px;
  letter-spacing: 0.08em;
}
.palette-item {
  width: 100%;
  height: 34px;
  min-height: 0;
  justify-content: flex-start;
  gap: 10px;
  padding: 0 10px;
  border-radius: 6px;
  background: transparent;
  color: var(--text-2);
  font-size: 14px;
}
.palette-item.active {
  background: var(--accent-soft);
  color: var(--accent-strong);
}
.palette-item.active :deep(.app-icon) {
  color: var(--accent);
}
.palette-label {
  flex: 0 0 auto;
}
.palette-hint {
  margin-left: auto;
  color: var(--muted-foreground);
  font-size: 13px;
  max-width: 55%;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.palette-empty {
  padding: 30px;
  text-align: center;
  color: var(--muted-foreground);
  font-size: 14px;
}
.palette footer {
  display: flex;
  gap: 16px;
  padding: 7px 14px;
  border-top: 1px solid var(--line);
  color: var(--muted-2);
  font-size: 13px;
}
.palette footer span {
  display: flex;
  align-items: center;
  gap: 4px;
}
.palette-input input,
.palette-input input:focus,
.palette-input input:focus-visible {
  border: 0;
  outline: none;
  box-shadow: none;
}</style>




