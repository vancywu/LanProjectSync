<script setup lang="ts">
type DotTone = "online" | "running" | "waiting" | "error" | "sleeping" | "idle" | "muted";

withDefaults(defineProps<{ tone?: DotTone; size?: number }>(), { tone: "idle", size: 7 });
</script>

<template>
  <span
    class="status-dot"
    :class="tone"
    :style="{ width: `${size}px`, height: `${size}px` }"
    aria-hidden="true"
  ></span>
</template>

<style scoped>
.status-dot {
  display: inline-block;
  flex: 0 0 auto;
  border-radius: 50%;
  background: var(--muted-foreground);
}
.status-dot.online,
.status-dot.running {
  background: var(--primary);
  box-shadow: 0 0 0 2px color-mix(in srgb, var(--primary) 16%, transparent);
}
.status-dot.waiting {
  background: var(--warn);
  box-shadow: 0 0 0 2px color-mix(in srgb, var(--warn) 18%, transparent);
}
.status-dot.error {
  background: var(--danger);
  box-shadow: 0 0 0 2px color-mix(in srgb, var(--danger) 16%, transparent);
}
.status-dot.sleeping,
.status-dot.idle,
.status-dot.muted {
  background: var(--muted-foreground);
}
</style>
