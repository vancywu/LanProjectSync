<script setup lang="ts">
import { ref } from "vue";
import type { FileEntry, FileListing } from "../api";

defineOptions({ name: "FileTreeNode" });
const props = defineProps<{
  label: string;
  path: string;
  load: (path: string) => Promise<FileListing>;
  open: (path: string) => void;
}>();

const expanded = ref(false);
const loaded = ref(false);
const loading = ref(false);
const children = ref<FileEntry[]>([]);

async function toggle() {
  if (expanded.value) {
    expanded.value = false;
    return;
  }
  props.open(props.path);
  expanded.value = true;
  if (loaded.value) return;
  loading.value = true;
  try {
    const listing = await props.load(props.path);
    children.value = listing.entries.filter((entry) => entry.dir && !entry.link);
    loaded.value = true;
  } catch {
    expanded.value = false;
  } finally {
    loading.value = false;
  }
}

function openChild(path: string) {
  props.open(path);
}
</script>

<template>
  <div class="tree-node">
    <button type="button" class="tree-label" :class="{ expanded }" @click.stop="toggle">
      <span class="tree-caret">{{ expanded ? "▾" : "▸" }}</span>
      <span class="tree-icon">📁</span>
      <span class="tree-name">{{ label }}</span>
      <span v-if="loading" class="tree-loading">…</span>
    </button>
    <div v-if="expanded" class="tree-children">
      <FileTreeNode
        v-for="child in children"
        :key="child.path"
        :label="child.name"
        :path="child.path"
        :load="load"
        :open="openChild"
      />
      <small v-if="!loading && !children.length" class="tree-empty">空目录</small>
    </div>
  </div>
</template>
