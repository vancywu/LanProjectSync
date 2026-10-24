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
    <div class="dashboard-scroll">
      <header class="dashboard-heading">
        <div>
          <span class="dashboard-eyebrow">LOCAL NETWORK</span>
          <h1>设备总览</h1>
          <p>在局域网内发现、连接并管理你的工作设备</p>
        </div>
        <div class="dashboard-actions">
          <span class="online-summary"><i></i>{{ onlineCount }} 台在线</span>
          <Button variant="outline" @click="openManual"><AppIcon name="plus" :size="15" />添加设备</Button>
          <Button variant="ghost" size="icon" class="refresh-action" title="刷新设备信息" :disabled="refreshing" @click="refreshMetrics(true)"><AppIcon name="refresh" :size="16" /></Button>
        </div>
      </header>

      <section v-if="connectedRow" class="connected-banner">
        <span class="connected-icon"><AppIcon name="network" :size="19" /></span>
        <div class="connected-copy"><small>当前连接</small><strong>{{ connectedRow.name }}</strong><span>{{ connectedRow.address }}</span></div>
        <div class="connected-meta"><span><i class="state-dot on"></i>连接正常</span><span v-if="connectedRow.latency">{{ connectedRow.latency }} ms</span></div>
        <div class="connected-actions">
          <Button size="sm" @click="connectSync(connectedRow)"><AppIcon name="sync" :size="14" />项目同步</Button>
          <Button variant="outline" size="sm" @click="openFiles(connectedRow)"><AppIcon name="folder-open" :size="14" />文件</Button>
          <Button variant="outline" size="sm" @click="openTerminal(connectedRow)"><AppIcon name="terminal" :size="14" />终端</Button>
        </div>
      </section>

      <div class="dashboard-toolbar">
        <div class="search-box">
          <AppIcon name="search" :size="15" class="search-icon" />
          <Input v-model="search" class="host-search" placeholder="搜索设备名称或地址" spellcheck="false" />
          <button v-if="search" class="search-clear" type="button" aria-label="清除搜索" @click="search = ''"><AppIcon name="x" :size="13" /></button>
        </div>
        <div class="dashboard-stats">
          <span><strong>{{ onlineCount }}</strong> 在线</span><b></b><span><strong>{{ pairedCount }}</strong> 已配对</span><b></b><span><strong>{{ favoriteCount }}</strong> 收藏</span>
        </div>
      </div>

      <div v-if="visibleRows.length" class="host-grid">
        <article v-for="row in visibleRows" :key="row.key" class="host-card" :class="{ offline: !row.online, connected: row.connected }" @contextmenu="openMenu($event, row)">
          <header class="card-head">
            <span class="os-mark"><AppIcon :name="row.online ? 'server' : 'laptop'" :size="17" /></span>
            <div class="host-id"><strong>{{ row.name }}</strong><span>{{ row.address }}</span></div>
            <button class="card-icon" :class="{ on: row.favorite }" title="收藏设备" @click.stop="favorite(row)"><AppIcon name="star" :size="15" /></button>
            <button class="card-icon" title="更多操作" @click.stop="openMenu($event, row)"><AppIcon name="more" :size="15" /></button>
          </header>
          <div class="host-state">
            <span class="state-dot" :class="{ on: row.online }"></span><span>{{ stateText(row) }}</span>
            <span v-if="row.connected" class="badge primary">已连接</span>
            <span v-else-if="!row.verified" class="badge warn">待配对</span>
            <span v-else-if="row.online" class="badge">已配对</span>
          </div>
          <div v-if="row.verified && row.infoState === 'ready' && row.cores" class="host-specs">
            <span>{{ row.platform }} {{ row.version }}</span><span>{{ row.cores }} 核</span><span>{{ human(row.memory) }} 内存</span>
          </div>
          <div v-else class="host-specs muted">{{ row.online ? '设备信息' : '设备离线' }}</div>
          <footer class="host-actions">
            <Button size="sm" :disabled="!row.online" @click.stop="connectSync(row)"><AppIcon name="sync" :size="13" />同步</Button>
            <Button variant="outline" size="sm" :disabled="!row.online" @click.stop="openFiles(row)"><AppIcon name="folder-open" :size="13" />文件</Button>
            <Button variant="outline" size="sm" :disabled="!row.online" @click.stop="openTerminal(row)"><AppIcon name="terminal" :size="13" />终端</Button>
          </footer>
        </article>
      </div>

      <EmptyState v-else :icon="devices.length ? 'search' : 'network'" :title="devices.length ? '没有找到匹配设备' : '正在寻找局域网设备'" :description="devices.length ? '调整搜索内容，或清除搜索条件。' : '请确认另一台设备已打开邻同步，并连接到同一局域网。'">
        <Button size="sm" @click="openManual"><AppIcon name="plus" :size="14" />手动连接</Button>
      </EmptyState>
    </div>

    <ContextMenu :open="!!menu" :x="menu?.x || 0" :y="menu?.y || 0" :items="menuItems" @close="menu = null" />
    <Dialog :open="manual" title="连接局域网设备" description="输入设备地址；同一局域网内的设备通常会自动发现。" @update:open="manual = $event">
      <div class="manual-form"><label>IP 地址或主机名</label><Input v-model="manualAddress" placeholder="192.168.1.20:47831" @keyup.enter="submitManual" /><label>设备备注（可选）</label><Input v-model="manualName" placeholder="实验室工作站" @keyup.enter="submitManual" /></div>
      <footer class="manual-actions"><Button variant="outline" @click="manual = false">取消</Button><Button :disabled="!manualAddress.trim()" @click="submitManual">连接</Button></footer>
    </Dialog>
  </div>
