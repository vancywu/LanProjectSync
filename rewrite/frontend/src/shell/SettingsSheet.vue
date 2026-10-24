<script setup lang="ts">
import { computed, defineAsyncComponent, ref, watch } from "vue";
import AppIcon from "../components/AppIcon.vue";
import Dialog from "../components/ui/Dialog.vue";
import Select from "../components/ui/Select.vue";
import UpdatesPanel from "../components/UpdatesPanel.vue";
const SettingsPage = defineAsyncComponent(() => import("../pages/SettingsPage.vue"));
const NetworkPanel = defineAsyncComponent(() => import("../NetworkPanel.vue"));
import { terminalThemes } from "../composables/terminalThemes";
import type { State } from "../api";
import { monoFontOptions, type Workspace } from "../composables/useWorkspace";

const props = defineProps<{ open: boolean; workspace: Workspace; state: State; version: string }>();
const emit = defineEmits<{ close: []; notify: [text: string] }>();
const section = ref("terminal");

const sections = [
  { id: "terminal", label: "终端外观", icon: "terminal" },
  { id: "sync", label: "同步与设备", icon: "sync" },
  { id: "network", label: "网络", icon: "wifi" },
  { id: "about", label: "关于", icon: "help" },
] as const;

const themeList = computed(() => Object.values(terminalThemes));
const settings = computed(() => props.workspace.settings);

watch(
  () => props.open,
  (open) => {
    if (open) section.value = "terminal";
  },
);
function updateTheme(value: string) {
  settings.value.theme = value;
  props.workspace.saveSettings();
}
function updateFont(value?: string) {
  if (!value) return;
  settings.value.fontFamily = value;
  props.workspace.saveSettings();
}
function updateNumber(key: "fontSize" | "lineHeight", value: number) {
  if (key === "fontSize") settings.value.fontSize = Math.min(28, Math.max(10, value));
  else settings.value.lineHeight = Math.min(1.8, Math.max(0.9, value));
  props.workspace.saveSettings();
}
function toggle(key: "cursorBlink") {
  settings.value[key] = !settings.value[key];
  props.workspace.saveSettings();
}
function setShell(value: "powershell" | "cmd") {
  settings.value.shell = value;
  props.workspace.saveSettings();
}
</script>

<template>
  <Dialog
    :open="open"
    title="设置"
    class="settings-dialog"
    @update:open="(value: boolean) => { if (!value) emit('close'); }"
  >
      <div class="sheet-body">
        <nav class="sheet-nav">
          <button
            v-for="item in sections"
            :key="item.id"
            :class="{ active: section === item.id }"
            @click="section = item.id"
          >
            <AppIcon :name="item.icon" :size="15" /><span>{{ item.label }}</span>
          </button>
          <div class="nav-sep"></div>
          <div class="nav-meta">
            <span>邻同步</span>
            <small>v{{ version }}</small>
          </div>
        </nav>
        <div class="sheet-content">
          <template v-if="section === 'terminal'">
            <h2>终端外观</h2>
            <div class="terminal-settings-layout">
            <section class="set-card appearance-card">
              <div class="set-head"><span>终端配色</span></div>
              <div class="theme-grid">
                <button
                  v-for="theme in themeList"
                  :key="theme.name"
                  class="theme-swatch"
                  :class="{ active: settings.theme === theme.name }"
                  @click="updateTheme(theme.name)"
                >
                  <div class="swatch-preview" :style="{ background: theme.background, color: theme.foreground }">
                    <span :style="{ color: theme.green }">user@lan</span><span :style="{ color: theme.foreground }">:~$</span>
                    <span :style="{ color: theme.blue }"> ls</span>
                  </div>
                  <span class="swatch-name">{{ theme.label }}</span>
                </button>
              </div>
            </section>
            <section class="set-card type-card">
              <div class="set-head"><span>终端字体</span></div>
              <Select
                :model-value="settings.fontFamily"
                :options="monoFontOptions"
                class="w-full"
                @update:model-value="updateFont"
              />
              <div class="set-grid">
                <div>
                  <label>字号 {{ settings.fontSize }} px</label>
                  <input type="range" min="10" max="24" :value="settings.fontSize" @input="updateNumber('fontSize', Number(($event.target as HTMLInputElement).value))" />
                </div>
                <div>
                  <label>行高 {{ settings.lineHeight.toFixed(2) }}</label>
                  <input type="range" min="0.9" max="1.8" step="0.05" :value="settings.lineHeight" @input="updateNumber('lineHeight', Number(($event.target as HTMLInputElement).value))" />
                </div>
              </div>
            </section>
            <section class="set-card behavior-card">
              <div class="set-head"><span>行为</span></div>
              <label>默认 Shell</label>
              <div class="seg-row">
                <button :class="{ active: settings.shell === 'powershell' }" @click="setShell('powershell')">PowerShell</button>
                <button :class="{ active: settings.shell === 'cmd' }" @click="setShell('cmd')">CMD</button>
              </div>
              <label class="switch-line">
                <span>光标闪烁</span>
                <input type="checkbox" :checked="settings.cursorBlink" @change="toggle('cursorBlink')" />
              </label>
              <div class="term-preview" :style="{ background: terminalThemes[settings.theme]?.background, color: terminalThemes[settings.theme]?.foreground, fontFamily: settings.fontFamily, fontSize: settings.fontSize + 'px', lineHeight: settings.lineHeight }">
                <div><span :style="{ color: terminalThemes[settings.theme]?.green }">邻同步</span><span> C:\Users\lan&gt; </span><span>dir</span></div>
                <div :style="{ color: terminalThemes[settings.theme]?.brightBlack }">2026/10/24  09:12    &lt;DIR&gt;    projects</div>
                <div><span :style="{ color: terminalThemes[settings.theme]?.cyan }">C:\Users\lan&gt; </span><span class="caret">▌</span></div>
              </div>
            </section>
            </div>
          </template>

          <template v-else-if="section === 'sync'">
            <h2>同步与设备</h2>
            <SettingsPage embedded />
          </template>

          <template v-else-if="section === 'network'">
            <h2>网络</h2>
            <NetworkPanel :state="state" @notice="emit('notify', $event)" />
          </template>

          <template v-else>
            <h2>关于</h2>
            <div class="about">
              <div class="about-mark">邻</div>
              <div>
                <h3>邻同步</h3>
                <p class="meta">版本 v{{ version }}</p>
              </div>
            </div>
            <UpdatesPanel />
          </template>
        </div>
      </div>
  </Dialog>
