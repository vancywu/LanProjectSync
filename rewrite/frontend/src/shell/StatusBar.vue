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
      <span>{{ online }} 台设备在线</span>
    </div>
    <div class="status-center">
      <template v-if="tab?.kind === 'terminal'">
        <span class="tag-host">{{ tab.host?.name }}</span>
        <span class="status-sep">·</span>
        <span>{{ tab.panes.length }} 个会话</span>
      </template>
      <template v-else-if="tab?.kind === 'sync'">
        <span>{{ state.peer ? `已连接 ${state.peer.name}` : "等待连接设备" }}</span>
      </template>
      <template v-else-if="tab?.kind === 'files'">
        <span>{{ state.peer ? `文件工作区 · ${state.peer.name}` : "文件工作区 · 未连接" }}</span>
      </template>
      <template v-else-if="tab?.kind === 'send'"><span>{{ state.peer ? `发送到 ${state.peer.name}` : "发送文件" }}</span></template>
      <template v-else-if="tab?.kind === 'receive'"><span>接收申请</span></template>
      <template v-else-if="tab?.kind === 'history'"><span>传输历史</span></template>
      <template v-else>
        <span>局域网直连</span>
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
      <span class="status-version">v{{ version }}</span>
    </div>
  </footer>
</template>

<style scoped>
.status-bar {
  height: var(--status-height);
  flex: 0 0 var(--status-height);
  display: flex;
  align-items: center;
  gap: 12px;
  padding: 0 14px;
  background: var(--card);
  border-top: 1px solid var(--border);
  color: var(--muted-foreground);
  font-size: 10px;
}
.status-left,
.status-right {
  display: flex;
  align-items: center;
  gap: 7px;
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
  color: var(--primary-text);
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
  background: var(--primary);
  box-shadow: 0 0 0 2px color-mix(in srgb, var(--primary) 18%, transparent);
}
.status-name {
  color: var(--foreground);
  font-weight: 650;
}
.status-sep {
  color: var(--border);
}
.tag-host {
  color: var(--primary-text);
  font-weight: 600;
}
.status-right {
  margin-left: auto;
}
.status-chip {
  padding: 1px 6px;
  border-radius: 4px;
  background: var(--secondary);
  border: 1px solid var(--border);
  color: var(--muted-foreground);
  font-size: var(--text-2xs);
}
.status-version {
  color: var(--muted-foreground);
  font-family: "Cascadia Mono", Consolas, monospace;
  font-size: 9px;
}
.transfer-state {
  display: flex;
  align-items: center;
  gap: 5px;
  color: var(--primary-text);
  max-width: 300px;
  overflow: hidden;
  white-space: nowrap;
  text-overflow: ellipsis;
}
.transfer-state.file {
  color: var(--info);
}
.spinner {
  width: 8px;
  height: 8px;
  border-radius: 50%;
  border: 1.5px solid color-mix(in srgb, var(--primary) 30%, transparent);
  border-top-color: var(--primary);
  animation: spin 0.8s linear infinite;
}
@keyframes spin {
  to {
    transform: rotate(360deg);
  }
}
</style>
