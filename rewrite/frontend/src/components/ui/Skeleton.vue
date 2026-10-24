<script setup lang="ts">
withDefaults(
  defineProps<{
    width?: string;
    height?: string;
    radius?: string;
  }>(),
  { width: "100%", height: "14px", radius: "6px" },
);
</script>

<template>
  <div class="ui-skeleton" :style="{ width, height, borderRadius: radius }" aria-hidden="true"></div>
</template>

<style scoped>
.ui-skeleton {
  position: relative;
  overflow: hidden;
  background: var(--secondary);
}
.ui-skeleton::after {
  content: "";
  position: absolute;
  inset: 0;
  transform: translateX(-100%);
  background: linear-gradient(90deg, transparent, color-mix(in srgb, var(--foreground) 6%, transparent), transparent);
  animation: ui-skeleton-sweep 1.4s ease-in-out infinite;
}
@keyframes ui-skeleton-sweep {
  100% {
    transform: translateX(100%);
  }
}
@media (prefers-reduced-motion: reduce) {
  .ui-skeleton::after {
    animation: none;
  }
}
</style>
