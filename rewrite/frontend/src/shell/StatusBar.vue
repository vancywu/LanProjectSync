<script setup lang="ts">
import { computed } from "vue";
import type { State } from "../api";
import StatusDot from "../components/ui/StatusDot.vue";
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
      <StatusDot tone="online" :size="6" />
      <span class="status-name">{{ state.name }}</span>
      <span class="status-sep">·</span>
      <span>{{ online }} 台设备在线</span>
    </div>
    <div v-if="tab?.kind === 'terminal'" class="status-center">
      <span class="tag-host">{{ tab.title }}</span>
      <template v-if="tab.host?.name && tab.host.name !== tab.title">
        <span class="status-sep">·</span>
        <span>{{ tab.host.name }}</span>
      </template>
      <span class="status-sep">·</span>
      <span>{{ tab.panes.length }} 个会话</span>
    </div>
    <div class="status-right">
      <span v-if="busy && progress.phase !== 'idle'" class="transfer-state">
        <i class="spinner"></i>{{ progress.phase }}
        <template v-if="progress.total">{{ Math.round((progress.done / progress.total) * 100) }}%</template>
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
  font-size: 12px;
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
  font-size: 13px;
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
  font-family: var(--font-ui);
  font-size: 11px;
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
