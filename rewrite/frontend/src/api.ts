export type Progress = {
 task_id?: string;
  phase: string;
  done: number;
  total: number;
  path: string;
  speed: number;
};
export type Project = {
  id: string;
  name: string;
  path: string;
  excludes: string[];
  file_write?: boolean;
};
export type Peer = {
  id: string;
  name: string;
  address: string;
  connected: boolean;
  favorite: boolean;
  seen: number;
  verified: boolean;
};
export type Metrics = {
  copy: number;
  mkdir: number;
  delete: number;
  bytes: number;
};
export type Preview = {
  id: string;
  name: string;
  kind: string;
  summary: Metrics;
  count: number;
  counts?: FileStatusCounts;
};
export type Job = {
	can_authorize?: boolean;
	auto_approved?: boolean;
  outgoing?: boolean;
  id: string;
  name: string;
  state: string;
  message: string;
  kind: string;
  direction: string;
  requester: string;
  created: number;
  summary: Metrics;
  progress: Progress;
  paused_by?: string;
  can_resume?: boolean;
};
export type Backup = {
  id: string;
  root: string;
  state: string;
  time: number;
  legacy: boolean;
};
export type ConflictRecord = {
  id: string;
  project: string;
  project_name: string;
  path: string;
  copy: string;
  time: number;
  size: number;
  restored?: boolean;
};
export type FailedFile = {
  path: string;
  op: string;
  error: string;
  attempts: number;
  retryable: boolean;
};
export type RetryItem = {
  id: string;
  root: string;
  created: number;
  updated: number;
  count: number;
  failures: FailedFile[];
};
export type AutoSyncProfile = {
  project: string;
  project_name: string;
  enabled: boolean;
  watch: boolean;
  schedule: string;
  time: string;
  direction: string;
  mirror: boolean;
  conflict_keep: boolean;
  peer_name: string;
  remote_name: string;
  last_run: number;
  last_result: string;
  last_error: string;
  next_run: number;
};
export type UpdateState = {
  current_version: string;
  latest_version: string;
  source: string;
  source_name: string;
  gitee_version: string;
  gitee_sequence: number;
  gitee_available: boolean;
  downgrade: boolean;
  available: boolean;
  status: string;
  error: string;
  notes: string;
  progress: number;
  total: number;
  downloaded: boolean;
  can_install: boolean;
  has_key: boolean;
  last_checked: number;
  preferences: { auto_check: boolean; auto_download: boolean };
};
export type State = {
  network_auth?: NetworkAuth;
	sync_authorizations: {id:string;name:string;project:string}[];
	terminal: TerminalLocal;
  pairing: { id: string; address: string; name: string } | null;
  active_job: { id: string; paused_by: string; can_resume: boolean } | null;
  id: string;
  name: string;
  mappings: Record<string, string>;
  projects: Project[];
  devices: Peer[];
  connections: { id: string; name: string; address: string; projects: { id: string; name: string }[] }[];
  peer: {
    id: string;
    name: string;
    projects: { id: string; name: string; excludes: string[]; file_write?: boolean }[];
  } | null;
  busy: boolean;
  receiving: boolean;
  message: string;
  error: string;
  progress: Progress;
  preview: Preview | null;
  jobs: Job[];
  backups: Backup[];
  conflicts: ConflictRecord[];
  retries: RetryItem[];
  snapshot: { id: string; project: string; root: string; created: number }[];
  snapshot_available: boolean;
  snapshot_storage: { used: number; allocated: number; max: number; volumes: number; checked: number };
  file_transfer: { active: boolean; op: string; current: string; done: number; total: number; bytes: number; file_done: number; file_total: number; speed: number; remaining: number };
  resumes: { id: string; project: string; remote: string; direction: string; created: number; bytes: number; files: number }[];
  auto_sync: AutoSyncProfile[];
  parallel: number;
  backup_enabled: boolean;
  full_check: boolean;
  code: string;
  port: number;
  logs: string[];
  version: string;
  update: UpdateState;
  frontend_version: string;
  frontend_reload_required: boolean;
  frontend_update: UpdateState;
};
export type NetworkProfile={enabled:boolean;ssid:string;url:string;username:string;service:string;user_selector:string;password_selector:string;submit_selector:string};
export type NetworkAuth=NetworkProfile&{has_password:boolean;result:{state:string;message:string;checked:number};schedule:string};
export type FileRow = {
  path: string;
  op: string;
  status?: "new" | "overwrite" | "delete" | "";
  size: number;
  kind: "file" | "dir";
  count?: number;
  depth?: number;
};
export type FileStatusCounts = { new: number; overwrite: number; delete: number };
export type PreviewPage = {
  rows: FileRow[];
  total: number;
  all: number;
  page: number;
  counts: FileStatusCounts;
  dirs: string[];
};
export type FileRoot = { id: string; name: string; path: string; kind: string; writable: boolean };
export type FileEntry = { name: string; path: string; dir: boolean; link: boolean; size: number; modified: number; mode: string };
export type FileListing = { path: string; parent: string; entries: FileEntry[]; truncated: boolean; read_only: boolean };
export type TextFile = { content: string; hash: string; size: number; modified: number };
export type QuickSyncPlan = { copy_files: number; copy_bytes: number; deletes: string[] };

