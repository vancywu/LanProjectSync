const BYTE_UNITS = ["B", "KB", "MB", "GB", "TB", "PB"];

/** Human-readable byte size shared by transfer rows, host cards and monitors. */
export function formatBytes(value: number, digits = 1, space = true): string {
  if (!Number.isFinite(value) || value <= 0) return "0 B";
  let index = 0;
  let size = value;
  while (size >= 1024 && index < BYTE_UNITS.length - 1) {
    size /= 1024;
    index += 1;
  }
  const fixed = size.toFixed(index === 0 ? 0 : digits);
  return space ? `${fixed} ${BYTE_UNITS[index]}` : `${fixed}${BYTE_UNITS[index]}`;
}

export function formatSpeed(value: number, digits = 1): string {
  return `${formatBytes(value, digits)}/s`;
}

export function formatUptime(seconds: number): string {
  if (!seconds || !Number.isFinite(seconds)) return "—";
  const days = Math.floor(seconds / 86400);
  const hours = Math.floor((seconds % 86400) / 3600);
  const minutes = Math.floor((seconds % 3600) / 60);
  if (days > 0) return `${days} 天 ${hours} 小时`;
  if (hours > 0) return `${hours} 小时 ${minutes} 分`;
  return `${minutes} 分`;
}

export function formatEta(seconds: number): string {
  if (!seconds || seconds < 0) return "";
  if (seconds < 60) return `${seconds} 秒`;
  if (seconds < 3600) return `${Math.ceil(seconds / 60)} 分钟`;
  return `${Math.floor(seconds / 3600)} 小时 ${Math.ceil((seconds % 3600) / 60)} 分`;
}

export function formatDateTime(seconds?: number): string {
  if (!seconds) return "";
  return new Date(seconds * 1000).toLocaleString("zh-CN", { hour12: false });
}

export function formatShortDateTime(seconds?: number): string {
  if (!seconds) return "";
  return new Date(seconds * 1000).toLocaleString("zh-CN", {
    month: "2-digit",
    day: "2-digit",
    hour: "2-digit",
    minute: "2-digit",
    hour12: false,
  });
}

export function formatRelativeTime(seconds?: number): string {
  if (!seconds) return "从未连接";
  const delta = Math.max(0, Date.now() / 1000 - seconds);
  if (delta < 15) return "在线";
  if (delta < 60) return `${Math.floor(delta)} 秒前`;
  if (delta < 3600) return `${Math.floor(delta / 60)} 分钟前`;
  if (delta < 86400) return `${Math.floor(delta / 3600)} 小时前`;
  return `${Math.floor(delta / 86400)} 天前`;
}
