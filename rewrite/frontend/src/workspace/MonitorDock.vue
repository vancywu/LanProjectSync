<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from "vue";
import * as api from "../api";
import { formatBytes, formatSpeed, formatUptime } from "../lib/format";
import type { HostRef } from "../composables/useWorkspace";

const props = defineProps<{ host: HostRef; visible: boolean }>();
const emit = defineEmits<{ close: [] }>();
const data = ref<api.HostMetrics | null>(null);
const error = ref("");
const paused = ref(false);
const loading = ref(false);
let timer: ReturnType<typeof setTimeout> | undefined;
let alive = true;
let failures = 0;

const cpuHistory = ref<number[]>([]);
const upHistory = ref<number[]>([]);
const downHistory = ref<number[]>([]);

function human(value: number, digits = 1) {
  return formatBytes(value, digits);
}
function rate(value: number) {
  return formatSpeed(value);
}
function uptime(seconds: number) {
  return formatUptime(seconds);
}
function points(values: number[], width = 132, height = 34) {
  if (!values.length) return "";
  const max = Math.max(1, ...values);
  const step = values.length > 1 ? width / (values.length - 1) : width;
  return values
    .map((value, index) => `${(index * step).toFixed(1)},${(height - (value / max) * (height - 4) - 2).toFixed(1)}`)
    .join(" ");
}
function push(list: typeof cpuHistory, value: number) {
  list.value = [...list.value.slice(-39), value];
}

async function load() {
  if (!alive || loading.value || !props.visible || document.visibilityState === "hidden") return;
  clearTimeout(timer);
  timer = undefined;
  loading.value = true;
  try {
    const snapshot = await api.hostMetrics(props.host.key);
    if (!alive) return;
    data.value = snapshot;
    error.value = "";
    failures = 0;
    paused.value = false;
    push(cpuHistory, snapshot.cpu.percent);
    push(upHistory, snapshot.network.upload_rate);
    push(downHistory, snapshot.network.download_rate);
  } catch (e) {
    if (!alive) return;
    failures++;
    error.value = String(e).replace(/^Error: /, "");
    if (failures >= 3) paused.value = true;
  } finally {
    loading.value = false;
    if (alive && props.visible && document.visibilityState === "visible") timer = setTimeout(load, paused.value ? 15000 : 4000);
  }
}

function resume() {
  paused.value = false;
  failures = 0;
  clearTimeout(timer);
  void load();
}

watch(
  () => [props.host.key, props.visible] as const,
  () => {
    data.value = null;
    cpuHistory.value = [];
    upHistory.value = [];
    downHistory.value = [];
    paused.value = false;
    failures = 0;
    clearTimeout(timer);
    if (props.visible && document.visibilityState === "visible") void load();
  },
);

function onDocumentVisibility() {
  if (document.visibilityState === "visible" && props.visible) void load();
  else clearTimeout(timer);
}
onMounted(() => {
  document.addEventListener("visibilitychange", onDocumentVisibility);
  if (props.visible) void load();
});
onUnmounted(() => {
  alive = false;
  document.removeEventListener("visibilitychange", onDocumentVisibility);
  clearTimeout(timer);
});

const memDonut = computed(() => {
  const used = data.value?.memory.percent || 0;
  return `conic-gradient(var(--accent) 0 ${used}%, var(--line) ${used}% 100%)`;
});
const diskTotal = computed(() => data.value?.disks.reduce((sum, disk) => sum + disk.total, 0) || 0);
const diskUsed = computed(() => data.value?.disks.reduce((sum, disk) => sum + disk.used, 0) || 0);
</script>

