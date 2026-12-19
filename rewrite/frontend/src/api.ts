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
  initiator?: "agent";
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
export type UpdateNotice = { message: string; time: number } | null;
export type AgentSendGrant = { peer_id: string; local_project_id: string };
export type AgentSyncGrant = AgentSendGrant & { remote_project_id: string; mirror?: boolean };
export type AgentLaunchConfig = { command: string; args: string[] };
export type AgentSettings = {
  enabled: boolean;
  local_projects?: string[];
  peers?: Record<string, string[]>;
  excludes?: string[];
  push_enabled?: boolean;
  push_grants?: AgentSyncGrant[];
  pull_enabled?: boolean;
  pull_grants?: AgentSyncGrant[];
  send_enabled?: boolean;
  send_grants?: AgentSendGrant[];
};
export type AgentConfirmation = {
  job_id: string;
  preview: Preview;
  peer_name: string;
  remote_name: string;
  expires_at: string;
  skipped: number;
  scope: string;
  direction: "push" | "pull";
  mirror: boolean;
  source_path?: string;
};
export type State = {
	sync_authorizations: {id:string;name:string;project:string}[];
	terminal: TerminalLocal;
  agent?: { settings: AgentSettings; running: boolean; error: string; confirmation?: AgentConfirmation | null; active?: boolean; launch?: AgentLaunchConfig | null };
  pairing: { id: string; address: string; name: string } | null;
  active_job: { id: string; paused_by: string; can_resume: boolean } | null;
  id: string;
  name: string;
  platform?: string;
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
  version: string;
  update: UpdateState;
  update_notice: UpdateNotice;
  netbird: NetBirdState;
};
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
export type FileListing = { path: string; parent: string; entries: FileEntry[]; truncated: boolean; read_only: boolean; next_offset?: number };
export type FolderCheckpoint = Record<string, { source: { size: number; modified: number }; target_modified?: number }>;
type FolderTransfer = {
  project: string;
  remote: string;
  local: string;
  upload: boolean;
  overwrite: boolean;
  move: boolean;
  completed: FolderCheckpoint;
};
type FolderTransferResult = { completed?: FolderCheckpoint; error?: string };
export type TextFile = { content: string; hash: string; size: number; modified: number };

export type Command = { action: string; [key: string]: unknown };
export type AssistantCapabilities = {
  thinking?: boolean;
  reasoningEfforts?: string[];
  defaultReasoningEffort?: string;
  imageInput?: boolean;
  anyFile?: boolean;
};

export type AssistantFile = { name: string; data: string };

export type AssistantToolTrace = {
  id: string;
  name: string;
  target?: string;
  status: "running" | "pending_approval" | "done" | "error" | string;
  summary?: string;
  input?: string;
  output?: string;
};

export type AssistantTodoItem = {
  id: string;
  content: string;
  status: "pending" | "in_progress" | "completed" | string;
};

export type AssistantMCPJob = {
  id: string;
  tool: string;
  state: string;
  summary: string;
  previewId?: string;
  expiresAt?: string;
};

export type AssistantView = {
	conversationId?: string;
	conversations?: { id: string; title: string; projectId?: string }[];
  signedIn: boolean;
  deepSeekModel?: string;
  models: { value: string; label: string; attr?: { capabilities?: AssistantCapabilities } }[];
  defaultModel: string;
  model: string;
  project: string;
  projectId: string;
  operation: "" | "login" | "install" | "send" | "model" | "mcp";
  status: string;
  error: string;
  storageError?: string;
  messages: { role: "user" | "assistant"; text: string; files?: string[]; tools?: AssistantToolTrace[] }[];
  approval: { id: string; tool: string; target: string; detail: string } | null;
  todos?: AssistantTodoItem[];
  projectProgress?: { running?: boolean; analysisOnly?: boolean; detail?: string };
  mcp?: {
    status?: "ready" | "disabled" | "unavailable";
    detail?: string;
    tools?: string[];
    jobs?: AssistantMCPJob[];
  };
  runtime: { node: boolean; installed: boolean; version: string };
};

export type AssistantCommand =
  | { action: "login"; account: string; password: string; proxy: string }
  | { action: "configure-deepseek"; apiKey: string }
  | { action: "open"; model: string; project: string }
  | { action: "switch-model"; model: string }
  | { action: "resume"; conversationId: string }
  | { action: "delete"; conversationId: string }
  | { action: "send"; text: string; thinking?: boolean; reasoningEffort?: string; files?: AssistantFile[]; analysisOnly?: boolean }
  | { action: "continue-project"; thinking?: boolean; reasoningEffort?: string; analysisOnly?: boolean }
  | { action: "approve"; approvalId: string; allow: boolean }
  | { action: "check-mcp"; jobId?: string }
  | { action: "cancel-mcp-job"; jobId: string }
  | { action: "logout" | "install" | "stop" };

