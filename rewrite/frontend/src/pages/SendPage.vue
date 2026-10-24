<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from "vue";
import type { Peer, State } from "../api";
import AppIcon from "../components/AppIcon.vue";
import Button from "../components/ui/Button.vue";

const props = defineProps<{ state: State; connectedKey: string }>();
const emit = defineEmits<{
  send: [host: { key: string; name: string; address: string; online: boolean }, kind: "file" | "directory"];
  newHost: [];
  history: [];
}>();

const tick = ref(Date.now());
const selectedKey = ref("");
let timer: ReturnType<typeof setInterval> | undefined;
const devices = computed(() => [...props.state.devices].sort((a, b) => {
  const aOnline = a.connected || (tick.value / 1000 - (a.seen || 0) < 14);
  const bOnline = b.connected || (tick.value / 1000 - (b.seen || 0) < 14);
  if (aOnline !== bOnline) return aOnline ? -1 : 1;
  if (a.favorite !== b.favorite) return a.favorite ? -1 : 1;
  return (a.name || a.address).localeCompare(b.name || b.address, "zh-CN");
}));
const selectedDevice = computed(() => devices.value.find((device) => (device.id || device.address) === selectedKey.value)
  || devices.value.find((device) => device.id === props.connectedKey)
  || devices.value.find((device) => device.connected)
  || devices.value.find((device) => tick.value / 1000 - (device.seen || 0) < 14)
  || null);
const online = computed(() => !!selectedDevice.value && (selectedDevice.value.connected || tick.value / 1000 - (selectedDevice.value.seen || 0) < 14));
const connected = computed(() => !!selectedDevice.value && (selectedDevice.value.connected || selectedDevice.value.id === props.connectedKey || selectedDevice.value.id === props.state.peer?.id));
const paired = computed(() => !!selectedDevice.value?.verified);

watch(devices, (list) => {
  if (selectedKey.value && list.some((device) => (device.id || device.address) === selectedKey.value)) return;
  const preferred = list.find((device) => device.id === props.connectedKey) || list.find((device) => device.connected) || list.find((device) => tick.value / 1000 - (device.seen || 0) < 14) || list[0];
  selectedKey.value = preferred?.id || preferred?.address || "";
}, { immediate: true });

function send(kind: "file" | "directory") {
  const device = selectedDevice.value;
  if (!device) return;
  emit("send", { key: device.id || device.address, name: device.name || device.address, address: device.address, online: online.value }, kind);
}
function status(device: Peer) {
  if (device.connected || device.id === props.connectedKey) return "已连接";
  return tick.value / 1000 - (device.seen || 0) < 14 ? (device.verified ? "在线 · 已配对" : "在线 · 首次连接需配对") : "离线";
}
onMounted(() => { timer = setInterval(() => { tick.value = Date.now(); }, 5000); });
onUnmounted(() => { if (timer) clearInterval(timer); });
</script>

