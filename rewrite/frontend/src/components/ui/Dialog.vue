<script setup lang="ts">
import { DialogClose, DialogContent, DialogDescription, DialogOverlay, DialogPortal, DialogRoot, DialogTitle } from "reka-ui";
import AppIcon from "../AppIcon.vue";

withDefaults(
  defineProps<{
    open: boolean;
    title?: string;
    description?: string;
    class?: string;
    bare?: boolean;
    showClose?: boolean;
  }>(),
  { title: "", description: "", class: "", bare: false, showClose: true },
);
const emit = defineEmits<{ "update:open": [value: boolean] }>();
</script>

<template>
  <DialogRoot :open="open" @update:open="emit('update:open', $event)">
    <DialogPortal>
      <DialogOverlay class="dialog-overlay fixed inset-0 z-50" />
      <DialogContent
        :class="[
          'theme-shadow-dialog fixed left-1/2 top-1/2 z-50 flex max-h-[88vh] w-[min(560px,calc(100vw-2rem))] -translate-x-1/2 -translate-y-1/2 flex-col gap-4 overflow-y-auto rounded-xl border border-border bg-card p-6 text-card-foreground focus:outline-none',
          $props.class,
        ]"
      >
        <template v-if="bare">
          <DialogTitle class="sr-only">{{ title || "对话框" }}</DialogTitle>
          <slot />
        </template>
        <template v-else>
          <div v-if="title || description" class="space-y-1.5 pr-8">
            <DialogTitle v-if="title" class="text-base font-semibold tracking-tight">{{ title }}</DialogTitle>
            <DialogDescription v-if="description" class="text-sm text-muted-foreground">{{ description }}</DialogDescription>
          </div>
          <slot />
          <DialogClose
            v-if="showClose"
            class="absolute right-4 top-4 grid size-8 place-items-center rounded-md text-muted-foreground transition-colors hover:bg-secondary hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
            aria-label="关闭"
          >
            <AppIcon name="x" :size="16" />
          </DialogClose>
        </template>
      </DialogContent>
    </DialogPortal>
  </DialogRoot>
</template>
