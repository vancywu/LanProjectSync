import ContextMenu from "@/ui/ContextMenu";
import AppDialog from "@/ui/AppDialog";
import EmptyState from "@/ui/EmptyState";
import PromptDialog from "@/ui/PromptDialog";
import { Suspense, lazy, useEffect, useMemo, useRef, useState } from "react";
import type { DragEvent as ReactDragEvent, MouseEvent as ReactMouseEvent } from "react";
import {
  Badge, Button, Input, MenuDivider, MenuItem, MenuList, MessageBar, ProgressBar,
  Select, Spinner, Text, Tooltip, makeStyles, tokens,
} from "@/ui/fluent";
import {
  ArrowClockwise24Regular,
  ArrowDownload24Regular,
  ArrowUpload24Regular,
  ChevronDown16Regular,
  ChevronUp16Regular,
  ClipboardPaste24Regular,
  Copy24Regular,
  Delete24Regular,
  Dismiss24Regular,
  DocumentText24Regular,
  FolderAdd24Regular,
  FolderOpen24Regular,
  Pause24Regular,
  Play24Regular,
  PlugConnected24Regular,
  Rename24Regular,
  Save24Regular,
  Search24Regular,
} from "@fluentui/react-icons";
import * as api from "@/api";
import type { FileEntry, FileListing, FileRoot, FolderCheckpoint, Peer } from "@/api";
import { getAppState, runCommand, useAppState } from "@/app/state";
import { useShell } from "@/app/AppProvider";
import { fileQueue, useFileQueue } from "@/files/queue";
import type { DeviceView } from "@/lib/devices";
import { formatBytes } from "@/lib/format";
import { isTextFile, parentRemotePath, sortEntries } from "@/lib/explorer";
import FilePane from "@/files/FilePane";
import type { Crumb } from "@/files/FilePane";

const CodeEditor = lazy(() => import("@/files/CodeEditor"));

