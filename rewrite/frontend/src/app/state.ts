import { useRef, useSyncExternalStore } from "react";
import * as api from "@/api";
import type { AyakaleafState, NetBirdState, State } from "@/api";
import { stabilizeSnapshot } from "@/lib/state";
import { recordTransferTelemetry } from "@/lib/transferTelemetry";
import { DEFAULT_PORT } from "@/lib/constants";

export type NoticeIntent = "info" | "success" | "warning" | "error";
type Notifier = (text: string, intent?: NoticeIntent) => void;

/** Defaults mirror the Go snapshot so every render has a complete shape. */
const EMPTY_AYAKALEAF: AyakaleafState = {
  supported: false, checked: false, background_check_enabled: false, environment_ready: false, distro: "", distro_installed: false, docker_installed: false, docker_ready: false,
  toolkit_ready: false, installed: false, running: false, busy: false, operation: "",
  status: "尚未检查运行环境", error: "", url: "", lan_urls: [], lan_enabled: false,
  port: 18080, current_version: "", latest_version: "", update_available: false,
  release_url: "", release_notes: "", published_at: "", last_checked: 0, backups: [], logs: [],
};

const EMPTY_NETBIRD: NetBirdState = {
  management_url: "", device_name: "", has_identity: false, active: false, busy: false,
  management_connected: false, signal_connected: false, ip: "", status: "未启动", error: "", peers: [], updated: 0,
};

const INITIAL: State = {
  sync_authorizations: [],
  terminal: { supported: false, requests: [], grants: [], sessions: [] },
  id: "",
  name: "GeneralStore",
  mappings: {},
  projects: [],
  devices: [],
  connections: [],
  peer: null,
  pairing: null,
  active_job: null,
  busy: false,
  receiving: false,
  message: "准备就绪",
  error: "",
  progress: { phase: "idle", done: 0, total: 0, path: "", speed: 0 },
  preview: null,
  jobs: [],
  backups: [],
  conflicts: [],
  retries: [],
  transfer_result: null,
  acl_repair: null,
  file_transfer: { active: false, op: "", current: "", done: 0, total: 0, bytes: 0, file_done: 0, file_total: 0, speed: 0, remaining: 0 },
  resumes: [],
  auto_sync: [],
  parallel: 32,
  backup_enabled: false,
  full_check: false,
  resume_enabled: false,
  code: "",
  fingerprint: "",
  port: DEFAULT_PORT,
  version: "",
  update: {
    current_version: "", latest_version: "", source: "", source_name: "",
    gitee_version: "", gitee_sequence: 0, gitee_available: false, downgrade: false,
    available: false, status: "正在准备", error: "", notes: "", progress: 0, total: 0,
    downloaded: false, can_install: false, has_key: false, last_checked: 0,
    preferences: { auto_check: true, auto_download: false },
  },
  update_notice: null,
  ayakaleaf: EMPTY_AYAKALEAF,
  netbird: EMPTY_NETBIRD,
};

let current: State = INITIAL;
const listeners = new Set<() => void>();
let notifier: Notifier | null = null;
let started = false;
let stopStream: (() => void) | null = null;
let pendingSnapshot: State | null = null;
let seenJobStates: Map<string, string> | null = null;
let previousError = "";

export function setNotifier(fn: Notifier | null): void {
  notifier = fn;
}

export function notify(text: string, intent: NoticeIntent = "info"): void {
  const clean = String(text || "").replace(/^Error: /, "");
  if (!clean) return;
  if (notifier) notifier(clean, intent);
  else console.info(clean);
}

/** Actions report failures through the same toast channel as state events. */
export async function runCommand(command: api.Command): Promise<boolean> {
  try {
    await api.action(command);
    return true;
  } catch (error) {
    notify(String(error), "error");
    return false;
  }
}

function emit(): void {
  for (const listener of listeners) listener();
}

const TOP_ARRAY_KEYS = [
  "projects",
  "devices",
  "jobs",
  "backups",
  "conflicts",
  "auto_sync",
  "connections",
  "retries",
  "resumes",
  "sync_authorizations",
] as const;

export function normalizeSnapshot(next: State): State {
  for (const key of TOP_ARRAY_KEYS) {
    if (!next[key]) (next as unknown as Record<string, unknown>)[key] = [];
  }
  if (!next.mappings) next.mappings = {};
  if (next.peer && !next.peer.projects) next.peer.projects = [];

  const term = next.terminal || INITIAL.terminal;
  next.terminal = {
    ...INITIAL.terminal,
    ...term,
    requests: term.requests || [],
    grants: term.grants || [],
    sessions: term.sessions || [],
  };

  const nb = next.netbird || EMPTY_NETBIRD;
  next.netbird = {
    ...EMPTY_NETBIRD,
    ...nb,
    peers: nb.peers || [],
  };

  const ak = next.ayakaleaf || EMPTY_AYAKALEAF;
  next.ayakaleaf = {
    ...EMPTY_AYAKALEAF,
    ...ak,
    lan_urls: ak.lan_urls || [],
    backups: ak.backups || [],
    logs: ak.logs || [],
  };

  if (next.progress?.scheduling && !next.progress.scheduling.paths) {
    next.progress.scheduling.paths = [];
  }
  for (const job of next.jobs) {
    if (job.progress?.scheduling && !job.progress.scheduling.paths) {
      job.progress.scheduling.paths = [];
    }
  }
  if (next.acl_repair) {
    if (!next.acl_repair.candidates) next.acl_repair.candidates = [];
    if (!next.acl_repair.errors) next.acl_repair.errors = [];
  }
  return next;
}

