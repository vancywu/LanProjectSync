import { beforeEach, describe, expect, it } from "vitest";
import type { Job, State } from "@/api";
import {
  FILE_TRANSFER_TELEMETRY_KEY,
  MAX_TELEMETRY_SAMPLES,
  getTransferSeries,
  niceSpeedCeiling,
  recordTransferTelemetry,
  resetTransferTelemetry,
  splitTransferPath,
} from "./transferTelemetry";

function makeJob(id: string, state: string, speed: number, phase = "transfer"): Job {
  return {
    id,
    name: `Job ${id}`,
    state,
    message: "",
    kind: "project",
    direction: "pull",
    requester: "Peer",
    created: 0,
    summary: { copy: 1, mkdir: 0, delete: 0, bytes: 1024 },
    progress: { phase, done: 512, total: 1024, path: "dir/file.bin", speed, eta: 5 },
  };
}

function makeSnapshot(
  jobs: Job[],
  fileTransfer?: Partial<State["file_transfer"]>,
): Pick<State, "jobs" | "file_transfer"> {
  return {
    jobs,
    file_transfer: {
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
      ...fileTransfer,
    },
  };
}

describe("transferTelemetry", () => {
  beforeEach(() => {
    resetTransferTelemetry();
  });

  it("accumulates speed history capped at MAX_TELEMETRY_SAMPLES and computes peak/avg", () => {
    for (let i = 1; i <= MAX_TELEMETRY_SAMPLES + 10; i += 1) {
      recordTransferTelemetry(makeSnapshot([makeJob("job-1", "transferring", i * 100)]), i * 1000);
    }

    const series = getTransferSeries("job-1");
    expect(series.samples).toHaveLength(MAX_TELEMETRY_SAMPLES);
    expect(series.samples[0].speed).toBe(1100);
    expect(series.latestSpeed).toBe((MAX_TELEMETRY_SAMPLES + 10) * 100);
    expect(series.peakSpeed).toBe((MAX_TELEMETRY_SAMPLES + 10) * 100);
    expect(series.avgSpeed).toBeCloseTo(3550, 1);
  });

  it("preserves samples when paused, records zero stalls during transfer, and prunes finished jobs", () => {
    recordTransferTelemetry(makeSnapshot([makeJob("job-1", "transferring", 4096)]), 1000);
    recordTransferTelemetry(makeSnapshot([makeJob("job-1", "transferring", 0)]), 2000);
    expect(getTransferSeries("job-1").samples.map((s) => s.speed)).toEqual([4096, 0]);

    recordTransferTelemetry(makeSnapshot([makeJob("job-1", "paused", 0)]), 3000);
    expect(getTransferSeries("job-1").samples.map((s) => s.speed)).toEqual([4096, 0]);

    recordTransferTelemetry(makeSnapshot([makeJob("job-1", "complete", 0)]), 4000);
    expect(getTransferSeries("job-1").samples).toEqual([]);
  });

  it("tracks active file_transfer telemetry and clears it when inactive", () => {
    recordTransferTelemetry(
      makeSnapshot([], { active: true, op: "copy", current: "a/b.bin", speed: 2048 }),
      1000,
    );
    expect(getTransferSeries(FILE_TRANSFER_TELEMETRY_KEY).samples).toHaveLength(1);
    expect(getTransferSeries(FILE_TRANSFER_TELEMETRY_KEY).latestSpeed).toBe(2048);

    recordTransferTelemetry(makeSnapshot([], { active: false, speed: 0 }), 2000);
    expect(getTransferSeries(FILE_TRANSFER_TELEMETRY_KEY).samples).toEqual([]);
  });

  it("picks clean binary-aligned speed ceilings with headroom", () => {
    expect(niceSpeedCeiling(0)).toBe(64 * 1024);
    const hundredMbps = 100 * 1024 * 1024;
    const ceiling = niceSpeedCeiling(hundredMbps);
    expect(ceiling).toBe(125 * 1024 * 1024);
    expect(ceiling).toBeGreaterThanOrEqual(hundredMbps);
  });

  it("splits POSIX and Windows transfer paths cleanly", () => {
    expect(splitTransferPath("")).toEqual({ fileName: "", directory: "" });
    expect(splitTransferPath("readme.md")).toEqual({ fileName: "readme.md", directory: "" });
    expect(splitTransferPath("src/ui/TransferDetailsPanel.tsx")).toEqual({
      fileName: "TransferDetailsPanel.tsx",
      directory: "src/ui",
    });
    expect(splitTransferPath("C:\\work\\project\\bundle.zip")).toEqual({
      fileName: "bundle.zip",
      directory: "C:\\work\\project",
    });
    expect(splitTransferPath("C:\\root.bin")).toEqual({
      fileName: "root.bin",
      directory: "C:\\",
    });
    expect(splitTransferPath("nested/folder/")).toEqual({
      fileName: "folder",
      directory: "nested",
    });
  });
});
