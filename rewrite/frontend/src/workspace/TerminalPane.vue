<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, ref, watch } from "vue";
import { Terminal } from "@xterm/xterm";
import { FitAddon } from "@xterm/addon-fit";
import { WebglAddon } from "@xterm/addon-webgl";
import { SearchAddon } from "@xterm/addon-search";
import "@xterm/xterm/css/xterm.css";
import * as api from "../api";
import Button from "../components/ui/Button.vue";
import Dialog from "../components/ui/Dialog.vue";
import { xtermTheme } from "../composables/terminalThemes";
import { MAX_WEBGL_PANES } from "../lib/terminal";
import type { TerminalPaneApi } from "../composables/useWorkspace";

const props = defineProps<{
  hostKey: string;
  sessionId: string;
  fontSize: number;
  fontFamily: string;
  lineHeight: number;
  cursorBlink: boolean;
  themeKey: string;
  active: boolean;
  visible?: boolean;
}>();
const emit = defineEmits<{
  exit: [number];
  focus: [];
  context: [payload: { x: number; y: number; hasSelection: boolean }];
  restart: [];
  "font-size": [size: number];
  error: [text: string];
}>();
const host = ref<HTMLDivElement>();
const root = ref<HTMLDivElement>();
const searchOpen = ref(false);
const searchText = ref("");
const searchInfo = ref("");
const pasteText = ref("");
const errorText = ref("");
const ended = ref(false);
const exitCode = ref(0);
let term: Terminal | undefined;
let fitAddon: FitAddon | undefined;
let searchAddon: SearchAddon | undefined;
let observer: ResizeObserver | undefined;
let disposed = false;
let generation = 0;
let offset = 0;
let inputQueue: Uint8Array[] = [];
let writing = false;
let resizeTimer: ReturnType<typeof setTimeout> | undefined;
let searchTimer: ReturnType<typeof setTimeout> | undefined;
let inputTimer: ReturnType<typeof setTimeout> | undefined;
let webglRelease: (() => void) | undefined;

// Browsers cap the number of live WebGL contexts. Terminal tabs stay mounted
// while hidden, so allocating one context per pane quickly exhausts that budget
// and breaks rendering. Keep a global cap and let the remaining panes use the
// DOM renderer instead.
let webglContexts = 0;

function releaseWebgl() {
  webglRelease?.();
  webglRelease = undefined;
}

function enableWebgl() {
  if (disposed || !term || webglRelease || props.visible === false) return;
  if (webglContexts >= MAX_WEBGL_PANES) return;
  let addon: WebglAddon | undefined;
  let released = false;
  const release = () => {
    if (released) return;
    released = true;
    webglContexts = Math.max(0, webglContexts - 1);
    if (webglRelease === release) webglRelease = undefined;
    try {
      addon?.dispose();
    } catch {}
  };
  try {
    addon = new WebglAddon();
    webglContexts += 1;
    addon.onContextLoss(release);
    term.loadAddon(addon);
    if (!released) webglRelease = release;
  } catch {
    if (!released) {
      released = true;
      webglContexts = Math.max(0, webglContexts - 1);
    }
    try {
      addon?.dispose();
    } catch {}
  }
}

const theme = computed(() => xtermTheme(props.themeKey));

function decode(value: string): Uint8Array {
  const binary = atob(value);
  const bytes = new Uint8Array(binary.length);
  for (let i = 0; i < binary.length; i++) bytes[i] = binary.charCodeAt(i);
  return bytes;
}
function encode(value: Uint8Array): string {
  let text = "";
  for (let i = 0; i < value.length; i += 8192) {
    text += String.fromCharCode(...value.subarray(i, i + 8192));
  }
  return btoa(text);
}
function sleep(ms: number) {
  return new Promise<void>((resolve) => setTimeout(resolve, ms));
}