export type Command = { action: string; [key: string]: unknown };
declare global {
  interface Window {
    go?: {
      main: {
        App: {
          State(): Promise<State>;
          Logs(): Promise<string[]>;
          Action(c: Command): Promise<void>;
          Files(
            id: string,
            page: number,
          ): Promise<{ rows: FileRow[]; total: number }>;
          PreviewFiles(
            id: string,
            page: number,
            search: string,
            status: string,
            kind: string,
            dir: string,
          ): Promise<PreviewPage>;
          OpenBrowser(): Promise<void>;
		  Terminal(host: string, c: TerminalCommand): Promise<TerminalReply>;
		  HostMetrics(host: string): Promise<HostMetrics>;
		  PingHost(host: string): Promise<number>;
          FileRoots(): Promise<FileRoot[]>;
          LocalFiles(path: string): Promise<FileListing>;
          RemoteFiles(project: string, path: string): Promise<FileListing>;
          LocalMkdir(parent: string, name: string): Promise<string>;
          LocalRename(path: string, name: string): Promise<string>;
          LocalDelete(path: string): Promise<void>;
          RemoteFileOp(project: string, op: string, path: string, name: string): Promise<void>;
          UploadFile(project: string, remotePath: string, localPath: string, overwrite: boolean): Promise<number>;
          DownloadFile(project: string, remotePath: string, localPath: string, overwrite: boolean): Promise<number>;
          UploadPath(project: string, remoteBase: string, localPath: string, overwrite: boolean): Promise<number>;
          DownloadPath(project: string, remotePath: string, localBase: string, isDir: boolean, overwrite: boolean): Promise<number>;
          ReadLocalText(path: string): Promise<TextFile>;
          WriteLocalText(path: string, content: string, hash: string): Promise<void>;
          ReadRemoteText(project: string, path: string): Promise<TextFile>;
          WriteRemoteText(project: string, path: string, content: string, hash: string): Promise<void>;
          LocalCopy(src: string, dst: string): Promise<void>;
          LocalMove(src: string, dst: string): Promise<void>;
          RemoteCopy(project: string, src: string, dst: string): Promise<void>;
          RemoteMove(project: string, src: string, dst: string): Promise<void>;
          RemoteTransfer(sourceProject: string, sourcePath: string, targetProject: string, targetPath: string, move: boolean): Promise<void>;
          QuickSyncPreview(project: string, localPath: string, remotePath: string, direction: string, mirror: boolean): Promise<QuickSyncPlan>;
          QuickSync(project: string, localPath: string, remotePath: string, direction: string, mirror: boolean): Promise<void>;
          CancelFileTransfer(): Promise<void>;
        };
      };
    };
    runtime?: {
      EventsOn(name: string, callback: (state: State) => void): () => void;
      ClipboardGetText(): Promise<string>;
      ClipboardSetText(text: string): Promise<boolean>;
    };
  }
}
// Desktop bindings run on the operator's computer; browser mode uses that
// browser's clipboard. Never forward clipboard operations to the LAN peer.
export async function readLocalClipboard(): Promise<string> {
  if (window.runtime?.ClipboardGetText) return window.runtime.ClipboardGetText();
  if (!navigator.clipboard?.readText) throw new Error('浏览器无法读取剪贴板，请使用本机地址或桌面客户端');
  return navigator.clipboard.readText();
}
export async function writeLocalClipboard(text: string): Promise<void> {
  if (window.runtime?.ClipboardSetText) {
    if (!await window.runtime.ClipboardSetText(text)) throw new Error('无法写入本机剪贴板');
    return;
  }
  if (!navigator.clipboard?.writeText) throw new Error('浏览器无法写入剪贴板，请使用本机地址或桌面客户端');
  await navigator.clipboard.writeText(text);
}
const token =
  location.hash.slice(1) || sessionStorage.getItem("lps-go-token") || "";
