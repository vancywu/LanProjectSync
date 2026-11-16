import { API_REQUEST_TIMEOUT_MS } from "@/lib/constants";
export type SchedulingPath = {
  local: string;
  remote: string;
  interface: string;
  rate_bps: number;
  rtt_ms: number;
  in_flight_bytes: number;
  samples: number;
  age_ms: number;
  share: number;
  status: string;
};
export type SchedulingStatus = {
  state: string;
  decisions?: Record<string, number>;
  paths: SchedulingPath[];
  active: number;
  total: number;
};
export type Progress = {
 task_id?: string;
  phase: string;
  done: number;
  total: number;
  path: string;
  speed: number;
  eta?: number;
  scheduling?: SchedulingStatus;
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
export type RemoteDesktopHost = { configured: boolean; enabled: boolean; username: string; port: number };
export type RemoteDesktopState = {
  supported: boolean;
  initialized: boolean;
  version: string;
  error: string;
  host: RemoteDesktopHost;
};
export type RemoteDesktopSession = { id: string; endpoint: string; stream_url: string; token: string };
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
  transfer_result: TransferResult | null;
  acl_repair: ACLRepairState | null;
  file_transfer: { active: boolean; op: string; current: string; done: number; total: number; bytes: number; file_done: number; file_total: number; speed: number; remaining: number };
  resumes: { id: string; project: string; remote: string; direction: string; created: number; bytes: number; files: number }[];
  auto_sync: AutoSyncProfile[];
  parallel: number;
  backup_enabled: boolean;
  full_check: boolean;
  resume_enabled: boolean;
  code: string;
  fingerprint: string;
  port: number;
  logs: string[];
  version: string;
  update: UpdateState;
  ayakaleaf: AyakaleafState;
  netbird: NetBirdState;
};
export type NetworkProfile={enabled:boolean;mode?:'wifi'|'wired';ssid:string;url:string;username:string;service:string;user_selector:string;password_selector:string;submit_selector:string;allow_insecure?:boolean};
export type NetworkAuth=NetworkProfile&{has_password:boolean;result:{state:string;message:string;checked:number};schedule:string};
export type NetBirdPeer = { name: string; ip: string; connected: boolean; relayed: boolean };
export type NetBirdState = {
  management_url: string;
  device_name: string;
  has_identity: boolean;
  active: boolean;
  busy: boolean;
  management_connected: boolean;
  signal_connected: boolean;
  ip: string;
  status: string;
  error: string;
  peers: NetBirdPeer[];
  updated: number;
};
export type ActionResult = { path: string; op: string; state: "ok" | "failed" | "skipped" | "notrun"; message?: string };
export type ResultCounts = { ok: number; failed: number; skipped: number; not_run: number };
export type TransferResult = {
  id: string;
  name: string;
  direction: string;
  state: string;
  message: string;
  created: number;
  summary: Metrics;
  result_counts: ResultCounts;
};
export type FileRow = {
  path: string;
  op: string;
  status?: "new" | "overwrite" | "delete" | "";
  result?: "ok" | "failed" | "skipped" | "notrun" | "";
  error?: string;
  size: number;
  kind: "file" | "dir";
  count?: number;
  depth?: number;
};
export type FileStatusCounts = { new: number; overwrite: number; delete: number };
export type ACLCandidate = { project: string; name: string; path: string; kind: string; owner: string; owner_unhealthy: boolean; access_denied: boolean; reason: string };
export type ACLRepairState = {
  scanning: boolean;
  scanned: number;
  projects: number;
  total: number;
  candidates: ACLCandidate[];
  truncated: boolean;
  errors: string[];
  backup: string;
  done: boolean;
  last: { repaired: number; failed: number; cancelled?: number; errors?: string[] };
};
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