async function attach() {
  detach();
  const token = ++generation;
  offset = 0;
  ended.value = false;
  errorText.value = "";
  term?.reset();
  await nextTick();
  fit();
  term?.focus();
  let snapshot = true;
  let failures = 0;
  while (!disposed && token === generation) {
    if (!props.active || props.visible === false || document.visibilityState === "hidden") {
      await sleep(500);
      continue;
    }
    try {
      const reply = await api.terminal(props.hostKey, {
        op: "poll",
        id: props.sessionId,
        offset,
        snapshot,
      });
      if (disposed || token !== generation) return;
      failures = 0;
      errorText.value = "";
      snapshot = false;
      if (reply.reset) {
        term?.reset();
        if (reply.cols && reply.rows) term?.resize(reply.cols, reply.rows);
      }
      if (reply.data) {
        const bytes = decode(reply.data);
        await new Promise<void>((resolve) => term?.write(bytes, resolve));
      }
      offset = reply.offset;
      if (reply.reset) {
        fit();
        void resizeRemote();
      }
      if (reply.state !== "running") {
        ended.value = true;
        exitCode.value = reply.exit || 0;
        emit("exit", reply.exit);
        return;
      }
      if (!reply.data) await sleep(80);
    } catch (e) {
      if (disposed || token !== generation) return;
      failures++;
      if (failures > 60) {
        errorText.value = String(e).replace(/^Error: /, "");
        emit("error", errorText.value);
        return;
      }
      // The shell lives on the peer. Keep this pane attached to the same
      // session and request a fresh snapshot after the network comes back.
      errorText.value = "连接中断，正在恢复…";
      snapshot = true;
      offset = 0;
      await sleep(Math.min(600 * failures, 4000));
    }
  }
}

function detach() {
  generation++;
  inputQueue = [];
  writing = false;
  clearTimeout(inputTimer);
  inputTimer = undefined;
}

function queueInput(bytes: Uint8Array) {
  if (!term) return;
  if (inputQueue.reduce((n, value) => n + value.length, 0) + bytes.length > 512 * 1024) {
    errorText.value = "输入过多，请分批粘贴";
    return;
  }
  for (let i = 0; i < bytes.length; i += 8192) inputQueue.push(bytes.slice(i, i + 8192));
  // Coalesce keystrokes that arrive in the same frame. Without this every
  // character becomes a separate authenticated HTTPS request.
  if (!inputTimer) inputTimer = setTimeout(() => {
    inputTimer = undefined;
    void flushInput();
  }, 16);
}

async function flushInput() {
  if (writing) return;
  writing = true;
  const token = generation;
  try {
    while (inputQueue.length && token === generation) {
      const first = inputQueue.shift()!;
      let merged = first;
      while (inputQueue.length && merged.length + inputQueue[0].length <= 16 * 1024) {
        const next = inputQueue.shift()!;
        const combined = new Uint8Array(merged.length + next.length);
        combined.set(merged);
        combined.set(next, merged.length);
        merged = combined;
      }
      await api.terminal(props.hostKey, { op: "input", id: props.sessionId, data: encode(merged) });
    }
  } catch (e) {
    if (token === generation) {
      errorText.value = String(e).replace(/^Error: /, "");
      emit("error", errorText.value);
    }
  } finally {
    writing = false;
    if (inputQueue.length && token === generation) void flushInput();
  }
}

function send(text: string, enter = true) {
  const value = enter ? text + "\r" : text;
  queueInput(new TextEncoder().encode(value));
  term?.focus();
}

function fit() {
  if (!host.value?.clientWidth || !host.value?.clientHeight || !fitAddon || !term) return;
  try {
    const dims = fitAddon.proposeDimensions();
    if (!dims || !Number.isFinite(dims.cols) || !Number.isFinite(dims.rows)) return;
    const cols = Math.max(20, Math.min(400, dims.cols));
    const rows = Math.max(5, Math.min(200, dims.rows));
    if (cols !== term.cols || rows !== term.rows) {
      term.resize(cols, rows);
      void resizeRemote();
    }
  } catch {}
}

async function resizeRemote() {
  clearTimeout(resizeTimer);
  resizeTimer = setTimeout(() => {
    if (!term || disposed) return;
    void api
      .terminal(props.hostKey, { op: "resize", id: props.sessionId, cols: term.cols, rows: term.rows })
      .catch(() => undefined);
  }, 120);
}

async function copySelection() {
  const text = term?.getSelection() || "";
  if (!text) return;
  try {
    await api.writeLocalClipboard(text);
  } catch (e) {
    emit("error", String(e).replace(/^Error: /, ""));
  }
}

function handlePasteText(text: string) {
  if (!text) return;
  if (text.includes("\n") || text.includes("\r")) {
    pasteText.value = text;
    return;
  }
  queueInput(new TextEncoder().encode(text));
  term?.focus();
}

async function pasteClipboard() {
  try {
    const text = await api.readLocalClipboard();
    handlePasteText(text);
  } catch (e) {
    emit("error", String(e).replace(/^Error: /, ""));
  }
}

function confirmPaste() {
  const text = pasteText.value;
  pasteText.value = "";
  queueInput(new TextEncoder().encode(text));
  term?.focus();
}

