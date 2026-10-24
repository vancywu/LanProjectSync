<script setup lang="ts">
import { computed } from "vue";
import AppIcon from "../components/AppIcon.vue";
import type { Workspace } from "../composables/useWorkspace";

const props = defineProps<{ workspace: Workspace; activeKind: string }>();
const emit = defineEmits<{ terminal: [] }>();

const items = [
  { kind: "center", icon: "server", label: "主机" },
  { kind: "sync", icon: "sync", label: "同步" },
  { kind: "files", icon: "folder-open", label: "文件" },
  { kind: "terminal", icon: "terminal", label: "终端" },
  { kind: "history", icon: "clock", label: "历史" },
] as const;

const terminalCount = computed(() => props.workspace.tabs.value.filter((t) => t.kind === "terminal").length);

function open(kind: string) {
  if (kind === "terminal") {
    const latest = [...props.workspace.tabs.value].reverse().find((t) => t.kind === "terminal");
    if (latest) props.workspace.activate(latest.id);
    else emit("terminal");
    return;
  }
  if (kind === "center") {
    props.workspace.openUtility("center");
    return;
  }
  props.workspace.openUtility(kind as "files" | "sync" | "history");
}
</script>

<template>
  <nav class="side-rail">
    <button
      v-for="item in items"
      :key="item.kind"
      class="rail-item"
      :class="{ active: activeKind === item.kind }"
      :title="item.label"
      @click="open(item.kind)"
    >
      <AppIcon :name="item.icon" :size="18" />
      <span v-if="item.kind === 'terminal' && terminalCount" class="rail-count">{{ terminalCount }}</span>
    </button>
  </nav>
</template>

<style scoped>
.side-rail {
  width: 52px;
  flex: 0 0 44px;
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 3px;
  padding: 8px 0;
  background: var(--surface-2);
  border-right: 1px solid var(--surface-3);
}
.rail-item {
  position: relative;
  width: 32px;
  height: 32px;
  min-height: 0;
  padding: 0;
  border-radius: 6px;
  background: transparent;
  color: var(--muted-foreground);
  border: 1px solid transparent;
}
.rail-item:hover {
  background: var(--surface-2);
  color: var(--line-strong);
}
.rail-item.active {
  background: var(--accent-soft);
  color: var(--accent);
  border-color: var(--accent-soft);
}
.rail-item.active::before {
  content: "";
  position: absolute;
  left: -6px;
  top: 7px;
  bottom: 7px;
  width: 2px;
  border-radius: 2px;
  background: var(--accent);
}
.rail-count {
  position: absolute;
  top: 1px;
  right: 0;
  min-width: 12px;
  height: 12px;
  padding: 0 3px;
  border-radius: 6px;
  background: var(--accent);
  color: var(--accent-ink);
  font-size: 11px;
  line-height: 12px;
  font-weight: 700;
}
</style>
