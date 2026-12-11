import type { Progress, SchedulingPath, SchedulingStatus } from "@/api";
import { formatBytes } from "@/lib/format";

const PHASES: Record<string, string> = {
  connect: "连接设备", pair: "配对设备", walk: "扫描目录", plan: "整理文件清单", "agent-confirmation": "等待本机确认",
  "peer-wait": "等待对端检查", files: "检查文件", request: "提交申请", approval: "等待对端批准",
  backup: "备份旧文件", transfer: "传输与校验", verify: "校验文件", apply: "应用变更",
  "apply-wait": "等待对端应用", complete: "已完成", idle: "准备就绪",
};

export function phaseLabel(progress: Progress, fallback: string): string {
  return PHASES[progress.phase] || fallback;
}

export function percentOf(progress: Progress): number | undefined {
  if (progress.total <= 0) return undefined;
  return Math.min(100, Math.max(0, (progress.done / progress.total) * 100));
}

export function remainingText(progress: Progress): string {
  if (progress.total <= 0 || progress.done >= progress.total) return "";
  let seconds = 0;
  if (progress.eta && progress.eta > 0) {
    seconds = Math.ceil(progress.eta);
  } else if (progress.phase === "transfer" && progress.speed > 0) {
    seconds = Math.ceil((progress.total - progress.done) / progress.speed);
  } else {
    return "";
  }
  if (seconds < 1) return "<1 秒";
  if (seconds < 60) return seconds + " 秒";
  const minutes = Math.floor(seconds / 60);
  const rest = seconds % 60;
  if (minutes < 60) return rest ? minutes + " 分 " + rest + " 秒" : minutes + " 分";
  const hours = Math.floor(minutes / 60);
  const minuteRest = minutes % 60;
  return minuteRest ? hours + " 小时 " + minuteRest + " 分" : hours + " 小时";
}

export function progressSummary(progress: Progress): string {
  if (progress.phase === "transfer") return formatBytes(progress.done) + " / " + formatBytes(progress.total);
  if (progress.total > 0) return progress.done + " / " + progress.total;
  return progress.done > 0 ? "已检查 " + progress.done + " 项" : "";
}

export function schedulingLabel(status: SchedulingStatus | null | undefined): string {
  if (!status) return "";
  if (status.state === "cooling") return "链路冷却中";
  if (status.state === "exploring") return "正在探测新链路";
  return "多链路聚合";
}

export function sharePercent(share: number): number {
  return Math.round((share || 0) * 100);
}

export function pathTitle(path: SchedulingPath): string {
  const parts = [(path.local || "?") + " → " + (path.remote || "?")];
  if (path.rtt_ms > 0) parts.push("RTT " + Math.round(path.rtt_ms) + " ms");
  if (path.age_ms > 0) parts.push("采样于 " + (path.age_ms / 1000).toFixed(1) + " 秒前");
  parts.push("在途 " + formatBytes(path.in_flight_bytes));
  return parts.join(" · ");
}
export function jobStateLabel(state: string): string {
  const labels: Record<string, string> = {
    waiting: "待批准", checking: "检查中", approved: "已批准", transferring: "传输中",
    paused: "已暂停", applying: "应用中", complete: "已完成", failed: "失败",
    cancelled: "已取消", "resume-waiting": "等待同意续传", interrupted: "传输已中断",
    rejected: "已拒绝", expired: "已过期", restored: "已恢复", rolled_back: "已回滚",
    recovery_required: "需恢复",
  };
  return labels[state] || state || "—";
}
