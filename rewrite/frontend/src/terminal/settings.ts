import { useSyncExternalStore } from "react";

export type TerminalSettings = {
  fontFamily: string;
  fontSize: number;
  lineHeight: number;
  shell: "powershell" | "cmd";
  theme: string;
  cursorBlink: boolean;
};

export const monoFontOptions = [
  { value: "Cascadia Mono, Consolas, monospace", label: "Cascadia Mono" },
  { value: "Consolas, monospace", label: "Consolas" },
  { value: "JetBrains Mono, Consolas, monospace", label: "JetBrains Mono" },
  { value: "Sarasa Mono SC, Consolas, monospace", label: "Sarasa Mono SC" },
];

const KEY = "lps.terminal.settings.v1";
const listeners = new Set<() => void>();
const DEFAULTS: TerminalSettings = { fontFamily: monoFontOptions[0].value, fontSize: 16, lineHeight: 1.25, shell: "powershell", theme: "github-light", cursorBlink: true };

function load(): TerminalSettings {
  try {
    const raw = localStorage.getItem(KEY);
    if (raw) {
      const parsed = JSON.parse(raw) as Partial<TerminalSettings>;
      return { ...DEFAULTS, ...parsed, fontFamily: monoFontOptions.some((font) => font.value === parsed.fontFamily) ? parsed.fontFamily! : DEFAULTS.fontFamily };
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