export type AssistantMode = "web" | "api";
export type AssistantConfig = {
  mode: AssistantMode;
  endpoint: string;
  model: string;
  root: string;
  max_steps: number;
  context_tokens: number;
  temperature: number;
  approval_mode: "ask" | "readonly" | "auto";
  allow_network: boolean;
  allow_dangerous: boolean;
  command_timeout: number;
  max_output: number;
  max_tokens: number;
  system_prompt: string;
  web_min_delay_seconds: number;
  web_max_delay_seconds: number;
  web_hourly_limit: number;
  web_daily_limit: number;
  web_auto_handoff_turns: number;
  web_file_upload: boolean;
  web_long_output_runes: number;
};
export type AssistantPublicConfig = AssistantConfig & { has_key: boolean; key_hint: string };
export type AssistantToolCall = { id: string; name: string; arguments: string };
export type AssistantMessage = {
  id: string;
  role: "user" | "assistant" | "tool" | "notice";
  content?: string;
  reasoning?: string;
  tool_calls?: AssistantToolCall[];
  tool_call_id?: string;
  name?: string;
  error?: boolean;
  created: number;
};
export type AssistantConversation = {
  id: string;
  workspace_id: string;
  title: string;
  created: number;
  updated: number;
  messages: AssistantMessage[];
  summary?: string;
  compacted?: number;
  last_context_used?: number;
  input_tokens?: number;
  output_tokens?: number;
};
export type AssistantSummary = { id: string; workspace_id: string; title: string; created: number; updated: number; message_count: number };
export type AssistantWorkspace = { id: string; name: string; path: string; created: number; updated: number };
export type AssistantApproval = {
  id: string;
  tool: string;
  risk: string;
  summary: string;
  arguments: string;
  reason: string;
  created: number;
};
export type AssistantRun = {
  running: boolean;
  phase: string;
  step: number;
  max_steps: number;
  error?: string;
  approval?: AssistantApproval;
};
export type AssistantUsage = {
  input_tokens: number;
  output_tokens: number;
  context_used: number;
  context_budget: number;
  message_count: number;
  compacted: number;
};
export type AssistantRoot = { name: string; path: string };
export type AssistantSkill = { name: string; description: string };
export type AssistantToolInfo = { name: string; description: string; risk: string };
export type AssistantWebStatus = {
  running: boolean;
  ready: boolean;
  login_required: boolean;
  browser?: string;
  url?: string;
  thread_id?: string;
  thread_title?: string;
  page_state?: string;
  blocked?: boolean;
  blocked_reason?: string;
  retry_after?: number;
  last_send_at?: number;
  next_send_at?: number;
  send_count_hour?: number;
  send_count_day?: number;
  message: string;
};
export type AssistantState = {
  revision: number;
  configured: boolean;
  config: AssistantPublicConfig;
  conversations: AssistantSummary[];
  active_id: string;
  workspaces: AssistantWorkspace[];
  active_workspace: string;
  run: AssistantRun;
  usage: AssistantUsage;
  roots: AssistantRoot[];
  skills: AssistantSkill[];
  tools: AssistantToolInfo[];
  web: AssistantWebStatus;
};
export type AssistantTestResult = { ok: boolean; model: string; latency_ms: number; reply?: string; web?: AssistantWebStatus };

