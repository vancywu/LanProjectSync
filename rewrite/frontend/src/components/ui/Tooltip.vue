<script setup lang="ts">
import { TooltipArrow, TooltipContent, TooltipPortal, TooltipProvider, TooltipRoot, TooltipTrigger } from "reka-ui";

withDefaults(
  defineProps<{
    text: string;
    side?: "top" | "right" | "bottom" | "left";
    delay?: number;
  }>(),
  { side: "right", delay: 350 },
);
</script>

<template>
  <TooltipProvider :delay-duration="delay">
    <TooltipRoot>
      <TooltipTrigger as-child>
        <slot />
      </TooltipTrigger>
      <TooltipPortal>
        <TooltipContent :side="side" :side-offset="8" class="ui-tooltip">
          {{ text }}
          <TooltipArrow class="ui-tooltip-arrow" />
        </TooltipContent>
      </TooltipPortal>
    </TooltipRoot>
  </TooltipProvider>
</template>

<style scoped>
:global(.ui-tooltip) {
  z-index: 1000;
  padding: 4px 8px;
  border: 1px solid var(--border);
  border-radius: 6px;
  background: var(--popover);
  color: var(--popover-foreground);
  font-size: var(--text-xs);
  line-height: 1.4;
  box-shadow: 0 8px 24px rgb(0 0 0 / 0.14);
}
:global(.ui-tooltip-arrow) {
  fill: var(--popover);
}
</style>