if (token) {
  sessionStorage.setItem("lps-go-token", token);
  history.replaceState(null, "", location.pathname);
}
async function request<T>(path: string, body?: unknown): Promise<T> {
  const response = await fetch(path, {
    method: body ? "POST" : "GET",
    headers: { "X-LPS-Token": token, "Content-Type": "application/json" },
    body: body ? JSON.stringify(body) : undefined,
  });
  const data = await response.json();
  if (!response.ok) throw Error(data.error || "操作失败");
  return data;
}
export async function state(): Promise<State> {
  return window.go ? window.go.main.App.State() : request<State>("/api/state");
}
export async function logs(): Promise<string[]> {
  return window.go ? window.go.main.App.Logs() : request<string[]>("/api/logs");
}
export async function fileRoots(): Promise<FileRoot[]> {
  if (window.go) return window.go.main.App.FileRoots();
  return request<FileRoot[]>("/api/fs/roots");
}
export async function localFiles(path: string): Promise<FileListing> {
  if (window.go) return window.go.main.App.LocalFiles(path);
  return request<FileListing>("/api/fs/local?path=" + encodeURIComponent(path));
}
export async function remoteFiles(project: string, path: string): Promise<FileListing> {
  if (window.go) return window.go.main.App.RemoteFiles(project, path);
  return request<FileListing>("/api/fs/remote?project=" + encodeURIComponent(project) + "&path=" + encodeURIComponent(path));
}
export async function localMkdir(parent: string, name: string): Promise<string> {
  if (window.go) return window.go.main.App.LocalMkdir(parent, name);
  await request("/api/fs/local-op", { action: "mkdir", path: parent, name });
  return parent.replace(/[\\/]+$/, "") + "\\" + name;
}
export async function localRename(path: string, name: string): Promise<string> {
  if (window.go) return window.go.main.App.LocalRename(path, name);
  await request("/api/fs/local-op", { action: "rename", path, name });
  return path.replace(/[\\/][^\\/]+$/, "") + "\\" + name;
}
export async function localDelete(path: string): Promise<void> {
  if (window.go) return window.go.main.App.LocalDelete(path);
  await request("/api/fs/local-op", { action: "delete", path });
}
export async function remoteFileOp(project: string, op: string, path: string, name = ""): Promise<void> {
  if (window.go) return window.go.main.App.RemoteFileOp(project, op, path, name);
  await request("/api/fs/remote-op", { project, op, path, name });
}
export async function uploadFile(project: string, remotePath: string, localPath: string, overwrite: boolean): Promise<number> {
  if (!window.go) throw new Error("文件传输需要桌面客户端");
  return window.go.main.App.UploadFile(project, remotePath, localPath, overwrite);
}
export async function downloadFile(project: string, remotePath: string, localPath: string, overwrite: boolean): Promise<number> {
  if (!window.go) throw new Error("文件传输需要桌面客户端");
  return window.go.main.App.DownloadFile(project, remotePath, localPath, overwrite);
}
export async function uploadPath(project: string, remoteBase: string, localPath: string, overwrite: boolean): Promise<number> {
  if (!window.go) throw new Error("文件传输需要桌面客户端");
  return window.go.main.App.UploadPath(project, remoteBase, localPath, overwrite);
}
export async function downloadPath(project: string, remotePath: string, localBase: string, isDir: boolean, overwrite: boolean): Promise<number> {
  if (!window.go) throw new Error("文件传输需要桌面客户端");
  return window.go.main.App.DownloadPath(project, remotePath, localBase, isDir, overwrite);
}
export async function readLocalText(path: string): Promise<TextFile> {
  if (window.go) return window.go.main.App.ReadLocalText(path);
  return request<TextFile>("/api/fs/read-local-text?path=" + encodeURIComponent(path));
}
export async function writeLocalText(path: string, content: string, hash: string): Promise<void> {
  if (window.go) return window.go.main.App.WriteLocalText(path, content, hash);
  await request("/api/fs/write-local-text", { path, content, hash });
}
export async function readRemoteText(project: string, path: string): Promise<TextFile> {
  if (window.go) return window.go.main.App.ReadRemoteText(project, path);
  return request<TextFile>("/api/fs/read-remote-text?project=" + encodeURIComponent(project) + "&path=" + encodeURIComponent(path));
}
export async function writeRemoteText(project: string, path: string, content: string, hash: string): Promise<void> {
  if (window.go) return window.go.main.App.WriteRemoteText(project, path, content, hash);
  await request("/api/fs/write-remote-text", { project, path, content, hash });
}
export async function localCopy(src: string, dst: string): Promise<void> {
  if (window.go) return window.go.main.App.LocalCopy(src, dst);
  await request("/api/fs/local-copy", { src, dst });
}
export async function localMove(src: string, dst: string): Promise<void> {
  if (window.go) return window.go.main.App.LocalMove(src, dst);
  await request("/api/fs/local-move", { src, dst });
}
export async function remoteCopy(project: string, src: string, dst: string): Promise<void> {
  if (window.go) return window.go.main.App.RemoteCopy(project, src, dst);
  await request("/api/fs/remote-copy", { project, src, dst });
}
export async function remoteMove(project: string, src: string, dst: string): Promise<void> {
  if (window.go) return window.go.main.App.RemoteMove(project, src, dst);
  await request("/api/fs/remote-move", { project, src, dst });
}
export async function remoteTransfer(sourceProject: string, sourcePath: string, targetProject: string, targetPath: string, move: boolean): Promise<void> {
  if (!window.go) throw new Error("文件操作需要桌面客户端");
  return window.go.main.App.RemoteTransfer(sourceProject, sourcePath, targetProject, targetPath, move);
}
export async function cancelFileTransfer(): Promise<void> {
  if (!window.go) return;
  return window.go.main.App.CancelFileTransfer();
}
export async function quickSyncPreview(project: string, localPath: string, remotePath: string, direction: string, mirror: boolean): Promise<QuickSyncPlan> {
  if (!window.go) throw new Error("快速同步需要桌面客户端");
  return window.go.main.App.QuickSyncPreview(project, localPath, remotePath, direction, mirror);
}
export async function quickSync(project: string, localPath: string, remotePath: string, direction: string, mirror: boolean): Promise<void> {
  if (!window.go) throw new Error("快速同步需要桌面客户端");
  return window.go.main.App.QuickSync(project, localPath, remotePath, direction, mirror);
}
export async function action(c: Command): Promise<void> {
  if (window.go) return window.go.main.App.Action(c);
  await request("/api/action", c);
}
export async function files(
  id: string,
  page: number,
): Promise<{ rows: FileRow[]; total: number }> {
  return window.go
    ? window.go.main.App.Files(id, page)
    : request("/api/files?id=" + encodeURIComponent(id) + "&page=" + page);
}
export async function previewFiles(
  id: string,
  page: number,
  search: string,
  status: string,
  kind: string,
  dir: string,
): Promise<PreviewPage> {
  if (window.go) {
    return window.go.main.App.PreviewFiles(id, page, search, status, kind, dir);
  }
  const query = new URLSearchParams({
    id,
    page: String(page),
    search,
    status,
    kind,
    dir,
  });
  return request("/api/preview-files?" + query.toString());
}
export function subscribe(callback: (s: State) => void): () => void {
  if (window.runtime) return window.runtime.EventsOn("state", callback);
  const events = new EventSource(
    "/api/events?token=" + encodeURIComponent(token),
  );
  events.onmessage = (e) => callback(JSON.parse(e.data));
  return () => events.close();
}