export type AyakaleafBackup = { id: string };
export type AyakaleafState = {
  supported: boolean;
  checked: boolean;
  background_check_enabled: boolean;
  environment_ready: boolean;
  distro: string;
  distro_installed: boolean;
  docker_installed: boolean;
  docker_ready: boolean;
  toolkit_ready: boolean;
  installed: boolean;
  running: boolean;
  busy: boolean;
  operation: string;
  status: string;
  error: string;
  url: string;
  lan_urls: string[];
  lan_enabled: boolean;
  port: number;
  current_version: string;
  latest_version: string;
  update_available: boolean;
  release_url: string;
  release_notes: string;
  published_at: string;
  last_checked: number;
  backups: AyakaleafBackup[];
  logs: string[];
};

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
          PreviewChildren(id: string, parent: string, page: number): Promise<PreviewPage>;
          ResultChildren(id: string, parent: string, page: number): Promise<{ rows: FileRow[]; total: number; all: number; page: number }>;
          ResultFiles(id: string, page: number, search: string, status: string, kind: string): Promise<{ rows: FileRow[]; total: number; all: number; page: number }>;
          ReleasePreview(id: string): Promise<void>;
          OpenBrowser(): Promise<void>;
		  Terminal(host: string, c: TerminalCommand): Promise<TerminalReply>;
		  HostMetrics(host: string): Promise<HostMetrics>;
		  PingHost(host: string): Promise<number>;
          FileRoots(): Promise<FileRoot[]>;
          ShellFileIcon(name: string, isDir: boolean, size: number): Promise<string>;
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
          Pick(kind: string): Promise<string>;
          RemoteDesktopStatus(): Promise<RemoteDesktopState>;
          RemoteDesktopSetHostEnabled(enabled: boolean): Promise<void>;
          RemoteDesktopConnectPeer(peerID: string): Promise<RemoteDesktopSession>;
          RemoteDesktopDecideAuthorization(requestID: string, approved: boolean): Promise<void>;
          RemoteDesktopCloseSession(sessionID: string): Promise<void>;
          RemoteDesktopSendMouse(sessionID: string, event: Record<string, string>): Promise<void>;
          RemoteDesktopSendKey(sessionID: string, key: string, down: boolean, press: boolean, alt: boolean, ctrl: boolean, shift: boolean, command: boolean): Promise<void>;
          RemoteDesktopSendText(sessionID: string, value: string): Promise<void>;
          RemoteDesktopSetFocus(sessionID: string, focused: boolean): Promise<void>;
          AssistantState(): Promise<AssistantState>;
          AssistantConversation(id: string): Promise<AssistantConversation>;
          AssistantSend(text: string): Promise<AssistantState>;
          AssistantStop(): Promise<void>;
          AssistantApprove(id: string, allow: boolean, remember: boolean): Promise<void>;
          AssistantNew(): Promise<AssistantState>;
          AssistantWorkspaceCreate(name: string, path: string): Promise<AssistantState>;
          AssistantWorkspaceSelect(id: string): Promise<AssistantState>;
          AssistantSelect(id: string): Promise<AssistantState>;
          AssistantDelete(id: string): Promise<AssistantState>;
          AssistantSaveConfig(config: AssistantConfig, apiKey: string, clearKey: boolean): Promise<AssistantState>;
          AssistantTest(config: AssistantConfig, apiKey: string): Promise<AssistantTestResult>;
          AssistantWebOpen(): Promise<AssistantWebStatus>;
          AssistantWebStatus(): Promise<AssistantWebStatus>;
          AssistantWebInterrupt(): Promise<void>;
        };
      };
    };
    runtime?: {
      EventsOn(name: string, callback: (state: any) => void): () => void;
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
  const controller = new AbortController();
  const timeout = window.setTimeout(() => controller.abort(), API_REQUEST_TIMEOUT_MS);
  let response: Response;
  try {
    response = await fetch(path, {
      method: body ? "POST" : "GET",
      headers: { "X-LPS-Token": token, "Content-Type": "application/json" },
      body: body ? JSON.stringify(body) : undefined,
      signal: controller.signal,
    });
  } catch (err) {
    if (controller.signal.aborted) throw Error("操作超时，请检查对端连接");
    throw err;
  } finally {
    window.clearTimeout(timeout);
  }
  if (response.status === 204) return undefined as T;
  const text = await response.text();
  let data: { error?: string } = {};
  if (text) {
    try { data = JSON.parse(text); }
    catch { throw Error(response.ok ? "服务端返回了无效响应" : text.slice(0, 200) || "操作失败"); }
  }
  if (!response.ok) throw Error(data.error || "操作失败");
  return data as T;
}

export async function assistantState(): Promise<AssistantState> {
  if (window.go) return window.go.main.App.AssistantState();
  return request<AssistantState>("/api/assistant");
}

export async function assistantConversation(id: string): Promise<AssistantConversation> {
  if (window.go) return window.go.main.App.AssistantConversation(id);
  return request<AssistantConversation>("/api/assistant/conversation?id=" + encodeURIComponent(id));
}

export async function assistantSend(text: string): Promise<AssistantState> {
  if (window.go) return window.go.main.App.AssistantSend(text);
  return request<AssistantState>("/api/assistant/action", { action: "send", text });
}

export async function assistantStop(): Promise<void> {
  if (window.go) return window.go.main.App.AssistantStop();
  await request<{ ok: boolean }>("/api/assistant/action", { action: "stop" });
}

export async function assistantApprove(id: string, allow: boolean, remember: boolean): Promise<void> {
  if (window.go) return window.go.main.App.AssistantApprove(id, allow, remember);
  await request<{ ok: boolean }>("/api/assistant/action", { action: "approve", id, allow, remember });
}

export async function assistantNew(): Promise<AssistantState> {
  if (window.go) return window.go.main.App.AssistantNew();
  return request<AssistantState>("/api/assistant/action", { action: "new" });
}