function applySnapshot(next: State): void {
  normalizeSnapshot(next);
  if (next.id) next.devices = next.devices.filter((device) => device.id !== next.id);
  stabilizeSnapshot(current, next);
  recordTransferTelemetry(next);

  const jobs = next.jobs;
  let terminalFailureNotified = false;
  if (seenJobStates === null) {
    seenJobStates = new Map(jobs.map((job) => [job.id, job.state]));
    previousError = next.error || "";
  } else {
    const nextStates = new Map<string, string>();
    for (const job of jobs) {
      const previous = seenJobStates.get(job.id);
      nextStates.set(job.id, job.state);
      if (!previous && !job.outgoing && job.state === "waiting" && !job.auto_approved) {
        notify("收到来自" + (job.requester || "对端设备") + "的审批申请：" + job.name, "warning");
        continue;
      }
      if (!previous || previous === job.state) continue;
      if (job.state === "approved") notify(job.outgoing ? "对方已批准：" + job.name : "已批准，开始传输：" + job.name, "success");
      else if (job.state === "complete") notify(job.message?.includes("未应用") ? "同步完成，但有文件未应用：" + job.name : "传输完成：" + job.name, "success");
      else if (job.state === "failed") { notify("传输失败：" + (job.message || job.name), "error"); terminalFailureNotified = true; }
      else if (job.state === "cancelled") notify("传输已取消：" + job.name, "warning");
    }
    seenJobStates = nextStates;
    const nextError = next.error || "";
    if (nextError && nextError !== previousError && !terminalFailureNotified) notify("操作未完成：" + nextError, "error");
    previousError = nextError;
  }

  current = next;
  emit();
}

function ingest(value: State): void {
  if (typeof document !== "undefined" && document.visibilityState === "hidden") {
    pendingSnapshot = value;
    return;
  }
  pendingSnapshot = null;
  applySnapshot(value);
}

function flushPending(): void {
  if (!pendingSnapshot) return;
  const value = pendingSnapshot;
  pendingSnapshot = null;
  applySnapshot(value);
}

/**
 * Starts the single Wails state subscription. Snapshots arriving while the
 * window is hidden are collapsed into the next visible tick.
 */
export function startAppState(): void {
  if (started) return;
  started = true;
  const onVisibility = () => { if (document.visibilityState === "visible") flushPending(); };
  document.addEventListener("visibilitychange", onVisibility);
  window.addEventListener("focus", onVisibility);
  api.state()
    .then((initial) => {
      ingest(initial);
      stopStream = api.subscribe(ingest);
      void api.action({ action: "confirm-update-startup" }).catch((error) => notify(String(error), "error"));
    })
    .catch((error) => notify(String(error), "error"));
}

export function stopAppState(): void {
  stopStream?.();
  stopStream = null;
  started = false;
}

function subscribe(listener: () => void): () => void {
  listeners.add(listener);
  return () => listeners.delete(listener);
}

function getSnapshot(): State {
  return current;
}

export function shallowEqual<T>(a: T, b: T): boolean {
  if (Object.is(a, b)) return true;
  if (typeof a !== "object" || a === null || typeof b !== "object" || b === null) return false;
  if (Array.isArray(a) || Array.isArray(b)) {
    if (!Array.isArray(a) || !Array.isArray(b) || a.length !== b.length) return false;
    for (let i = 0; i < a.length; i += 1) {
      if (!Object.is(a[i], b[i])) return false;
    }
    return true;
  }
  const keysA = Object.keys(a as Record<string, unknown>);
  const keysB = Object.keys(b as Record<string, unknown>);
  if (keysA.length !== keysB.length) return false;
  for (const key of keysA) {
    if (!Object.prototype.hasOwnProperty.call(b, key)) return false;
    if (!Object.is((a as Record<string, unknown>)[key], (b as Record<string, unknown>)[key])) return false;
  }
  return true;
}

export function useAppSelector<T>(
  selector: (state: State) => T,
  isEqual: (a: T, b: T) => boolean = Object.is,
): T {
  const cacheRef = useRef<{ initialized: boolean; value: T }>({
    initialized: false,
    value: undefined as unknown as T,
  });
  const getSelectedSnapshot = () => {
    const next = selector(current);
    if (cacheRef.current.initialized && isEqual(cacheRef.current.value, next)) {
      return cacheRef.current.value;
    }
    cacheRef.current.initialized = true;
    cacheRef.current.value = next;
    return next;
  };
  return useSyncExternalStore(subscribe, getSelectedSnapshot, getSelectedSnapshot);
}

export function useAppState(): State {
  return useSyncExternalStore(subscribe, getSnapshot, getSnapshot);
}

export function getAppState(): State {
  return current;
}
