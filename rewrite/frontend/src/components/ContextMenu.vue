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

const focusIndex = ref(0);

function menuItems() {
  return Array.from(menu.value?.querySelectorAll<HTMLButtonElement>(".ctx-item:not(:disabled)") || []);
}
function focusAt(index: number) {
  const nodes = menuItems();
  if (!nodes.length) return;
  const next = (index + nodes.length) % nodes.length;
  focusIndex.value = next;
  nodes[next].focus();
}

function onKey(event: KeyboardEvent) {
  if (!props.open) return;
  if (event.key === "Escape") {
    emit("close");
    event.preventDefault();
    return;
  }
  if (!["ArrowDown", "ArrowUp", "Home", "End", "Enter", " "].includes(event.key)) return;
  const nodes = menuItems();
  if (!nodes.length) return;
  event.preventDefault();
  if (event.key === "Enter" || event.key === " ") {
    if (document.activeElement instanceof HTMLButtonElement) document.activeElement.click();
    return;
  }
  if (event.key === "Home") focusAt(0);
  else if (event.key === "End") focusAt(nodes.length - 1);
  else if (event.key === "ArrowDown") focusAt(focusIndex.value + 1);
  else focusAt(focusIndex.value - 1);
}

watch(() => [props.open, props.x, props.y], () => {
  if (!props.open) return;
  focusIndex.value = 0;
  void place().then(() => nextTick(() => focusAt(0)));
});
onMounted(() => window.addEventListener("keydown", onKey));
onUnmounted(() => window.removeEventListener("keydown", onKey));
</script>

<template>
  <Teleport to="body">
    <div v-if="open" class="ctx-layer" @mousedown.self="emit('close')" @contextmenu.prevent>
      <div
        ref="menu"
        class="ctx-panel"
        role="menu"
        tabindex="-1"
        :style="{ left: left + 'px', top: top + 'px', width: width ? width + 'px' : undefined }"
        @mousedown.stop
      >
        <template v-for="(item, index) in items" :key="index">
          <div v-if="item.separator" class="ctx-sep"></div>
          <button
            v-else
            class="ctx-item"
            role="menuitem"
            :class="{ danger: item.danger }"
            :disabled="item.disabled"
            @click="run(item)"
          >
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
  min-width: 184px;
  padding: 4px;
  border-radius: 9px;
  background: var(--popover);
  border: 1px solid var(--border);
  box-shadow: 0 16px 40px rgb(0 0 0 / 0.18);
  user-select: none;
}
.ctx-item {
  width: 100%;
  height: 30px;
  min-height: 0;
  padding: 0 8px;
  justify-content: flex-start;
  gap: 8px;
  border-radius: 6px;
  background: transparent;
  border: 0;
  color: var(--foreground);
  font-size: var(--text-sm);
  text-align: left;
  outline: none;
}
.ctx-item:hover:not(:disabled),
.ctx-item:focus-visible:not(:disabled) {
  background: var(--secondary);
  color: var(--foreground);
}
.ctx-item:focus-visible {
  box-shadow: inset 0 0 0 1px var(--ring);
}
.ctx-item:disabled {
  opacity: 0.4;
}
.ctx-item.danger {
  color: var(--destructive);
}
.ctx-item.danger:hover:not(:disabled),
.ctx-item.danger:focus-visible:not(:disabled) {
  background: color-mix(in srgb, var(--destructive) 12%, transparent);
  color: var(--destructive);
}
.ctx-icon {
  color: var(--muted-foreground);
}
.ctx-item:hover:not(:disabled) .ctx-icon,
.ctx-item:focus-visible:not(:disabled) .ctx-icon {
  color: currentColor;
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
  background: var(--border);
}
</style>

