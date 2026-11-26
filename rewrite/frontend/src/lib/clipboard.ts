import * as api from "@/api";

/**
 * Copies text through the Wails desktop runtime clipboard bridge first and falls
 * back to browser navigator.clipboard when running in standalone web/preview mode.
 */
export async function copyText(text: string): Promise<boolean> {
  if (typeof window !== "undefined" && typeof window.runtime?.ClipboardSetText === "function") {
    try {
      await api.writeLocalClipboard(text);
      return true;
    } catch {
      // Fall through to navigator.clipboard if desktop clipboard call fails.
    }
  }
  if (typeof navigator !== "undefined" && typeof navigator.clipboard?.writeText === "function") {
    try {
      await navigator.clipboard.writeText(text);
      return true;
    } catch {
      return false;
    }
  }
  return false;
}
