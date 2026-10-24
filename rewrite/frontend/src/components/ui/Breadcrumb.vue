<script setup lang="ts">
import { computed } from "vue";
import AppIcon from "../AppIcon.vue";

export type Crumb = { label: string; path: string };

const props = withDefaults(defineProps<{ items: Crumb[]; max?: number }>(), { max: 4 });
const emit = defineEmits<{ navigate: [path: string] }>();

const compact = computed(() => {
  const max = Math.max(3, props.max);
  if (props.items.length <= max) return props.items;
  return [props.items[0], { label: "…", path: "" }, ...props.items.slice(-2)];
});
</script>

<template>
  <nav class="ui-crumbs" aria-label="路径">
    <template v-for="(item, index) in compact" :key="item.path || index">
      <AppIcon v-if="index" name="chevron-right" :size="12" class="ui-crumb-sep" />
      <button
        v-if="item.path"
        type="button"
        class="ui-crumb"
        :class="{ current: index === compact.length - 1 }"
        :title="item.label"
        @click="emit('navigate', item.path)"
      >
        {{ item.label }}
      </button>
      <span v-else class="ui-crumb-ellipsis" aria-hidden="true">{{ item.label }}</span>
    </template>
  </nav>
</template>

<style scoped>
.ui-crumbs {
  display: flex;
  align-items: center;
  gap: 2px;
  flex: 1 1 auto;
  min-width: 0;
  height: var(--control-md);
  padding: 0 var(--space-2);
  overflow: hidden;
  border: 1px solid var(--border);
  border-radius: calc(var(--radius) - 2px);
  background: var(--card);
}
.ui-crumb-sep {
  flex: 0 0 auto;
  color: var(--muted-foreground);
  opacity: 0.55;
}
.ui-crumb {
  flex: 0 1 auto;
  min-width: 0;
  max-width: 100%;
  height: 24px;
  min-height: 0;
  padding: 0 6px;
  overflow: hidden;
  border: 0;
  background: transparent;
  color: var(--muted-foreground);
  font-size: var(--text-xs);
  line-height: 24px;
  white-space: nowrap;
  text-overflow: ellipsis;
  display: block;
}
.ui-crumb:hover {
  background: var(--secondary);
  color: var(--foreground);
}
.ui-crumb.current {
  color: var(--foreground);
  font-weight: 600;
}
.ui-crumb-ellipsis {
  padding: 0 4px;
  color: var(--muted-foreground);
  font-size: var(--text-xs);
}
</style>
