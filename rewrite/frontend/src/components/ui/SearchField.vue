<script setup lang="ts">
import AppIcon from "../AppIcon.vue";

defineProps<{ modelValue: string; placeholder?: string }>();
const emit = defineEmits<{ "update:modelValue": [value: string] }>();

function update(event: Event) {
  emit("update:modelValue", (event.target as HTMLInputElement).value);
}
</script>

<template>
  <div class="search-field">
    <AppIcon name="search" :size="13" />
    <input :value="modelValue" :placeholder="placeholder" spellcheck="false" @input="update" />
    <button v-if="modelValue" type="button" title="清除" @click="emit('update:modelValue', '')">
      <AppIcon name="x" :size="12" />
    </button>
  </div>
</template>

<style scoped>
.search-field {
  display: flex;
  align-items: center;
  gap: 8px;
  height: 36px;
  flex: 0 0 36px;
  padding: 0 12px;
  border-bottom: 1px solid var(--border);
  background: var(--card);
  color: var(--muted-foreground);
}
.search-field input {
  flex: 1;
  min-width: 0;
  height: 100%;
  border: 0;
  background: transparent;
  color: var(--foreground);
  font-size: 13px;
  outline: none;
}
.search-field button {
  display: grid;
  place-items: center;
  width: 20px;
  height: 20px;
  border: 0;
  border-radius: 3px;
  background: transparent;
  color: var(--muted-foreground);
}
.search-field button:hover {
  background: var(--secondary);
  color: var(--foreground);
}
</style>
