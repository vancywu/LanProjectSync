<script setup lang="ts">
import { cn } from "../../lib/utils";

const model = defineModel<string | number>();
withDefaults(defineProps<{ class?: string; type?: string; placeholder?: string }>(), {
  class: "",
  type: "text",
});
</script>

<template>
  <input
    v-model="model"
    :type="type"
    :placeholder="placeholder"
    :class="cn('theme-shadow-control flex h-9 w-full rounded-md border border-input bg-background px-3 py-1 text-sm transition-colors placeholder:text-muted-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring disabled:cursor-not-allowed disabled:opacity-50', $props.class)"
  />
</template>
