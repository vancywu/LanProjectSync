import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";
import type { ComponentProps } from "react";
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

vi.mock("@/ui/fluent", async (importOriginal) => {
  const fluent = await importOriginal<typeof import("@/ui/fluent")>();
  const { ProgressBar } = fluent;
  // The status bar tests exercise the control state without running the looping animation.
  return {
    ...fluent,
    ProgressBar: (props: ComponentProps<typeof ProgressBar>) => <ProgressBar {...props} indeterminateMotion={null} />,
  };
});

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
        <StatusBar online={1} hosted={0} onHosted={vi.fn()} onAgentConfirm={vi.fn()} />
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
        <StatusBar online={2} hosted={0} onHosted={vi.fn()} onAgentConfirm={vi.fn()} />
      </FluentProvider>,
    );

    expect(screen.getByText("12 / 40")).toBeInTheDocument();
    expect(screen.queryByText(/40 B/)).not.toBeInTheDocument();
  });

  it.each(["peer-wait", "request", "approval"])("can cancel desktop work in %s before a job appears", (phase) => {
    mockUseAppState.mockReturnValue(baseState({
      busy: true,
      progress: { phase, done: 0, total: 0, path: "", speed: 0 },
    }));
    render(
      <FluentProvider theme={lightTheme}>
        <StatusBar online={0} hosted={0} onHosted={vi.fn()} onAgentConfirm={vi.fn()} />
      </FluentProvider>,
    );
    fireEvent.click(screen.getByRole("button", { name: "取消任务" }));
    expect(runCommandMock).toHaveBeenLastCalledWith({ action: "cancel-transfer" });
  });

  it("shows the disconnect error without a running progress bar after the task ends", () => {
    mockUseAppState.mockReturnValue(baseState({
      error: "与对端的连接已断开",
      progress: { phase: "peer-wait", done: 0, total: 0, path: "", speed: 0 },
    }));
    render(
      <FluentProvider theme={lightTheme}>
        <StatusBar online={0} hosted={0} onHosted={vi.fn()} onAgentConfirm={vi.fn()} />
      </FluentProvider>,
    );
    expect(screen.getByText("与对端的连接已断开")).toBeInTheDocument();
    expect(screen.queryByRole("progressbar")).not.toBeInTheDocument();
  });

  it("cancels local Harness work while an incoming transfer is running", () => {
    mockUseAppState.mockReturnValue(baseState({
      busy: true,
      receiving: true,
      agent: { active: true },
      progress: { phase: "files", done: 2, total: 10, path: "", speed: 0 },
      jobs: [{ id: "incoming", state: "transferring", outgoing: false }],
    }));
    render(
      <FluentProvider theme={lightTheme}>
        <StatusBar online={1} hosted={0} onHosted={vi.fn()} onAgentConfirm={vi.fn()} />
      </FluentProvider>,
    );
    fireEvent.click(screen.getByRole("button", { name: "取消任务" }));
    expect(runCommandMock).toHaveBeenLastCalledWith({ action: "cancel-transfer" });
  });
});