function onNativeCopy(event: ClipboardEvent) {
  const text = term?.getSelection() || "";
  if (!text) return;
  event.preventDefault();
  event.stopImmediatePropagation();
  event.clipboardData?.setData("text/plain", text);
  void api.writeLocalClipboard(text).catch(() => undefined);
}

function onNativePaste(event: ClipboardEvent) {
  const text = event.clipboardData?.getData("text/plain") || "";
  if (!text) return;
  event.preventDefault();
  event.stopImmediatePropagation();
  handlePasteText(text);
}

function clear() {
  term?.clear();
  term?.focus();
}

function search() {
  searchOpen.value = true;
  nextTick(() => {
    const input = root.value?.querySelector<HTMLInputElement>(".term-search input");
    input?.focus();
    input?.select();
  });
}

function closeSearch() {
  searchOpen.value = false;
  searchInfo.value = "";
  searchAddon?.clearDecorations();
  term?.focus();
}

function doSearch(incremental = true) {
  clearTimeout(searchTimer);
  searchTimer = setTimeout(() => {
    if (!searchText.value) {
      searchAddon?.clearDecorations();
      searchInfo.value = "";
      return;
    }
    searchAddon?.findNext(searchText.value, { incremental });
  }, 80);
}

function findNext() {
  if (searchText.value) searchAddon?.findNext(searchText.value);
}
function findPrevious() {
  if (searchText.value) searchAddon?.findPrevious(searchText.value);
}

function openContext(event: MouseEvent) {
  event.preventDefault();
  emit("context", {
    x: event.clientX,
    y: event.clientY,
    hasSelection: !!term?.getSelection(),
  });
}

function applyOptions() {
  if (!term) return;
  term.options.fontSize = props.fontSize;
  term.options.fontFamily = props.fontFamily;
  term.options.lineHeight = props.lineHeight;
  term.options.cursorBlink = props.cursorBlink;
  term.options.theme = {
    ...theme.value,
    background: theme.value.background,
    foreground: theme.value.foreground,
    cursor: theme.value.cursor,
    selectionBackground: theme.value.selectionBackground,
  };
  fit();
}

watch(() => [props.fontSize, props.fontFamily, props.lineHeight, props.cursorBlink, props.themeKey], applyOptions);
watch(
  () => [props.active, props.visible],
  ([active, visible]) => {
    if (visible !== false) {
      nextTick(() => {
        enableWebgl();
        if (active) {
          fit();
          term?.focus();
        }
      });
    }
  },
);

onMounted(() => {
  term = new Terminal({
    fontFamily: props.fontFamily,
    fontSize: props.fontSize,
    lineHeight: props.lineHeight,
    cursorBlink: props.cursorBlink,
    cursorStyle: "bar",
    scrollback: 2000,
    allowProposedApi: true,
    macOptionIsMeta: true,
    theme: theme.value,
  });
  fitAddon = new FitAddon();
  searchAddon = new SearchAddon();
  term.loadAddon(fitAddon);
  term.loadAddon(searchAddon);
  term.open(host.value!);
  term.textarea?.addEventListener("copy", onNativeCopy, true);
  term.textarea?.addEventListener("paste", onNativePaste, true);
  enableWebgl();
  term.parser.registerOscHandler(52, () => true);
  term.onData((data) => {
    if (ended.value) return;
    queueInput(new TextEncoder().encode(data));
  });
  term.onBinary((data) => {
    if (ended.value) return;
    queueInput(Uint8Array.from(data, (ch) => ch.charCodeAt(0)));
  });
  term.onResize(() => void resizeRemote());
  term.onSelectionChange(() => {
    if (!term?.hasSelection()) return;
  });
  term.textarea?.addEventListener("focus", () => emit("focus"));
  searchAddon.onDidChangeResults((result) => {
    searchInfo.value = result.resultCount ? `${result.resultIndex + 1}/${result.resultCount}` : "无结果";
  });
  observer = new ResizeObserver(() => fit());
  observer.observe(host.value!);
  void document.fonts.ready.then(() => fit());
  void attach();
});

onUnmounted(() => {
  disposed = true;
  detach();
  releaseWebgl();
  clearTimeout(resizeTimer);
  clearTimeout(searchTimer);
  clearTimeout(inputTimer);
  observer?.disconnect();
  term?.dispose();
});

