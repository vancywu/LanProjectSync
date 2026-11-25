import { beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";
import { FluentProvider } from "@/ui/fluent";
import { lightTheme } from "@/theme";
import { getTerminalSettings, saveTerminalSettings } from "@/terminal/settings";

vi.mock("@/app/state", () => ({
  runCommand: vi.fn(async () => true),
  useAppState: () => ({
    name: "本机",
    code: "1234567890123456",
    parallel: 8,
    backup_enabled: false,
    full_check: false,
    resume_enabled: true,
    port: 47831,
    version: "0.13.0",
    fingerprint: "fp-1",
    projects: [],
    sync_authorizations: [],
    terminal: { supported: true, requests: [], grants: [], sessions: [] },
    update: null,
    acl_repair: null,
  }),
}));

vi.mock("@/app/AppProvider", () => ({
  useShell: () => ({ mode: "light", toggleMode: vi.fn(), ask: vi.fn(), notify: vi.fn() }),
}));

import SettingsPage from "./SettingsPage";

describe("SettingsPage terminal fontSize input", () => {
  beforeEach(() => {
    saveTerminalSettings({ fontSize: 16 });
  });

  it("allows clearing and typing freely before committing or clamping on blur", () => {
    render(
      <FluentProvider theme={lightTheme}>
        <SettingsPage />
      </FluentProvider>,
    );

    fireEvent.click(screen.getByRole("button", { name: "终端" }));
    const input = screen.getByLabelText("字号") as HTMLInputElement;
    expect(input.value).toBe("16");

    fireEvent.change(input, { target: { value: "" } });
    expect(input.value).toBe("");

    fireEvent.change(input, { target: { value: "20" } });
    expect(getTerminalSettings().fontSize).toBe(20);

    fireEvent.change(input, { target: { value: "4" } });
    fireEvent.blur(input);
    expect(input.value).toBe("10");
    expect(getTerminalSettings().fontSize).toBe(10);
  });
});
