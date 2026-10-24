<script setup lang="ts">
import { nextTick, onMounted, onUnmounted, ref, watch } from "vue";
import AppIcon from "./AppIcon.vue";

export type MenuItem = {
  label?: string;
  icon?: string;
  shortcut?: string;
  danger?: boolean;
  separator?: boolean;
  disabled?: boolean;
  action?: () => void;
};

const props = defineProps<{ open: boolean; x: number; y: number; items: MenuItem[]; width?: number }>();
const emit = defineEmits<{ close: [] }>();
const menu = ref<HTMLDivElement>();
const left = ref(props.x);
const top = ref(props.y);

async function place() {
  left.value = props.x;
  top.value = props.y;
  await nextTick();
  const el = menu.value;
  if (!el) return;
  const rect = el.getBoundingClientRect();
  const margin = 8;
  if (left.value + rect.width > window.innerWidth - margin) left.value = Math.max(margin, props.x - rect.width);
  if (top.value + rect.height > window.innerHeight - margin) top.value = Math.max(margin, props.y - rect.height);
}

function run(item: MenuItem) {
  if (item.disabled || item.separator) return;
  emit("close");
  item.action?.();
}

function onKey(event: KeyboardEvent) {
  if (event.key === "Escape") emit("close");
}

watch(() => [props.open, props.x, props.y], () => {
  if (props.open) void place();
});
onMounted(() => window.addEventListener("keydown", onKey));
onUnmounted(() => window.removeEventListener("keydown", onKey));
</script>

<template>
  <Teleport to="body">
    <div v-if="open" class="ctx-layer" @mousedown.self="emit('close')" @contextmenu.prevent>
      <div ref="menu" class="ctx-panel" :style="{ left: left + 'px', top: top + 'px', width: width ? width + 'px' : undefined }" @mousedown.stop>
        <template v-for="(item, index) in items" :key="index">
          <div v-if="item.separator" class="ctx-sep"></div>
          <button v-else class="ctx-item" :class="{ danger: item.danger }" :disabled="item.disabled" @click="run(item)">
            <AppIcon v-if="item.icon" :name="item.icon" :size="14" class="ctx-icon" />
            <span class="ctx-label">{{ item.label }}</span>
            <kbd v-if="item.shortcut">{{ item.shortcut }}</kbd>
          </button>
        </template>
      </div>
    </div>
  </Teleport>
</template>

<style scoped>
.ctx-layer {
  position: fixed;
  inset: 0;
  z-index: 900;
}
.ctx-panel {
  position: fixed;
  min-width: 176px;
  padding: 4px;
  border-radius: 7px;
  background: var(--surface-3);
  border: 1px solid var(--line-strong);
  box-shadow: 0 14px 36px #000a;
  user-select: none;
}
.ctx-item {
  width: 100%;
  height: 30px;
  min-height: 0;
  padding: 0 8px;
  justify-content: flex-start;
  gap: 8px;
  border-radius: 4px;
  background: transparent;
  border: 0;
  color: var(--text-2);
  font-size: 13.5px;
  text-align: left;
}
.ctx-item:hover:not(:disabled) {
  background: var(--line);
  color: var(--text);
}
.ctx-item:disabled {
  opacity: 0.4;
}
.ctx-item.danger {
  color: var(--danger);
}
.ctx-item.danger:hover:not(:disabled) {
  background: var(--danger-soft);
  color: var(--danger-strong);
}
.ctx-icon {
  color: var(--muted-foreground);
}
.ctx-item:hover:not(:disabled) .ctx-icon {
  color: var(--text-2);
}
.ctx-label {
  flex: 1;
}
.ctx-item kbd {
  color: var(--muted-foreground);
  font: 9.5px "Cascadia Mono", Consolas, monospace;
  letter-spacing: 0.02em;
}
.ctx-sep {
  height: 1px;
  margin: 4px 6px;
  background: var(--line-strong);
}
</style>

