<script setup lang="ts">
import { onMounted, onUnmounted, ref, watch } from "vue";
import { EditorView, keymap } from "@codemirror/view";
import { Compartment, EditorState } from "@codemirror/state";
import { basicSetup } from "codemirror";
import { oneDark } from "@codemirror/theme-one-dark";

const props = defineProps<{
  modelValue: string;
  readonly?: boolean;
  placeholder?: string;
}>();
const emit = defineEmits<{ "update:modelValue": [value: string]; save: [] }>();

const host = ref<HTMLDivElement>();
const readonlyCompartment = new Compartment();
let view: EditorView | null = null;
let syncing = false;

function isDark() {
  return document.documentElement.classList.contains("dark");
}

onMounted(() => {
  if (!host.value) return;
  view = new EditorView({
    parent: host.value,
    state: EditorState.create({
      doc: props.modelValue,
      extensions: [
        basicSetup,
        EditorView.lineWrapping,
        EditorView.updateListener.of((update) => {
          if (!update.docChanged || syncing) return;
          emit("update:modelValue", update.state.doc.toString());
        }),
        keymap.of([
          {
            key: "Mod-s",
            preventDefault: true,
            run: () => {
              emit("save");
              return true;
            },
          },
        ]),
        readonlyCompartment.of(EditorState.readOnly.of(!!props.readonly)),
        ...(isDark() ? [oneDark] : []),
      ],
    }),
  });
});

watch(
  () => props.modelValue,
  (value) => {
    if (!view) return;
    const current = view.state.doc.toString();
    if (value === current) return;
    syncing = true;
    view.dispatch({ changes: { from: 0, to: current.length, insert: value } });
    syncing = false;
  },
);

watch(
  () => props.readonly,
  (readonly) => {
    view?.dispatch({
      effects: readonlyCompartment.reconfigure(EditorState.readOnly.of(!!readonly)),
    });
  },
);

onUnmounted(() => {
  view?.destroy();
  view = null;
});
</script>

<template>
  <div ref="host" class="code-editor"></div>
</template>

<style scoped>
.code-editor {
  flex: 1;
  min-height: 0;
  overflow: hidden;
  border: 1px solid var(--border);
  border-radius: 9px;
  background: var(--background);
}
.code-editor :deep(.cm-editor) {
  height: 100%;
}
.code-editor :deep(.cm-scroller) {
  font-family: "Cascadia Mono", Consolas, monospace;
  font-size: 13px;
  line-height: 1.65;
}
.code-editor :deep(.cm-content) {
  min-height: 100%;
  padding: 8px 0;
}
.code-editor :deep(.cm-gutters) {
  background: var(--card);
  border-right: 1px solid var(--border);
  color: var(--muted-foreground);
}
.code-editor :deep(.cm-activeLineGutter),
.code-editor :deep(.cm-activeLine) {
  background: color-mix(in srgb, var(--primary) 6%, transparent);
}
.code-editor :deep(.cm-selectionBackground) {
  background: color-mix(in srgb, var(--primary) 18%, transparent) !important;
}
</style>
