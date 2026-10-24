<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from "vue";
import AppIcon from "../components/AppIcon.vue";
import Button from "../components/ui/Button.vue";
import ContextMenu from "../components/ContextMenu.vue";
import type { MenuItem } from "../components/ContextMenu.vue";
import * as api from "../api";
import type { HostRef, Workspace } from "../composables/useWorkspace";

const props = defineProps<{
  workspace: Workspace;
  devices: api.Peer[];
  connectedKey: string;
  collapsed: boolean;
}>();
const emit = defineEmits<{
  notify: [text: string];
  connect: [address: string];
  sync: [host: HostRef];
  send: [host: HostRef, kind: "file" | "directory"];
  newHost: [];
}>();

type Host = {
  key: string;
  name: string;
  address: string;
  online: boolean;
  verified: boolean;
  favorite: boolean;
  connected: boolean;
};

const section = ref<Record<string, boolean>>({ all: true, favorite: true });
const menu = ref<{ x: number; y: number; key: string } | null>(null);
const tick = ref(Date.now());
let timer: ReturnType<typeof setInterval> | undefined;

const hosts = computed<Host[]>(() => {
  const now = tick.value / 1000;
  return props.devices
    .map((device) => ({
      key: device.id || device.address,
      name: device.name || device.address,
      address: device.address,
      online: now - (device.seen || 0) < 14,
      verified: device.verified,
      favorite: device.favorite,
      connected: device.connected || (device.id || device.address) === props.connectedKey,
    }))
    .sort((a, b) => {
      if (a.online !== b.online) return a.online ? -1 : 1;
      if (a.favorite !== b.favorite) return a.favorite ? -1 : 1;
      return a.name.localeCompare(b.name, "zh-CN");
    });
});
const favorites = computed(() => hosts.value.filter((host) => host.favorite));

function toggle(key: string) {
  section.value[key] = !section.value[key];
}
function hostRef(host: Host): HostRef {
  return { key: host.key, name: host.name, address: host.address, online: host.online };
}
async function openTerminal(host: Host) {
  if (!host.verified) {
    emit("connect", host.address);
    emit("notify", "首次连接需要配对，请输入对方配对码");
    return;
  }
  await props.workspace.openTerminal(hostRef(host));
  menu.value = null;
}
function connectSync(host: Host) {
  if (!host.connected) emit("connect", host.address);
  emit("sync", hostRef(host));
  menu.value = null;
}
async function favorite(host: Host) {
  await api.action({ action: "favorite", address: host.address });
  menu.value = null;
}
function openMenu(event: MouseEvent, host: Host) {
  event.preventDefault();
  menu.value = { x: event.clientX, y: event.clientY, key: host.key };
}
function copyAddress(host: Host) {
  navigator.clipboard?.writeText(host.address).catch(() => {});
  menu.value = null;
}
const menuHost = computed(() => hosts.value.find((host) => host.key === menu.value?.key));
const menuItems = computed<MenuItem[]>(() => {
  const host = menuHost.value;
  if (!host) return [];
  return [
    { label: "打开终端", icon: "terminal", action: () => void openTerminal(host) },
    { label: "项目同步", icon: "sync", action: () => connectSync(host) },
    { label: "发送文件", icon: "file-text", action: () => emit("send", hostRef(host), "file") },
    { label: "发送文件夹", icon: "folder", action: () => emit("send", hostRef(host), "directory") },
    { separator: true },
    { label: host.favorite ? "取消收藏" : "加入收藏", icon: "star", action: () => void favorite(host) },
    { label: "复制地址", icon: "copy", action: () => copyAddress(host) },
  ];
});

onMounted(() => {
  timer = setInterval(() => (tick.value = Date.now()), 10000);
});
onUnmounted(() => clearInterval(timer));
</script>