</template>

<style scoped>
.center { flex: 1; min-width: 0; min-height: 0; display: flex; flex-direction: column; overflow: auto; background: var(--background); }
.dashboard-scroll { width: min(1160px, 100%); margin: 0 auto; padding: 34px 38px 50px; }
.dashboard-heading { display: flex; align-items: flex-end; justify-content: space-between; gap: 20px; margin-bottom: 24px; }
.dashboard-eyebrow { color: var(--primary-text); font-size: 9px; letter-spacing: .13em; font-weight: 750; }
.dashboard-heading h1 { margin: 5px 0 2px; color: var(--foreground); font-size: 24px; line-height: 1.3; font-weight: 700; letter-spacing: -.02em; }
.dashboard-heading p { margin: 0; color: var(--muted-foreground); font-size: 12px; }
.dashboard-actions { display: flex; align-items: center; gap: 8px; }
.online-summary { display: inline-flex; align-items: center; gap: 7px; margin-right: 5px; color: var(--muted-foreground); font-size: 11px; white-space: nowrap; }
.online-summary i { width: 7px; height: 7px; border-radius: 50%; background: var(--primary); }
.refresh-action { width: 36px !important; min-height: 36px; }
.connected-banner { display: flex; align-items: center; gap: 14px; margin-bottom: 22px; padding: 15px 18px; border: 1px solid color-mix(in srgb, var(--primary) 24%, var(--border)); border-radius: 14px; background: color-mix(in srgb, var(--primary) 6%, var(--card)); }
.connected-icon { width: 38px; height: 38px; display: grid; place-items: center; flex: 0 0 auto; border-radius: 11px; background: color-mix(in srgb, var(--primary) 13%, var(--card)); color: var(--primary-text); }
.connected-copy { min-width: 150px; display: grid; grid-template-columns: 1fr; line-height: 1.3; }
.connected-copy small { color: var(--muted-foreground); font-size: 10px; }
.connected-copy strong { color: var(--foreground); font-size: 13px; }
.connected-copy span { color: var(--muted-foreground); font-size: 10px; }
.connected-meta { display: flex; align-items: center; gap: 12px; margin-left: auto; color: var(--muted-foreground); font-size: 10px; }
.connected-meta > span:first-child { display: flex; align-items: center; gap: 6px; }
.connected-actions { display: flex; align-items: center; gap: 6px; }
.dashboard-toolbar { display: flex; align-items: center; justify-content: space-between; gap: 16px; margin-bottom: 14px; }
.search-box { position: relative; display: flex; align-items: center; width: min(330px, 48%); }
.search-icon { position: absolute; left: 11px; z-index: 1; color: var(--muted-foreground); }
.host-search { width: 100%; height: 36px; padding-left: 35px !important; padding-right: 34px !important; font-size: 11px !important; }
.search-clear { position: absolute; right: 5px; width: 26px; min-height: 26px; height: 26px; padding: 0; border: 0; background: transparent; color: var(--muted-foreground); }
.dashboard-stats { display: flex; align-items: center; gap: 11px; color: var(--muted-foreground); font-size: 10px; white-space: nowrap; }
.dashboard-stats strong { color: var(--foreground); font-size: 11px; font-weight: 650; }
.dashboard-stats b { width: 3px; height: 3px; border-radius: 50%; background: var(--border); }
.host-grid { display: grid; grid-template-columns: repeat(auto-fill, minmax(250px, 1fr)); gap: 12px; align-content: start; }
.host-card { min-width: 0; padding: 15px; border: 1px solid var(--border); border-radius: 13px; background: var(--card); }
.card-head { display: flex; align-items: center; gap: 10px; margin: 0 0 12px; }
.os-mark { width: 34px; height: 34px; display: grid; place-items: center; flex: 0 0 auto; border-radius: 10px; background: var(--secondary); color: var(--primary-text); }
.host-id { min-width: 0; flex: 1; display: flex; flex-direction: column; gap: 3px; }
.host-id strong { overflow: hidden; color: var(--foreground); font-size: 12px; font-weight: 650; text-overflow: ellipsis; white-space: nowrap; }
.host-id span { overflow: hidden; color: var(--muted-foreground); font: 10px/1.3 "Cascadia Mono", Consolas, monospace; text-overflow: ellipsis; white-space: nowrap; }
.card-icon { width: 28px; height: 28px; min-height: 28px; padding: 0; border: 0; border-radius: 7px; background: transparent; color: var(--muted-foreground); }
.card-icon:hover { background: var(--secondary); color: var(--foreground); }
.card-icon.on { color: var(--amber-9); }
.host-state { min-height: 25px; display: flex; align-items: center; gap: 7px; color: var(--muted-foreground); font-size: 10px; }
.state-dot { width: 7px; height: 7px; border-radius: 50%; background: #aab5b1; }
.state-dot.on { background: var(--primary); }
.badge { margin-left: auto; padding: 2px 7px; border-radius: 999px; background: var(--secondary); color: var(--muted-foreground); font-size: 9px; }
.badge.primary { background: var(--accent); color: var(--primary-text); }
.badge.warn { background: var(--warn-soft); color: var(--warn); }
.host-specs { min-height: 28px; display: flex; align-items: center; gap: 7px; overflow: hidden; color: var(--muted-foreground); font-size: 9px; white-space: nowrap; }
.host-specs span { overflow: hidden; text-overflow: ellipsis; }
.host-specs.muted { color: color-mix(in srgb, var(--muted-foreground) 78%, transparent); }
.host-actions { display: flex; gap: 6px; padding-top: 10px; border-top: 1px solid var(--border); }
.host-actions :deep(button) { flex: 1; min-width: 0; padding-inline: 8px; }
.empty-state { margin-top: 18px; }
.manual-form { display: grid; gap: 8px; }
.manual-form label { margin-top: 4px; color: var(--secondary-foreground); font-size: 11px; font-weight: 600; }
.manual-actions { display: flex; justify-content: flex-end; gap: 8px; margin-top: 18px; }
@media (max-width: 980px) {
  .dashboard-scroll { padding: 24px 20px 36px; }
  .connected-banner { flex-wrap: wrap; }
  .connected-meta { margin-left: 0; }
  .connected-actions { width: 100%; margin-left: 51px; }
}
@media (max-width: 660px) {
  .dashboard-heading { align-items: flex-start; flex-direction: column; }
  .dashboard-actions { width: 100%; }
  .dashboard-actions .online-summary { margin-right: auto; }
  .dashboard-toolbar { align-items: flex-start; flex-direction: column; }
  .search-box { width: 100%; }
  .connected-copy { min-width: 100px; }
  .connected-meta { width: 100%; margin-left: 52px; }
  .connected-actions { margin-left: 0; }
  .host-grid { grid-template-columns: 1fr; }
}
</style>