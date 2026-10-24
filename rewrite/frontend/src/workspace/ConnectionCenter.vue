<script setup lang="ts">
import { computed, onMounted, ref, watch } from "vue";
import AppIcon from "../components/AppIcon.vue";
import Button from "../components/ui/Button.vue";
import Input from "../components/ui/Input.vue";
import ContextMenu from "../components/ContextMenu.vue";
import type { MenuItem } from "../components/ContextMenu.vue";
import * as api from "../api";
import type { Workspace, HostRef } from "../composables/useWorkspace";

const props = defineProps<{
  workspace: Workspace;
  devices: api.Peer[];
  connectedKey: string;
}>();
const emit = defineEmits<{ notify: [text: string]; connect: [address: string]; sync: [host: HostRef]; files: [host: HostRef]; send: [host: HostRef, kind: "file" | "directory"] }>();

type Row = {
  key: string;
  id: string;
  name: string;
  address: string;
  online: boolean;
  verified: boolean;
  favorite: boolean;
  connected: boolean;
  seen: number;
  projects: number;
  latency: number;
  platform: string;
  version: string;
  cores: number;
  memory: number;
  disk: number;
  infoState: "idle" | "loading" | "ready" | "error";
};

const search = ref("");
const menu = ref<{ x: number; y: number; key: string } | null>(null);
const manual = ref(false);
const manualAddress = ref("");
const manualName = ref("");
const showInfo = ref(true);
const refreshing = ref(false);
const metricsCache = new Map<string, { at: number; data: api.HostMetrics; latency: number }>();
const tick = ref(Date.now());

const rows = computed<Row[]>(() => {
  const now = tick.value / 1000;
  return props.devices.map((device) => {
    const key = device.id || device.address;
    const cached = metricsCache.get(key);
    return {
      key,
      id: device.id,
      name: device.name || device.address,
      address: device.address,
      online: now - (device.seen || 0) < 14,
      verified: device.verified,
      favorite: device.favorite,
      connected: device.connected || key === props.connectedKey,
      seen: device.seen,
      projects: 0,
      latency: cached?.latency || 0,
      platform: cached?.data.host.platform || "Windows",
      version: cached?.data.host.version || "",
      cores: cached?.data.host.cores || cached?.data.cpu.cores || 0,
      memory: cached?.data.host.memory || 0,
      disk: cached?.data.disks.reduce((sum, disk) => sum + disk.total, 0) || 0,
      infoState: cached ? "ready" : "idle",
    };
  });
});

const visibleRows = computed(() => {
  const keyword = search.value.trim().toLowerCase();
  return rows.value
    .filter((row) => !keyword || (row.name + " " + row.address).toLowerCase().includes(keyword))
    .sort((a, b) => {
      if (a.online !== b.online) return a.online ? -1 : 1;
      if (a.favorite !== b.favorite) return a.favorite ? -1 : 1;
      return a.name.localeCompare(b.name, "zh-CN");
    });
});

function human(value: number) {
  if (!value) return "";
  const units = ["B", "KB", "MB", "GB", "TB"];
  let index = 0;
  while (value >= 1024 && index < units.length - 1) {
    value /= 1024;
    index++;
  }
  return value.toFixed(index > 1 ? 0 : 1) + units[index];
}
function seenText(seconds: number) {
  if (!seconds) return "从未连接";
  const delta = Math.max(0, Date.now() / 1000 - seconds);
  if (delta < 15) return "在线";
  if (delta < 60) return `${Math.floor(delta)} 秒前`;
  if (delta < 3600) return `${Math.floor(delta / 60)} 分钟前`;
  if (delta < 86400) return `${Math.floor(delta / 3600)} 小时前`;
  return `${Math.floor(delta / 86400)} 天前`;
}
function hostRef(row: Row): HostRef {
  return { key: row.key, name: row.name, address: row.address, online: row.online };
}

