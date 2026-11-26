import { useEffect, useState } from "react";
import type { FileEntry } from "@/api";
import { tokens } from "@/ui/fluent";
import {
  Code24Regular, Document24Regular, DocumentText24Regular, Folder24Regular, FolderZip24Regular, Image24Regular,
} from "@fluentui/react-icons";

const iconRequests = new Map<string, Promise<string>>();

function loadWindowsIcon(name: string, isDir: boolean, size: number): Promise<string> {
  const extension = name.includes(".") ? name.slice(name.lastIndexOf(".")).toLowerCase() : "";
  const key = (isDir ? "folder" : extension || "file") + ":" + size;
  const existing = iconRequests.get(key);
  if (existing) return existing;
  const request = window.go.main.App.ShellFileIcon(name, isDir, size).catch(() => "");
  iconRequests.set(key, request);
  return request;
}

export function EntryIcon({ entry, size = 24 }: { entry: FileEntry; size?: number }) {
  const [windowsIcon, setWindowsIcon] = useState("");
  const ext = entry.name.toLowerCase().split(".").pop() || "";
  const dpr = typeof window !== "undefined" ? Math.max(1, window.devicePixelRatio || 1) : 1;
  const requestSize = Math.min(96, Math.max(size, Math.round(size * dpr)));
  useEffect(() => {
    let active = true;
    void loadWindowsIcon(entry.name, entry.dir, requestSize).then((icon) => { if (active) setWindowsIcon(icon); });
    return () => { active = false; };
  }, [entry.dir, entry.name, requestSize]);

  if (windowsIcon) return <img src={windowsIcon} width={size} height={size} alt="" aria-hidden="true" style={{ display: "block", objectFit: "contain", flexShrink: 0 }} />;

  const props = { style: { fontSize: size } } as const;
  const color = entry.dir ? tokens.colorPaletteYellowForeground1
    : ["png", "jpg", "jpeg", "gif", "webp", "svg", "bmp", "ico"].includes(ext) ? tokens.colorPalettePurpleForeground2
      : ["zip", "rar", "7z", "tar", "gz"].includes(ext) ? tokens.colorPaletteDarkOrangeForeground2
        : ["js", "ts", "json", "py", "go", "rs", "c", "cpp", "h", "java", "html", "css", "sh", "ps1", "yml", "yaml", "toml"].includes(ext) ? tokens.colorPaletteBlueForeground2
          : tokens.colorBrandForeground1;
  const icon = entry.dir ? <Folder24Regular {...props} />
    : ["png", "jpg", "jpeg", "gif", "webp", "svg", "bmp", "ico"].includes(ext) ? <Image24Regular {...props} />
      : ["zip", "rar", "7z", "tar", "gz"].includes(ext) ? <FolderZip24Regular {...props} />
        : ["js", "ts", "json", "py", "go", "rs", "c", "cpp", "h", "java", "html", "css", "sh", "ps1", "yml", "yaml", "toml"].includes(ext) ? <Code24Regular {...props} />
          : ["txt", "md", "log", "pdf", "doc", "docx", "xls", "xlsx", "ppt", "pptx"].includes(ext) ? <DocumentText24Regular {...props} />
            : <Document24Regular {...props} />;
  return <span style={{ display: "grid", placeItems: "center", width: size, height: size, color, flexShrink: 0 }}>{icon}</span>;
}
