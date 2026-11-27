import { useSyncExternalStore } from "react";
import type { Job, State } from "@/api";
import { jobFinished, jobRunning } from "@/lib/jobs";

export interface SpeedSample {
  at: number;
  speed: number;
}

export interface TransferSeries {
  samples: SpeedSample[];
  peakSpeed: number;
  avgSpeed: number;
  latestSpeed: number;
}

export const FILE_TRANSFER_TELEMETRY_KEY = "__file_transfer__";
export const MAX_TELEMETRY_SAMPLES = 60;

const MIN_SPEED_CEILING = 64 * 1024;
const SPEED_SCALE_STEPS = [
  1, 2, 2.5, 4, 5, 8, 10, 16, 20, 25, 40, 50, 64, 80, 100, 125, 160, 200, 250, 400, 500, 800, 1024,
] as const;

const EMPTY_SERIES: TransferSeries = Object.freeze({
  samples: [],
  peakSpeed: 0,
  avgSpeed: 0,
  latestSpeed: 0,
});

interface InternalSeries {
  samples: SpeedSample[];
  peakSpeed: number;
  totalSpeed: number;
  sampleCount: number;
  publicView: TransferSeries;
}

const seriesMap = new Map<string, InternalSeries>();
const listeners = new Set<() => void>();

function emitTelemetry(): void {
  for (const listener of listeners) listener();
}

function subscribeTelemetry(listener: () => void): () => void {
  listeners.add(listener);
  return () => listeners.delete(listener);
}

function appendSample(id: string, rawSpeed: number, at: number): boolean {
  const speed = Number.isFinite(rawSpeed) && rawSpeed > 0 ? rawSpeed : 0;
  const prev = seriesMap.get(id);
  const nextSamples = prev ? [...prev.samples, { at, speed }] : [{ at, speed }];
  const trimmedSamples =
    nextSamples.length > MAX_TELEMETRY_SAMPLES
      ? nextSamples.slice(nextSamples.length - MAX_TELEMETRY_SAMPLES)
      : nextSamples;
  const peakSpeed = prev ? Math.max(prev.peakSpeed, speed) : speed;
  const totalSpeed = (prev?.totalSpeed ?? 0) + speed;
  const sampleCount = (prev?.sampleCount ?? 0) + 1;
  const avgSpeed = totalSpeed / sampleCount;

  const publicView: TransferSeries = {
    samples: trimmedSamples,
    peakSpeed,
    avgSpeed,
    latestSpeed: speed,
  };
  seriesMap.set(id, {
    samples: trimmedSamples,
    peakSpeed,
    totalSpeed,
    sampleCount,
    publicView,
  });
  return true;
}

function shouldSampleJob(job: Job): boolean {
  if (!job.progress || !jobRunning(job)) return false;
  return job.progress.phase === "transfer" || job.progress.speed > 0;
}

/**
 * Record one speed sample per active transfer inside snapshot application so
 * opening or expanding a task shows the accumulated speed history immediately.
 */
export function recordTransferTelemetry(
  next: Pick<State, "jobs" | "file_transfer">,
  now = Date.now(),
): void {
  const activeKeys = new Set<string>();
  let changed = false;

  for (const job of next.jobs ?? []) {
    if (!job.id || jobFinished(job)) continue;
    activeKeys.add(job.id);
    if (shouldSampleJob(job)) {
      changed = appendSample(job.id, job.progress.speed, now) || changed;
    }
  }

  if (next.file_transfer?.active) {
    activeKeys.add(FILE_TRANSFER_TELEMETRY_KEY);
    changed = appendSample(FILE_TRANSFER_TELEMETRY_KEY, next.file_transfer.speed, now) || changed;
  }

  for (const key of Array.from(seriesMap.keys())) {
    if (!activeKeys.has(key)) {
      seriesMap.delete(key);
      changed = true;
    }
  }

  if (changed) emitTelemetry();
}

export function getTransferSeries(id: string): TransferSeries {
  return seriesMap.get(id)?.publicView ?? EMPTY_SERIES;
}

export function useTransferSeries(id: string): TransferSeries {
  return useSyncExternalStore(subscribeTelemetry, () => getTransferSeries(id));
}

export function resetTransferTelemetry(): void {
  if (seriesMap.size === 0) return;
  seriesMap.clear();
  emitTelemetry();
}

/**
 * Compute a smooth binary-aligned Y-axis ceiling with headroom so the speed
 * chart does not rescale erratically on minor throughput jitter.
 */
export function niceSpeedCeiling(peakBps: number): number {
  const raw = Number.isFinite(peakBps) && peakBps > 0 ? peakBps * 1.15 : MIN_SPEED_CEILING;
  const target = Math.max(MIN_SPEED_CEILING, raw);

  let unit = 1;
  for (let i = 0; i < 5 && target >= unit * 1024; i += 1) {
    unit *= 1024;
  }

  const scaled = target / unit;
  for (const step of SPEED_SCALE_STEPS) {
    if (scaled <= step) return step * unit;
  }
  return 1024 * unit;
}

/**
 * Split a transfer path (`/` or `\`) into display filename and parent directory.
 */
export function splitTransferPath(rawPath: string): { fileName: string; directory: string } {
  const trimmed = rawPath.trim();
  if (!trimmed) return { fileName: "", directory: "" };

  const normalized = trimmed.replace(/[\\/]+$/, "");
  if (!normalized) {
    return { fileName: trimmed[0] ?? "", directory: "" };
  }
  if (/^[A-Za-z]:$/.test(normalized)) {
    return { fileName: normalized, directory: "" };
  }

  const slashIdx = Math.max(normalized.lastIndexOf("/"), normalized.lastIndexOf("\\"));
  if (slashIdx < 0) {
    return { fileName: normalized, directory: "" };
  }
  if (slashIdx === 0) {
    return { fileName: normalized.slice(1), directory: normalized[0] ?? "/" };
  }
  if (slashIdx === 2 && /^[A-Za-z]:[\\/]/.test(normalized)) {
    return { fileName: normalized.slice(3), directory: normalized.slice(0, 3) };
  }
  return {
    fileName: normalized.slice(slashIdx + 1),
    directory: normalized.slice(0, slashIdx),
  };
}