export type PapilotStatus = {
  installed: boolean;
  running: boolean;
  version: string;
  previous_version: string;
  latest_version: string;
  update_available: boolean;
  url: string;
  operation: string;
  progress: string;
  error: string;
  data_dir: string;
  log_file: string;
};
declare global {
  interface Window {
    go: {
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
		  Terminal(host: string, c: TerminalCommand): Promise<TerminalReply>;
		  HostMetrics(host: string): Promise<HostMetrics>;
		  PingHost(host: string): Promise<number>;
          PapilotStatus(): Promise<PapilotStatus>;
          AssistantState(): Promise<AssistantView>;
          Assistant(command: AssistantCommand): Promise<void>;
          PapilotInstall(): Promise<void>;
          PapilotStart(): Promise<void>;
          PapilotStop(): Promise<void>;
          PapilotCheckUpdate(): Promise<void>;
          PapilotUpdate(): Promise<void>;
          PapilotReinstall(): Promise<void>;
          PapilotUninstall(purgeData: boolean): Promise<void>;
          FileRoots(): Promise<FileRoot[]>;
          ShellFileIcon(name: string, isDir: boolean, size: number): Promise<string>;
          LocalFiles(path: string): Promise<FileListing>;
          RemoteFiles(project: string, path: string): Promise<FileListing>;
          FilePage(project: string, path: string, offset: number): Promise<FileListing>;
          LocalMkdir(parent: string, name: string): Promise<string>;
          LocalRename(path: string, name: string): Promise<string>;
          LocalDelete(path: string): Promise<void>;
          RemoteFileOp(project: string, op: string, path: string, name: string): Promise<void>;
          UploadFile(project: string, remotePath: string, localPath: string, overwrite: boolean): Promise<number>;
          DownloadFile(project: string, remotePath: string, localPath: string, overwrite: boolean): Promise<number>;
          MoveFile(project: string, remotePath: string, localPath: string, upload: boolean, overwrite: boolean): Promise<void>;
          TransferFolder(request: FolderTransfer): Promise<FolderTransferResult>;
          ReadLocalText(path: string): Promise<TextFile>;
          WriteLocalText(path: string, content: string, hash: string): Promise<void>;
          ReadRemoteText(project: string, path: string): Promise<TextFile>;
          WriteRemoteText(project: string, path: string, content: string, hash: string): Promise<void>;
          LocalCopy(src: string, dst: string): Promise<void>;
          LocalMove(src: string, dst: string): Promise<void>;
          RemoteCopy(project: string, src: string, dst: string): Promise<void>;
          RemoteMove(project: string, src: string, dst: string): Promise<void>;
          RemoteTransfer(sourceProject: string, sourcePath: string, targetProject: string, targetPath: string, move: boolean): Promise<void>;
          CancelFileTransfer(): Promise<void>;
          Pick(kind: string): Promise<string>;
        };
      };
    };
    runtime: {
      EventsOn(name: string, callback: (state: any) => void): () => void;
      ClipboardGetText(): Promise<string>;
      ClipboardSetText(text: string): Promise<boolean>;
    };
  }
}
export async function readLocalClipboard(): Promise<string> {
  return window.runtime.ClipboardGetText();
}
export async function writeLocalClipboard(text: string): Promise<void> {
  if (!await window.runtime.ClipboardSetText(text)) throw new Error("无法写入本机剪贴板");
}
export async function state(): Promise<State> {
  return window.go.main.App.State();
}
export async function logs(): Promise<string[]> {
  return window.go.main.App.Logs();
}
export async function fileRoots(): Promise<FileRoot[]> {
  return window.go.main.App.FileRoots();
}
export async function localFiles(path: string, offset = 0): Promise<FileListing> {
  return offset ? window.go.main.App.FilePage("", path, offset) : window.go.main.App.LocalFiles(path);
}
export async function remoteFiles(project: string, path: string, offset = 0): Promise<FileListing> {
  return offset ? window.go.main.App.FilePage(project, path, offset) : window.go.main.App.RemoteFiles(project, path);
}
export async function localMkdir(parent: string, name: string): Promise<string> {
  return window.go.main.App.LocalMkdir(parent, name);
}
export async function localRename(path: string, name: string): Promise<string> {
  return window.go.main.App.LocalRename(path, name);
}
export async function localDelete(path: string): Promise<void> {
  return window.go.main.App.LocalDelete(path);
}
export async function remoteFileOp(project: string, op: string, path: string, name = ""): Promise<void> {
  return window.go.main.App.RemoteFileOp(project, op, path, name);
}
export async function uploadFile(project: string, remotePath: string, localPath: string, overwrite: boolean): Promise<number> {
  return window.go.main.App.UploadFile(project, remotePath, localPath, overwrite);
}
export async function downloadFile(project: string, remotePath: string, localPath: string, overwrite: boolean): Promise<number> {
  return window.go.main.App.DownloadFile(project, remotePath, localPath, overwrite);
}
export async function transferFolder(request: FolderTransfer): Promise<FolderTransferResult> {
  return window.go.main.App.TransferFolder(request);
}