<template>
  <section class="send-page">
    <div class="send-scroll">
      <header class="send-heading">
        <div><span class="page-eyebrow">QUICK TRANSFER</span><h1>发送文件</h1><p>选择一台设备，直接发送文件或整个文件夹</p></div>
        <Button variant="outline" @click="emit('history')"><AppIcon name="clock" :size="14" />传输历史</Button>
      </header>

      <div class="send-layout">
        <main class="send-main">
          <section class="send-card target-card">
            <header class="send-card-head"><span class="send-card-icon"><AppIcon name="network" :size="17" /></span><div><h2>接收设备</h2><p>选择要发送到的局域网设备</p></div><span class="device-total">{{ devices.length }} 台设备</span></header>
            <div v-if="devices.length" class="target-row">
              <select v-model="selectedKey" aria-label="选择接收设备">
                <option v-for="device in devices" :key="device.id || device.address" :value="device.id || device.address">{{ device.name || device.address }}　·　{{ status(device) }}</option>
              </select>
              <Button variant="outline" @click="emit('newHost')"><AppIcon name="plus" :size="14" />连接设备</Button>
            </div>
            <div v-else class="no-devices"><span class="empty-device-icon"><AppIcon name="network" :size="18" /></span><div><strong>还没有发现设备</strong><small>确保两台设备已启动邻同步并连接同一局域网</small></div><Button variant="outline" @click="emit('newHost')">手动连接</Button></div>
            <div v-if="selectedDevice" class="target-status">
              <span class="status-pulse" :class="{ online }"></span>
              <span>{{ selectedDevice.name || selectedDevice.address }}</span>
              <small>{{ selectedDevice.address }}</small>
              <span class="status-pill" :class="{ connected }">{{ connected ? "已连接" : paired ? (online ? "已配对" : "离线") : (online ? "首次连接需配对" : "离线") }}</span>
            </div>
          </section>

          <section class="send-card content-card">
            <header class="send-card-head"><span class="send-card-icon"><AppIcon name="upload" :size="17" /></span><div><h2>选择要发送的内容</h2><p>无需先添加到同步项目</p></div></header>
            <div class="send-choices">
              <button class="send-choice" :disabled="!selectedDevice || !online" @click="send('file')">
                <span class="choice-icon"><AppIcon name="file" :size="20" /></span><span class="choice-copy"><strong>发送文件</strong><small>选择一个文件传到对端</small></span><AppIcon name="chevron-right" :size="16" class="choice-arrow" />
              </button>
              <button class="send-choice" :disabled="!selectedDevice || !online" @click="send('directory')">
                <span class="choice-icon"><AppIcon name="folder-open" :size="20" /></span><span class="choice-copy"><strong>发送文件夹</strong><small>发送目录及其中全部内容</small></span><AppIcon name="chevron-right" :size="16" class="choice-arrow" />
              </button>
            </div>
            <div v-if="selectedDevice && !online" class="send-offline"><AppIcon name="info" :size="14" />设备离线时无法开始发送</div>
          </section>
        </main>

        <aside class="send-aside">
          <section class="send-card process-card"><strong>传输流程</strong><ol><li class="current"><i>1</i><span>选择文件或目录</span></li><li><i>2</i><span>对端确认接收</span></li><li><i>3</i><span>查看双方传输进度</span></li></ol></section>
          <div class="send-note"><AppIcon name="info" :size="15" /><span>对端批准后才会写入文件，传输完成后可在历史中查看</span></div>
        </aside>
      </div>
    </div>
  </section>
</template>

