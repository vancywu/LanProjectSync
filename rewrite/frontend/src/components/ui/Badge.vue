<script setup lang="ts">
import { cn } from "../../lib/utils";

withDefaults(defineProps<{ class?: string; variant?: "default" | "secondary" | "outline" | "success" | "warning" | "destructive" }>(), {
  class: "",
  variant: "default",
});
const variants: Record<string, string> = {
  default: "border-transparent bg-secondary text-secondary-foreground",
  secondary: "border-transparent bg-secondary text-secondary-foreground",
  outline: "border-border text-foreground",
  success: "border-[var(--green-6)] bg-[var(--green-3)] text-[var(--green-11)]",
  warning: "border-[var(--amber-6)] bg-[var(--amber-3)] text-[var(--amber-11)]",
  destructive: "border-[var(--red-6)] bg-[var(--red-3)] text-[var(--red-11)]",
};
</script>

<template>
  <span :class="cn('inline-flex items-center rounded-md border px-2 py-0.5 text-xs font-medium', variants[variant], $props.class)">
    <slot />
  </span>
</template>