export type TerminalSession = {
 id: string; name: string; project: string; dir?: string; shell: string;
 state: string; created: number; cols: number; rows: number; exit: number;
};
export type TerminalPermission = {id: string; name: string; device: string; state: string; created: number};
export type TerminalLocal = {supported: boolean; requests: TerminalPermission[]; grants: TerminalPermission[]; sessions: TerminalSession[]};
export type TerminalCommand = {op: string; id?: string; project?: string; dir?: string; shell?: string; name?: string; data?: string; offset?: number; cols?: number; rows?: number; snapshot?: boolean};
export type TerminalReply = {state?: string; id?: string; name?: string; sessions?: TerminalSession[]; data?: string; offset: number; reset?: boolean; cols?: number; rows?: number; exit: number};
export async function terminal(host: string, c: TerminalCommand): Promise<TerminalReply> {
 return window.go ? window.go.main.App.Terminal(host, c) : request<TerminalReply>("/api/terminal?host=" + encodeURIComponent(host), c);
}

export async function endHostedTerminal(id: string): Promise<void> {
 await terminal("", { op: "end-local", id });
}
export async function endHostedTerminals(): Promise<number> {
 const reply = await terminal("", { op: "end-all" });
 return Number(reply.state || 0) || 0;
}

export type HostMetrics = {
  time: number;
  host: { name: string; os: string; platform: string; version: string; kernel: string; arch: string; uptime: number; boot_time: number; timezone: string; offset: number; cpu_model: string; cores: number; threads: number; mhz: number; memory: number };
  cpu: { percent: number; per_core: number[]; user: number; system: number; idle: number; model: string; cores: number; threads: number; mhz: number };
  memory: { total: number; used: number; free: number; available: number; cached: number; percent: number; swap_total: number; swap_used: number; swap_percent: number };
  network: { upload_rate: number; download_rate: number; sent: number; recv: number; interfaces: { name: string; up: boolean; speed: number; upload_rate: number; download_rate: number; sent: number; recv: number }[] };
  disks: { mount: string; device: string; fstype: string; total: number; used: number; free: number; percent: number; read_rate: number; write_rate: number }[];
  processes: { pid: number; name: string; user: string; cpu: number; memory: number; rss: number; command: string }[];
};
export async function hostMetrics(host: string): Promise<HostMetrics> {
  return window.go ? window.go.main.App.HostMetrics(host) : request<HostMetrics>("/api/metrics?host=" + encodeURIComponent(host));
}
export async function pingHost(host: string): Promise<number> {
  if (window.go) return window.go.main.App.PingHost(host);
  const reply = await request<{ ms: number }>("/api/ping?host=" + encodeURIComponent(host));
  return reply.ms;
}