<template>
  <aside class="host-side" :class="{ collapsed }" @click="menu = null">
    <div class="side-head">
      <span class="side-title">主机</span>
      <Button variant="outline" size="sm" class="ml-auto" title="添加主机" @click="emit('newHost')">
        <AppIcon name="plus" :size="13" />主机
      </Button>
    </div>

    <div class="side-scroll">
      <div class="tree-section">
        <button class="tree-head" @click="toggle('all')">
          <AppIcon name="chevron-right" :size="11" class="caret" :class="{ open: section.all }" />
          <span>全部主机</span>
          <small>{{ hosts.length }}</small>
        </button>
        <div v-if="section.all" class="tree-children">
          <button
            v-for="host in hosts"
            :key="host.key"
            class="host-item"
            :class="{ active: host.key === connectedKey }"
            @click="openTerminal(host)"
            @contextmenu="openMenu($event, host)"
          >
            <i class="status-dot" :class="{ online: host.online }"></i>
            <span class="host-name">{{ host.name }}</span>
            <span v-if="host.favorite" class="fav">★</span>
          </button>
          <div v-if="!hosts.length" class="tree-empty">正在搜索局域网主机…</div>
        </div>
      </div>

      <div v-if="favorites.length" class="tree-section">
        <button class="tree-head" @click="toggle('favorite')">
          <AppIcon name="chevron-right" :size="11" class="caret" :class="{ open: section.favorite }" />
          <span>收藏</span>
          <small>{{ favorites.length }}</small>
        </button>
        <div v-if="section.favorite" class="tree-children">
          <button v-for="host in favorites" :key="'f-' + host.key" class="host-item" @click="openTerminal(host)" @contextmenu="openMenu($event, host)">
            <i class="status-dot" :class="{ online: host.online }"></i><span class="host-name">{{ host.name }}</span>
          </button>
        </div>
      </div>
    </div>

    <ContextMenu :open="!!menu" :x="menu?.x || 0" :y="menu?.y || 0" :items="menuItems" @close="menu = null" />
  </aside>
</template>

<style scoped>
.host-side {
  width: 260px;
  flex: 0 0 260px;
  display: flex;
  flex-direction: column;
  min-height: 0;
  background: var(--surface-2);
  border-right: 1px solid var(--line-soft);
}
.host-side.collapsed {
  display: none;
}
.side-head {
  height: 42px;
  flex: 0 0 42px;
  display: flex;
  align-items: center;
  gap: 7px;
  padding: 0 8px 0 12px;
  border-bottom: 1px solid var(--surface-3);
}
.side-title {
  font-size: 13.5px;
  color: var(--text-2);
  font-weight: 600;
}
.side-head .add {
  margin-left: auto;
  height: 24px;
  min-height: 0;
  padding: 0 8px;
  font-size: 13px;
  color: var(--accent-strong);
  background: var(--accent-soft);
  border: 1px solid var(--accent-soft);
}
.side-scroll {
  flex: 1;
  overflow: auto;
  padding: 8px 8px 10px;
}
.tree-section {
  margin-bottom: 2px;
}
.tree-head {
  width: 100%;
  height: 32px;
  min-height: 0;
  padding: 0 6px;
  justify-content: flex-start;
  gap: 6px;
  border-radius: 4px;
  background: transparent;
  color: var(--muted-foreground);
  font-size: 13px;
}
.tree-head:hover {
  background: var(--surface-3);
}
.caret {
  color: var(--muted-2);
  transition: transform 0.12s;
}
.caret.open {
  transform: rotate(90deg);
}
.tree-head small {
  margin-left: auto;
  color: var(--muted-2);
  font-size: 12.5px;
}
.tree-children {
  padding: 2px 0 6px;
}
.host-item {
  width: 100%;
  height: 32px;
  min-height: 0;
  padding: 0 6px 0 23px;
  justify-content: flex-start;
  gap: 7px;
  border-radius: 4px;
  background: transparent;
  color: var(--muted-foreground);
  font-size: 13px;
}
.host-item:hover {
  background: var(--surface-3);
  color: var(--text);
}
.host-item.active {
  background: var(--surface-3);
  color: var(--primary-text);
  font-weight: 600;
  box-shadow: inset 2px 0 0 var(--accent);
}
.status-dot {
  width: 5px;
  height: 5px;
  border-radius: 50%;
  background: var(--muted);
  flex: 0 0 auto;
}
.status-dot.online {
  background: var(--accent);
}
.host-name {
  flex: 1;
  text-align: left;
  overflow: hidden;
  white-space: nowrap;
  text-overflow: ellipsis;
}
.fav {
  color: var(--warn);
  font-size: 12.5px;
}
.tree-empty {
  padding: 5px 24px;
  color: var(--muted-foreground);
  font-size: 13px;
}
</style>


