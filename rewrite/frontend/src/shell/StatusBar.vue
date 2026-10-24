<script setup lang="ts">
import { computed } from "vue";
import type { State } from "../api";
import type { WorkspaceTab } from "../composables/useWorkspace";

const props = defineProps<{ state: State; tab?: WorkspaceTab; online: number; version: string }>();
const emit = defineEmits<{ manage: [] }>();
const hosted = computed(() => (props.state.terminal?.sessions || []).filter((session) => session.state === "running").length);
const transfer = computed(() => props.state.file_transfer);
const progress = computed(() => props.state.progress);
const busy = computed(() => props.state.busy || props.state.receiving);
</script>

<template>
  <footer class="status-bar">
    <div class="status-left">
      <span class="status-dot"></span>
      <span class="status-name">{{ state.name }}</span>
      <span class="status-sep">·</span>
      <span>局域网直连</span>
      <span class="status-sep">·</span>
      <span>{{ online }} 台在线</span>
    </div>
    <div class="status-center">
      <template v-if="tab?.kind === 'terminal'">
        <span class="tag-host">{{ tab.host?.name }}</span>
        <span>{{ tab.host?.address }}</span>
        <span class="status-sep">·</span>
        <span>{{ tab.panes.length }} 窗格</span>
      </template>
      <template v-else-if="tab?.kind === 'sync'">
        <span>项目同步</span>
        <span v-if="state.peer" class="status-sep">·</span>
        <span v-if="state.peer">已连接 {{ state.peer.name }}</span>
      </template>
      <template v-else-if="tab?.kind === 'files'">
        <span>文件工作区</span>
        <span class="status-sep">·</span>
        <span>{{ state.peer?.name || "未连接" }}</span>
      </template>
      <template v-else>
        <span>连接中心</span>
      </template>
    </div>
    <div class="status-right">
      <span v-if="busy && progress.phase !== 'idle'" class="transfer-state">
        <i class="spinner"></i>{{ progress.phase }}
        <template v-if="progress.total">{{ Math.round((progress.done / progress.total) * 100) }}%</template>
      </span>
      <span v-if="transfer.active" class="transfer-state file">
        <i class="spinner"></i>{{ transfer.op }} {{ transfer.current }}
      </span>
      <button v-if="hosted" class="status-hosted" type="button" title="管理本机托管的终端" @click="emit('manage')">
        <i class="hosted-dot"></i>托管终端 {{ hosted }}
      </button>
      <span class="status-chip">UTF-8</span>
      <span class="status-chip">LAN</span>
      <span class="status-version">v{{ version }}</span>
    </div>
  </footer>
</template>

<style scoped>
.status-bar {
  height: 30px;
  flex: 0 0 30px;
  display: flex;
  align-items: center;
  gap: 14px;
  padding: 0 12px;
  background: var(--surface);
  border-top: 1px solid var(--line-soft);
  color: var(--muted-foreground);
  font-size: 13.5px;
}
.status-left,
.status-right {
  display: flex;
  align-items: center;
  gap: 6px;
  white-space: nowrap;
}
.status-center {
  flex: 1;
  min-width: 0;
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 6px;
  overflow: hidden;
}
.status-hosted {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  height: 20px;
  padding: 0 8px;
  border: 1px solid color-mix(in srgb, var(--primary) 34%, var(--border));
  border-radius: 999px;
  background: color-mix(in srgb, var(--primary) 8%, transparent);
  color: var(--primary);
  font-size: 11.5px;
  cursor: pointer;
}
.status-hosted:hover {
  background: color-mix(in srgb, var(--primary) 16%, transparent);
}
.hosted-dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: currentColor;
}
.status-dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: var(--accent);
  box-shadow: 0 0 0 2px #3ecf7218;
}
.status-name {
  color: var(--muted-2);
}
.status-sep {
  color: var(--line-strong);
}
.tag-host {
  color: #8fdcaa;
}
.status-right {
  margin-left: auto;
}
.status-chip {
  padding: 1px 6px;
  border-radius: 4px;
  background: var(--surface-2);
  border: 1px solid #282b2f;
  color: var(--muted-2);
  font-size: 12.5px;
}
.status-version {
  color: #5b6168;
  font-family: "Cascadia Mono", Consolas, monospace;
  font-size: 12.5px;
}
.transfer-state {
  display: flex;
  align-items: center;
  gap: 5px;
  color: var(--accent-strong);
  max-width: 300px;
  overflow: hidden;
  white-space: nowrap;
  text-overflow: ellipsis;
}
.transfer-state.file {
  color: #8fb8e8;
}
.spinner {
  width: 8px;
  height: 8px;
  border-radius: 50%;
  border: 1.5px solid #3e7a5a;
  border-top-color: var(--accent);
  animation: spin 0.8s linear infinite;
}
@keyframes spin {
  to {
    transform: rotate(360deg);
  }
}
</style>
