import { beforeEach, describe, expect, it, vi } from "vitest";
import { act, fireEvent, render, screen } from "@testing-library/react";
import { FluentProvider } from "@/ui/fluent";
import { lightTheme } from "@/theme";
import type { AyakaleafState } from "@/api";

const { mockUseAppSelector, runCommandMock, askMock, notifyMock, copyTextMock } = vi.hoisted(() => ({
  mockUseAppSelector: vi.fn(),
  runCommandMock: vi.fn(async () => true),
  askMock: vi.fn(),
  notifyMock: vi.fn(),
  copyTextMock: vi.fn(async () => true),
}));

vi.mock("@/app/state", () => ({
  useAppSelector: mockUseAppSelector,
  runCommand: runCommandMock,
}));

vi.mock("@/app/AppProvider", () => ({
  useShell: () => ({ mode: "light", toggleMode: vi.fn(), ask: askMock, notify: notifyMock }),
}));

vi.mock("@/lib/clipboard", () => ({
  copyText: copyTextMock,
}));

import AyakaleafPage from "./AyakaleafPage";

function makeAyakaleaf(overrides: Partial<AyakaleafState> = {}): AyakaleafState {
  return {
    supported: true,
    checked: false,
    background_check_enabled: false,
    environment_ready: false,
    distro: "GeneralStore-Ayakaleaf",
    distro_installed: false,
    docker_installed: false,
    docker_ready: false,
    toolkit_ready: false,
    installed: false,
    running: false,
    busy: false,
    operation: "",
    status: "尚未检查运行环境",
    error: "",
    url: "http://127.0.0.1:18080/",
    lan_urls: [],
    lan_enabled: false,
    port: 18080,
    current_version: "",
    latest_version: "",
    update_available: false,
    release_url: "",
    release_notes: "",
    published_at: "",
    last_checked: 0,
    backups: [],
    logs: [],
    ...overrides,
  };
}

describe("AyakaleafPage", () => {
  beforeEach(() => {
    runCommandMock.mockClear();
    askMock.mockClear();
    notifyMock.mockClear();
    copyTextMock.mockClear();
  });

  it("avoids duplicate environment warning banners and concise unchecked prompt", () => {
    const state = makeAyakaleaf({
      checked: true,
      environment_ready: false,
      status: "独立运行环境尚未安装",
      error: "",
    });
    mockUseAppSelector.mockImplementation((selector: (s: { ayakaleaf: AyakaleafState }) => unknown) =>
      selector({ ayakaleaf: state }),
    );

    render(
      <FluentProvider theme={lightTheme}>
        <AyakaleafPage />
      </FluentProvider>,
    );

    expect(screen.getAllByText("独立运行环境尚未安装")).toHaveLength(1);
    expect(screen.getByRole("button", { name: "初始化并启动" })).not.toBeDisabled();
  });

  it("shows unchecked prompt before check and copies local URL on click", async () => {
    const state = makeAyakaleaf({ checked: false, busy: false });
    mockUseAppSelector.mockImplementation((selector: (s: { ayakaleaf: AyakaleafState }) => unknown) =>
      selector({ ayakaleaf: state }),
    );

    render(
      <FluentProvider theme={lightTheme}>
        <AyakaleafPage />
      </FluentProvider>,
    );

    expect(screen.getByText("尚未检查环境，点击“刷新状态”检测")).toBeInTheDocument();
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: "复制本机地址" }));
    });
    expect(copyTextMock).toHaveBeenCalledWith("http://127.0.0.1:18080/");
    expect(notifyMock).toHaveBeenCalledWith("地址已复制", "success");
  });

  it("resets stale restoreID when backup list changes and removes selection", () => {
    let currentState = makeAyakaleaf({
      checked: true,
      environment_ready: true,
      distro_installed: true,
      docker_installed: true,
      installed: true,
      backups: [{ id: "ayakaleaf-20261127-120000-manual.tar.gz" }],
    });
    mockUseAppSelector.mockImplementation((selector: (s: { ayakaleaf: AyakaleafState }) => unknown) =>
      selector({ ayakaleaf: currentState }),
    );

    const { rerender } = render(
      <FluentProvider theme={lightTheme}>
        <AyakaleafPage />
      </FluentProvider>,
    );

    const select = screen.getByLabelText("选择 Ayakaleaf Pro 备份") as HTMLSelectElement;
    fireEvent.change(select, { target: { value: "ayakaleaf-20261127-120000-manual.tar.gz" } });
    expect(select.value).toBe("ayakaleaf-20261127-120000-manual.tar.gz");
    expect(screen.getByRole("button", { name: "恢复备份" })).not.toBeDisabled();

    currentState = makeAyakaleaf({
      checked: true,
      environment_ready: true,
      distro_installed: true,
      docker_installed: true,
      installed: true,
      backups: [],
    });
    rerender(
      <FluentProvider theme={lightTheme}>
        <AyakaleafPage />
      </FluentProvider>,
    );

    expect(select.value).toBe("");
    expect(screen.getByRole("button", { name: "恢复备份" })).toBeDisabled();
  });
});
