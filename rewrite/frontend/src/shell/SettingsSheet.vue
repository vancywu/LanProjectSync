<script setup lang="ts">
import { computed, defineAsyncComponent, ref, watch } from "vue";
import AppIcon from "../components/AppIcon.vue";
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
function updateFont(value: string) {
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
  <Teleport to="body">
  <div v-if="open" class="settings-mask" @click.self="emit('close')">
    <div class="settings-sheet">
      <header>
        <div class="sheet-title"><AppIcon name="settings" :size="16" /><span>系统配置</span></div>
        <button class="sheet-close" @click="emit('close')"><AppIcon name="x" :size="16" /></button>
      </header>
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
              <div class="set-head"><span>字体</span></div>
              <label>字体</label>
              <select :value="settings.fontFamily" @change="updateFont(($event.target as HTMLSelectElement).value)">
                <option value="Cascadia Mono, Consolas, monospace">Cascadia Mono</option>
                <option value="Consolas, monospace">Consolas</option>
                <option value="JetBrains Mono, Consolas, monospace">JetBrains Mono</option>
                <option value="Sarasa Mono SC, Consolas, monospace">Sarasa Mono SC</option>
                <option value="Microsoft YaHei UI, Consolas, monospace">微软雅黑 UI</option>
              </select>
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
    </div>
  </div>
  </Teleport>
</template>

<style scoped>
.settings-mask {
  position: fixed;
  inset: 0;
  z-index: 400;
  display: grid;
  place-items: center;
  background: #0f172a6624;
}
.settings-sheet {
  width: min(1000px, 92vw);
  height: min(700px, 84vh);
  display: flex;
  flex-direction: column;
  border-radius: 12px;
  background: var(--surface-2);
  border: 1px solid var(--line-strong);
  box-shadow: 0 40px 100px #000c;
  overflow: hidden;
}
.settings-sheet > header {
  height: 48px;
  flex: 0 0 48px;
  display: flex;
  align-items: center;
  padding: 0 14px 0 18px;
  border-bottom: 1px solid var(--line);
  background: var(--surface-2);
}
.sheet-title {
  display: flex;
  align-items: center;
  gap: 9px;
  color: var(--text);
  font-size: 15px;
  font-weight: 600;
}
.sheet-close {
  margin-left: auto;
  width: 28px;
  height: 28px;
  min-height: 0;
  padding: 0;
  border-radius: 5px;
  background: transparent;
  color: var(--muted);
  font-size: 18px;
}
.sheet-close:hover {
  background: var(--surface-3);
  color: var(--text);
}
.sheet-body {
  flex: 1;
  min-height: 0;
  display: flex;
}
.sheet-nav {
  width: 196px;
  flex: 0 0 196px;
  padding: 12px 10px;
  border-right: 1px solid var(--line);
  background: var(--surface-2);
  display: flex;
  flex-direction: column;
  gap: 3px;
}
.sheet-nav > button {
  width: 100%;
  height: 36px;
  min-height: 0;
  padding: 0 12px;
  justify-content: flex-start;
  gap: 9px;
  border-radius: 6px;
  background: transparent;
  color: #a3a9b1;
  font-size: 14px;
}
.sheet-nav > button:hover {
  background: var(--surface-3);
  color: var(--text);
}
.sheet-nav > button.active {
  background: var(--accent-soft);
  color: var(--accent-strong);
}
.sheet-nav > button.active :deep(.app-icon) {
  color: var(--accent);
}
.nav-sep {
  flex: 1;
}
.nav-meta {
  padding: 10px 12px 2px;
  border-top: 1px solid var(--line-soft);
  color: var(--muted-2);
  font-size: 13px;
  display: flex;
  justify-content: space-between;
}
.nav-meta small {
  color: #5f656c;
  font-family: "Cascadia Mono", Consolas, monospace;
}
.sheet-content {
  flex: 1;
  min-width: 0;
  overflow: auto;
  padding: 20px 24px 32px;
}
.sheet-content h2 {
  margin: 0 0 4px;
  font-size: 18px;
  color: var(--text);
  font-weight: 600;
}
.sheet-desc {
  margin: 0 0 16px;
  color: var(--muted);
  font-size: 13.5px;
}
.set-card {
  border: 1px solid var(--line);
  border-radius: 7px;
  background: var(--surface-2);
  padding: 12px 14px;
  margin-bottom: 12px;
}
.set-head {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  margin-bottom: 10px;
  color: var(--text-2);
  font-size: 14.5px;
}
.set-head small {
  color: #737980;
  font-size: 13px;
}
.theme-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(140px, 1fr));
  gap: 9px;
}
.theme-swatch {
  padding: 0;
  display: flex;
  flex-direction: column;
  border-radius: 7px;
  background: transparent;
  border: 1px solid var(--line-strong);
  overflow: hidden;
}
.theme-swatch.active {
  border-color: var(--accent);
  box-shadow: 0 0 0 2px #3ecf7222;
}
.swatch-preview {
  height: 54px;
  padding: 9px 9px;
  font: 9.5px/1.5 "Cascadia Mono", Consolas, monospace;
  text-align: left;
}
.swatch-name {
  padding: 5px 8px;
  font-size: 13px;
  color: var(--text-2);
  background: var(--surface-3);
  text-align: left;
}
.seg-row {
  display: inline-flex;
  padding: 3px;
  gap: 2px;
  border-radius: 7px;
  background: var(--surface-2);
  border: 1px solid var(--line);
}
.seg-row button {
  height: 27px;
  min-height: 0;
  padding: 0 14px;
  border-radius: 5px;
  background: transparent;
  color: var(--muted-2);
  font-size: 13.5px;
}
.seg-row button.active {
  background: var(--accent-soft);
  color: #c9f0d8;
}
.set-card label {
  display: block;
  margin: 10px 0 5px;
  color: #8b9199;
  font-size: 13px;
}
.set-card select,
.set-card input[type="range"] {
  width: 100%;
  height: 32px;
  margin: 0;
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
  padding: 9px 0 2px;
  border-top: 1px solid var(--line-strong);
  margin-top: 12px !important;
}
.switch-line input {
  width: 15px;
  height: 15px;
  accent-color: var(--accent);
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
  background: linear-gradient(145deg, #3ed373, #1d9a4c);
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
  color: var(--muted);
  font-size: 13.5px;
  line-height: 1.7;
}
.about .meta {
  color: var(--muted);
  font-size: 13px;
}
.about-note {
  margin: 0;
  color: var(--muted);
  font-size: 13.5px;
  line-height: 1.7;
}
.sheet-content :deep(.card) {
  background: var(--surface-2);
  border: 0;
}
</style>





