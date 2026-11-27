import { beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";
import { FluentProvider } from "@/ui/fluent";
import { lightTheme } from "@/theme";
import type { Job, State } from "@/api";
import { recordTransferTelemetry, resetTransferTelemetry } from "@/lib/transferTelemetry";
import TransferDetailsPanel, { TransferDetailsToggle, jobDetailsProps } from "./TransferDetailsPanel";

function wrap(node: React.ReactNode) {
  return render(<FluentProvider theme={lightTheme}>{node}</FluentProvider>);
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

describe("TransferDetailsPanel", () => {
  beforeEach(() => {
    resetTransferTelemetry();
  });

  it("renders speed curve, current file path, transfer bytes, ETA and multipath info", () => {
    const job: Job = {
      id: "job-det-1",
      name: "Bundle",
      state: "transferring",
      message: "",
      kind: "project",
      direction: "pull",
      requester: "Peer",
      created: 0,
      summary: { copy: 1, mkdir: 0, delete: 0, bytes: 10 * 1024 * 1024 },
      progress: {
        phase: "transfer",
        done: 5 * 1024 * 1024,
        total: 10 * 1024 * 1024,
        path: "assets/models/scene.glb",
        speed: 2 * 1024 * 1024,
        eta: 3,
        scheduling: {
          state: "active",
          active: 1,
          total: 1,
          paths: [
            {
              local: "192.168.1.2",
              remote: "192.168.1.3",
              interface: "WLAN",
              rate_bps: 2 * 1024 * 1024,
              rtt_ms: 4,
              in_flight_bytes: 0,
              samples: 5,
              age_ms: 50,
              share: 1,
              status: "active",
            },
          ],
        },
      },
    };

    recordTransferTelemetry({ jobs: [{ ...job, progress: { ...job.progress, speed: 1024 * 1024 } }], file_transfer: emptyFileTransfer() }, 1000);
    recordTransferTelemetry({ jobs: [job], file_transfer: emptyFileTransfer() }, 2000);

    wrap(<TransferDetailsPanel {...jobDetailsProps(job, "panel-1")} />);

    expect(screen.getByRole("img", { name: /实时传输速率曲线/ })).toBeInTheDocument();
    expect(screen.getByText("scene.glb")).toBeInTheDocument();
    expect(screen.getByText("assets/models")).toBeInTheDocument();
    expect(screen.getByText(/5\.0 MB \/ 10\.0 MB \(50%\)/)).toBeInTheDocument();
    expect(screen.getByText("3 秒")).toBeInTheDocument();
    expect(screen.getByText(/WLAN · 100%/)).toBeInTheDocument();
  });

  it("shows waiting overlay when no samples recorded yet and toggles aria-expanded", () => {
    const onToggle = vi.fn();
    wrap(
      <>
        <TransferDetailsToggle expanded={false} onToggle={onToggle} controlsId="det-box" />
        <TransferDetailsPanel id="det-box" seriesKey="missing" speed={0} currentPath="" />
      </>,
    );

    const btn = screen.getByRole("button", { name: "详细信息" });
    expect(btn).toHaveAttribute("aria-expanded", "false");
    expect(screen.getByText("等待速率采样...")).toBeInTheDocument();
    fireEvent.click(btn);
    expect(onToggle).toHaveBeenCalledTimes(1);
  });
});
