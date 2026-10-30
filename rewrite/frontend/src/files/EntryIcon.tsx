import type { FileEntry } from "@/api";
import {
  Code24Regular, Document24Regular, DocumentText24Regular, Folder24Regular, FolderZip24Regular, Image24Regular,
} from "@fluentui/react-icons";

export function EntryIcon({ entry, size = 24 }: { entry: FileEntry; size?: number }) {
  const props = { style: { fontSize: size } } as const;
  if (entry.dir) return <Folder24Regular {...props} />;
  const ext = entry.name.toLowerCase().split(".").pop() || "";
  if (["png", "jpg", "jpeg", "gif", "webp", "svg", "bmp", "ico"].includes(ext)) return <Image24Regular {...props} />;
  if (["zip", "rar", "7z", "tar", "gz"].includes(ext)) return <FolderZip24Regular {...props} />;
  if (["js", "ts", "json", "py", "go", "rs", "c", "cpp", "h", "java", "html", "css", "sh", "ps1", "yml", "yaml", "toml"].includes(ext)) return <Code24Regular {...props} />;
  if (["txt", "md", "log", "pdf", "doc", "docx", "xls", "xlsx", "ppt", "pptx"].includes(ext)) return <DocumentText24Regular {...props} />;
  return <Document24Regular {...props} />;
}