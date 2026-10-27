<script setup lang="ts">
import { computed } from "vue";
import AppIcon from "../components/AppIcon.vue";
import type { Workspace } from "../composables/useWorkspace";

const props = defineProps<{ workspace: Workspace; activeKind: string; pendingCount?: number; settingsActive?: boolean }>();
const emit = defineEmits<{ terminal: []; settings: [] }>();

const items = [
  { kind: "center", icon: "grid", label: "主机总览" },
  { kind: "sync", icon: "sync", label: "项目同步" },
  { kind: "files", icon: "folder-open", label: "文件管理" },
  { kind: "receive", icon: "inbox", label: "接收申请" },
  { kind: "terminal", icon: "terminal", label: "远程终端" },
  { kind: "assistant", icon: "sparkles", label: "智能助手" },
  { kind: "history", icon: "clock", label: "传输历史" },
] as const;

const terminalCount = computed(() => props.workspace.terminalTabs.value.length);

function open(kind: string) {
  if (kind === "terminal") {
    emit("terminal");
    return;
  }
  props.workspace.openUtility(kind as "center" | "files" | "sync" | "history" | "receive" | "assistant");
}
</script>

<template>
  <nav class="side-rail" aria-label="主导航">
    <div class="sidebar-brand">
      <span class="brand-mark"><AppIcon name="network" :size="20" /></span>
      <span class="brand-copy"><strong>邻同步</strong></span>
    </div>

    <div class="nav-list">
      <button
        v-for="item in items"
        :key="item.kind"
        class="rail-item"
        :class="{ active: activeKind === item.kind }"
        :aria-current="activeKind === item.kind ? 'page' : undefined"
        @click="open(item.kind)"
      >
        <AppIcon :name="item.icon" :size="17" />
        <span>{{ item.label }}</span>
        <span v-if="item.kind === 'receive' && pendingCount" class="nav-count attention">{{ pendingCount }}</span>
        <span v-else-if="item.kind === 'terminal' && terminalCount" class="nav-count">{{ terminalCount }}</span>
      </button>
    </div>

    <div class="nav-spacer"></div>
    <button class="rail-item settings-item" :class="{ active: settingsActive }" @click="emit('settings')">
      <AppIcon name="settings" :size="17" /><span>设置</span>
    </button>
  </nav>
</template>

<style scoped>
.side-rail {
  flex: 1 1 auto;
  min-height: 0;
  display: flex;
  flex-direction: column;
  padding: 16px 12px 10px;
  gap: 0;
  background: transparent;
}
.sidebar-brand {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 2px 8px 22px;
}
.brand-mark {
  width: 36px;
  height: 36px;
  display: grid;
  place-items: center;
  border-radius: 11px;
  color: var(--primary-foreground);
  background: var(--primary);
  box-shadow: var(--shadow-primary);
}
.brand-copy { display: flex; flex-direction: column; line-height: 1.15; }
.brand-copy strong { font-size: 17px; letter-spacing: .02em; color: var(--foreground); }
.nav-list { display: grid; min-height: 0; gap: 3px; overflow-y: auto; }
.rail-item {
  position: relative;
  width: 100%;
  min-height: 40px;
  display: flex;
  align-items: center;
  justify-content: flex-start;
  gap: 11px;
  padding: 0 10px;
  border: 1px solid transparent;
  border-radius: 9px;
  background: transparent;
  color: var(--muted-foreground);
  text-align: left;
  font-size: 14px;
  font-weight: 500;
  transition: background-color 130ms ease, color 130ms ease, border-color 130ms ease;
}
.rail-item:hover { background: var(--secondary); color: var(--foreground); }
.rail-item.active { background: color-mix(in srgb, var(--primary) 11%, var(--card)); border-color: color-mix(in srgb, var(--primary) 15%, transparent); color: var(--primary-text); font-weight: 650; }
.rail-item.active::before { content: ""; position: absolute; left: -1px; top: 8px; bottom: 8px; width: 3px; border-radius: 0 3px 3px 0; background: var(--primary); }
.nav-count { margin-left: auto; min-width: 20px; height: 20px; display: grid; place-items: center; padding: 0 6px; border-radius: 999px; background: var(--secondary); color: var(--muted-foreground); font-size: 12px; font-weight: 700; }
.nav-count.attention { background: var(--destructive); color: var(--destructive-foreground); }
.nav-spacer { flex: 1; min-height: 12px; }
.settings-item { margin-top: 8px; border-top-color: var(--border); border-radius: 0 0 9px 9px; }
@media (max-width: 780px) {
  .side-rail { padding: 10px 8px 6px; }
  .sidebar-brand { padding-bottom: 14px; }
  .rail-item { min-height: 36px; }
}
</style>
