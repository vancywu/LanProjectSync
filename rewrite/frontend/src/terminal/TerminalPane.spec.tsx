import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, render, screen } from "@testing-library/react";
import { FluentProvider } from "@/ui/fluent";
import { lightTheme } from "@/theme";

const { terminalMock, writeMock, resetMock } = vi.hoisted(() => ({
  terminalMock: vi.fn(),
  writeMock: vi.fn(),
  resetMock: vi.fn(),
}));

vi.mock("@xterm/xterm", () => {
  class MockTerminal {
    cols = 80;
    rows = 24;
    options: Record<string, unknown> = {};
    loadAddon() {}
    open() {}
    focus() {}
    resize(cols: number, rows: number) { this.cols = cols; this.rows = rows; }
    write(data: Uint8Array) { writeMock(data); }
    reset() { resetMock(); }
    clear() {}
    selectAll() {}
    getSelection() { return ""; }
    onData() { return { dispose() {} }; }
    attachCustomKeyEventHandler() {}
    dispose() {}
  }
  return { Terminal: MockTerminal };
});

vi.mock("@xterm/addon-fit", () => ({
  FitAddon: class {
    proposeDimensions() { return { cols: 80, rows: 24 }; }
  },
}));

vi.mock("@xterm/addon-search", () => ({
  SearchAddon: class {
    findNext() {}
    findPrevious() {}
  },
}));

vi.mock("@/api", () => ({
  terminal: terminalMock,
  readLocalClipboard: vi.fn(async () => ""),
  writeLocalClipboard: vi.fn(async () => undefined),
}));

vi.mock("@/app/AppProvider", () => ({
  useShell: () => ({ ask: vi.fn() }),
}));

import TerminalPane from "./TerminalPane";
import { getTerminalSettings } from "./settings";

describe("TerminalPane reconnect across peer restart", () => {
  beforeEach(() => {
    vi.useFakeTimers();
    terminalMock.mockReset();
    writeMock.mockReset();
    resetMock.mockReset();
    if (!globalThis.ResizeObserver) {
      globalThis.ResizeObserver = class {
        observe() {}
        disconnect() {}
        unobserve() {}
      } as unknown as typeof ResizeObserver;
    }
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  it("retries without ending session or resetting offset during peer restart", async () => {
    const onExit = vi.fn();
    let resolveStopPoll = (_value: unknown) => {};
    terminalMock
      .mockResolvedValueOnce({ state: "running", data: btoa("hello"), offset: 120, reset: true, cols: 80, rows: 24 })
      .mockRejectedValueOnce(new Error("终端服务已关闭"))
      .mockRejectedValueOnce(new Error("对端程序正在重启，请稍候自动重连"))
      .mockResolvedValueOnce({ state: "running", data: btoa(" world"), offset: 126, reset: false })
      .mockImplementationOnce(() => new Promise((resolve) => { resolveStopPoll = resolve; }));

    const { unmount } = render(
      <FluentProvider theme={lightTheme}>
        <TerminalPane
          hostKey="peer-1"
          sessionId="sess-1"
          settings={getTerminalSettings()}
          onExit={onExit}
          onContextMenu={vi.fn()}
        />
      </FluentProvider>,
    );

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });
    expect(terminalMock).toHaveBeenCalledWith("peer-1", { op: "poll", id: "sess-1", offset: 0, snapshot: true });

    // Advance past two exponential backoff intervals so the third poll after failures runs.
    await act(async () => {
      await vi.advanceTimersByTimeAsync(1500);
    });
    expect(screen.getByText("对端连接中断（可能正在更新重启），正在自动重连…")).toBeInTheDocument();

    await act(async () => {
      await vi.advanceTimersByTimeAsync(2000);
    });

    expect(onExit).not.toHaveBeenCalled();
    expect(terminalMock.mock.calls[2][1]).toEqual({ op: "poll", id: "sess-1", offset: 120, snapshot: false });
    expect(terminalMock.mock.calls[3][1]).toEqual({ op: "poll", id: "sess-1", offset: 120, snapshot: false });
    expect(resetMock).toHaveBeenCalledTimes(1);
    expect(writeMock).toHaveBeenCalledTimes(2);

    unmount();
    resolveStopPoll({ state: "ended", offset: 126 });
  });
});