<style scoped>
.send-page { flex: 1; min-width: 0; min-height: 0; overflow: auto; background: var(--background); }
.send-scroll { width: min(1080px, 100%); margin: 0 auto; padding: 28px 34px 72px; }
.send-heading { display: flex; align-items: flex-end; justify-content: space-between; gap: 16px; margin-bottom: 22px; }
.page-eyebrow { color: var(--primary-text); font-size: 9px; letter-spacing: .14em; font-weight: 750; }
.send-heading h1 { margin: 5px 0 3px; color: var(--foreground); font-size: 22px; font-weight: 700; letter-spacing: -.02em; }
.send-heading p { margin: 0; color: var(--muted-foreground); font-size: 11px; }
.send-layout { display: grid; grid-template-columns: minmax(0, 1fr) 245px; align-items: start; gap: 14px; }
.send-main, .send-aside { min-width: 0; display: grid; align-content: start; gap: 14px; }
.send-card { min-width: 0; padding: 18px; border: 1px solid var(--border); border-radius: 14px; background: var(--card); box-shadow: 0 2px 8px rgb(25 55 44 / 2%); }
.send-card-head { display: flex; align-items: center; gap: 10px; margin-bottom: 15px; }
.send-card-icon { width: 34px; height: 34px; display: grid; place-items: center; flex: 0 0 auto; border-radius: 10px; background: var(--accent); color: var(--primary-text); }
.send-card-head > div { min-width: 0; flex: 1; }
.send-card-head h2 { margin: 0; color: var(--foreground); font-size: 12px; font-weight: 650; }
.send-card-head p { margin: 3px 0 0; color: var(--muted-foreground); font-size: 9px; }
.device-total { color: var(--muted-foreground); font-size: 9px; }
.target-row { display: flex; gap: 8px; }
.target-row select { min-width: 0; flex: 1; height: 40px; }
.target-status { display: flex; align-items: center; gap: 8px; margin-top: 12px; padding: 10px; border-radius: 9px; background: var(--background); color: var(--foreground); font-size: 10px; }
.target-status small { margin-left: auto; color: var(--muted-foreground); font: 9px "Cascadia Mono", Consolas, monospace; }
.status-pulse { width: 7px; height: 7px; flex: 0 0 auto; border-radius: 50%; background: #aab5b1; }
.status-pulse.online { background: var(--primary); box-shadow: 0 0 0 3px color-mix(in srgb, var(--primary) 13%, transparent); }
.status-pill { padding: 3px 7px; border-radius: 999px; background: var(--secondary); color: var(--muted-foreground); font-size: 9px; white-space: nowrap; }
.status-pill.connected { background: var(--accent); color: var(--primary-text); }
.no-devices { display: flex; align-items: center; gap: 10px; padding: 13px; border: 1px dashed var(--border); border-radius: 10px; }
.empty-device-icon { width: 34px; height: 34px; display: grid; place-items: center; border-radius: 10px; background: var(--secondary); color: var(--muted-foreground); }
.no-devices > div { min-width: 0; flex: 1; display: flex; flex-direction: column; }
.no-devices strong { color: var(--foreground); font-size: 10px; }
.no-devices small { color: var(--muted-foreground); font-size: 9px; }
.send-choices { display: grid; grid-template-columns: 1fr 1fr; gap: 10px; }
.send-choice { min-height: 82px; display: flex; align-items: center; gap: 11px; padding: 13px; border: 1px solid var(--border); border-radius: 11px; background: var(--card); text-align: left; }
.send-choice:hover:not(:disabled) { border-color: color-mix(in srgb, var(--primary) 35%, var(--border)); background: color-mix(in srgb, var(--primary) 4%, var(--card)); }
.send-choice:disabled { opacity: .5; cursor: not-allowed; }
.choice-icon { width: 38px; height: 38px; display: grid; place-items: center; flex: 0 0 auto; border-radius: 10px; background: var(--secondary); color: var(--primary-text); }
.choice-copy { min-width: 0; flex: 1; display: flex; flex-direction: column; gap: 3px; }
.choice-copy strong { color: var(--foreground); font-size: 11px; }
.choice-copy small { color: var(--muted-foreground); font-size: 9px; }
.choice-arrow { color: var(--muted-foreground); }
.send-offline { display: flex; align-items: center; gap: 6px; margin-top: 11px; color: var(--muted-foreground); font-size: 9px; }
.process-card > strong { color: var(--foreground); font-size: 11px; }
.process-card ol { display: grid; gap: 0; margin: 14px 0 0; padding: 0; list-style: none; }
.process-card li { position: relative; display: flex; align-items: center; gap: 9px; min-height: 39px; color: var(--muted-foreground); font-size: 10px; }
.process-card li:not(:last-child)::after { content: ""; position: absolute; left: 11px; top: 27px; bottom: -2px; width: 1px; background: var(--border); }
.process-card li i { z-index: 1; width: 22px; height: 22px; display: grid; place-items: center; border: 1px solid var(--border); border-radius: 50%; background: var(--card); color: var(--muted-foreground); font-family: inherit; font-size: 9px; font-style: normal; line-height: 1; }
.process-card li.current i { border-color: var(--primary); background: var(--accent); color: var(--primary-text); }
.process-card li.current span { color: var(--foreground); font-weight: 600; }
.send-note { display: flex; align-items: flex-start; gap: 8px; padding: 11px; border-radius: 9px; background: var(--secondary); color: var(--muted-foreground); font-size: 9px; line-height: 1.55; }
.send-note svg { flex: 0 0 auto; margin-top: 1px; color: var(--primary-text); }
@media (max-width: 900px) { .send-layout { grid-template-columns: 1fr; } .send-aside { grid-template-columns: 1fr 1fr; } }
@media (max-width: 640px) { .send-scroll { padding: 18px 12px 68px; } .send-choices, .send-aside { grid-template-columns: 1fr; } .target-row { align-items: stretch; flex-direction: column; } .target-status { flex-wrap: wrap; } .target-status small { margin-left: 0; } }
</style>
