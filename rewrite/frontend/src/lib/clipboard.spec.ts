import { afterEach, describe, expect, it, vi } from "vitest";
import { copyText } from "./clipboard";

describe("copyText", () => {
  const origRuntime = window.runtime;
  const origClipboard = navigator.clipboard;

  afterEach(() => {
    (window as { runtime?: unknown }).runtime = origRuntime;
    Object.defineProperty(navigator, "clipboard", { configurable: true, value: origClipboard });
  });

  it("prefers window.runtime.ClipboardSetText when available", async () => {
    const setText = vi.fn(async () => true);
    const navWrite = vi.fn(async () => undefined);
    (window as unknown as { runtime: { ClipboardSetText: (t: string) => Promise<boolean> } }).runtime = {
      ClipboardSetText: setText,
    };
    Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText: navWrite } });

    await expect(copyText("192.168.1.20:47831")).resolves.toBe(true);
    expect(setText).toHaveBeenCalledWith("192.168.1.20:47831");
    expect(navWrite).not.toHaveBeenCalled();
  });

  it("falls back to navigator.clipboard when desktop runtime fails or is absent", async () => {
    const navWrite = vi.fn(async () => undefined);
    (window as unknown as { runtime: { ClipboardSetText: () => Promise<boolean> } }).runtime = {
      ClipboardSetText: vi.fn(async () => false),
    };
    Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText: navWrite } });

    await expect(copyText("PAIR-CODE")).resolves.toBe(true);
    expect(navWrite).toHaveBeenCalledWith("PAIR-CODE");
  });

  it("returns false when no clipboard implementation succeeds", async () => {
    (window as unknown as { runtime?: unknown }).runtime = undefined;
    Object.defineProperty(navigator, "clipboard", { configurable: true, value: undefined });
    await expect(copyText("abc")).resolves.toBe(false);
  });
});
