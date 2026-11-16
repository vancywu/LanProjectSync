import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, renderHook } from "@testing-library/react";

const { terminalMock, getTerminalSettingsMock } = vi.hoisted(() => ({
  terminalMock: vi.fn(),
  getTerminalSettingsMock: vi.fn(() => ({ shell: "powershell" })),
}));

vi.mock("@/api", () => ({ terminal: terminalMock }));
vi.mock("./settings", () => ({ getTerminalSettings: getTerminalSettingsMock }));

import { closeTab, openTerminal, useTerminalStore } from "./store";

describe("terminal approval polling", () => {
  beforeEach(() => {
    vi.useFakeTimers();
    terminalMock.mockReset();
    localStorage.clear();
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  it("shows a retryable connection error after repeated unreachable checks", async () => {
    terminalMock
      .mockResolvedValueOnce({ state: "waiting", id: "permission-1" })
      .mockRejectedValueOnce(new Error("offline"))
      .mockRejectedValueOnce(new Error("offline"))
      .mockRejectedValueOnce(new Error("offline"))
      .mockRejectedValueOnce(new Error("offline"));

    const { result, unmount } = renderHook(() => useTerminalStore());
    let id: string | null = null;
    await act(async () => {
      const opening = openTerminal({ hostKey: "unreachable-peer", hostName: "远程设备", newTab: true });
      await vi.advanceTimersByTimeAsync(4 * 1500);
      id = await opening;
    });
    const tab = result.current.tabs.find((item) => item.id === id);
    expect(tab?.status).toBe("error");
    expect(tab?.message).toBe("对端连接中断，请重试");
    if (id) await closeTab(id);
    unmount();
  });

  it("continues waiting through transient errors and opens after approval", async () => {
    terminalMock
      .mockResolvedValueOnce({ state: "waiting", id: "permission-2" })
      .mockRejectedValueOnce(new Error("temporary"))
      .mockRejectedValueOnce(new Error("temporary"))
      .mockResolvedValueOnce({ state: "waiting", id: "permission-2" })
      .mockRejectedValueOnce(new Error("temporary"))
      .mockResolvedValueOnce({ state: "approved", id: "permission-2" })
      .mockResolvedValueOnce({ id: "session-2", name: "PowerShell" });

    const { result, unmount } = renderHook(() => useTerminalStore());
    let id: string | null = null;
    await act(async () => {
      const opening = openTerminal({ hostKey: "recovering-peer", hostName: "远程设备", newTab: true });
      await vi.advanceTimersByTimeAsync(5 * 1500);
      id = await opening;
    });
    const tab = result.current.tabs.find((item) => item.id === id);
    expect(tab?.status).toBe("ready");
    expect(tab?.panes).toHaveLength(1);
    if (id) await closeTab(id);
    unmount();
  });
});
