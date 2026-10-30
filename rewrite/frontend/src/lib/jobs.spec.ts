import { describe, expect, it } from "vitest";
import type { Job } from "../api";
import { jobFinished, jobInFlight, jobPausable, jobResumable, jobRunning, jobWaiting } from "./jobs";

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

describe("job state helpers", () => {
  it("等待批准与等待续传都算等待", () => {
    expect(jobWaiting(makeJob({ state: "waiting" }))).toBe(true);
    expect(jobWaiting(makeJob({ state: "resume-waiting" }))).toBe(true);
    expect(jobWaiting(makeJob({ state: "transferring" }))).toBe(false);
  });

  it("只有进行中的阶段可以暂停", () => {
    expect(jobPausable(makeJob({ state: "approved" }))).toBe(true);
    expect(jobPausable(makeJob({ state: "transferring" }))).toBe(true);
    expect(jobPausable(makeJob({ state: "paused" }))).toBe(false);
    expect(jobPausable(makeJob({ state: "waiting" }))).toBe(false);
  });

  it("续传需要后端确认 can_resume", () => {
    expect(jobResumable(makeJob({ state: "paused", can_resume: true }))).toBe(true);
    expect(jobResumable(makeJob({ state: "paused", can_resume: false }))).toBe(false);
    expect(jobResumable(makeJob({ state: "transferring", can_resume: true }))).toBe(false);
  });

  it("运行中阶段覆盖检查、批准、传输与应用", () => {
    for (const state of ["checking", "approved", "transferring", "applying"]) {
      expect(jobRunning(makeJob({ state }))).toBe(true);
    }
    expect(jobRunning(makeJob({ state: "paused" }))).toBe(false);
    expect(jobRunning(makeJob({ state: "complete" }))).toBe(false);
  });
});
