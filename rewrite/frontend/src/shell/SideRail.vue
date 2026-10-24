<script setup lang="ts">
import { computed } from "vue";
import AppIcon from "../components/AppIcon.vue";
import Tooltip from "../components/ui/Tooltip.vue";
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
    <Tooltip v-for="item in items" :key="item.kind" :text="item.label" side="right">
      <button
        class="rail-item"
        :class="{ active: activeKind === item.kind }"
        :aria-label="item.label"
        :aria-current="activeKind === item.kind ? 'page' : undefined"
        @click="open(item.kind)"
      >
        <AppIcon :name="item.icon" :size="18" />
        <span v-if="item.kind === 'terminal' && terminalCount" class="rail-count">{{ terminalCount }}</span>
      </button>
    </Tooltip>
  </nav>
</template>

<style scoped>
.side-rail {
  width: var(--rail-width);
  flex: 0 0 var(--rail-width);
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 2px;
  padding: var(--space-2) 0;
  background: var(--sidebar);
  border-right: 1px solid var(--border);
}
.rail-item {
  position: relative;
  width: 36px;
  height: 36px;
  min-height: 0;
  padding: 0;
  border: 1px solid transparent;
  border-radius: 8px;
  background: transparent;
  color: var(--muted-foreground);
  transition: background-color 120ms ease, color 120ms ease;
}
.rail-item:hover {
  background: var(--secondary);
  color: var(--foreground);
}
.rail-item.active {
  background: color-mix(in srgb, var(--primary) 12%, transparent);
  color: var(--primary-text);
  border-color: color-mix(in srgb, var(--primary) 22%, transparent);
}
.rail-item.active::before {
  content: "";
  position: absolute;
  left: -7px;
  top: 9px;
  bottom: 9px;
  width: 2px;
  border-radius: 2px;
  background: var(--primary);
}
.rail-item:focus-visible {
  outline: 2px solid var(--ring);
  outline-offset: 1px;
}
.rail-count {
  position: absolute;
  top: 3px;
  right: 3px;
  min-width: 13px;
  height: 13px;
  padding: 0 3px;
  border-radius: 7px;
  background: var(--primary);
  color: var(--primary-foreground);
  font-size: 10px;
  line-height: 13px;
  font-weight: 700;
}
</style>
