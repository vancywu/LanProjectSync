import type { FileEntry, FileListing } from "../api";

/**
 * 文件浏览器的纯逻辑：路径上卷、图标分类、排序、可编辑的文本类型。
 *
 * 这些函数不读响应式状态，也不碰 DOM，抽出来的收益是能被单测直接覆盖——
 * 尤其是 Windows 路径上卷那种"看起来对、盘符根目录却错了"的边界。
 */

const TEXT_EXTENSIONS = new Set([
  "txt", "md", "py", "js", "ts", "json", "yaml", "yml", "toml", "ini",
  "cfg", "sh", "ps1", "c", "h", "cpp", "java", "go", "rs", "sql", "csv", "log",
]);

/** 对端路径一律用 / 分隔，去掉首尾斜杠后取最后一段之前的部分。 */
export function parentRemotePath(value: string): string {
  const normalized = value.replace(/\\/g, "/").replace(/^\/+|\/+$/g, "");
  const index = normalized.lastIndexOf("/");
  return index < 0 ? "" : normalized.slice(0, index);
}

/**
 * 本机路径上卷。Windows 上有三个边界：
 * 盘符根 `C:\` 不能再上卷；`C:` 只有 3 个字符；反斜杠与正斜杠都可能出现。
 */
export function parentLocalPath(value: string): string {
  if (value.startsWith("/")) {
    const normalized = value.replace(/\/+$/, "");
    if (!normalized) return "/";
    const index = normalized.lastIndexOf("/");
    return index <= 0 ? "/" : normalized.slice(0, index);
  }
  const normalized = value.replace(/[\\/]+$/, "");
  // 裸盘符（"C:"）在 Windows 上表示"该盘当前目录"，不是根目录；补回斜杠，
  // 否则上卷到根目录时会把浏览位置带到意料之外的地方。
  if (/^[A-Za-z]:$/.test(normalized)) return normalized + "\\";
  const index = Math.max(normalized.lastIndexOf("\\"), normalized.lastIndexOf("/"));
  if (index <= 0) return normalized;
  if (index === 2 && /^[A-Za-z]:/.test(normalized)) return normalized.slice(0, 3);
  return normalized.slice(0, index);
}

export function isTextFile(entry: FileEntry): boolean {
  const ext = entry.name.toLowerCase().split(".").pop() || "";
  return TEXT_EXTENSIONS.has(ext);
}

export function fileIcon(entry: FileEntry): string {
  if (entry.dir) return "folder";
  const ext = entry.name.toLowerCase().split(".").pop() || "";
  if (["png", "jpg", "jpeg", "gif", "webp", "svg", "bmp", "ico"].includes(ext)) return "image";
  if (["zip", "rar", "7z", "tar", "gz"].includes(ext)) return "archive";
  if (["js", "ts", "json", "py", "go", "rs", "c", "cpp", "h", "java", "html", "css", "sh", "ps1", "yml", "yaml", "toml"].includes(ext)) return "code";
  if (["txt", "md", "log", "pdf", "doc", "docx", "xls", "xlsx", "ppt", "pptx"].includes(ext)) return "file-text";
  return "file";
}

/** 目录在前、同类按名称自然序（让 "第2章" 排在 "第10章" 前面）。 */
export function sortEntries(listing: FileListing | null): FileEntry[] {
  return [...(listing?.entries || [])].sort((a, b) => {
    if (a.dir !== b.dir) return a.dir ? -1 : 1;
    return a.name.localeCompare(b.name, "zh-CN", { numeric: true });
  });
}