export async function assistantWorkspaceCreate(name: string, path: string): Promise<AssistantState> {
  if (window.go) return window.go.main.App.AssistantWorkspaceCreate(name, path);
  return request<AssistantState>("/api/assistant/action", { action: "workspace-create", name, path });
}

export async function assistantWorkspaceSelect(id: string): Promise<AssistantState> {
  if (window.go) return window.go.main.App.AssistantWorkspaceSelect(id);
  return request<AssistantState>("/api/assistant/action", { action: "workspace-select", id });
}

export async function assistantSelect(id: string): Promise<AssistantState> {
  if (window.go) return window.go.main.App.AssistantSelect(id);
  return request<AssistantState>("/api/assistant/action", { action: "select", id });
}

export async function assistantDelete(id: string): Promise<AssistantState> {
  if (window.go) return window.go.main.App.AssistantDelete(id);
  return request<AssistantState>("/api/assistant/action", { action: "delete", id });
}

export async function assistantSaveConfig(config: AssistantConfig, apiKey: string, clearKey: boolean): Promise<AssistantState> {
  if (window.go) return window.go.main.App.AssistantSaveConfig(config, apiKey, clearKey);
  return request<AssistantState>("/api/assistant/action", { action: "save-config", config, api_key: apiKey, clear_key: clearKey });
}

export async function assistantTest(config: AssistantConfig, apiKey: string): Promise<AssistantTestResult> {
  if (window.go) return window.go.main.App.AssistantTest(config, apiKey);
  return request<AssistantTestResult>("/api/assistant/action", { action: "test", config, api_key: apiKey });
}

export async function assistantWebOpen(): Promise<AssistantWebStatus> {
  if (window.go) return window.go.main.App.AssistantWebOpen();
  return request<AssistantWebStatus>("/api/assistant/action", { action: "web-open" });
}

export async function assistantWebStatus(): Promise<AssistantWebStatus> {
  if (window.go) return window.go.main.App.AssistantWebStatus();
  return request<AssistantWebStatus>("/api/assistant/action", { action: "web-status" });
}

export async function assistantWebInterrupt(): Promise<void> {
  if (window.go) return window.go.main.App.AssistantWebInterrupt();
  await request<{ ok: boolean }>("/api/assistant/action", { action: "web-interrupt-delay" });
}

export async function session(): Promise<void> {
  if (window.go) return;
  await request<void>("/api/session");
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
export async function previewChildren(id: string, parent: string, page: number): Promise<PreviewPage> {
  if (window.go) return window.go.main.App.PreviewChildren(id, parent, page);
  const query = new URLSearchParams({ id, parent, page: String(page) });
  return request("/api/preview-children?" + query.toString());
}
export async function resultChildren(id: string, parent: string, page: number): Promise<{ rows: FileRow[]; total: number; all: number; page: number }> {
  if (window.go) return window.go.main.App.ResultChildren(id, parent, page);
  const query = new URLSearchParams({ id, parent, page: String(page) });
  return request("/api/result-children?" + query.toString());
}
export async function resultFiles(id: string, page: number, search: string, status: string, kind: string): Promise<{ rows: FileRow[]; total: number; all: number; page: number }> {
  if (window.go) return window.go.main.App.ResultFiles(id, page, search, status, kind);
  const query = new URLSearchParams({ id, page: String(page), search, status, kind });
  return request("/api/result-files?" + query.toString());
}
export async function releasePreview(id: string): Promise<void> {
  if (window.go) return window.go.main.App.ReleasePreview(id);
  await request("/api/preview-release?id=" + encodeURIComponent(id), {});
}
export function subscribe(callback: (s: State) => void): () => void {
  if (window.runtime) return window.runtime.EventsOn("state", callback);
  // 先用 X-LPS-Token 换取 HttpOnly cookie，再开 EventSource。
  // 静态页面不再无条件种 cookie，未认证的本机请求拿不到 SSE 凭证。
  let closed = false;
  let events: EventSource | undefined;
  request("/api/session").then(() => {
    if (closed) return;
    events = new EventSource("/api/events", { withCredentials: true });
    events.onmessage = (e) => callback(JSON.parse(e.data));
  }).catch(() => { /* 页面会通过普通请求显示连接错误 */ });
  return () => {
    closed = true;
    events?.close();
  };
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
