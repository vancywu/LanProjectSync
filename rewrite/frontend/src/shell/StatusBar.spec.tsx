import { describe, expect, it, vi } from "vitest";
import { render, screen } from "@testing-library/react";
import { FluentProvider } from "@/ui/fluent";
import { lightTheme } from "@/theme";

const { mockUseAppState, runCommandMock } = vi.hoisted(() => ({
  mockUseAppState: vi.fn(),
  runCommandMock: vi.fn(),
}));

vi.mock("@/app/state", () => ({
  useAppState: mockUseAppState,
  runCommand: runCommandMock,
}));

import StatusBar from "./StatusBar";

function baseState(patch: Record<string, unknown> = {}) {
  return {
    busy: false,
    receiving: false,
    error: "",
    message: "准备就绪",
    active_job: null,
    jobs: [],
    progress: { phase: "idle", done: 0, total: 0, path: "", speed: 0 },
    ...patch,
  };
}

describe("StatusBar", () => {
  it("keeps paused tasks visible with Resume action even when busy is false", () => {
    mockUseAppState.mockReturnValue(
      baseState({
        active_job: { id: "job-1" },
        jobs: [
          {
            id: "job-1",
            name: "文档",
            state: "paused",
            outgoing: true,
            can_resume: true,
            progress: { phase: "transfer", done: 512, total: 1024, path: "", speed: 0 },
          },
        ],
        progress: { phase: "transfer", done: 512, total: 1024, path: "", speed: 0 },
      }),
    );

    render(
      <FluentProvider theme={lightTheme}>
        <StatusBar online={1} hosted={0} onHosted={vi.fn()} />
      </FluentProvider>,
    );

    expect(screen.getAllByText("已暂停").length).toBeGreaterThan(0);
    expect(screen.getByRole("button", { name: "继续" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "取消任务" })).toBeInTheDocument();
  });

  it("formats non-byte counting phase without byte units", () => {
    mockUseAppState.mockReturnValue(
      baseState({
        busy: true,
        progress: { phase: "files", done: 12, total: 40, path: "", speed: 0 },
      }),
    );

    render(
      <FluentProvider theme={lightTheme}>
        <StatusBar online={2} hosted={0} onHosted={vi.fn()} />
      </FluentProvider>,
    );

    expect(screen.getByText("12 / 40")).toBeInTheDocument();
    expect(screen.queryByText(/40 B/)).not.toBeInTheDocument();
  });
});