</template>

<style scoped>
:global(.settings-dialog) {
  display: flex;
  flex-direction: column;
  width: min(1180px, calc(100vw - 48px)) !important;
  max-width: calc(100vw - 32px) !important;
  height: min(820px, calc(100vh - 48px)) !important;
  max-height: calc(100vh - 32px) !important;
  gap: 0 !important;
  overflow: hidden !important;
  padding: 0 !important;
  border-radius: 16px;
  background: var(--card);
  color: var(--foreground);
}
:global(.settings-dialog > div:first-child) {
  min-height: 58px;
  padding: 15px 24px;
  border-bottom: 1px solid var(--border);
  background: var(--card);
}
:global(.settings-dialog > div:first-child h2) {
  color: var(--foreground);
  font-size: 18px;
  letter-spacing: 0;
}
.sheet-body {
  flex: 1;
  min-height: 0;
  display: flex;
  background: var(--background);
}
.sheet-nav {
  width: 224px;
  flex: 0 0 224px;
  padding: 18px 13px;
  border-right: 1px solid var(--border);
  background: var(--sidebar);
  display: flex;
  flex-direction: column;
  gap: 5px;
}
.sheet-nav > button {
  width: 100%;
  height: 44px;
  min-height: 0;
  padding: 0 14px;
  justify-content: flex-start;
  gap: 12px;
  border-radius: 9px;
  background: transparent;
  color: var(--muted-foreground);
  font-size: 16px;
  font-weight: 550;
}
.sheet-nav > button:hover {
  background: var(--secondary);
  color: var(--foreground);
}
.sheet-nav > button.active {
  background: color-mix(in srgb, var(--primary) 13%, var(--card));
  color: var(--primary-text);
}
.sheet-nav > button.active :deep(.app-icon) {
  color: var(--primary);
}
.nav-sep {
  flex: 1;
}
.nav-meta {
  padding: 12px 13px 0;
  border-top: 1px solid var(--border);
  color: var(--muted-foreground);
  font-size: 14px;
  display: flex;
  justify-content: space-between;
}
.nav-meta small {
  color: var(--muted-foreground);
  font-family: var(--font-mono);
  font-size: 14px;
}
.sheet-content {
  flex: 1;
  min-width: 0;
  overflow: auto;
  padding: 22px 26px 26px;
  background: var(--background);
}
.sheet-content h2 {
  margin: 0 0 3px;
  font-size: 23px;
  letter-spacing: -0.01em;
  color: var(--foreground);
  font-weight: 650;
}
.terminal-settings-layout {
  display: grid;
  grid-template-columns: minmax(0, 1.15fr) minmax(0, 0.85fr);
  align-items: start;
  gap: 14px;
}
.set-card {
  min-width: 0;
  border: 1px solid var(--border);
  border-radius: 12px;
  background: var(--card);
  box-shadow: none;
  padding: 16px;
  margin: 0;
}
.set-head {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: 12px;
  margin-bottom: 13px;
  color: var(--foreground);
  font-size: 17px;
  font-weight: 600;
}
.theme-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 11px;
}
.theme-swatch {
  height: 108px;
  min-height: 0;
  padding: 0;
  display: flex;
  flex-direction: column;
  border-radius: 9px;
  background: var(--card);
  border: 1px solid var(--border);
  overflow: hidden;
}
.theme-swatch.active {
  border-color: var(--primary);
  box-shadow: 0 0 0 2px color-mix(in srgb, var(--primary) 18%, transparent);
}
.swatch-preview {
  height: 76px;
  padding: 11px 12px;
  font: 14px/1.6 var(--font-mono);
  text-align: left;
}
.swatch-name {
  flex: 1;
  display: flex;
  align-items: center;
  padding: 0 12px;
  font-size: 14px;
  color: var(--foreground);
  background: var(--secondary);
  text-align: left;
}
.seg-row {
  display: inline-flex;
  padding: 3px;
  gap: 2px;
  border-radius: 9px;
  background: var(--secondary);
  border: 1px solid var(--border);
}
.seg-row button {
  height: 34px;
  min-height: 0;
  padding: 0 16px;
  border-radius: 7px;
  background: transparent;
  color: var(--muted-foreground);
  font-size: 15px;
}
.seg-row button.active {
  background: var(--card);
  color: var(--foreground);
  box-shadow: var(--shadow-control);
}
.set-card label {
  display: block;
  margin: 13px 0 7px;
  color: var(--muted-foreground);
  font-size: 14px;
}
.set-card select,
.set-card input[type="range"] {
  width: 100%;
  height: 38px;
  margin: 0;
}
.set-card input[type="range"] {
  -webkit-appearance: none;
  appearance: none;
  height: 4px;
  border-radius: 999px;
  background: var(--border);
  cursor: pointer;
}
.set-card input[type="range"]::-webkit-slider-thumb {
  -webkit-appearance: none;
  appearance: none;
  width: 14px;
  height: 14px;
  border-radius: 50%;
  border: 2px solid var(--card);
  background: var(--primary);
  box-shadow: 0 0 0 1px var(--primary);
}
.set-card select {
  width: 100%;
  max-width: 100%;
}
.set-grid {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 16px;
  margin-top: 12px;
}
.set-grid label { margin: 0 0 8px; color: var(--foreground); font-size: 14px; }
.set-card label.switch-line {
  display: flex;
  align-items: center;
  justify-content: space-between;
  width: 100%;
  padding: 12px 0 0;
  border-top: 1px solid var(--border);
  margin-top: 12px !important;
}
.switch-line span {
  flex: 1;
}
.switch-line input {
  width: 16px;
  height: 16px;
  margin-left: auto;
  accent-color: var(--primary);
}
.term-preview {
  margin-top: 15px;
  border-radius: 9px;
  border: 1px solid var(--line);
  padding: 14px 15px;
  min-height: 108px;
  overflow: hidden;
}
.term-preview .caret {
  opacity: 0.8;
}
.about {
  display: flex;
  gap: 18px;
  align-items: center;
  padding: 22px;
  border: 1px solid var(--border);
  border-radius: 12px;
  background: var(--card);
  margin-bottom: 14px;
}
.about-mark {
  width: 58px;
  height: 58px;
  border-radius: 14px;
  display: grid;
  place-items: center;
  background: var(--accent);
  color: var(--primary-text);
  font-size: 30px;
  font-weight: 800;
}
.about h3 {
  margin: 0 0 6px;
  color: var(--foreground);
  font-size: 19px;
}
.about p {
  margin: 0 0 4px;
  color: var(--muted-foreground);
  font-size: 15px;
  line-height: 1.7;
}
.about .meta {
  color: var(--muted-foreground);
  font-size: 14px;
}
.sheet-content :deep(.card) {
  background: var(--surface-2);
  border: 0;
}

@media (max-width: 1000px) {
  .sheet-nav { width: 190px; flex-basis: 190px; }
  .sheet-content { padding: 18px; }
  .terminal-settings-layout { grid-template-columns: 1fr; }
}
@media (max-width: 700px) {
  :global(.settings-dialog) { width: calc(100vw - 16px) !important; max-width: calc(100vw - 16px) !important; height: calc(100vh - 16px) !important; max-height: calc(100vh - 16px) !important; }
  .sheet-body { flex-direction: column; }
  .sheet-nav { width: 100%; flex: 0 0 auto; flex-direction: row; gap: 4px; padding: 8px; overflow-x: auto; border-right: 0; border-bottom: 1px solid var(--border); }
  .sheet-nav > button { width: auto; flex: 1 0 auto; height: 40px; padding: 0 10px; gap: 7px; font-size: 14px; }
  .nav-sep, .nav-meta { display: none; }
  .sheet-content { padding: 16px; }
  .terminal-settings-layout { grid-template-columns: 1fr; }
  .set-grid { grid-template-columns: 1fr; gap: 13px; }
}
</style>









