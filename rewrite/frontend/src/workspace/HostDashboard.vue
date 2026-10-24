<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from "vue";
import AppIcon from "../components/AppIcon.vue";
import Button from "../components/ui/Button.vue";
import Input from "../components/ui/Input.vue";
import Dialog from "../components/ui/Dialog.vue";
import EmptyState from "../components/ui/EmptyState.vue";
import ContextMenu from "../components/ContextMenu.vue";
import type { MenuItem } from "../components/ContextMenu.vue";
import * as api from "../api";
import type { Workspace, HostRef } from "../composables/useWorkspace";

const props = defineProps<{
  workspace: Workspace;
  devices: api.Peer[];
  connectedKey: string;
}>();
const emit = defineEmits<{
  notify: [text: string];
  connect: [address: string];
  sync: [host: HostRef];
  files: [host: HostRef];
  send: [host: HostRef, kind: "file" | "directory"];
}>();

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
const onlineCount = computed(() => rows.value.filter((row) => row.online).length);
const pairedCount = computed(() => rows.value.filter((row) => row.verified).length);
const favoriteCount = computed(() => rows.value.filter((row) => row.favorite).length);
const connectedRow = computed(() => rows.value.find((row) => row.connected) || null);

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
  if (delta < 60) return Math.floor(delta) + " 秒前";
  if (delta < 3600) return Math.floor(delta / 60) + " 分钟前";
  if (delta < 86400) return Math.floor(delta / 3600) + " 小时前";
  return Math.floor(delta / 86400) + " 天前";
}
function hostRef(row: Row): HostRef {
  return { key: row.key, name: row.name, address: row.address, online: row.online };
}
function stateText(row: Row) {
  if (!row.online) return seenText(row.seen);
  if (!row.verified) return "未配对";
  return row.latency ? row.latency + " ms" : "LAN 直连";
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

let timer: ReturnType<typeof setInterval> | null = null;
onMounted(() => {
  void refreshMetrics();
  timer = setInterval(() => {
    tick.value = Date.now();
    if (document.visibilityState === "visible") void refreshMetrics();
  }, 30000);
});
onUnmounted(() => {
  if (timer) clearInterval(timer);
});
watch(() => props.devices.map((d) => d.id + d.address).join("|"), () => void refreshMetrics(false));
</script>

<template>
  <div class="center" @click="menu = null">
    <header class="center-head">
      <div class="head-title">
        <AppIcon name="server" :size="15" />
        <strong>主机工作台</strong>
        <span class="head-count">{{ rows.length }} 台</span>
      </div>
      <div class="head-actions">
        <Button variant="outline" size="sm" @click="openManual">
          <AppIcon name="plus" :size="13" />添加主机
        </Button>
        <Button variant="ghost" size="icon" class="size-8" title="刷新" :disabled="refreshing" @click="refreshMetrics(true)">
          <AppIcon name="refresh" :size="15" />
        </Button>
      </div>
    </header>

    <div class="center-body">
      <section class="stats">
        <div class="stat">
          <span class="stat-icon"><AppIcon name="server" :size="15" /></span>
          <div><strong>{{ onlineCount }}</strong><small>在线主机</small></div>
        </div>
        <div class="stat">
          <span class="stat-icon"><AppIcon name="key" :size="15" /></span>
          <div><strong>{{ pairedCount }}</strong><small>已配对</small></div>
        </div>
        <div class="stat">
          <span class="stat-icon"><AppIcon name="sync" :size="15" /></span>
          <div><strong>{{ connectedRow ? connectedRow.name : "未连接" }}</strong><small>当前连接</small></div>
        </div>
        <div class="stat">
          <span class="stat-icon"><AppIcon name="star" :size="15" /></span>
          <div><strong>{{ favoriteCount }}</strong><small>收藏主机</small></div>
        </div>
      </section>

      <div class="toolbar">
        <div class="search-box">
          <AppIcon name="search" :size="15" class="search-icon" />
          <Input v-model="search" class="h-9 pl-9 pr-9" placeholder="搜索主机名、IP 地址…" spellcheck="false" />
          <button v-if="search" class="search-clear" type="button" @click="search = ''"><AppIcon name="x" :size="12" /></button>
        </div>
        <span class="toolbar-count">显示 {{ visibleRows.length }} / {{ rows.length }}</span>
      </div>

      <div v-if="visibleRows.length" class="host-grid">
        <article
          v-for="row in visibleRows"
          :key="row.key"
          class="host-card"
          :class="{ offline: !row.online, connected: row.connected }"
          @dblclick="connectSync(row)"
          @contextmenu="openMenu($event, row)"
        >
          <header class="card-head">
            <span class="os-mark">Win</span>
            <div class="host-id">
              <strong>{{ row.name }}</strong>
              <span>{{ row.address }}</span>
            </div>
            <button class="card-icon" :class="{ on: row.favorite }" title="收藏" @click.stop="favorite(row)">
              <AppIcon name="star" :size="14" />
            </button>
            <button class="card-icon" title="更多操作" @click.stop="openMenu($event, row)">
              <AppIcon name="more" :size="14" />
            </button>
          </header>

          <div class="host-state">
            <i class="state-dot" :class="{ on: row.online }"></i>
            <span>{{ stateText(row) }}</span>
            <span v-if="row.connected" class="badge primary">同步中</span>
            <span v-else-if="!row.verified" class="badge warn">未配对</span>
            <span v-else-if="row.online" class="badge">已配对</span>
          </div>

          <div v-if="row.verified && row.infoState === 'ready' && row.cores" class="host-specs">
            <span>{{ row.platform }} {{ row.version }}</span>
            <span>{{ row.cores }} 核</span>
            <span>{{ human(row.memory) }} 内存</span>
            <span>{{ human(row.disk) }} 磁盘</span>
          </div>
          <div v-else class="host-specs muted">{{ row.online ? "正在读取主机信息…" : "主机离线" }}</div>

          <footer class="host-actions">
            <Button size="sm" :disabled="!row.online" @click.stop="connectSync(row)">同步</Button>
            <Button variant="outline" size="sm" :disabled="!row.online" @click.stop="openFiles(row)">文件</Button>
            <Button variant="outline" size="sm" :disabled="!row.online" @click.stop="openTerminal(row)">终端</Button>
          </footer>
        </article>
      </div>

      <EmptyState
        v-else
        :icon="devices.length ? 'search' : 'server'"
        :title="devices.length ? '没有匹配的主机' : '正在寻找局域网主机'"
        :description="devices.length ? '换个关键词试试，或清除搜索。' : '确保另一台设备已打开邻同步，并处于同一局域网。'"
      >
        <Button size="sm" @click="openManual">手动连接主机</Button>
      </EmptyState>
    </div>

    <ContextMenu :open="!!menu" :x="menu?.x || 0" :y="menu?.y || 0" :items="menuItems" @close="menu = null" />

    <Dialog :open="manual" title="添加局域网主机" description="同一局域网内的设备通常会自动出现。跨网段或 VPN 请填写对端虚拟 IP 与端口。" @update:open="manual = $event">
      <div class="manual-form">
        <label>IP 地址或主机名</label>
        <Input v-model="manualAddress" placeholder="192.168.1.20:47831" @keyup.enter="submitManual" />
        <label>显示名称（可选）</label>
        <Input v-model="manualName" placeholder="实验室工作站" @keyup.enter="submitManual" />
      </div>
      <footer class="manual-actions">
        <Button variant="outline" @click="manual = false">取消</Button>
        <Button :disabled="!manualAddress.trim()" @click="submitManual">连接</Button>
      </footer>
    </Dialog>
  </div>
</template>

<style scoped>
.center {
  flex: 1;
  min-width: 0;
  min-height: 0;
  display: flex;
  flex-direction: column;
  background: var(--background);
}
.center-head {
  height: 48px;
  flex: 0 0 48px;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 0 20px;
  border-bottom: 1px solid var(--border);
  background: var(--card);
}
.head-title {
  display: flex;
  align-items: center;
  gap: 8px;
  color: var(--foreground);
}
.head-title strong {
  font-size: var(--text-base);
  font-weight: 600;
}
.head-count {
  padding: 1px 7px;
  border-radius: 999px;
  background: var(--secondary);
  color: var(--muted-foreground);
  font-size: var(--text-2xs);
}
.head-actions {
  display: flex;
  align-items: center;
  gap: 6px;
}
.center-body {
  flex: 1;
  min-height: 0;
  overflow: auto;
  display: flex;
  flex-direction: column;
  gap: 16px;
  padding: 20px 24px 40px;
}
.stats {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 10px;
}
.stat {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 12px 14px;
  border: 1px solid var(--border);
  border-radius: 10px;
  background: var(--card);
}
.stat-icon {
  display: grid;
  place-items: center;
  width: 30px;
  height: 30px;
  border-radius: 8px;
  background: color-mix(in srgb, var(--primary) 10%, transparent);
  color: var(--primary-text);
}
.stat div {
  display: flex;
  flex-direction: column;
  min-width: 0;
}
.stat strong {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: var(--text-base);
  font-weight: 600;
  color: var(--foreground);
}
.stat small {
  font-size: var(--text-2xs);
  color: var(--muted-foreground);
}
.toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
}
.search-box {
  position: relative;
  width: min(420px, 100%);
}
.search-icon {
  position: absolute;
  left: 12px;
  top: 50%;
  transform: translateY(-50%);
  color: var(--muted-foreground);
  pointer-events: none;
}
.search-box :deep(input) {
  padding-left: 34px;
  padding-right: 34px;
}
.search-clear {
  position: absolute;
  right: 6px;
  top: 50%;
  transform: translateY(-50%);
  width: 24px;
  height: 24px;
  min-height: 0;
  padding: 0;
  border: 0;
  border-radius: 6px;
  background: transparent;
  color: var(--muted-foreground);
}
.search-clear:hover {
  background: var(--secondary);
  color: var(--foreground);
}
.toolbar-count {
  font-size: var(--text-xs);
  color: var(--muted-foreground);
  white-space: nowrap;
}
.host-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(320px, 1fr));
  gap: 12px;
}
.host-card {
  display: flex;
  flex-direction: column;
  gap: 10px;
  padding: 14px;
  border: 1px solid var(--border);
  border-radius: 12px;
  background: var(--card);
  transition: border-color 120ms ease, box-shadow 120ms ease, transform 120ms ease;
}
.host-card:hover {
  border-color: color-mix(in srgb, var(--primary) 30%, var(--border));
  box-shadow: 0 8px 24px rgb(0 0 0 / 0.06);
  transform: translateY(-1px);
}
.host-card.connected {
  border-color: color-mix(in srgb, var(--primary) 40%, var(--border));
}
.host-card.offline {
  opacity: 0.72;
}
.card-head {
  display: flex;
  align-items: center;
  gap: 10px;
}
.os-mark {
  display: grid;
  place-items: center;
  width: 32px;
  height: 32px;
  flex: 0 0 32px;
  border-radius: 9px;
  background: var(--secondary);
  color: var(--foreground);
  font-size: 10px;
  font-weight: 700;
  letter-spacing: 0.02em;
}
.host-id {
  display: flex;
  flex-direction: column;
  gap: 1px;
  min-width: 0;
  flex: 1 1 auto;
}
.host-id strong {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: var(--text-sm);
  font-weight: 600;
  color: var(--foreground);
}
.host-id span {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-family: "Cascadia Mono", Consolas, monospace;
  font-size: var(--text-2xs);
  color: var(--muted-foreground);
}
.card-icon {
  width: 26px;
  height: 26px;
  min-height: 0;
  flex: 0 0 26px;
  padding: 0;
  border: 0;
  border-radius: 6px;
  background: transparent;
  color: var(--muted-foreground);
}
.card-icon:hover {
  background: var(--secondary);
  color: var(--foreground);
}
.card-icon.on {
  color: var(--amber-9);
}
.host-state {
  display: flex;
  align-items: center;
  gap: 7px;
  min-height: 20px;
  font-size: var(--text-xs);
  color: var(--muted-foreground);
}
.state-dot {
  width: 7px;
  height: 7px;
  border-radius: 50%;
  background: var(--border);
}
.state-dot.on {
  background: var(--primary);
  box-shadow: 0 0 0 3px color-mix(in srgb, var(--primary) 14%, transparent);
}
.badge {
  margin-left: auto;
  padding: 1px 7px;
  border-radius: 999px;
  background: var(--secondary);
  color: var(--muted-foreground);
  font-size: var(--text-2xs);
}
.badge.primary {
  background: color-mix(in srgb, var(--primary) 12%, transparent);
  color: var(--primary-text);
}
.badge.warn {
  background: color-mix(in srgb, var(--amber-9) 14%, transparent);
  color: var(--amber-11);
}
.host-specs {
  display: flex;
  flex-wrap: wrap;
  gap: 5px;
  min-height: 22px;
}
.host-specs span {
  padding: 2px 7px;
  border: 1px solid var(--border);
  border-radius: 6px;
  color: var(--muted-foreground);
  font-size: var(--text-2xs);
}
.host-specs.muted {
  border: 0;
  padding: 0;
  font-size: var(--text-xs);
  color: var(--muted-foreground);
}
.host-actions {
  display: flex;
  gap: 8px;
  margin-top: auto;
  padding-top: 10px;
  border-top: 1px solid var(--border);
}
.manual-form {
  display: flex;
  flex-direction: column;
  gap: 6px;
}
.manual-form label {
  margin-top: 6px;
  font-size: var(--text-xs);
  color: var(--muted-foreground);
}
.manual-actions {
  display: flex;
  justify-content: flex-end;
  gap: 8px;
}
@media (max-width: 980px) {
  .stats {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
}
@media (max-width: 640px) {
  .host-grid {
    grid-template-columns: 1fr;
  }
  .toolbar {
    align-items: flex-start;
    flex-direction: column;
  }
}
</style>