<template>
  <aside class="monitor-dock">
    <header>
      <div class="monitor-title">
        <span class="pulse"></span>
        <strong>主机监控</strong>
      </div>
      <div class="monitor-actions">
        <button title="刷新" :class="{ spin: loading }" @click="load">↻</button>
        <button title="关闭" @click="emit('close')">×</button>
      </div>
    </header>
    <div class="monitor-host">
      <div>
        <strong>{{ data?.host.name || host.name }}</strong>
        <small>{{ host.address }}</small>
      </div>
      <span class="os-pill">{{ data?.host.platform || "Windows" }}</span>
    </div>
    <div class="monitor-scroll">
      <div v-if="error && !data" class="monitor-error">
        <strong>无法读取主机指标</strong>
        <p>{{ error }}</p>
        <button class="primary" @click="resume">重试</button>
      </div>
      <template v-else-if="data">
        <section class="m-card">
          <div class="m-card-head"><span>系统</span><span class="m-muted">{{ data.host.version }}</span></div>
          <div class="m-kv"><span>时区</span><b>{{ data.host.timezone }}</b></div>
          <div class="m-kv"><span>运行时间</span><b>{{ uptime(data.host.uptime) }}</b></div>
          <div class="m-kv"><span>处理器</span><b class="ellipsis">{{ data.host.cpu_model || "—" }}</b></div>
          <div class="m-kv"><span>内存</span><b>{{ human(data.host.memory) }}</b></div>
        </section>

        <section class="m-card">
          <div class="m-card-head">
            <span>CPU</span>
            <b class="m-value">{{ data.cpu.percent.toFixed(1) }}%</b>
          </div>
          <svg class="spark" viewBox="0 0 132 34" preserveAspectRatio="none">
            <polyline :points="points(cpuHistory)" fill="none" stroke="var(--accent)" stroke-width="1.6" />
          </svg>
          <div class="m-sub"><span>{{ data.cpu.cores }} 核 / {{ data.cpu.threads }} 线程</span><span>{{ data.cpu.mhz ? data.cpu.mhz.toFixed(0) + " MHz" : "" }}</span></div>
          <div class="core-grid">
            <div v-for="(core, index) in data.cpu.per_core.slice(0, 8)" :key="index" class="core">
              <span class="core-name">{{ index }}</span>
              <div class="core-bar"><i :style="{ width: Math.min(100, core) + '%' }"></i></div>
              <span class="core-value">{{ core.toFixed(0) }}%</span>
            </div>
          </div>
        </section>

        <section class="m-card">
          <div class="m-card-head"><span>内存</span><b class="m-value">{{ human(data.memory.total) }}</b></div>
          <div class="mem-row">
            <div class="mem-donut" :style="{ background: memDonut }">
              <div class="mem-hole">{{ data.memory.percent.toFixed(0) }}%</div>
            </div>
            <div class="mem-legend">
              <div><i class="dot used"></i><span>已用</span><b>{{ human(data.memory.used) }}</b></div>
              <div><i class="dot cache"></i><span>缓存</span><b>{{ human(data.memory.cached) }}</b></div>
              <div><i class="dot free"></i><span>空闲</span><b>{{ human(data.memory.free) }}</b></div>
            </div>
          </div>
        </section>

        <section class="m-card">
          <div class="m-card-head"><span>网络</span><span class="m-muted">{{ data.network.interfaces.length }} 个接口</span></div>
          <svg class="spark" viewBox="0 0 132 34" preserveAspectRatio="none">
            <polyline :points="points(upHistory)" fill="none" stroke="var(--accent)" stroke-width="1.4" />
            <polyline :points="points(downHistory)" fill="none" stroke="var(--info)" stroke-width="1.4" />
          </svg>
          <div class="net-row">
            <div><span class="net-dot up"></span><span>上传</span><b>{{ rate(data.network.upload_rate) }}</b></div>
            <div><span class="net-dot down"></span><span>下载</span><b>{{ rate(data.network.download_rate) }}</b></div>
          </div>
          <div class="m-sub"><span>发送 {{ human(data.network.sent) }}</span><span>接收 {{ human(data.network.recv) }}</span></div>
        </section>

        <section class="m-card">
          <div class="m-card-head"><span>磁盘</span><b class="m-value">{{ human(diskUsed) }} / {{ human(diskTotal) }}</b></div>
          <div v-for="disk in data.disks.slice(0, 4)" :key="disk.mount" class="disk-row">
            <div class="disk-head">
              <span class="disk-name">{{ disk.mount }}</span>
              <span class="disk-fs">{{ disk.fstype }}</span>
              <b>{{ disk.percent.toFixed(0) }}%</b>
            </div>
            <div class="disk-bar"><i :style="{ width: Math.min(100, disk.percent) + '%' }"></i></div>
            <div class="disk-foot">
              <span>{{ human(disk.used) }} / {{ human(disk.total) }}</span>
              <span>读 {{ rate(disk.read_rate) }} · 写 {{ rate(disk.write_rate) }}</span>
            </div>
          </div>
        </section>

        <section class="m-card">
          <div class="m-card-head"><span>进程</span><span class="m-muted">CPU / 内存</span></div>
          <div class="proc-head"><span>名称</span><span>CPU</span><span>内存</span></div>
          <div v-for="proc in data.processes.slice(0, 6)" :key="proc.pid" class="proc-row">
            <span class="proc-name" :title="proc.command">{{ proc.name }}<small>{{ proc.pid }}</small></span>
            <span>{{ proc.cpu.toFixed(1) }}%</span>
            <span>{{ proc.memory.toFixed(1) }}%</span>
          </div>
        </section>
      </template>
      <div v-else class="monitor-loading">
        <div class="spinner"></div>
        <span>正在连接主机监控…</span>
      </div>
      <div v-if="paused" class="monitor-paused">
        连续获取失败，监控已暂停。<button @click="resume">重新连接</button>
      </div>
    </div>
  </aside>
