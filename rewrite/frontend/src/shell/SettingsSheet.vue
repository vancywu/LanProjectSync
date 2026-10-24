<script setup lang="ts">
import { computed, defineAsyncComponent, ref, watch } from "vue";
import AppIcon from "../components/AppIcon.vue";
import Dialog from "../components/ui/Dialog.vue";
import Select from "../components/ui/Select.vue";
const SettingsPage = defineAsyncComponent(() => import("../pages/SettingsPage.vue"));
const NetworkPanel = defineAsyncComponent(() => import("../NetworkPanel.vue"));
import { terminalThemes } from "../composables/terminalThemes";
import type { State } from "../api";
import type { Workspace } from "../composables/useWorkspace";

const props = defineProps<{ open: boolean; workspace: Workspace; state: State; version: string }>();
const emit = defineEmits<{ close: []; notify: [text: string] }>();
const section = ref("terminal");

const sections = [
  { id: "terminal", label: "终端外观", icon: "terminal" },
  { id: "sync", label: "同步与设备", icon: "sync" },
  { id: "network", label: "校园网", icon: "wifi" },
  { id: "about", label: "关于", icon: "help" },
] as const;

const themeList = computed(() => Object.values(terminalThemes));
const fontOptions = [
  { value: "Cascadia Mono, Consolas, monospace", label: "Cascadia Mono" },
  { value: "Consolas, monospace", label: "Consolas" },
  { value: "JetBrains Mono, Consolas, monospace", label: "JetBrains Mono" },
  { value: "Sarasa Mono SC, Consolas, monospace", label: "Sarasa Mono SC" },
  { value: "Microsoft YaHei UI, Consolas, monospace", label: "微软雅黑 UI" },
];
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
    title="系统配置"
    class="settings-dialog flex h-[min(820px,90vh)] w-[min(1040px,94vw)] flex-col gap-0 overflow-hidden p-0"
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
            <p class="sheet-desc">配色、字体与 Shell 会立即应用到现有终端。</p>
            <section class="set-card">
              <div class="set-head"><span>终端配色</span><small>{{ themeList.length }} 套主题</small></div>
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
            <section class="set-card">
              <div class="set-head"><span>字体与排版</span><small>等宽字体效果最佳</small></div>
              <Select
                :model-value="settings.fontFamily"
                :options="fontOptions"
                class="w-[320px] max-w-full"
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
            <section class="set-card">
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
          </template>

          <template v-else-if="section === 'sync'">
            <h2>同步与设备</h2>
            <SettingsPage embedded />
          </template>

          <template v-else-if="section === 'network'">
            <h2>校园网</h2>
            <NetworkPanel :state="state" @notice="emit('notify', $event)" />
          </template>

          <template v-else>
            <h2>关于</h2>
            <div class="about">
              <div class="about-mark">邻</div>
              <div>
                <h3>邻同步 · LAN Workspace</h3>
                <p>面向局域网的 xTerminal 风格主机协同工具：远程终端、项目同步、文件工作区与实时主机监控。</p>
                <p class="meta">版本 v{{ version }} · Go + Wails + Vue 3 · MIT</p>
              </div>
            </div>
            <section class="set-card">
              <div class="set-head"><span>数据与诊断</span><small>同步诊断和日志位于“同步与设备”</small></div>
              <p class="about-note">终端会话由对方 Windows 主机托管；关闭标签页会结束对应会话。连接记录仅保存在本机。</p>
            </section>
          </template>
        </div>
      </div>
  </Dialog>
</template>

