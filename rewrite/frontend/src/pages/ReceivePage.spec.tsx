import { beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";
import { FluentProvider } from "@/ui/fluent";
import { lightTheme } from "@/theme";
import type { Job, State } from "@/api";
import { recordTransferTelemetry, resetTransferTelemetry } from "@/lib/transferTelemetry";

const { mockUseAppState, runCommandMock } = vi.hoisted(() => ({
  mockUseAppState: vi.fn(),
  runCommandMock: vi.fn(async () => true),
}));

vi.mock("@/app/state", () => ({
  useAppState: mockUseAppState,
  runCommand: runCommandMock,
}));

vi.mock("@/app/PageShell", () => ({
  default: ({ actions, children }: { actions?: unknown; children?: unknown }) => (
    <div>
      <div>{actions as never}</div>
      <div>{children as never}</div>
    </div>
  ),
}));

import ReceivePage from "./ReceivePage";

function emptyFileTransfer(): State["file_transfer"] {
  return {
    active: false,
    op: "",
    current: "",
    done: 0,
    total: 0,
    bytes: 0,
    file_done: 0,
    file_total: 0,
    speed: 0,
    remaining: 0,
  };
}

function makeIncomingJob(id: string, state: string, path: string, speed: number): Job {
  return {
    id,
    name: `Pkg-${id}`,
    state,
    message: "",
    kind: "project",
    direction: "push",
    requester: "Sender",
    created: 1700000000,
    summary: { copy: 3, mkdir: 0, delete: 0, bytes: 4096 },
    progress: {
      phase: "transfer",
      done: 2048,
      total: 4096,
      path,
      speed,
      eta: 2,
    },
  };
}

describe("ReceivePage expandable transfer details", () => {
  beforeEach(() => {
    resetTransferTelemetry();
    runCommandMock.mockClear();
  });

  it("renders compact progress by default and toggles detailed view per incoming job", () => {
    const runningJob = makeIncomingJob("recv-1", "transferring", "packages/core/index.ts", 1024 * 1024);
    const pausedJob = makeIncomingJob("recv-2", "paused", "packages/ui/button.tsx", 0);

    recordTransferTelemetry({ jobs: [runningJob, pausedJob], file_transfer: emptyFileTransfer() }, 1000);
    mockUseAppState.mockReturnValue({
      jobs: [runningJob, pausedJob],
      terminal: { requests: [] },
      file_transfer: emptyFileTransfer(),
    });

    render(
      <FluentProvider theme={lightTheme}>
        <ReceivePage onReview={vi.fn()} />
      </FluentProvider>,
    );

    expect(screen.queryByTestId("transfer-details-panel")).not.toBeInTheDocument();
    const toggles = screen.getAllByRole("button", { name: "详细信息" });
    expect(toggles).toHaveLength(2);

    fireEvent.click(toggles[0]);
    expect(screen.getAllByTestId("transfer-details-panel")).toHaveLength(1);
    expect(screen.getByText("index.ts")).toBeInTheDocument();
    expect(screen.getByText("packages/core")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "精简信息" }));
    expect(screen.queryByTestId("transfer-details-panel")).not.toBeInTheDocument();
  });
});