async function refreshMetrics(force = false) {
  refreshing.value = true;
  const targets = visibleRows.value.filter((row) => row.online && row.verified).slice(0, 12);
  await Promise.all(
    targets.map(async (row) => {
      const cached = metricsCache.get(row.key);
      const needsMetrics = force || !cached || Date.now() - cached.at > 60000;
      const [ping, metrics] = await Promise.allSettled([
        api.pingHost(row.key),
        needsMetrics ? api.hostMetrics(row.key) : Promise.resolve(cached?.data),
      ]);
      const latency = ping.status === "fulfilled" ? ping.value : 0;
      const data = metrics.status === "fulfilled" && metrics.value ? metrics.value : cached?.data;
      if (data) metricsCache.set(row.key, { at: needsMetrics ? Date.now() : cached?.at || Date.now(), data, latency });
    }),
  );
  refreshing.value = false;
  tick.value = Date.now();
}

async function openTerminal(row: Row) {
  if (!row.verified) {
    emit("connect", row.address);
    emit("notify", "首次连接需要配对，请在弹窗中输入对方配对码");
    return;
  }
  await props.workspace.openTerminal(hostRef(row));
}
async function connectSync(row: Row) {
  if (!row.verified) {
    emit("connect", row.address);
    return;
  }
  if (!row.connected) emit("connect", row.address);
  emit("sync", hostRef(row));
}
async function openFiles(row: Row) {
  if (!row.connected) emit("connect", row.address);
  emit("files", hostRef(row));
}
async function favorite(row: Row) {
  await api.action({ action: "favorite", address: row.address });
  emit("notify", row.favorite ? "已取消收藏" : "已加入收藏");
  menu.value = null;
}
function copyAddress(row: Row) {
  navigator.clipboard?.writeText(row.address).catch(() => {});
  menu.value = null;
}
function openMenu(event: MouseEvent, row: Row) {
  event.preventDefault();
  menu.value = { x: event.clientX, y: event.clientY, key: row.key };
}
const menuHost = computed(() => rows.value.find((row) => row.key === menu.value?.key));
const menuItems = computed<MenuItem[]>(() => {
  const host = menuHost.value;
  if (!host) return [];
  return [
    { label: "项目同步", icon: "sync", action: () => connectSync(host) },
    { label: "文件工作区", icon: "folder-open", action: () => openFiles(host) },
    { label: "打开终端", icon: "terminal", action: () => openTerminal(host) },
    { label: "发送文件", icon: "file-text", action: () => emit("send", hostRef(host), "file") },
    { label: "发送文件夹", icon: "folder", action: () => emit("send", hostRef(host), "directory") },
    { separator: true },
    { label: host.favorite ? "取消收藏" : "加入收藏", icon: "star", action: () => void favorite(host) },
    { label: "复制地址", icon: "copy", action: () => copyAddress(host) },
  ];
});
function openManual() {
  manual.value = true;
  manualAddress.value = "";
  manualName.value = "";
}
function submitManual() {
  const value = manualAddress.value.trim();
  if (!value) return;
  manual.value = false;
  emit("connect", value);
  emit("notify", "正在连接 " + (manualName.value || value));
}
defineExpose({
  openHostDialog() {
    manual.value = true;
    manualAddress.value = "";
    manualName.value = "";
  },
});

onMounted(() => {
  void refreshMetrics();
  const timer = setInterval(() => {
    tick.value = Date.now();
    if (document.visibilityState === "visible") void refreshMetrics();
  }, 30000);
  window.addEventListener("beforeunload", () => clearInterval(timer));
});
watch(() => props.devices.map((d) => d.id + d.address).join("|"), () => void refreshMetrics(false));
</script>