const useStyles = makeStyles({
  root: {
    display: "flex",
    flexDirection: "column",
    height: "100%",
    minHeight: 0,
    overflow: "hidden",
    backgroundColor: "transparent",
  },
  toolbar: {
    display: "flex",
    alignItems: "center",
    gap: "8px",
    flexWrap: "wrap",
    padding: "8px 14px",
    flexShrink: 0,
    borderBottom: "1px solid " + tokens.colorNeutralStroke2,
    backgroundColor: tokens.colorNeutralBackground1,
  },
  group: {
    display: "flex",
    alignItems: "center",
    gap: "6px",
    minWidth: 0,
    flexShrink: 0,
    padding: "3px 7px",
    borderRadius: "8px",
    backgroundColor: tokens.colorNeutralBackground2,
    border: "1px solid " + tokens.colorNeutralStroke3,
  },
  groupLabel: {
    color: tokens.colorNeutralForeground2,
    fontSize: tokens.fontSizeBase200,
    fontWeight: tokens.fontWeightSemibold,
    whiteSpace: "nowrap",
  },
  rootSelect: { width: "168px", minWidth: "136px" },
  deviceSelect: { width: "165px", minWidth: "136px" },
  projectSelect: { width: "160px", minWidth: "124px" },
  transferCluster: {
    display: "flex",
    alignItems: "center",
    gap: "6px",
    marginInline: "auto",
  },
  search: { width: "min(200px, 20vw)", minWidth: "136px" },
  panes: { flex: 1, display: "flex", gap: "10px", minHeight: 0, minWidth: 0, padding: "10px 14px", overflow: "hidden" },
  paneWrap: { flex: 1, minWidth: 0, minHeight: 0, display: "flex" },
  remoteEmpty: {
    flex: 1,
    minWidth: 0,
    minHeight: 0,
    display: "grid",
    placeItems: "center",
    border: "1px solid " + tokens.colorNeutralStroke2,
    borderRadius: "10px",
    backgroundColor: tokens.colorNeutralBackground1,
    boxShadow: "var(--gs-card-shadow, none)",
  },
  queue: {
    display: "flex",
    flexDirection: "column",
    gap: "6px",
    flexShrink: 0,
    padding: "6px 14px",
    borderTop: "1px solid " + tokens.colorNeutralStroke2,
    backgroundColor: tokens.colorNeutralBackground1,
  },
  queueExpanded: {
    maxHeight: "152px",
    minHeight: "76px",
    padding: "8px 14px",
  },
  queueHead: { display: "flex", alignItems: "center", gap: "8px", minHeight: "26px", flexShrink: 0 },
  queueTitle: { fontWeight: tokens.fontWeightSemibold, fontSize: tokens.fontSizeBase200 },
  queueMeta: { color: tokens.colorNeutralForeground3, fontSize: tokens.fontSizeBase200 },
  queueActions: { display: "flex", alignItems: "center", gap: "4px", marginInlineStart: "auto" },
  queueBody: { display: "grid", gap: "5px", minHeight: 0, overflowY: "auto", scrollbarGutter: "stable" },
  progressLine: { display: "grid", gap: "4px", padding: "2px 0 4px" },
  progressMeta: {
    display: "flex",
    alignItems: "center",
    gap: "8px",
    minWidth: 0,
    fontSize: tokens.fontSizeBase200,
    color: tokens.colorNeutralForeground2,
    fontVariantNumeric: "tabular-nums",
  },
  progressName: { minWidth: 0, flex: 1, overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" },
  task: {
    display: "flex",
    alignItems: "center",
    gap: "8px",
    minHeight: "28px",
    padding: "3px 8px",
    borderRadius: "7px",
    backgroundColor: tokens.colorNeutralBackground2,
    border: "1px solid " + tokens.colorNeutralStroke3,
  },
  taskName: { flex: 1, minWidth: 0, overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap", fontSize: tokens.fontSizeBase200 },
  taskError: { minWidth: 0, maxWidth: "38%", overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap", color: tokens.colorPaletteRedForeground1, fontSize: tokens.fontSizeBase200 },
  editor: { height: "58vh", minHeight: "300px" },
  editorMeta: { color: tokens.colorNeutralForeground3, fontSize: tokens.fontSizeBase200, fontVariantNumeric: "tabular-nums" },
  grow: { flex: 1 },
});

type Side = "local" | "remote";
type Clip = { side: Side; entries: FileEntry[]; mode: "copy" | "cut"; project?: string; hostId?: string };
type MenuState = { x: number; y: number; side: Side; entry: FileEntry | null } | null;
type Prompt = { side: Side; kind: "folder" | "rename"; path: string; name?: string; project?: string; hostId?: string } | null;
type EditorState = {
  request: number; open: boolean; side: Side; project: string; hostId: string; entry: FileEntry | null; content: string; hash: string; size: number;
  loading: boolean; saving: boolean; error: string;
};
type PathHistory = { items: string[]; index: number };
type DeviceOption = Pick<Peer, "id" | "name" | "address" | "connected" | "verified">;

const SAFE = (name: string) => !!name && name !== "." && name !== ".." && !/[\\/:*?"<>|]/.test(name) && !/[ .]$/.test(name);

function appendFilePage(current: FileListing | null, page: FileListing) {
  const entries = new Map((current?.entries ?? []).map((entry) => [entry.path, entry]));
  for (const entry of page.entries) entries.set(entry.path, entry);
  return { ...page, entries: [...entries.values()] };
}

function joinPath(side: Side, dir: string, name: string): string {
  if (!SAFE(name)) throw new Error("文件名无法安全保存：" + name);
  if (side === "remote") return dir ? dir + "/" + name : name;
  if (dir.startsWith("/")) return dir === "/" ? "/" + name : dir.replace(/\/+$/, "") + "/" + name;
  return dir.replace(/[\\/]+$/, "") + "\\" + name;
}

function localCrumbs(path: string): Crumb[] {
  if (path.startsWith("/")) {
    const parts = path.split("/").filter(Boolean);
    const crumbs: Crumb[] = [{ label: "/", path: "/" }];
    let current = "";
    for (const part of parts) {
      current += "/" + part;
      crumbs.push({ label: part, path: current });
    }
    return crumbs;
  }
  const normalized = (path || "").replace(/\//g, "\\").replace(/\\+$/, "");
  if (!normalized) return [];
  const crumbs: Crumb[] = [];
  let current = "";
  for (const part of normalized.split("\\").filter(Boolean)) {
    current = current ? current + "\\" + part : part + "\\";
    crumbs.push({ label: part, path: current });
  }
  return crumbs;
}

function remoteCrumbs(path: string): Crumb[] {
  const normalized = (path || "").replace(/^\/+|\/+$/g, "");
  if (!normalized || normalized === ".") return [];
  const crumbs: Crumb[] = [];
  let current = "";
  for (const part of normalized.split("/")) {
    current = current ? current + "/" + part : part;
    crumbs.push({ label: part, path: current });
  }
  return crumbs;
}

function durationText(seconds: number): string {
  if (seconds < 60) return seconds + " 秒";
  const minutes = Math.floor(seconds / 60);
  const rest = seconds % 60;
  if (minutes < 60) return rest ? minutes + " 分 " + rest + " 秒" : minutes + " 分";
  const hours = Math.floor(minutes / 60);
  const restMinutes = minutes % 60;
  return restMinutes ? hours + " 小时 " + restMinutes + " 分" : hours + " 小时";
}

interface Props {
  embedded?: boolean;
  device?: DeviceView;
  preferredRemoteProject?: string;
  connecting?: boolean;
  onConnect?: () => void;
  onOpenTerminal?: (hostKey: string, project: string, dir: string) => void;
}

export default function FilesPage({
  embedded = false, device, preferredRemoteProject, connecting: extConnecting = false, onConnect, onOpenTerminal,
}: Props) {
  const styles = useStyles();
  const state = useAppState();
  const isMac = state.platform === "darwin" || (typeof navigator !== "undefined" && /Mac/i.test(navigator.platform || navigator.userAgent));
  const queue = useFileQueue();
  const { notify, ask } = useShell();

  const [roots, setRoots] = useState<FileRoot[]>([]);
  const [localPath, setLocalPath] = useState("");
  const [localListing, setLocalListing] = useState<FileListing | null>(null);
  const [loadingLocal, setLoadingLocal] = useState(false);
  const [localError, setLocalError] = useState("");
  const [remotePath, setRemotePath] = useState("");
  const [remoteListing, setRemoteListing] = useState<FileListing | null>(null);
  const [loadingRemote, setLoadingRemote] = useState(false);
  const [remoteError, setRemoteError] = useState("");
  const [remoteProject, setRemoteProject] = useState("");
  const [selectedDevice, setSelectedDevice] = useState("");
  const [connecting, setConnecting] = useState(false);
  const [search, setSearch] = useState("");
  const [selection, setSelection] = useState<Record<Side, string[]>>({ local: [], remote: [] });
  const [history, setHistory] = useState<Record<Side, PathHistory>>({ local: { items: [], index: -1 }, remote: { items: [], index: -1 } });
  const [menu, setMenu] = useState<MenuState>(null);
  const [prompt, setPrompt] = useState<Prompt>(null);
  const [clip, setClip] = useState<Clip | null>(null);
  const [dropTarget, setDropTarget] = useState("");
  const [queueExpanded, setQueueExpanded] = useState(false);
  const [editor, setEditor] = useState<EditorState>({ request: 0, open: false, side: "local", project: "", hostId: "", entry: null, content: "", hash: "", size: 0, loading: false, saving: false, error: "" });

  const drag = useRef<{ side: Side; entries: FileEntry[]; project?: string; hostId?: string; copy: boolean } | null>(null);
  const last = useRef<Record<Side, string | null>>({ local: null, remote: null });
  const seqLocal = useRef(0);
  const seqRemote = useRef(0);
  const seqEditor = useRef(0);

  const peerReady = device ? device.activePeer && !!state.peer : !!state.peer;
  const routeRef = useRef({ localPath, remotePath, remoteProject, peerId: peerReady ? state.peer?.id || "" : "" });
  routeRef.current = { localPath, remotePath, remoteProject, peerId: peerReady ? state.peer?.id || "" : "" };

  const localEntries = useMemo(() => sortEntries(localListing), [localListing]);
  const remoteEntries = useMemo(() => sortEntries(remoteListing), [remoteListing]);
  const activeLocalRoot = useMemo(() => {
    if (localPath.startsWith("/")) {
      const normalizedLocalPath = localPath.replace(/\/+$/, "") || "/";
      return (
        roots
          .filter((root) => {
            if (!root.path.startsWith("/")) return false;
            const rootPath = root.path.replace(/\/+$/, "") || "/";
            return normalizedLocalPath === rootPath || (rootPath === "/" ? normalizedLocalPath.startsWith("/") : normalizedLocalPath.startsWith(rootPath + "/"));
          })
          .sort((left, right) => right.path.length - left.path.length)[0] || roots[0]
      );
    }
    const normalizedLocalPath = localPath.replace(/\//g, "\\").replace(/\\+$/, "").toLocaleLowerCase();
    return (
      roots
        .filter((root) => {
          const rootPath = root.path.replace(/\//g, "\\").replace(/\\+$/, "").toLocaleLowerCase();
          return normalizedLocalPath === rootPath || normalizedLocalPath.startsWith(rootPath + "\\");
        })
        .sort((left, right) => right.path.length - left.path.length)[0] || roots[0]
    );
  }, [roots, localPath]);
  const localWritable = activeLocalRoot?.writable ?? true;
  const peerProjects = peerReady ? (state.peer?.projects ?? []) : [];
  const activeRemoteProject = useMemo(
    () => peerProjects.find((project) => project.id === remoteProject),
    [peerProjects, remoteProject],
  );
  const remoteWritable = peerReady && !!activeRemoteProject?.file_write && !!remoteListing && !remoteListing.read_only;
  const remoteReady = peerReady && !!activeRemoteProject;
  const deviceOptions = useMemo<DeviceOption[]>(() => {
    const list: DeviceOption[] = state.devices.map(({ id, name, address, connected, verified }) => ({ id, name, address, connected, verified }));
    if (state.peer && !list.some((item) => item.id === state.peer?.id)) {
      list.unshift({ id: state.peer.id, name: state.peer.name, address: "", connected: true, verified: true });
    }
    return list;
  }, [state.devices, state.peer]);

  useEffect(() => {
    void api.fileRoots().then((list) => {
      setRoots(list);
      const preferred = list.find((root) => root.kind === "project") || list[0];
      if (preferred) void loadLocal(preferred.path);
    }).catch((error) => setLocalError(String(error)));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  useEffect(() => {
    seqRemote.current += 1;
    setLoadingRemote(false);
    setMenu(null);
    setRemoteListing(null);
    setRemotePath("");
    setRemoteError("");
    resetSelection("remote");
    setHistory((current) => ({ ...current, remote: { items: [], index: -1 } }));
    setEditor((current) => current.side === "remote" ? { ...current, open: false } : current);
    setPrompt((current) => current?.side === "remote" ? null : current);
    if (!peerReady || !state.peer) {
      setRemoteProject("");
      return;
    }
    setSelectedDevice(state.peer.id);
    const chosen = (preferredRemoteProject && state.peer.projects.some((p) => p.id === preferredRemoteProject))
      ? preferredRemoteProject
      : (state.peer.projects[0]?.id || "");
    setRemoteProject(chosen);
    if (chosen) void loadRemote(chosen, "");
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [peerReady, state.peer?.id, preferredRemoteProject]);

  function pushHistory(side: Side, path: string) {
    setHistory((current) => {
      const entry = current[side];
      const items = entry.items.slice(0, entry.index + 1);
      if (items[items.length - 1] !== path) items.push(path);
      return { ...current, [side]: { items, index: items.length - 1 } };
    });
  }

  function resetSelection(side: Side) {
    setSelection((current) => ({ ...current, [side]: [] }));
    last.current[side] = null;
  }

  function keepListedSelection(side: Side, entries: FileEntry[]) {
    const paths = new Set(entries.map((entry) => entry.path));
    setSelection((current) => ({ ...current, [side]: current[side].filter((path) => paths.has(path)) }));
    const lastPath = last.current[side];
    if (lastPath && !paths.has(lastPath)) last.current[side] = null;
  }

  async function loadLocal(path: string, record = true, offset = 0) {
    const seq = ++seqLocal.current;
    const changedPath = path !== localPath;
    setLoadingLocal(true);
    setLocalError("");
    setLocalPath(path);
    if (changedPath) { setLocalListing(null); resetSelection("local"); }
    try {
      const listing = await api.localFiles(path, offset);
      if (seq !== seqLocal.current) return;
      setLocalListing((current) => offset ? appendFilePage(current, listing) : listing);
      setLocalPath(listing.path);
      setLocalError("");
      if (!offset) keepListedSelection("local", listing.entries);
      if (record) pushHistory("local", listing.path);
    } catch (error) {
      if (seq === seqLocal.current) {
        if (changedPath) setLocalListing(null);
        setLocalError(String(error));
      }
    } finally {
      if (seq === seqLocal.current) setLoadingLocal(false);
    }
  }

  async function loadRemote(project: string, path: string, record = true, offset = 0) {
    if (!project) { setRemoteListing(null); return; }
    const seq = ++seqRemote.current;
    const changedPath = path !== remotePath || project !== remoteProject;
    setLoadingRemote(true);
    setRemoteError("");
    setRemotePath(path);
    if (changedPath) { setRemoteListing(null); resetSelection("remote"); }
    try {
      const listing = await api.remoteFiles(project, path, offset);
      if (seq !== seqRemote.current) return;
      setRemoteListing((current) => offset ? appendFilePage(current, listing) : listing);
      setRemotePath(listing.path);
      setRemoteError("");
      if (!offset) keepListedSelection("remote", listing.entries);
      if (record) pushHistory("remote", listing.path);
    } catch (error) {
      if (seq === seqRemote.current) {
        if (changedPath) setRemoteListing(null);
        setRemoteError(String(error));
      }
    } finally {
      if (seq === seqRemote.current) setLoadingRemote(false);
    }
  }

  function navigate(side: Side, path: string, record = true) {
    if (side === "local") void loadLocal(path, record);
    else void loadRemote(remoteProject, path, record);
  }

  function moveHistory(side: Side, direction: -1 | 1) {
    const current = history[side];
    const index = current.index + direction;
    const path = current.items[index];
    if (path === undefined) return;
    setHistory((value) => ({ ...value, [side]: { ...value[side], index } }));
    navigate(side, path, false);
  }

  function selectEntry(side: Side, entry: FileEntry, event: ReactMouseEvent, visiblePaths: string[]) {
    const chosen = entry.path;
    const previous = last.current[side];
    setSelection((current) => {
      const selected = current[side];
      let next: string[];
      if (event.shiftKey && previous) {
        const start = visiblePaths.indexOf(previous);
        const end = visiblePaths.indexOf(chosen);
        next = start >= 0 && end >= 0 ? visiblePaths.slice(Math.min(start, end), Math.max(start, end) + 1) : [chosen];
      } else if (event.ctrlKey || event.metaKey) {
        next = selected.includes(chosen) ? selected.filter((path) => path !== chosen) : [...selected, chosen];
      } else next = [chosen];
      return { ...current, [side]: next };
    });
    last.current[side] = chosen;
  }

  function selectPaths(side: Side, paths: string[], additive: boolean) {
    setSelection((current) => ({ ...current, [side]: additive ? [...new Set([...current[side], ...paths])] : paths }));
  }

  function selectedEntries(side: Side): FileEntry[] {
    const entries = side === "local" ? localEntries : remoteEntries;
    const chosen = new Set(selection[side]);
    return entries.filter((entry) => chosen.has(entry.path));
  }

  async function openEntry(entry: FileEntry, side: Side) {
    if (entry.dir) { navigate(side, entry.path); return; }
    if (!isTextFile(entry)) { notify("不支持预览该文件类型，请下载后打开"); return; }
    if (entry.size > 2 * 1024 * 1024) { notify("文本文件超过 2 MiB，请下载后编辑"); return; }
    const project = side === "remote" ? remoteProject : "";
    const hostId = side === "remote" ? routeRef.current.peerId : "";
    const request = ++seqEditor.current;
    setEditor({ request, open: true, side, project, hostId, entry, content: "", hash: "", size: entry.size, loading: true, saving: false, error: "" });
    try {
      const file = side === "local" ? await api.readLocalText(entry.path) : await api.readRemoteText(project, entry.path);
      setEditor((current) => current.open && current.request === request
        ? { ...current, content: file.content, hash: file.hash, size: file.size, loading: false } : current);
    } catch (error) {
      setEditor((current) => current.open && current.request === request ? { ...current, loading: false, error: String(error) } : current);
    }
  }

  const editorWritable = !!editor.hash && (editor.side === "local" || (editor.hostId === routeRef.current.peerId && remoteWritable));

  async function saveEditor() {
    const current = editor;
    if (!current.open || !current.entry || !editorWritable || current.loading || current.saving) return;
    if (current.side === "remote" && getAppState().peer?.id !== current.hostId) return;
    setEditor({ ...current, saving: true, error: "" });
    try {
      if (current.side === "local") await api.writeLocalText(current.entry.path, current.content, current.hash);
      else await api.writeRemoteText(current.project, current.entry.path, current.content, current.hash);
      notify("已保存 " + current.entry.name, "success");
      setEditor((latest) => latest.request === current.request ? { ...latest, saving: false, open: false } : latest);
      const route = routeRef.current;
      if (current.side === "local" && localPath === route.localPath) void loadLocal(route.localPath, false);
      else if (current.side === "remote" && current.hostId === route.peerId && current.project === route.remoteProject && remotePath === route.remotePath) {
        void loadRemote(current.project, route.remotePath, false);
      }
    } catch (error) {
      setEditor((latest) => latest.request === current.request ? { ...latest, saving: false, error: String(error) } : latest);
    }
  }

  function canWrite(side: Side) { return side === "local" ? localWritable : remoteWritable; }

  function changeSearch(value: string) {
    setSearch(value);
    setSelection({ local: [], remote: [] });
    last.current = { local: null, remote: null };
  }

  async function submitPrompt(value: string) {
    const current = prompt;
    setPrompt(null);
    if (!current) return;
    const side = current.side;
    const project = current.project || "";
    if (side === "remote" && getAppState().peer?.id !== current.hostId) {
      notify("设备已切换，请在目标设备重新发起操作", "error");
      return;
    }
    try {
      if (current.kind === "rename") {
        if (side === "local") await api.localRename(current.path, value);
        else await api.remoteFileOp(project, "rename", current.path, value);
      } else {
        const base = current.path;
        if (side === "local") await api.localMkdir(base, value);
        else await api.remoteFileOp(project, "mkdir", base ? base + "/" + value : value);
      }
      const route = routeRef.current;
      if (side === "local" && route.localPath === localPath) void loadLocal(route.localPath, false);
      else if (side === "remote" && current.hostId === route.peerId && project === route.remoteProject && remotePath === route.remotePath) {
        void loadRemote(project, route.remotePath, false);
      }
    } catch (error) {
      notify(String(error).includes("Access is denied") ? "操作失败：文件被占用或没有权限" : String(error), "error");
    }
  }

  function startRename(side: Side, entry: FileEntry) {
    if (!canWrite(side)) { notify("该共享目录为只读"); return; }
    setMenu(null);
    setPrompt({ side, kind: "rename", path: entry.path, name: entry.name, project: side === "remote" ? remoteProject : undefined, hostId: side === "remote" ? routeRef.current.peerId : undefined });
  }

  function createFolder(side: Side) {
    if (!canWrite(side)) { notify("该共享目录为只读"); return; }
    setMenu(null);
    setPrompt({ side, kind: "folder", path: side === "local" ? localPath : remotePath, project: side === "remote" ? remoteProject : undefined, hostId: side === "remote" ? routeRef.current.peerId : undefined });
  }

  function deleteSelected(side: Side) {
    const entries = selectedEntries(side);
    if (!entries.length) return;
    if (!canWrite(side)) { notify("该共享目录为只读"); return; }
    const project = remoteProject;
    const hostId = routeRef.current.peerId;
    const message = side === "local" ? `将 ${entries.length} 项移到${isMac ? "废纸篓" : "回收站"}？` : "永久删除对端的 " + entries.length + " 项？此操作不可撤销";
    ask("删除", message, () => {
      void (async () => {
        try {
          for (const entry of entries) {
            if (side === "local") await api.localDelete(entry.path);
            else {
              if (getAppState().peer?.id !== hostId) throw new Error("设备已切换，请在原设备重新选择文件");
              await api.remoteFileOp(project, "delete", entry.path);
            }
          }
          const route = routeRef.current;
          if (side === "local" && localPath === route.localPath) void loadLocal(route.localPath, false);
          else if (side === "remote" && hostId === route.peerId && project === route.remoteProject && remotePath === route.remotePath) {
            void loadRemote(project, route.remotePath, false);
          }
          notify("已删除 " + entries.length + " 项", "success");
        } catch (error) { notify(String(error), "error"); }
      })();
    });
  }

  function copySelection(side: Side, mode: "copy" | "cut") {
    const entries = selectedEntries(side);
    if (!entries.length) return;
    setClip({ side, entries, mode, project: side === "remote" ? remoteProject : undefined, hostId: side === "remote" ? state.peer?.id : undefined });
    setMenu(null);
    notify("已" + (mode === "cut" ? "剪切" : "复制") + " " + entries.length + " 项", "success");
  }

  async function runTransferEntry(
    sourceSide: Side, mode: "copy" | "cut", entry: FileEntry, targetSide: Side, targetDir: string,
    targetProject: string, sourceProject: string, overwrite: boolean,
  ) {
    const destination = joinPath(targetSide, targetDir, entry.name);
    if (sourceSide === targetSide) {
      if (targetSide === "local") {
        if (mode === "cut") await api.localMove(entry.path, destination);
        else await api.localCopy(entry.path, destination);
      } else if (sourceProject && sourceProject !== targetProject) {
        await api.remoteTransfer(sourceProject, entry.path, targetProject, destination, mode === "cut");
      } else if (mode === "cut") await api.remoteMove(targetProject, entry.path, destination);
      else await api.remoteCopy(targetProject, entry.path, destination);
    } else if (sourceSide === "local") {
      if (mode === "cut") await api.moveFile(targetProject, destination, entry.path, true, overwrite);
      else await api.uploadFile(targetProject, destination, entry.path, overwrite);
    } else {
      const remoteSource = sourceProject || targetProject;
      if (mode === "cut") await api.moveFile(remoteSource, entry.path, destination, false, overwrite);
      else await api.downloadFile(remoteSource, entry.path, destination, overwrite);
    }
  }

  function refreshAfterTransfer(sourceSide: Side, mode: "copy" | "cut", sourceProject: string, sourcePath: string, targetSide: Side, targetProject: string, targetPath: string, peerId: string) {
    const route = routeRef.current;
    if ((sourceSide === "local" && (mode === "cut" || targetSide === "local") && route.localPath === sourcePath) || (targetSide === "local" && route.localPath === targetPath)) {
      void loadLocal(route.localPath, false);
    }
    if (route.peerId === peerId && ((sourceSide === "remote" && (mode === "cut" || targetSide === "remote") && sourceProject === route.remoteProject && route.remotePath === sourcePath)
      || (targetSide === "remote" && targetProject === route.remoteProject && route.remotePath === targetPath))) {
      void loadRemote(route.remoteProject, route.remotePath, false);
    }
  }

  function enqueueTransfers(
    sourceSide: Side, mode: "copy" | "cut", entries: FileEntry[], targetSide: Side, targetDir: string,
    targetProject: string, sourceProject: string, overwrite: boolean,
  ) {
    const sourcePath = sourceSide === "local" ? localPath : remotePath;
    const peerId = state.peer?.id || "";
    const usesRemote = sourceSide === "remote" || targetSide === "remote";
    for (const entry of entries) {
      const verb = sourceSide !== targetSide ? (sourceSide === "local" ? "上传" : "下载") : mode === "cut" ? "移动" : "复制";
      const folder = entry.dir && sourceSide !== targetSide;
      let completed: FolderCheckpoint = {};
      let folderError = "";
      let allowOverwrite = overwrite;
      fileQueue.enqueue(verb + " · " + entry.name, async () => {
        if (usesRemote && getAppState().peer?.id !== peerId) throw new Error("当前连接的设备已更换，请切回原设备后重试");
        if (folder) {
          const upload = sourceSide === "local";
          const result = await api.transferFolder({
            project: upload ? targetProject : sourceProject || targetProject,
            remote: upload ? targetDir : entry.path,
            local: upload ? entry.path : targetDir,
            upload, overwrite: allowOverwrite, move: mode === "cut", completed,
          });
          completed = result.completed ?? {};
          folderError = result.error || "";
          if (folderError) throw new Error(folderError);
        } else {
          await runTransferEntry(sourceSide, mode, entry, targetSide, targetDir, targetProject, sourceProject, overwrite);
        }
        refreshAfterTransfer(sourceSide, mode, sourceProject, sourcePath, targetSide, targetProject, targetDir, peerId);
      }, folder ? (resume) => {
        if (allowOverwrite || (!folderError.includes("文件已存在") && !(mode === "cut" && Object.keys(completed).length > 0))) {
          resume();
          return;
        }
        ask("重试并替换同名文件", "目标已有同名文件。确认后继续重试此目录，允许替换同名目标。", () => {
          allowOverwrite = true;
          resume();
        });
      } : undefined);
    }
    notify("已加入 " + entries.length + " 项文件任务", "success");
  }

  async function transferItems(sourceSide: Side, mode: "copy" | "cut", entries: FileEntry[], targetSide: Side, targetDir: string, sourceProject = "") {
    if (!entries.length) return;
    const targetProject = remoteProject;
    if (targetSide === "remote" && !targetProject) { notify("请先连接设备并选择共享项目"); return; }
    if (targetSide === "remote" && !remoteWritable) { notify("该共享项目为只读"); return; }

    if (sourceSide !== targetSide) {
      const key = (name: string) => name.toLowerCase();
      const selectedNames = new Set<string>();
      for (const entry of entries) {
        const name = key(entry.name);
        if (selectedNames.has(name)) {
          notify("所选项目存在大小写名称冲突：" + entry.name, "error");
          return;
        }
        selectedNames.add(name);
      }
      try {
        let targetListing = targetSide === "local"
          ? targetDir === localPath && localListing ? localListing : await api.localFiles(targetDir)
          : targetProject === remoteProject && targetDir === remotePath && remoteListing ? remoteListing : await api.remoteFiles(targetProject, targetDir);
        if (targetSide === "remote" && targetListing.read_only) { notify("目标目录为只读"); return; }
        const names = new Set(targetListing.entries.map((entry) => key(entry.name)));
        while (targetListing.next_offset && !entries.some((entry) => names.has(key(entry.name)))) {
          targetListing = targetSide === "local"
            ? await api.localFiles(targetDir, targetListing.next_offset)
            : await api.remoteFiles(targetProject, targetDir, targetListing.next_offset);
          targetListing.entries.forEach((entry) => names.add(key(entry.name)));
        }
        const conflicts = entries.filter((entry) => names.has(key(entry.name)));
        if (conflicts.length || targetListing.truncated) {
          const detail = conflicts.length
            ? conflicts.slice(0, 5).map((entry) => entry.name).join("、") + (conflicts.length > 5 ? " 等" : "")
            : "目标目录包含较多项目，列表无法确认是否存在同名文件";
          ask("替换同名文件", detail + "。继续后会替换这些目标文件。", () => enqueueTransfers(sourceSide, mode, entries, targetSide, targetDir, targetProject, sourceProject, true));
          return;
        }
      } catch (error) {
        notify("无法读取目标目录：" + String(error), "error");
        return;
      }
    }
    enqueueTransfers(sourceSide, mode, entries, targetSide, targetDir, targetProject, sourceProject, false);
  }

  function pasteClipboard(side: Side) {
    const current = clip;
    setMenu(null);
    if (!current || !current.entries.length) return;
    if (current.side === "remote" && current.hostId !== state.peer?.id) { notify("来源设备已切换，请重新复制"); return; }
    const targetDir = side === "local" ? localPath : remotePath;
    const submit = () => {
      void transferItems(current.side, current.mode, current.entries, side, targetDir, current.project);
      if (current.mode === "cut") setClip(null);
    };
    if (current.mode === "cut") ask("移动文件", "移动 " + current.entries.length + " 项到当前目录？", submit);
    else submit();
  }

  function uploadSelection() {
    const entries = selectedEntries("local");
    if (!entries.length) { notify("先在本机面板选择要上传的文件"); return; }
    void transferItems("local", "copy", entries, "remote", remotePath);
  }

  function downloadSelection() {
    const entries = selectedEntries("remote");
    if (!entries.length) { notify("先在对端面板选择要下载的文件"); return; }
    void transferItems("remote", "copy", entries, "local", localPath, remoteProject);
  }

  function startDrag(side: Side, entry: FileEntry, event: ReactDragEvent) {
    let entries = selectedEntries(side);
    if (!entries.some((item) => item.path === entry.path)) entries = [entry];
    drag.current = { side, entries, project: side === "remote" ? remoteProject : undefined, hostId: side === "remote" ? state.peer?.id : undefined, copy: isMac ? event.altKey : event.ctrlKey };
    event.dataTransfer.effectAllowed = "copyMove";
    event.dataTransfer.setData("text/plain", entry.name);
  }

  function dropOn(side: Side, entry: FileEntry | null) {
    const current = drag.current;
    setDropTarget("");
    if (!current) return;
    if (current.side === "remote" && current.hostId !== state.peer?.id) { drag.current = null; notify("来源设备已切换，请重新选择文件"); return; }
    if (entry && !entry.dir) { notify("请拖到文件夹或空白处"); return; }
    const targetDir = entry ? entry.path : side === "local" ? localPath : remotePath;
    const mode = current.side === side ? (current.copy ? "copy" : "cut") : "copy";
    drag.current = null;
    const submit = () => { void transferItems(current.side, mode, current.entries, side, targetDir, current.project); };
    if (mode === "cut" && current.side === side) ask("移动文件", "移动 " + current.entries.length + " 项到所选目录？", submit);
    else submit();
  }

  function contextItems() {
    const current = menu;
    if (!current) return null;
    const side = current.side;
    const entry = current.entry;
    const entries = entry ? (selection[side].includes(entry.path) ? selectedEntries(side) : [entry]) : [];
    const writable = canWrite(side);
    return (
      <MenuList>
        {entry ? <MenuItem onClick={() => { setMenu(null); void openEntry(entry, side); }}>{entry.dir ? "打开文件夹" : "编辑文本"}</MenuItem> : null}
        {entry ? <MenuDivider /> : null}
        {side === "local" ? <MenuItem icon={<ArrowUpload24Regular />} disabled={!remoteReady || !remoteWritable || !entries.length} onClick={() => { setMenu(null); void transferItems("local", "copy", entries, "remote", remotePath); }}>上传到对端</MenuItem> : null}
        {side === "remote" ? <MenuItem icon={<ArrowDownload24Regular />} disabled={!entries.length} onClick={() => { setMenu(null); void transferItems("remote", "copy", entries, "local", localPath, remoteProject); }}>下载到本机</MenuItem> : null}
        {entry ? <MenuItem icon={<Copy24Regular />} onClick={() => copySelection(side, "copy")}>复制</MenuItem> : null}
        {entry ? <MenuItem onClick={() => copySelection(side, "cut")}>剪切</MenuItem> : null}
        <MenuItem icon={<ClipboardPaste24Regular />} disabled={!clip || !writable} onClick={() => pasteClipboard(side)}>粘贴</MenuItem>
        <MenuDivider />
        <MenuItem icon={<FolderAdd24Regular />} disabled={!writable} onClick={() => createFolder(side)}>新建文件夹</MenuItem>
        {entry ? <MenuItem icon={<Rename24Regular />} disabled={!writable} onClick={() => startRename(side, entry)}>重命名</MenuItem> : null}
        {entry ? <MenuItem icon={<Delete24Regular />} disabled={!writable} onClick={() => { setMenu(null); deleteSelected(side); }}>删除</MenuItem> : null}
        {entry && side === "remote" && onOpenTerminal ? <MenuItem icon={<DocumentText24Regular />} onClick={() => { setMenu(null); onOpenTerminal(state.peer?.id || selectedDevice, remoteProject, entry.dir ? entry.path : parentRemotePath(entry.path)); }}>在终端中打开</MenuItem> : null}
        <MenuDivider />
        <MenuItem icon={<ArrowClockwise24Regular />} onClick={() => { setMenu(null); if (side === "local") void loadLocal(localPath, false); else void loadRemote(remoteProject, remotePath, false); }}>刷新</MenuItem>
      </MenuList>
    );
  }

  async function connectSelectedDevice() {
    const chosen = deviceOptions.find((item) => item.id === selectedDevice);
    if (!chosen?.address || chosen.id === state.peer?.id) return;
    setConnecting(true);
    try { await runCommand({ action: "connect", address: chosen.address }); }
    finally { setConnecting(false); }
  }

  const localCanBack = history.local.index > 0;
  const localCanForward = history.local.index < history.local.items.length - 1;
  const remoteCanBack = history.remote.index > 0;
  const remoteCanForward = history.remote.index < history.remote.items.length - 1;
  const localSelectedCount = selectedEntries("local").length;
  const remoteSelectedCount = selectedEntries("remote").length;
  const activeTask = queue.tasks.find((task) => task.status === "running");
  const activeQueueCount = queue.tasks.filter((task) => task.status === "running" || task.status === "pending").length;
  const queueBusy = activeQueueCount > 0;
  const currentProgress = state.file_transfer;
  const currentFileProgress = currentProgress.file_total > 0 ? currentProgress.file_done / currentProgress.file_total : 0;
  const progress = currentProgress.total > 0
    ? Math.min(1, (currentProgress.done + currentFileProgress) / currentProgress.total)
    : currentProgress.file_total > 0 ? Math.min(1, currentFileProgress) : undefined;
  const queueTasks = queue.tasks.filter((task) => task.status !== "done").slice(-6).reverse();
  const hasFailed = queueTasks.some((t) => t.status === "failed");
  const showQueueBody = queueExpanded || currentProgress.active || activeQueueCount > 0 || hasFailed;
  const effectiveConnecting = connecting || extConnecting;

  return (
    <div className={styles.root}>
      <div className={styles.toolbar}>
        <div className={styles.group}>
          <span className={styles.groupLabel}>本机</span>
          <Select size="small" className={styles.rootSelect} value={activeLocalRoot?.path || ""} onChange={(event) => navigate("local", event.target.value)} aria-label="本机目录">
            {roots.map((root) => <option key={root.id} value={root.path}>{root.kind === "project" ? "项目 · " + root.name : root.name}</option>)}
          </Select>
        </div>

        <div className={styles.transferCluster}>
          <Button
            size="small"
            appearance="primary"
            icon={<ArrowUpload24Regular />}
            disabled={!remoteReady || !remoteWritable || localSelectedCount === 0}
            onClick={uploadSelection}
          >
            上传 {localSelectedCount ? localSelectedCount + " 项" : "所选"} →
          </Button>
          <Button
            size="small"
            appearance="secondary"
            icon={<ArrowDownload24Regular />}
            disabled={!remoteReady || remoteSelectedCount === 0}
            onClick={downloadSelection}
          >
            ← 下载 {remoteSelectedCount ? remoteSelectedCount + " 项" : "所选"}
          </Button>
        </div>

        <div className={styles.group}>
          {!embedded ? (
            <>
              <span className={styles.groupLabel}>对端</span>
              <Select size="small" className={styles.deviceSelect} value={selectedDevice} disabled={queueBusy} onChange={(event) => {
                const id = event.target.value;
                setSelectedDevice(id);
                const chosen = deviceOptions.find((item) => item.id === id);
                if (chosen?.address && chosen.id !== state.peer?.id) {
                  setConnecting(true);
                  void runCommand({ action: "connect", address: chosen.address }).finally(() => setConnecting(false));
                }
              }} aria-label="远程设备">
                <option value="">选择设备</option>
                {deviceOptions.map((item) => <option key={item.id} value={item.id}>{item.name}{item.connected ? " · 在线" : item.verified ? " · 已配对" : " · 未配对"}</option>)}
              </Select>
              {peerReady && selectedDevice === state.peer?.id ? null
                : <Button size="small" appearance="secondary" disabled={!selectedDevice || effectiveConnecting} onClick={() => void connectSelectedDevice()}>{effectiveConnecting ? "连接中" : "连接"}</Button>}
            </>
          ) : (
            <span className={styles.groupLabel}>{device?.name || "对端"}</span>
          )}
          <Select size="small" className={styles.projectSelect} value={remoteProject} disabled={!peerReady || queueBusy} onChange={(event) => {
            const project = event.target.value;
            setRemoteProject(project);
            setRemotePath("");
            setRemoteListing(null);
            setRemoteError("");
            setMenu(null);
            setSelection((current) => ({ ...current, remote: [] }));
            setHistory((current) => ({ ...current, remote: { items: [], index: -1 } }));
            void loadRemote(project, "");
          }} aria-label="对端共享项目">
            {!peerProjects.length ? <option value="">暂无共享项目</option> : null}
            {peerProjects.map((project) => <option key={project.id} value={project.id}>{project.name}</option>)}
          </Select>
        </div>

        <Input size="small" className={styles.search} value={search} contentBefore={<Search24Regular />} placeholder="筛选当前目录" aria-label="筛选文件"
          onChange={(_, data) => changeSearch(data.value)} />
      </div>

      <div className={styles.panes}>
        <div className={styles.paneWrap}>
          <FilePane
            side="local" label={activeLocalRoot ? "本机 · " + activeLocalRoot.name : "本机文件"}
            listing={localListing} entries={localEntries} selection={selection.local} loading={loadingLocal} error={localError}
            search={search} crumbs={localCrumbs(localPath)} canWrite={localWritable} canBack={localCanBack} canForward={localCanForward}
            onCrumb={(path) => navigate("local", path)} onBack={() => moveHistory("local", -1)} onForward={() => moveHistory("local", 1)}
            onUp={() => { if (localListing?.parent) navigate("local", localListing.parent); }}
            onRefresh={() => void loadLocal(localPath, false)} onNewFolder={() => createFolder("local")}
            onMore={() => void loadLocal(localPath, false, localListing?.next_offset)}
            onSelect={(entry, event, paths) => selectEntry("local", entry, event, paths)}
            onSelectPaths={(paths, additive) => selectPaths("local", paths, additive)}
            onOpen={(entry) => void openEntry(entry, "local")}
            onContextMenu={(entry, event) => setMenu({ x: event.clientX, y: event.clientY, side: "local", entry })}
            onDragStart={(entry, event) => startDrag("local", entry, event)} onDrop={(entry) => dropOn("local", entry)}
            onFolderHover={setDropTarget} dropTarget={dropTarget} emptyHint="选择目录，或拖拽文件到对端上传" />
        </div>
        <div className={styles.paneWrap}>
          {remoteReady ? (
            <FilePane
              side="remote" label={state.peer!.name + " · " + activeRemoteProject!.name}
              listing={remoteListing} entries={remoteEntries} selection={selection.remote} loading={loadingRemote} error={remoteError}
              search={search} crumbs={remoteCrumbs(remotePath)} canWrite={remoteWritable} canBack={remoteCanBack} canForward={remoteCanForward}
              onCrumb={(path) => navigate("remote", path)} onBack={() => moveHistory("remote", -1)} onForward={() => moveHistory("remote", 1)}
              onUp={() => { if (remoteListing && remoteListing.path !== "") navigate("remote", remoteListing.parent || ""); }}
              onRefresh={() => void loadRemote(remoteProject, remotePath, false)} onNewFolder={() => createFolder("remote")}
              onMore={() => void loadRemote(remoteProject, remotePath, false, remoteListing?.next_offset)}
              onSelect={(entry, event, paths) => selectEntry("remote", entry, event, paths)}
              onSelectPaths={(paths, additive) => selectPaths("remote", paths, additive)}
              onOpen={(entry) => void openEntry(entry, "remote")}
              onContextMenu={(entry, event) => setMenu({ x: event.clientX, y: event.clientY, side: "remote", entry })}
              onDragStart={(entry, event) => startDrag("remote", entry, event)} onDrop={(entry) => dropOn("remote", entry)}
              onFolderHover={setDropTarget} dropTarget={dropTarget}
              emptyHint={remoteWritable ? "拖拽本机文件到此上传" : "只读目录，可浏览与下载"} />
          ) : (
            <div className={styles.remoteEmpty}>
              <EmptyState
                icon={peerReady ? <FolderOpen24Regular /> : <PlugConnected24Regular />}
                title={peerReady ? "此设备没有共享项目" : device ? `尚未连接到 ${device.name}` : "选择或连接一台设备"}
                text={peerReady ? "对端未共享项目" : device ? "连接后可浏览并拖拽传输" : "在上方选择并连接设备"}
                action={effectiveConnecting ? <Spinner size="small" label="正在连接" /> : onConnect && device?.address ? (
                  <Button appearance="primary" icon={<PlugConnected24Regular />} onClick={onConnect}>
                    {device.verified ? "连接设备" : "配对并连接"}
                  </Button>
                ) : undefined}
              />
            </div>
          )}
        </div>
      </div>

      <section className={showQueueBody ? `${styles.queue} ${styles.queueExpanded}` : styles.queue} aria-label="文件传输队列">
        <div className={styles.queueHead}>
          <Button
            size="small"
            appearance="subtle"
            icon={showQueueBody ? <ChevronDown16Regular /> : <ChevronUp16Regular />}
            onClick={() => setQueueExpanded((v) => !v)}
            aria-label={showQueueBody ? "收起传输队列" : "展开传输队列"}
          />
          <Text className={styles.queueTitle}>文件传输</Text>
          {activeQueueCount ? <Badge density="compact" size="small" appearance="tint" color="brand">{activeQueueCount} 项进行中</Badge> : <Text className={styles.queueMeta}>{queue.tasks.filter((task) => task.status === "done").length ? "最近任务已完成" : "空闲 · 支持拖拽与多选"}</Text>}
          {queue.paused ? <Badge density="compact" size="small" appearance="tint" color="warning">队列已暂停</Badge> : null}
          <span className={styles.grow} />
          <div className={styles.queueActions}>
            {(activeQueueCount > 0 || queue.paused) ? (
              <Tooltip content={queue.paused ? "继续排队任务" : "暂停后续任务"} relationship="label">
                <Button size="small" appearance="subtle" icon={queue.paused ? <Play24Regular /> : <Pause24Regular />}
                  onClick={() => queue.paused ? fileQueue.resume() : fileQueue.pause()} aria-label={queue.paused ? "继续队列" : "暂停队列"} />
              </Tooltip>
            ) : null}
            {activeTask ? <Button size="small" appearance="subtle" icon={<Dismiss24Regular />} onClick={() => void fileQueue.cancelCurrent()}>取消当前</Button> : null}
            {activeQueueCount > 0 ? <Button size="small" appearance="subtle" onClick={() => void fileQueue.cancelAll()}>取消全部</Button> : null}
            {queue.tasks.some((task) => task.status === "done" || task.status === "failed" || task.status === "cancelled") ? (
              <Button size="small" appearance="subtle" onClick={() => fileQueue.clear()}>清理已结束</Button>
            ) : null}
          </div>
        </div>
        {showQueueBody ? (
          <div className={styles.queueBody}>
            {currentProgress.active ? (
              <div className={styles.progressLine}>
                <div className={styles.progressMeta}>
                  <Text className={styles.progressName}>{currentProgress.op} · {currentProgress.current || activeTask?.label || "正在传输"}</Text>
                  {currentProgress.total > 0 ? <span>{currentProgress.done} / {currentProgress.total} 个文件</span> : null}
                  {currentProgress.file_total > 0 ? <span>{formatBytes(currentProgress.file_done)} / {formatBytes(currentProgress.file_total)}</span> : null}
                  {currentProgress.speed > 0 ? <span>{formatBytes(currentProgress.speed)}/秒</span> : null}
                  {currentProgress.remaining > 0 ? <span>剩余 {durationText(currentProgress.remaining)}</span> : null}
                </div>
                {progress !== undefined ? <ProgressBar value={progress} thickness="medium" /> : <ProgressBar thickness="medium" />}
              </div>
            ) : null}
            {queueTasks.length ? queueTasks.map((task) => (
              <div className={styles.task} key={task.id}>
                <Text className={styles.taskName}>{task.label}</Text>
                <Badge density="compact" size="small" appearance="tint" color={task.status === "failed" ? "danger" : task.status === "done" ? "success" : task.status === "cancelled" ? "subtle" : "informative"}>
                  {task.status === "running" ? "正在传输" : task.status === "pending" ? "等待中" : task.status === "failed" ? "失败" : task.status === "cancelled" ? "已取消" : "已完成"}
                </Badge>
                {task.error ? <Text className={styles.taskError} title={task.error}>{task.error}</Text> : null}
                {task.status === "failed" || (task.status === "cancelled" && task.confirmRetry) ? <Button size="small" appearance="subtle" onClick={() => fileQueue.retry(task)}>重试</Button> : null}
              </div>
            )) : !currentProgress.active ? <Text className={styles.queueMeta}>选择文件后，上传和下载进度会显示在这里。</Text> : null}
          </div>
        ) : null}
      </section>

      <ContextMenu at={menu} onClose={() => setMenu(null)}>{contextItems()}</ContextMenu>

      <PromptDialog open={!!prompt} title={prompt?.kind === "rename" ? "重命名" : "新建文件夹"} label="名称"
        initialValue={prompt?.name || "新建文件夹"} submitLabel={prompt?.kind === "rename" ? "保存" : "创建"}
        onClose={() => setPrompt(null)} onSubmit={(value) => void submitPrompt(value)} />

      <AppDialog open={editor.open} onClose={() => setEditor({ ...editor, open: false })}
        title={<><span>{editor.entry?.name || "编辑文件"}</span><Badge size="small" appearance="outline">{editor.side === "local" ? "本机" : "对端"}</Badge></>}
        size="xlarge" footer={<>
          <Text className={styles.editorMeta}>{formatBytes(editor.size)} · {isMac ? "⌘S" : "Ctrl+S"} 保存</Text><span className={styles.grow} />
          <Button appearance="secondary" onClick={() => setEditor({ ...editor, open: false })}>关闭</Button>
          <Button appearance="primary" icon={<Save24Regular />} disabled={editor.loading || editor.saving || !editorWritable} onClick={() => void saveEditor()}>保存</Button>
        </>}>
        {editor.loading ? <Spinner label="正在读取文件" /> : editor.open ? <div className={styles.editor}>
          <Suspense fallback={<Spinner label="正在加载编辑器…" />}>
            <CodeEditor key={editor.request} value={editor.content} readOnly={!editorWritable || editor.saving} dark={document.documentElement.dataset.theme === "dark"}
              onChange={(value) => setEditor((current) => ({ ...current, content: value }))} onSave={() => void saveEditor()} />
          </Suspense>
        </div> : null}
        {editor.error ? <MessageBar intent="error">{editor.error}</MessageBar> : null}
      </AppDialog>
    </div>
  );
}