</template>

<style scoped>
.monitor-dock {
  width: 318px;
  flex: 0 0 318px;
  display: flex;
  flex-direction: column;
  min-height: 0;
  background: var(--surface);
  border-left: 1px solid var(--surface-3);
}
.monitor-dock > header {
  height: 38px;
  flex: 0 0 38px;
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 0 8px 0 14px;
  border-bottom: 1px solid var(--surface-3);
}
.monitor-title {
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: 15px;
  color: var(--text);
}
.pulse {
  width: 7px;
  height: 7px;
  border-radius: 50%;
  background: var(--accent);
  box-shadow: 0 0 0 3px color-mix(in srgb, var(--accent) 22%, transparent);
}
.monitor-actions {
  display: flex;
  gap: 2px;
}
.monitor-actions button {
  width: 24px;
  height: 24px;
  min-height: 0;
  padding: 0;
  border-radius: 4px;
  background: transparent;
  color: var(--muted-foreground);
}
.monitor-actions button:hover {
  background: var(--line-soft);
}
.monitor-actions button.spin {
  animation: spin 0.8s linear infinite;
}
@keyframes spin {
  to {
    transform: rotate(360deg);
  }
}
.monitor-host {
  padding: 11px 14px;
  display: flex;
  align-items: center;
  justify-content: space-between;
  border-bottom: 1px solid var(--surface-3);
}
.monitor-host strong {
  display: block;
  font-size: 15.5px;
  color: var(--text);
  font-weight: 600;
}
.monitor-host small {
  color: var(--muted-foreground);
  font: 12px var(--font-ui);
}
.os-pill {
  padding: 3px 8px;
  border-radius: 10px;
  background: var(--accent-soft);
  border: 1px solid var(--accent-soft);
  color: var(--accent);
  font-size: 14px;
}
.monitor-scroll {
  flex: 1;
  overflow: auto;
  padding: 10px;
  display: flex;
  flex-direction: column;
  gap: 10px;
}
.m-card {
  border: 1px solid var(--line);
  border-radius: 9px;
  background: var(--surface-2);
  padding: 11px 12px;
}
.m-card-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  color: var(--text-2);
  font-size: 14.5px;
  margin-bottom: 8px;
}
.m-value {
  color: var(--text);
  font-size: 15px;
  font-weight: 600;
}
.m-muted {
  color: var(--muted-foreground);
  font-size: 14px;
}
.m-kv {
  display: flex;
  justify-content: space-between;
  gap: 10px;
  padding: 3px 0;
  font-size: 14px;
  color: var(--muted-foreground);
}
.m-kv b {
  color: var(--line-strong);
  font-weight: 500;
  max-width: 62%;
  text-align: right;
}
.ellipsis {
  overflow: hidden;
  white-space: nowrap;
  text-overflow: ellipsis;
}
.spark {
  width: 100%;
  height: 34px;
  display: block;
  background: linear-gradient(color-mix(in srgb, var(--foreground) 3%, transparent), transparent);
  border-radius: 4px;
  margin-bottom: 6px;
}
.m-sub {
  display: flex;
  justify-content: space-between;
  color: var(--muted-foreground);
  font-size: 14px;
  margin-top: 4px;
}
.core-grid {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 4px 12px;
  margin-top: 9px;
}
.core {
  display: flex;
  align-items: center;
  gap: 5px;
  font-size: 14px;
  color: var(--muted-2);
}
.core-bar {
  flex: 1;
  height: 4px;
  border-radius: 3px;
  background: var(--line-soft);
  overflow: hidden;
}
.core-bar i {
  display: block;
  height: 100%;
  background: var(--accent);
  border-radius: 3px;
}
.core-value {
  width: 28px;
  text-align: right;
}
.mem-row {
  display: flex;
  align-items: center;
  gap: 16px;
}
.mem-donut {
  width: 76px;
  height: 76px;
  border-radius: 50%;
  display: grid;
  place-items: center;
  flex: 0 0 76px;
}
.mem-hole {
  width: 56px;
  height: 56px;
  border-radius: 50%;
  background: var(--surface-2);
  display: grid;
  place-items: center;
  font-size: 15px;
  color: var(--text);
  font-weight: 600;
}
.mem-legend {
  flex: 1;
  display: grid;
  gap: 5px;
  font-size: 14px;
  color: var(--muted-foreground);
}
.mem-legend div {
  display: flex;
  align-items: center;
  gap: 6px;
}
.mem-legend b {
  margin-left: auto;
  color: var(--text-2);
  font-weight: 500;
}
.dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
}
.dot.used {
  background: var(--accent);
}
.dot.cache {
  background: var(--folder);
}
.dot.free {
  background: var(--line-strong);
}
.net-row {
  display: flex;
  gap: 16px;
  margin-top: 4px;
}
.net-row div {
  flex: 1;
  display: flex;
  align-items: center;
  gap: 5px;
  font-size: 14px;
  color: var(--muted-foreground);
}
.net-row b {
  margin-left: auto;
  color: var(--text-2);
  font-weight: 500;
}
.net-dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
}
.net-dot.up {
  background: var(--accent);
}
.net-dot.down {
  background: var(--info);
}
.disk-row + .disk-row {
  margin-top: 10px;
}
.disk-head {
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: 14px;
}
.disk-name {
  color: var(--text-2);
  font-weight: 500;
}
.disk-fs {
  padding: 1px 5px;
  border-radius: 4px;
  background: var(--surface-3);
  color: var(--muted-foreground);
  font-size: 14px;
}
.disk-head b {
  margin-left: auto;
  color: var(--line-strong);
  font-size: 14px;
  font-weight: 500;
}
.disk-bar {
  height: 5px;
  border-radius: 3px;
  background: var(--line-soft);
  margin: 5px 0 4px;
  overflow: hidden;
}
.disk-bar i {
  display: block;
  height: 100%;
  border-radius: 3px;
  background: linear-gradient(90deg, var(--accent), var(--accent));
}
.disk-foot {
  display: flex;
  justify-content: space-between;
  font-size: 14px;
  color: var(--muted-foreground);
}
.proc-head,
.proc-row {
  display: grid;
  grid-template-columns: 1fr 46px 46px;
  gap: 6px;
  align-items: center;
  font-size: 14px;
}
.proc-head {
  color: var(--muted-foreground);
  padding-bottom: 5px;
  border-bottom: 1px solid var(--line-soft);
}
.proc-head span:nth-child(2),
.proc-head span:nth-child(3),
.proc-row span:nth-child(2),
.proc-row span:nth-child(3) {
  text-align: right;
}
.proc-row {
  padding: 5px 0;
  color: var(--text-2);
  border-bottom: 1px solid var(--surface-3);
}
.proc-row:last-child {
  border-bottom: 0;
}
.proc-name {
  overflow: hidden;
  white-space: nowrap;
  text-overflow: ellipsis;
}
.proc-name small {
  margin-left: 5px;
  color: var(--muted-foreground);
  font-size: 14px;
}
.monitor-loading,
.monitor-error {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 10px;
  padding: 40px 10px;
  color: var(--muted-foreground);
  font-size: 14.5px;
  text-align: center;
}
.monitor-error strong {
  color: var(--danger);
}
.monitor-error p {
  margin: 0;
  color: var(--muted-2);
  line-height: 1.6;
}
.monitor-paused {
  padding: 8px 10px;
  border-radius: 7px;
  background: var(--warn-soft);
  border: 1px solid var(--warn-soft);
  color: var(--warn);
  font-size: 14px;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}
.monitor-paused button {
  min-height: 24px;
  padding: 2px 8px;
  font-size: 14px;
  background: var(--warn-soft);
  color: var(--warn);
}
.spinner {
  width: 20px;
  height: 20px;
  border-radius: 50%;
  border: 2px solid var(--line);
  border-top-color: var(--accent);
  animation: spin 0.9s linear infinite;
}
</style>