<template>
  <div class="center" @click="menu = null">
    <div class="center-head">
      <div class="head-title">
        <AppIcon name="server" :size="14" />
        <strong>局域网主机</strong>
        <span class="center-count">{{ visibleRows.length }} 台</span>
      </div>
      <div class="head-actions">
        <Button variant="outline" size="sm" :disabled="refreshing" @click="refreshMetrics(true)">
          <AppIcon name="refresh" :size="13" />刷新
        </Button>
      </div>
    </div>
    <div class="center-toolbar">
      <div class="relative w-full max-w-[460px]">
        <AppIcon name="search" :size="15" class="pointer-events-none absolute left-3 top-1/2 -translate-y-1/2 text-muted-foreground" />
        <Input v-model="search" class="h-9 pl-9 pr-9" placeholder="搜索主机名、IP 地址…" spellcheck="false" />
        <button
          v-if="search"
          class="absolute right-2 top-1/2 grid size-6 -translate-y-1/2 place-items-center rounded text-muted-foreground hover:bg-secondary hover:text-foreground"
          @click="search = ''"
        >
          <AppIcon name="x" :size="12" />
        </button>
      </div>
      <div class="center-tools">
        <button :class="{ on: showInfo }" title="显示主机信息" @click="showInfo = !showInfo"><AppIcon name="info" :size="14" /></button>
      </div>
    </div>
    <div class="host-table">
      <div class="host-thead">
        <span class="col-star"></span>
        <span class="col-system">系统</span>
        <span class="col-latency">延迟</span>
        <span class="col-name">名称</span>
        <span class="col-address">地址</span>
        <span v-if="showInfo" class="col-info">信息</span>
        <span class="col-actions">操作</span>
      </div>
      <div class="host-tbody">
        <div v-for="row in visibleRows" :key="row.key" class="host-row" :class="{ offline: !row.online }" @dblclick="connectSync(row)" @contextmenu="openMenu($event, row)">
          <button class="star" :class="{ on: row.favorite }" title="收藏" @click.stop="favorite(row)">★</button>
          <span class="col-system">
            <i class="os-icon" :class="{ offline: !row.online }">Win</i>
          </span>
          <span class="col-latency">
            <template v-if="row.online && row.verified"><i class="lat-dot"></i>{{ row.latency ? row.latency + " ms" : "LAN" }}</template>
            <span v-else class="muted">—</span>
          </span>
          <span class="col-name">
            <b>{{ row.name }}</b>
            <small v-if="row.connected" class="connected-tag">同步中</small>
            <small v-else-if="!row.verified" class="unpaired-tag">未配对</small>
          </span>
          <span class="col-address mono">{{ row.address }}<button class="copy" title="复制地址" @click.stop="copyAddress(row)"><AppIcon name="copy" :size="12" /></button></span>
          <span v-if="showInfo" class="col-info">
            <template v-if="!row.verified"><span class="muted small">未配对</span></template>
            <template v-else-if="row.infoState === 'ready' && row.cores">
              <i class="chip">{{ row.platform }} {{ row.version }}</i>
              <i class="chip">{{ row.cores }} 核</i>
              <i class="chip">{{ human(row.memory) }} 内存</i>
              <i class="chip">{{ human(row.disk) }} 磁盘</i>
            </template>
            <template v-else-if="row.online"><i class="chip dim">读取中…</i></template>
            <span v-else class="muted small">{{ seenText(row.seen) }}</span>
          </span>
          <span class="col-actions">
            <Button size="sm" :disabled="!row.online" @click.stop="connectSync(row)">同步</Button>
            <Button variant="outline" size="sm" :disabled="!row.online" @click.stop="openTerminal(row)">终端</Button>
            <Button variant="ghost" size="icon" class="size-8" title="更多操作" @click.stop="openMenu($event, row)">
              <AppIcon name="more" :size="14" />
            </Button>
          </span>
        </div>
      </div>
      <div v-if="!visibleRows.length" class="center-empty">
        <div class="empty-art">⌁</div>
        <h3>{{ devices.length ? "没有匹配的主机" : "正在寻找局域网主机" }}</h3>
        <p>{{ devices.length ? "换个关键词，或切换视图" : "确保另一台设备已打开邻同步并处于同一局域网" }}</p>
        <button class="primary" @click="openManual">手动连接主机</button>
      </div>
    </div>

    <ContextMenu :open="!!menu" :x="menu?.x || 0" :y="menu?.y || 0" :items="menuItems" @close="menu = null" />

    <div v-if="manual" class="overlay" @click.self="manual = false">
      <div class="dialog host-dialog">
        <div class="dialog-head">
          <h3>添加局域网主机</h3>
          <button class="icon" @click="manual = false">×</button>
        </div>
        <label>IP 地址或主机名</label>
        <input v-model="manualAddress" placeholder="192.168.1.20:47831" @keyup.enter="submitManual" />
        <label>显示名称（可选）</label>
        <input v-model="manualName" placeholder="实验室工作站" @keyup.enter="submitManual" />
        <p class="dialog-hint">同一局域网内的设备通常会自动出现。跨网段或 VPN 请填写对端虚拟 IP 与端口。</p>
        <footer>
          <button @click="manual = false">取消</button>
          <button class="primary" :disabled="!manualAddress.trim()" @click="submitManual">连接</button>
        </footer>
      </div>
    </div>
  </div>
