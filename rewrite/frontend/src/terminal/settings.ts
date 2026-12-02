import { useSyncExternalStore } from "react";

export type TerminalSettings = {
  fontFamily: string;
  fontSize: number;
  lineHeight: number;
  shell: "powershell" | "cmd" | "zsh" | "bash" | "sh";
  theme: string;
  cursorBlink: boolean;
};

const VALID_SHELLS = new Set<TerminalSettings["shell"]>(["powershell", "cmd", "zsh", "bash", "sh"]);

export const monoFontOptions = [
  { value: "'Cascadia Mono', Consolas, 'Microsoft YaHei UI', monospace", label: "Cascadia Mono" },
  { value: "'SF Mono', Menlo, Monaco, 'PingFang SC', monospace", label: "SF Mono" },
  { value: "Consolas, 'Microsoft YaHei UI', monospace", label: "Consolas" },
  { value: "'JetBrains Mono', Consolas, 'Microsoft YaHei UI', monospace", label: "JetBrains Mono" },
  { value: "'Sarasa Mono SC', Consolas, 'Microsoft YaHei UI', monospace", label: "Sarasa Mono SC" },
];

const KEY = "lps.terminal.settings.v1";
const listeners = new Set<() => void>();
const DEFAULTS: TerminalSettings = { fontFamily: monoFontOptions[0].value, fontSize: 16, lineHeight: 1.25, shell: "powershell", theme: "github-light", cursorBlink: true };

function resolveMonoFont(saved: string | undefined): string {
  if (!saved) return DEFAULTS.fontFamily;
  const exact = monoFontOptions.find((font) => font.value === saved);
  if (exact) return exact.value;
  const primary = saved.split(",")[0].replace(/['"]/g, "").trim().toLowerCase();
  const upgraded = monoFontOptions.find((font) => font.label.toLowerCase() === primary);
  return upgraded ? upgraded.value : DEFAULTS.fontFamily;
}

function load(): TerminalSettings {
  try {
    const raw = localStorage.getItem(KEY);
    if (raw) {
      const parsed = JSON.parse(raw) as Partial<TerminalSettings>;
      const shell = parsed.shell && VALID_SHELLS.has(parsed.shell) ? parsed.shell : DEFAULTS.shell;
      return { ...DEFAULTS, ...parsed, shell, fontFamily: resolveMonoFont(parsed.fontFamily) };
    }
  } catch { /* ignore corrupt preferences */ }
  return { ...DEFAULTS };
}

let current = load();
function emit() { for (const listener of listeners) listener(); }

export function getTerminalSettings() { return current; }
export function saveTerminalSettings(patch: Partial<TerminalSettings>) {
  current = { ...current, ...patch };
  try { localStorage.setItem(KEY, JSON.stringify(current)); } catch { /* ignore quota */ }
  emit();
}
export function useTerminalSettings(): TerminalSettings {
  return useSyncExternalStore((listener) => { listeners.add(listener); return () => { listeners.delete(listener); }; }, getTerminalSettings, getTerminalSettings);
}