<style scoped>
.sheet-body {
  flex: 1;
  min-height: 0;
  display: flex;
}
.sheet-nav {
  width: 208px;
  flex: 0 0 208px;
  padding: var(--space-3) var(--space-2);
  border-right: 1px solid var(--border);
  background: var(--sidebar);
  display: flex;
  flex-direction: column;
  gap: 3px;
}
.sheet-nav > button {
  width: 100%;
  height: 36px;
  min-height: 0;
  padding: 0 var(--space-3);
  justify-content: flex-start;
  gap: 9px;
  border-radius: calc(var(--radius) - 2px);
  background: transparent;
  color: var(--muted-foreground);
  font-size: var(--text-base);
  font-weight: 500;
}
.sheet-nav > button:hover {
  background: var(--secondary);
  color: var(--foreground);
}
.sheet-nav > button.active {
  background: color-mix(in srgb, var(--primary) 12%, transparent);
  color: var(--primary);
}
.sheet-nav > button.active :deep(.app-icon) {
  color: var(--primary);
}
.nav-sep {
  flex: 1;
}
.nav-meta {
  padding: var(--space-2) var(--space-3) 0;
  border-top: 1px solid var(--border);
  color: var(--muted-foreground);
  font-size: var(--text-xs);
  display: flex;
  justify-content: space-between;
}
.nav-meta small {
  color: var(--muted-foreground);
  font-family: "Cascadia Mono", Consolas, monospace;
}
.sheet-content {
  flex: 1;
  min-width: 0;
  overflow: auto;
  padding: 24px 28px 32px;
}
.sheet-content h2 {
  margin: 0 0 4px;
  font-size: 17px;
  letter-spacing: -0.01em;
  color: var(--foreground);
  font-weight: 600;
}
.sheet-desc {
  margin: 0 0 18px;
  color: var(--muted-foreground);
  font-size: var(--text-sm);
  line-height: 1.6;
}
.set-card {
  border: 1px solid var(--border);
  border-radius: 10px;
  background: color-mix(in srgb, var(--foreground) 3%, var(--card));
  padding: 16px;
  margin-bottom: 12px;
}
.set-head {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: 12px;
  margin-bottom: 12px;
  color: var(--foreground);
  font-size: var(--text-base);
  font-weight: 600;
}
.set-head small {
  color: var(--muted-foreground);
  font-size: var(--text-xs);
  font-weight: 400;
}
.theme-grid {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 10px;
}
.theme-swatch {
  height: 92px;
  min-height: 0;
  padding: 0;
  display: flex;
  flex-direction: column;
  border-radius: 7px;
  background: transparent;
  border: 1px solid var(--line-strong);
  overflow: hidden;
}
.theme-swatch.active {
  border-color: var(--primary);
  box-shadow: 0 0 0 2px color-mix(in srgb, var(--primary) 22%, transparent);
}
.swatch-preview {
  height: 62px;
  padding: 9px 10px;
  font: 10px/1.5 "Cascadia Mono", Consolas, monospace;
  text-align: left;
}
.swatch-name {
  flex: 1;
  display: flex;
  align-items: center;
  padding: 0 10px;
  font-size: var(--text-xs);
  color: var(--muted-foreground);
  background: var(--secondary);
  text-align: left;
}
.seg-row {
  display: inline-flex;
  padding: 3px;
  gap: 2px;
  border-radius: 8px;
  background: var(--secondary);
  border: 1px solid var(--border);
}
.seg-row button {
  height: 28px;
  min-height: 0;
  padding: 0 14px;
  border-radius: 6px;
  background: transparent;
  color: var(--muted-foreground);
  font-size: var(--text-sm);
}
.seg-row button.active {
  background: var(--card);
  color: var(--foreground);
  box-shadow: 0 1px 2px rgb(0 0 0 / 0.08);
}
.set-card label {
  display: block;
  margin: 10px 0 6px;
  color: var(--muted-foreground);
  font-size: var(--text-xs);
}
.set-card select,
.set-card input[type="range"] {
  width: 100%;
  height: 32px;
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
  width: 320px;
  max-width: 100%;
}
.set-grid {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 20px;
  margin-top: 8px;
}
.switch-line {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 10px 0 2px;
  border-top: 1px solid var(--border);
  margin-top: 12px !important;
}
.switch-line input {
  width: 15px;
  height: 15px;
  accent-color: var(--primary);
}
.term-preview {
  margin-top: 12px;
  border-radius: 7px;
  border: 1px solid var(--line);
  padding: 12px 14px;
  min-height: 96px;
  overflow: hidden;
}
.term-preview .caret {
  opacity: 0.8;
}
.about {
  display: flex;
  gap: 18px;
  align-items: center;
  padding: 18px;
  border: 1px solid var(--line);
  border-radius: 10px;
  background: var(--surface-2);
  margin-bottom: 12px;
}
.about-mark {
  width: 58px;
  height: 58px;
  border-radius: 14px;
  display: grid;
  place-items: center;
  background: linear-gradient(145deg, var(--accent), var(--accent-strong));
  color: var(--accent-ink);
  font-size: 28px;
  font-weight: 800;
}
.about h3 {
  margin: 0 0 6px;
  color: var(--text);
  font-size: 16.5px;
}
.about p {
  margin: 0 0 4px;
  color: var(--muted-foreground);
  font-size: 13.5px;
  line-height: 1.7;
}
.about .meta {
  color: var(--muted-foreground);
  font-size: 13px;
}
.about-note {
  margin: 0;
  color: var(--muted-foreground);
  font-size: 13.5px;
  line-height: 1.7;
}
.sheet-content :deep(.card) {
  background: var(--surface-2);
  border: 0;
}

.settings-dialog > div:first-child {
  padding: 18px 24px 14px;
  border-bottom: 1px solid var(--border);
  background: var(--card);
}
.settings-dialog > div:first-child h2 {
  font-size: 15px;
  letter-spacing: -0.01em;
}
.sheet-body {
  flex: 1;
  min-height: 0;
  display: flex;
}
</style>