</template>

<style scoped>
.center {
  flex: 1;
  min-width: 0;
  min-height: 0;
  display: flex;
  flex-direction: column;
  background: var(--bg);
}
.center-head {
  height: 52px;
  flex: 0 0 44px;
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 0 12px;
  border-bottom: 1px solid var(--line-soft);
  background: var(--surface-2);
}
.head-title {
  display: flex;
  align-items: center;
  gap: 7px;
  color: var(--text);
  font-size: 14px;
}
.head-title strong {
  font-weight: 600;
}
.head-title :deep(.app-icon) {
  color: var(--muted-foreground);
}
.head-actions {
  margin-left: auto;
  display: flex;
  align-items: center;
  gap: 6px;
}
.head-actions .ghost {
  height: 31px;
  min-height: 0;
  padding: 0 10px;
  border: 1px solid var(--line);
  background: transparent;
  color: var(--text-2);
  font-size: 13px;
}
.head-actions .primary {
  height: 31px;
  min-height: 0;
  padding: 0 10px;
  font-size: 13px;
}
.center-toolbar {
  height: 46px;
  flex: 0 0 40px;
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 0 12px;
  border-bottom: 1px solid var(--line-soft);
}
.center-count {
  color: var(--muted-foreground);
  font-size: 13px;
}
.center-tools {
  margin-left: auto;
  display: flex;
  gap: 5px;
}
.center-tools button {
  width: 28px;
  height: 28px;
  min-height: 0;
  padding: 0;
  border-radius: 5px;
  border: 1px solid transparent;
  background: transparent;
  color: var(--muted-foreground);
}
.center-tools button:hover,
.center-tools button.on {
  background: var(--surface-3);
  border-color: var(--text);
  color: var(--text-2);
}
.center-tools button.spin {
  opacity: 0.6;
}
.host-table {
  flex: 1;
  min-height: 0;
  overflow: auto;
  position: relative;
}
.host-thead,
.host-row {
  display: grid;
  grid-template-columns: 26px 54px 72px minmax(150px, 1.1fr) minmax(150px, 1fr) minmax(260px, 2fr) 156px;
  align-items: center;
  gap: 4px;
  padding: 0 12px;
}
.host-thead {
  position: sticky;
  top: 0;
  z-index: 3;
  height: 36px;
  background: var(--surface);
  border-bottom: 1px solid var(--surface-3);
  color: var(--muted-foreground);
  font-size: 13px;
  letter-spacing: 0.02em;
}
.host-row {
  height: 54px;
  border-bottom: 1px solid var(--surface-3);
  color: var(--text-2);
  font-size: 14px;
  cursor: default;
}
.host-row:hover {
  background: var(--surface);
}
.host-row.offline {
  opacity: 0.55;
}
.star {
  width: 26px;
  height: 30px;
  min-height: 0;
  padding: 0;
  background: transparent;
  color: var(--line-strong);
  font-size: 16.5px;
}
.star:hover {
  color: var(--warn);
}
.star.on {
  color: var(--warn);
}
.os-icon {
  display: inline-grid;
  place-items: center;
  width: 30px;
  height: 22px;
  border-radius: 4px;
  background: var(--selected);
  color: var(--info);
  font: 600 9.5px "Cascadia Mono", Consolas, monospace;
}
.os-icon.offline {
  filter: grayscale(1);
  opacity: 0.6;
}
.col-latency {
  display: flex;
  align-items: center;
  gap: 5px;
  color: var(--muted-foreground);
  font-size: 13px;
}
.lat-dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: var(--accent);
  box-shadow: 0 0 0 2px #3ecf7222;
}
.col-name {
  display: flex;
  align-items: center;
  gap: 7px;
  min-width: 0;
}
.col-name b {
  color: var(--text);
  font-weight: 500;
  overflow: hidden;
  white-space: nowrap;
  text-overflow: ellipsis;
}
.connected-tag,
.unpaired-tag {
  flex: 0 0 auto;
  padding: 1px 6px;
  border-radius: 8px;
  background: var(--accent-soft);
  border: 1px solid var(--accent-soft);
  color: var(--accent);
  font-size: 12.5px;
}
.unpaired-tag {
  background: var(--warn-soft);
  border-color: var(--warn);
  color: var(--warn);
}
.col-address {
  display: flex;
  align-items: center;
  gap: 6px;
  color: var(--muted-2);
  font-size: 13px;
  overflow: hidden;
  white-space: nowrap;
}
.mono {
  font-family: "Cascadia Mono", Consolas, monospace;
}
.copy {
  width: 20px;
  height: 20px;
  min-height: 0;
  padding: 0;
  background: transparent;
  color: #5d636b;
  opacity: 0;
}
.host-row:hover .copy {
  opacity: 1;
}
.copy:hover {
  color: var(--text-2);
}
.col-info {
  display: flex;
  align-items: center;
  gap: 5px;
  overflow: hidden;
  flex-wrap: nowrap;
}
.chip {
  flex: 0 0 auto;
  padding: 1px 6px;
  border-radius: 3px;
  background: transparent;
  border: 1px solid var(--line);
  color: var(--muted-foreground);
  font-size: 12.5px;
  font-style: normal;
}
.chip.dim {
  color: var(--muted-2);
}
.muted {
  color: var(--muted-2);
}
.small {
  font-size: 13px;
}
.col-actions {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: 5px;
}
.col-actions .ghost:hover {
  background: var(--surface-3);
}
.col-actions .more {
  width: 30px;
  padding: 0;
}
.center-empty {
  position: absolute;
  inset: 0;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 6px;
  color: var(--muted-foreground);
}
.empty-art {
  width: 76px;
  height: 62px;
  display: grid;
  place-items: center;
  border-radius: 12px;
  border: 1px dashed var(--line-strong);
  color: #565c64;
  font-size: 28px;
  margin-bottom: 4px;
}
.center-empty h3 {
  margin: 0;
  color: var(--text-2);
  font-size: 15.5px;
  font-weight: 500;
}
.center-empty p {
  margin: 0;
  font-size: 13.5px;
}
.center-empty button {
  margin-top: 10px;
}
.dialog-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin-bottom: 8px;
}
.dialog-head h3 {
  margin: 0;
  font-size: 16.5px;
  color: var(--text);
}
.dialog-head .icon {
  width: 26px;
  height: 30px;
  min-height: 0;
  padding: 0;
  background: transparent;
  color: var(--muted-foreground);
}
.host-dialog {
  width: min(460px, 90%);
}
.dialog-hint {
  margin: 12px 0 0;
  color: var(--muted-2);
  font-size: 13px;
  line-height: 1.7;
}
.host-table {
  margin: 14px;
  border: 1px solid var(--border);
  border-radius: 12px;
  background: var(--card);
  overflow: auto;
  flex: 0 0 auto;
  height: auto;
  max-height: calc(100% - 28px);
}
.host-thead {
  background: var(--muted);
  border-bottom: 1px solid var(--border);
}
.host-row {
  border-bottom: 1px solid var(--border);
}
.host-row:last-child {
  border-bottom: 0;
}.host-thead,
.host-row {
  grid-template-columns: 26px 54px 72px minmax(150px, 1fr) minmax(140px, 0.9fr) minmax(360px, 2fr) 146px;
}
.col-info .chip:first-child {
  max-width: 180px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}.chip {
  background: var(--secondary);
  border-color: transparent;
  border-radius: 6px;
  color: var(--muted-foreground);
  font-size: 12px;
  padding: 2px 7px;
}</style>












