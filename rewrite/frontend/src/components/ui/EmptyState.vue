<script setup lang="ts">
import AppIcon from "../AppIcon.vue";

withDefaults(
  defineProps<{
    title: string;
    description?: string;
    icon?: string;
    compact?: boolean;
  }>(),
  { icon: "inbox", compact: false },
);
</script>

<template>
  <div class="ui-empty" :class="{ compact }">
    <span class="ui-empty-icon"><AppIcon :name="icon" :size="compact ? 18 : 22" /></span>
    <strong>{{ title }}</strong>
    <p v-if="description">{{ description }}</p>
    <div v-if="$slots.default" class="ui-empty-actions"><slot /></div>
  </div>
</template>

<style scoped>
.ui-empty {
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 6px;
  min-height: 160px;
  padding: var(--space-6);
  text-align: center;
  color: var(--muted-foreground);
}
.ui-empty.compact {
  min-height: 92px;
  padding: var(--space-4);
}
.ui-empty-icon {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 36px;
  height: 36px;
  margin-bottom: 2px;
  border: 1px solid var(--border);
  border-radius: 10px;
  background: var(--secondary);
  color: var(--muted-foreground);
}
.ui-empty strong {
  font-size: var(--text-sm);
  font-weight: 600;
  color: var(--foreground);
}
.ui-empty p {
  margin: 0;
  max-width: 42ch;
  font-size: var(--text-xs);
  line-height: 1.6;
}
.ui-empty-actions {
  margin-top: var(--space-2);
}
</style>
