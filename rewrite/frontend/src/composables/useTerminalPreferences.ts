import { reactive, ref } from "vue";
import {
  load,
  monoFontOptions,
  QUICK_KEY,
  SETTINGS_KEY,
  type QuickCommand,
  type TerminalSettings,
} from "./workspaceStore";

const DEFAULT_QUICK_COMMANDS: QuickCommand[] = [
  { id: "qc-1", name: "查看磁盘", command: "df -h", group: "日常" },
  { id: "qc-2", name: "当前目录", command: "pwd", group: "日常" },
  { id: "qc-3", name: "查看进程", command: "ps aux | head -20", group: "日常" },
];

function loadQuickCommands(): QuickCommand[] {
  try {
    const raw = localStorage.getItem(QUICK_KEY);
    if (raw) return JSON.parse(raw) as QuickCommand[];
  } catch {}
  return DEFAULT_QUICK_COMMANDS.map((item) => ({ ...item }));
}

/**
 * 终端外观设置与快捷命令。
 *
 * 这两项都只读写 localStorage，和标签页状态机没有关系；单独放一个 composable
 * 之后，改默认值或加一项设置不必碰 950 行的 useWorkspace。
 */
export function useTerminalPreferences() {
  const loaded = load(SETTINGS_KEY, {
    fontFamily: monoFontOptions[0].value,
    fontSize: 16,
    lineHeight: 1.25,
    shell: "powershell" as const,
    theme: "github-light",
    cursorBlink: true,
  });
  // 旧版本可能存了已下线的字体名，回落到第一个可用项，避免终端渲染成方块。
  if (!monoFontOptions.some((font) => font.value === loaded.fontFamily)) {
    loaded.fontFamily = monoFontOptions[0].value;
  }
  const settings = reactive<TerminalSettings>(loaded);
  const quickCommands = ref<QuickCommand[]>(loadQuickCommands());

  function saveSettings() {
    localStorage.setItem(SETTINGS_KEY, JSON.stringify(settings));
  }
  function saveQuick() {
    localStorage.setItem(QUICK_KEY, JSON.stringify(quickCommands.value));
  }

  return { settings, quickCommands, saveSettings, saveQuick };
}