const apiRef: TerminalPaneApi = {
  focus: () => term?.focus(),
  send,
  clear,
  search,
  fit,
  copy: () => void copySelection(),
  paste: () => void pasteClipboard(),
  selectAll: () => term?.selectAll(),
  reconnect: () => void attach(),
};
defineExpose(apiRef);
</script>

<template>
  <div ref="root" class="terminal-pane" :class="{ active }" @mousedown="emit('focus')">
    <div ref="host" class="terminal-pane-host" @contextmenu="openContext"></div>
    <div v-if="searchOpen" class="term-search" @mousedown.stop>
      <div class="term-search-box">
        <input
          v-model="searchText"
          placeholder="在终端中搜索"
          spellcheck="false"
          @input="doSearch()"
          @keydown.enter.prevent="findNext()"
          @keydown.esc.prevent="closeSearch()"
          @keydown.shift.enter.prevent="findPrevious()"
        />
        <span class="term-search-count">{{ searchInfo }}</span>
        <button title="上一个" @click="findPrevious">↑</button>
        <button title="下一个" @click="findNext">↓</button>
        <button title="关闭" @click="closeSearch">×</button>
      </div>
    </div>
    <div v-if="errorText" class="term-error" @click="attach">
      <span>{{ errorText }}</span>
      <button @click.stop="attach">重新连接</button>
    </div>
    <div v-if="ended" class="term-ended">
      <span>会话已结束（退出码 {{ exitCode }}）</span>
      <button @click="emit('restart')">新建会话</button>
    </div>
    <Dialog
      :open="!!pasteText"
      title="粘贴多行内容"
      description="内容包含多行，粘贴后将立即执行。确定继续？"
      class="w-[min(560px,92vw)]"
      @update:open="(value: boolean) => { if (!value) pasteText = ''; }"
    >
      <pre class="max-h-[260px] overflow-auto rounded-md border border-border bg-muted p-3 font-mono text-xs leading-5 text-muted-foreground">{{ pasteText.slice(0, 600) }}</pre>
      <footer class="flex justify-end gap-2">
        <Button variant="outline" @click="pasteText = ''">取消</Button>
        <Button @click="confirmPaste">粘贴</Button>
      </footer>
    </Dialog>
  </div>
</template>

<style scoped>
.terminal-pane {
  position: relative;
  min-width: 0;
  min-height: 0;
  display: flex;
  background: var(--surface);
  overflow: hidden;
  border: 1px solid transparent;
}
.terminal-pane.active {
  border-color: var(--accent-soft);
}
.terminal-pane-host {
  flex: 1;
  min-width: 0;
  min-height: 0;
  padding: 8px 0 6px 12px;
}
.terminal-pane-host :deep(.xterm) {
  height: 100%;
}
.terminal-pane-host :deep(.xterm-viewport) {
  background-color: transparent !important;
  scrollbar-width: thin;
}
.terminal-pane-host :deep(.xterm-screen) {
  border-radius: 2px;
}
.term-search {
  position: absolute;
  right: 14px;
  top: 10px;
  z-index: 5;
}
.term-search-box {
  display: flex;
  align-items: center;
  gap: 6px;
  padding: 6px;
  border-radius: 8px;
  background: var(--surface);
  border: 1px solid var(--line);
  box-shadow: var(--shadow-raised);
}
.term-search-box input {
  width: 240px;
  height: 32px;
  border: 0;
  border-radius: 5px;
  background: var(--surface);
  color: var(--text);
  padding: 0 8px;
  font-size: 14px;
  outline: none;
  box-shadow: none;
}
.term-search-count {
  min-width: 42px;
  text-align: center;
  font-size: 13px;
  color: var(--muted-2);
}
.term-search-box button {
  width: 26px;
  height: 26px;
  min-height: 0;
  padding: 0;
  border-radius: 5px;
  background: transparent;
  color: var(--text-2);
}
.term-search-box button:hover {
  background: var(--surface-3);
}
.term-error,
.term-ended {
  position: absolute;
  left: 50%;
  bottom: 22px;
  transform: translateX(-50%);
  display: flex;
  align-items: center;
  gap: 12px;
  padding: 9px 14px;
  border-radius: 8px;
  background: var(--danger-soft);
  border: 1px solid var(--danger-strong);
  color: var(--danger);
  font-size: 14px;
  z-index: 4;
}
.term-ended {
  background: var(--accent-soft);
  border-color: var(--accent-soft);
  color: var(--accent-strong);
}
.term-error button,
.term-ended button {
  min-height: 26px;
  padding: 2px 10px;
  background: var(--danger-soft);
  color: var(--danger);
}
</style>


