<script setup lang="ts">
import { SelectContent, SelectIcon, SelectItem, SelectItemIndicator, SelectItemText, SelectPortal, SelectRoot, SelectTrigger, SelectValue, SelectViewport } from "reka-ui";
import AppIcon from "../AppIcon.vue";

type Option = { value: string; label: string };
const model = defineModel<string>();
withDefaults(defineProps<{ options: Option[]; placeholder?: string; class?: string; disabled?: boolean }>(), {
  placeholder: "请选择",
  class: "",
  disabled: false,
});
</script>

<template>
  <SelectRoot v-model="model" :disabled="disabled">
    <SelectTrigger
      :class="[
        'theme-shadow-control flex h-9 w-full items-center justify-between gap-2 rounded-md border border-input bg-background px-3 py-2 text-sm focus:outline-none focus:ring-2 focus:ring-ring disabled:cursor-not-allowed disabled:opacity-50',
        $props.class,
      ]"
    >
      <SelectValue :placeholder="placeholder" />
      <SelectIcon><AppIcon name="chevron-down" :size="14" /></SelectIcon>
    </SelectTrigger>
    <SelectPortal>
      <SelectContent
        position="popper"
        :side-offset="4"
        class="theme-shadow-dialog z-50 min-w-[var(--reka-select-trigger-width)] overflow-hidden rounded-lg border border-border bg-popover p-1 text-popover-foreground"
      >
        <SelectViewport>
          <SelectItem
            v-for="option in options"
            :key="option.value"
            :value="option.value"
            class="relative flex cursor-default select-none items-center rounded-md py-2 pl-8 pr-3 text-sm outline-none data-[highlighted]:bg-secondary data-[highlighted]:text-secondary-foreground"
          >
            <SelectItemIndicator class="absolute left-2 inline-flex items-center"><AppIcon name="check" :size="14" /></SelectItemIndicator>
            <SelectItemText>{{ option.label }}</SelectItemText>
          </SelectItem>
        </SelectViewport>
      </SelectContent>
    </SelectPortal>
  </SelectRoot>
</template>

