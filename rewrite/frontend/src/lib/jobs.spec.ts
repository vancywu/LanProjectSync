import { describe, expect, it } from "vitest";
import type { Job } from "../api";
import { jobFinished, jobInFlight } from "./jobs";

function makeJob(over: Partial<Job> = {}): Job {
  return {
    id: "job-1",
    name: "示例",
    state: "transferring",
    message: "",
    kind: "single",
    direction: "pull",
    requester: "",
    created: 0,
    summary: {} as Job["summary"],
    progress: { phase: "transfer", done: 90, total: 100, path: "", speed: 0 },
    ...over,
  };
}

describe("jobInFlight", () => {
  it("保留正在传输的任务", () => {
    expect(jobInFlight(makeJob())).toBe(true);
  });

  it("结束的任务即使进度停在 99% 也不再显示", () => {
    const job = makeJob({ state: "complete", progress: { phase: "transfer", done: 99, total: 100, path: "", speed: 0 } });
    expect(jobInFlight(job)).toBe(false);
  });

  it("结束的任务即使进度是 100% 也不再显示", () => {
    const job = makeJob({ state: "failed", progress: { phase: "transfer", done: 100, total: 100, path: "", speed: 0 } });
    expect(jobInFlight(job)).toBe(false);
  });

  it("后端已标记 done 的终态记录同样被过滤", () => {
    const job = makeJob({ state: "complete", progress: { phase: "done", done: 100, total: 100, path: "", speed: 0 } });
    expect(jobInFlight(job)).toBe(false);
  });

  it("没有有效进度的任务不占队列", () => {
    const job = makeJob({ state: "waiting", progress: { phase: "idle", done: 0, total: 0, path: "", speed: 0 } });
    expect(jobInFlight(job)).toBe(false);
  });
});

describe("jobFinished", () => {
  it("覆盖全部终态", () => {
    for (const state of ["complete", "failed", "cancelled", "rejected", "expired"]) {
      expect(jobFinished(makeJob({ state }))).toBe(true);
    }
    expect(jobFinished(makeJob({ state: "paused" }))).toBe(false);
  });
});
