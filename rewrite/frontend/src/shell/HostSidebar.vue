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
  <section class="host-side" :class="{ collapsed }" @click="menu = null">
    <div class="side-head">
      <div class="device-heading"><span class="side-title">附近设备</span><small>{{ hosts.length }}</small></div>
      <Button variant="ghost" size="icon" class="device-add" title="手动连接设备" @click="emit('newHost')">
        <AppIcon name="plus" :size="15" />
      </Button>
    </div>

    <div class="side-scroll">
      <div class="tree-section">
        <button class="tree-head" @click="toggle('all')">
          <AppIcon name="chevron-right" :size="11" class="caret" :class="{ open: section.all }" />
          <span>设备列表</span>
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
            <span class="host-copy"><span class="host-name">{{ host.name }}</span><small>{{ host.connected ? '已连接' : host.online ? '在线' : '离线' }}</small></span>
            <span v-if="host.connected" class="connected-mark"><AppIcon name="check" :size="12" /></span>
            <AppIcon v-else-if="host.favorite" name="star" :size="13" class="fav" />
          </button>
        </div>
      </div>

      <div v-if="!hosts.length" class="host-empty">
        <span class="empty-orbit"><AppIcon name="network" :size="17" /></span>
        <strong>正在查找设备</strong>
        <small>请确认两台设备连接在同一局域网</small>
        <button type="button" @click="emit('newHost')">手动输入地址</button>
      </div>
      <div v-else-if="!favorites.length" class="host-tip">右键设备可打开快捷操作</div>
    </div>

    <ContextMenu :open="!!menu" :x="menu?.x || 0" :y="menu?.y || 0" :items="menuItems" @close="menu = null" />
  </section>
</template>

<style scoped>
.host-side {
  width: auto;
  flex: 1 1 auto;
  min-height: 0;
  display: flex;
  flex-direction: column;
  padding: 10px 12px 8px;
  background: transparent;
}
.host-side.collapsed {
  display: none;
}
.side-head {
  min-height: 38px;
  flex: 0 0 auto;
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 0 4px 8px;
  border-bottom: 1px solid var(--border);
}
.device-heading { display: flex; align-items: center; gap: 8px; }
.side-title {
  font-size: 12px;
  color: var(--foreground);
  font-weight: 600;
}
.device-heading small { color: var(--muted-foreground); font-size: 11px; }
.device-add { width: 28px; min-height: 28px; height: 28px; color: var(--muted-foreground); }
.side-scroll {
  flex: 1;
  min-height: 0;
  overflow: auto;
  padding: 6px 0 8px;
}
.tree-section {
  margin-bottom: 0;
}
.tree-head {
  width: 100%;
  height: 30px;
  min-height: 30px;
  padding: 0 5px;
  justify-content: flex-start;
  gap: 7px;
  border-radius: 6px;
  background: transparent;
  color: var(--muted-foreground);
  font-size: 11px;
  font-weight: 600;
}
.tree-head:hover {
  background: var(--secondary);
}
.caret {
  color: var(--muted-foreground);
  transition: transform 0.12s;
}
.caret.open {
  transform: rotate(90deg);
}
.tree-head small {
  margin-left: auto;
  color: var(--muted-foreground);
  font-size: 11px;
}
.tree-children {
  padding: 4px 0;
}
.host-item {
  width: 100%;
  min-height: 48px;
  height: auto;
  padding: 7px 8px;
  justify-content: flex-start;
  gap: 10px;
  border-radius: 9px;
  background: transparent;
  color: var(--muted-foreground);
  font-size: 12px;
}
.host-item:hover {
  background: var(--secondary);
  color: var(--foreground);
}
.host-item.active {
  background: color-mix(in srgb, var(--primary) 9%, var(--card));
  color: var(--foreground);
  border: 1px solid color-mix(in srgb, var(--primary) 15%, transparent);
}
.host-copy { min-width: 0; flex: 1; display: flex; flex-direction: column; align-items: flex-start; gap: 2px; }
.status-dot {
  width: 8px;
  height: 8px;
  border-radius: 50%;
  background: var(--slate-8);
  flex: 0 0 auto;
}
.status-dot.online {
  background: var(--primary);
  box-shadow: 0 0 0 3px color-mix(in srgb, var(--primary) 13%, transparent);
}
.host-name {
  width: 100%;
  text-align: left;
  overflow: hidden;
  white-space: nowrap;
  text-overflow: ellipsis;
  color: inherit;
  font-weight: 600;
}
.host-copy small { color: var(--muted-foreground); font-size: 10px; }
.connected-mark { width: 21px; height: 21px; display: grid; place-items: center; border-radius: 50%; background: color-mix(in srgb, var(--primary) 13%, transparent); color: var(--primary-text); }
.fav {
  color: var(--amber-9);
  flex: 0 0 auto;
}
.tree-empty {
  padding: 8px;
  color: var(--muted-foreground);
  font-size: 11px;
}
.host-empty { min-height: 168px; display: flex; flex-direction: column; align-items: center; justify-content: center; gap: 5px; text-align: center; padding: 14px 4px; }
.empty-orbit { width: 34px; height: 34px; display: grid; place-items: center; margin-bottom: 3px; border-radius: 11px; background: var(--secondary); color: var(--primary-text); }
.host-empty strong { color: var(--foreground); font-size: 11px; font-weight: 600; }
.host-empty small, .host-tip { color: var(--muted-foreground); font-size: 10px; line-height: 1.5; }
.host-empty button { height: 25px; min-height: 25px; margin-top: 5px; padding: 0 9px; border: 1px solid var(--border); border-radius: 6px; background: var(--card); color: var(--primary-text); font-size: 10px; }
.host-tip { padding: 7px 6px; border-top: 1px solid var(--border); }
</style>