export async function moveFile(project: string, remotePath: string, localPath: string, upload: boolean, overwrite: boolean) {
  return window.go.main.App.MoveFile(project, remotePath, localPath, upload, overwrite);
}
export async function readLocalText(path: string): Promise<TextFile> {
  return window.go.main.App.ReadLocalText(path);
}
export async function writeLocalText(path: string, content: string, hash: string): Promise<void> {
  return window.go.main.App.WriteLocalText(path, content, hash);
}
export async function readRemoteText(project: string, path: string): Promise<TextFile> {
  return window.go.main.App.ReadRemoteText(project, path);
}
export async function writeRemoteText(project: string, path: string, content: string, hash: string): Promise<void> {
  return window.go.main.App.WriteRemoteText(project, path, content, hash);
}
export async function localCopy(src: string, dst: string): Promise<void> {
  return window.go.main.App.LocalCopy(src, dst);
}
export async function localMove(src: string, dst: string): Promise<void> {
  return window.go.main.App.LocalMove(src, dst);
}
export async function remoteCopy(project: string, src: string, dst: string): Promise<void> {
  return window.go.main.App.RemoteCopy(project, src, dst);
}
export async function remoteMove(project: string, src: string, dst: string): Promise<void> {
  return window.go.main.App.RemoteMove(project, src, dst);
}
export async function remoteTransfer(sourceProject: string, sourcePath: string, targetProject: string, targetPath: string, move: boolean): Promise<void> {
  return window.go.main.App.RemoteTransfer(sourceProject, sourcePath, targetProject, targetPath, move);
}
export async function cancelFileTransfer(): Promise<void> {
  return window.go.main.App.CancelFileTransfer();
}
export async function action(c: Command): Promise<void> {
  return window.go.main.App.Action(c);
}
export async function files(
  id: string,
  page: number,
): Promise<{ rows: FileRow[]; total: number }> {
  return window.go.main.App.Files(id, page);
}
export async function previewFiles(
  id: string,
  page: number,
  search: string,
  status: string,
  kind: string,
  dir: string,
): Promise<PreviewPage> {
  return window.go.main.App.PreviewFiles(id, page, search, status, kind, dir);
}
export async function previewChildren(id: string, parent: string, page: number): Promise<PreviewPage> {
  return window.go.main.App.PreviewChildren(id, parent, page);
}
export async function resultChildren(id: string, parent: string, page: number): Promise<{ rows: FileRow[]; total: number; all: number; page: number }> {
  return window.go.main.App.ResultChildren(id, parent, page);
}
export async function resultFiles(id: string, page: number, search: string, status: string, kind: string): Promise<{ rows: FileRow[]; total: number; all: number; page: number }> {
  return window.go.main.App.ResultFiles(id, page, search, status, kind);
}
export async function releasePreview(id: string): Promise<void> {
  return window.go.main.App.ReleasePreview(id);
}
export function subscribe(callback: (s: State) => void): () => void {
  return window.runtime.EventsOn("state", callback);
}

export type TerminalSession = {
 id: string; name: string; project: string; dir?: string; shell: string;
 state: string; created: number; cols: number; rows: number; exit: number; persistent?: boolean;
};
export type TerminalPermission = {id: string; name: string; device: string; state: string; created: number};
export type TerminalLocal = {supported: boolean; persistent?: boolean; requests: TerminalPermission[]; grants: TerminalPermission[]; sessions: TerminalSession[]};
export type TerminalCommand = {op: string; id?: string; project?: string; dir?: string; shell?: string; name?: string; data?: string; offset?: number; cols?: number; rows?: number; snapshot?: boolean};
export type TerminalReply = {state?: string; id?: string; name?: string; sessions?: TerminalSession[]; data?: string; offset: number; reset?: boolean; cols?: number; rows?: number; exit: number};
export async function terminal(host: string, c: TerminalCommand): Promise<TerminalReply> {
 return window.go.main.App.Terminal(host, c);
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
  return window.go.main.App.HostMetrics(host);
}
export async function pingHost(host: string): Promise<number> {
  return window.go.main.App.PingHost(host);
}

export async function papilotStatus(): Promise<PapilotStatus> {
  return window.go.main.App.PapilotStatus();
}

export function assistantState(): Promise<AssistantView> {
  return window.go.main.App.AssistantState();
}

export function assistantCommand(command: AssistantCommand): Promise<void> {
  return window.go.main.App.Assistant(command);
}

export function onAssistantChanged(callback: () => void): () => void {
  return window.runtime.EventsOn("assistant:changed", callback);
}

export async function papilotInstall(): Promise<void> {
  return window.go.main.App.PapilotInstall();
}

export async function papilotStart(): Promise<void> {
  return window.go.main.App.PapilotStart();
}

export async function papilotStop(): Promise<void> {
  return window.go.main.App.PapilotStop();
}

export async function papilotCheckUpdate(): Promise<void> {
  return window.go.main.App.PapilotCheckUpdate();
}

export async function papilotUpdate(): Promise<void> {
  return window.go.main.App.PapilotUpdate();
}

export async function papilotReinstall(): Promise<void> {
  return window.go.main.App.PapilotReinstall();
}

export async function papilotUninstall(purgeData: boolean): Promise<void> {
  return window.go.main.App.PapilotUninstall(purgeData);
}
