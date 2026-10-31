import type { State } from "../api";

/**
 * 服务端每 500ms 推一次完整快照。这些键里装的都是大数组，
 * 值没变时保留旧引用，避免整棵组件树跟着重渲染。
 */
export const STABLE_STATE_KEYS = [
  "terminal",
  "devices",
  "connections",
  "projects",
  "sync_authorizations",
  "auto_sync",
  "snapshot",
  "snapshot_storage",
  "resumes",
  "file_transfer",
  "progress",
  "update",
  "frontend_update",
  "ayakaleaf",
  "network_auth",
  "pairing",
  "peer",
  "active_job",
  "preview",
  "mappings",
] as const;

/**
 * 新快照里凡是“内容相同但引用不同”的稳定键，都换回旧引用。
 * 直接原地改写 next：调用方本来就要把它 Object.assign 进响应式状态。
 */
export function stabilizeSnapshot(previous: State, next: State): void {
  for (const key of STABLE_STATE_KEYS) {
    const before = previous[key];
    const after = next[key];
    if (before === after) continue;
    try {
      if (JSON.stringify(before) === JSON.stringify(after)) {
        (next as unknown as Record<string, unknown>)[key] = before;
      }
    } catch {
      // 形状异常、无法比较时保留新值，宁可多渲染一次也不要丢更新。
    }
  }
}
