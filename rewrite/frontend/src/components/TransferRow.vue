<script setup lang="ts">
import { computed } from "vue";
import { formatBytes, formatEta } from "../lib/format";

const props = defineProps<{
  title: string;
  subtitle?: string;
  done: number;
  total: number;
  speed?: number;
  remaining?: number;
}>();
const percent = computed(() => (props.total > 0 ? Math.min(100, Math.round((props.done / props.total) * 100)) : 0));

function human(value: number) {
  return formatBytes(value, 1);
}
function eta(seconds: number) {
  return formatEta(seconds);
}
</script>

<template>
  <div class="transfer-row">
    <div class="transfer-head">
      <strong>{{ title }}</strong>
      <span v-if="subtitle">{{ subtitle }}</span>
      <span class="transfer-grow"></span>
      <slot name="actions"></slot>
    </div>
    <div class="transfer-track"><i :style="{ width: percent + '%' }"></i></div>
    <div class="transfer-meta">
      <span>{{ percent }}%</span>
      <span v-if="speed">{{ human(speed) }}/s</span>
      <span v-if="remaining">剩余 {{ eta(remaining) }}</span>
    </div>
  </div>
</template>

<style scoped>
.transfer-row {
  padding: 10px 12px;
  border: 1px solid var(--border);
  border-radius: 4px;
  background: var(--card);
}
.transfer-head {
  display: flex;
  align-items: baseline;
  gap: 8px;
  min-width: 0;
  margin-bottom: 7px;
}
.transfer-head strong {
  font-size: 13px;
  font-weight: 600;
  white-space: nowrap;
}
.transfer-head span {
  overflow: hidden;
  color: var(--muted-foreground);
  font-size: 12px;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.transfer-grow { flex: 1; }
.transfer-track { height: 5px; overflow: hidden; background: var(--secondary); }
.transfer-track i { display: block; height: 100%; background: var(--primary); }
.transfer-meta {
  display: flex;
  gap: 12px;
  margin-top: 6px;
  color: var(--muted-foreground);
  font-size: 12px;
  font-variant-numeric: tabular-nums;
}
</style>
