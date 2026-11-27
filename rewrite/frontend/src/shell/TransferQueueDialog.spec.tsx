import { beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";
import { FluentProvider } from "@/ui/fluent";
import { lightTheme } from "@/theme";
import type { Job, State } from "@/api";
import { recordTransferTelemetry, resetTransferTelemetry } from "@/lib/transferTelemetry";

const { mockUseAppState, mockUseFileQueue, runCommandMock } = vi.hoisted(() => ({
  mockUseAppState: vi.fn(),
  mockUseFileQueue: vi.fn(),
  runCommandMock: vi.fn(async () => true),
}));

vi.mock("@/app/state", () => ({
  useAppState: mockUseAppState,
  runCommand: runCommandMock,
}));

vi.mock("@/files/queue", () => ({
  useFileQueue: mockUseFileQueue,
  fileQueue: {
    pause: vi.fn(),
    resume: vi.fn(),
    cancelAll: vi.fn(async () => {}),
    clear: vi.fn(),
    retry: vi.fn(),
  },
}));

vi.mock("@/ui/AppDialog", () => ({
  default: ({ open, title, children }: { open: boolean; title?: unknown; children?: unknown }) => (
    open ? <div role="dialog"><div>{title as never}</div><div>{children as never}</div></div> : null
  ),
}));

import TransferQueueDialog from "./TransferQueueDialog";

function makeJob(): Job {
  return {
    id: "net-job-1",
    name: "RemoteRepo",
    state: "transferring",
    message: "",
    kind: "project",
    direction: "pull",
    requester: "PeerA",
    created: 0,
    summary: { copy: 2, mkdir: 0, delete: 0, bytes: 2048 },
    progress: {
      phase: "transfer",
      done: 1024,
      total: 2048,
      path: "src/main/server.go",
      speed: 512 * 1024,
      eta: 4,
    },
  };
}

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

describe("TransferQueueDialog", () => {
  beforeEach(() => {
    resetTransferTelemetry();
    runCommandMock.mockClear();
  });

  it("keeps network job details collapsed by default and toggles detailed view on click", () => {
    const job = makeJob();
    recordTransferTelemetry({ jobs: [job], file_transfer: emptyFileTransfer() }, 1000);

    mockUseAppState.mockReturnValue({ jobs: [job], file_transfer: emptyFileTransfer() });
    mockUseFileQueue.mockReturnValue({ paused: false, tasks: [] });

    render(
      <FluentProvider theme={lightTheme}>
        <TransferQueueDialog open={true} onClose={vi.fn()} tab="network" onTab={vi.fn()} />
      </FluentProvider>,
    );

    expect(screen.getByText("RemoteRepo")).toBeInTheDocument();
    expect(screen.queryByTestId("transfer-details-panel")).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "详细信息" }));
    expect(screen.getByTestId("transfer-details-panel")).toBeInTheDocument();
    expect(screen.getByText("server.go")).toBeInTheDocument();
    expect(screen.getByText("src/main")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "精简信息" }));
    expect(screen.queryByTestId("transfer-details-panel")).not.toBeInTheDocument();
  });

  it("keeps file task details collapsed by default and expands running file_transfer progress", () => {
    const ft: State["file_transfer"] = {
      active: true,
      op: "复制",
      current: "C:\\data\\big\\movie.mp4",
      done: 2,
      total: 5,
      bytes: 15 * 1024 * 1024,
      file_done: 5 * 1024 * 1024,
      file_total: 10 * 1024 * 1024,
      speed: 2 * 1024 * 1024,
      remaining: 8,
    };
    recordTransferTelemetry({ jobs: [], file_transfer: ft }, 1000);

    mockUseAppState.mockReturnValue({ jobs: [], file_transfer: ft });
    mockUseFileQueue.mockReturnValue({
      paused: false,
      tasks: [
        { id: 1, label: "复制资料目录", status: "running", run: vi.fn() },
        { id: 2, label: "已完成归档", status: "done", run: vi.fn() },
      ],
    });

    render(
      <FluentProvider theme={lightTheme}>
        <TransferQueueDialog open={true} onClose={vi.fn()} tab="files" onTab={vi.fn()} />
      </FluentProvider>,
    );

    expect(screen.queryByTestId("transfer-details-panel")).not.toBeInTheDocument();
    const toggleButtons = screen.getAllByRole("button", { name: "详细信息" });
    expect(toggleButtons).toHaveLength(1);

    fireEvent.click(toggleButtons[0]);
    expect(screen.getByTestId("transfer-details-panel")).toBeInTheDocument();
    expect(screen.getByText("movie.mp4")).toBeInTheDocument();
    expect(screen.getByText("C:\\data\\big")).toBeInTheDocument();
    expect(screen.getByText(/本文件：5\.0 MB \/ 10\.0 MB \(50%\)/)).toBeInTheDocument();
    expect(screen.getByText("2 / 5 个")).toBeInTheDocument();
  });
});
