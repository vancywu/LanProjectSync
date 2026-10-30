import type { Job } from "../api";

/** 与 engine.Terminal 保持一致：这些状态的任务已经结束。 */
export const TERMINAL_JOB_STATES = ["complete", "failed", "cancelled", "rejected", "expired"] as const;

/** 任务仍在运行、可以暂停/取消的阶段。 */
const RUNNING_JOB_STATES = ["checking", "approved", "transferring", "applying"];

export function jobFinished(job: Pick<Job, "state">): boolean {
  return (TERMINAL_JOB_STATES as readonly string[]).includes(job.state);
}

export function jobWaiting(job: Pick<Job, "state">): boolean {
  return job.state === "waiting" || job.state === "resume-waiting";
}

export function jobRunning(job: Pick<Job, "state">): boolean {
  return RUNNING_JOB_STATES.includes(job.state);
}

export function jobPausable(job: Pick<Job, "state">): boolean {
  return job.state === "approved" || job.state === "transferring";
}

export function jobResumable(job: Pick<Job, "state" | "can_resume">): boolean {
  return job.state === "paused" && !!job.can_resume;
}

/**
 * 仍在进行、需要出现在传输队列里的任务。
 *
 * 只看 state，不看 progress：任务结束后后端会把结果留在历史里（Completed），
 * 进度字段可能停在进行中的最后快照，用进度过滤就会把完成项一直留在列表里。
 */
export function jobInFlight(job: Job): boolean {
  if (jobFinished(job)) return false;
  const p = job.progress;
  return !!p && p.total > 0 && p.phase !== "idle" && p.phase !== "done";
}
