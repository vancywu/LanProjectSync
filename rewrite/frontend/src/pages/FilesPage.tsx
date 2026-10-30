import { useEffect, useRef, useState } from "react";
import type { DragEvent as ReactDragEvent, MouseEvent as ReactMouseEvent } from "react";
import {
  Badge, Button, Dialog, DialogActions, DialogBody, DialogContent, DialogSurface, DialogTitle,
  Dropdown, Field, Input, Menu, MenuDivider, MenuItem, MenuList, MenuPopover, MenuTrigger,
  MessageBar, Option, OverlayDrawer, DrawerBody, DrawerHeader, DrawerHeaderTitle, ProgressBar,
  Select, Spinner, Switch, Tab, TabList, Text, Tooltip, makeStyles, tokens,
} from "@fluentui/react-components";
import {
  ArrowSync24Regular, ClipboardPaste24Regular, Copy24Regular, Delete24Regular, Dismiss24Regular,
  DocumentText24Regular, Folder24Regular, FolderAdd24Regular, Pause24Regular, Play24Regular,
  Rename24Regular, Save24Regular, ArrowUpload24Regular, ArrowDownload24Regular, ArrowClockwise24Regular,
} from "@fluentui/react-icons";
import * as api from "@/api";
import type { FileEntry, FileListing, FileRoot } from "@/api";
import { runCommand, useAppState } from "@/app/state";
import { useShell } from "@/app/AppProvider";
import { formatBytes, formatDateTime } from "@/lib/format";
import { isTextFile, parentLocalPath, parentRemotePath, sortEntries } from "@/lib/explorer";
import FilePane from "@/files/FilePane";
import type { Crumb } from "@/files/FilePane";
import CodeEditor from "@/files/CodeEditor";
import { fileQueue, useFileQueue, type QueueTask } from "@/files/queue";

const useStyles = makeStyles({
  root: { display: "flex", flexDirection: "column", height: "100%", minHeight: 0 },
  bar: { display: "flex", alignItems: "center", gap: "8px", padding: "10px 14px", minHeight: "56px", borderBottom: "1px solid " + tokens.colorNeutralStroke2, flexWrap: "wrap" },
  title: { fontWeight: tokens.fontWeightSemibold, fontSize: tokens.fontSizeBase400 },
  grow: { flex: 1 },
  panes: { flex: 1, display: "flex", minHeight: 0 },
  paneWrap: { minWidth: 0, display: "flex", flexDirection: "column", height: "100%" },
  splitter: { width: "5px", cursor: "col-resize", backgroundColor: tokens.colorNeutralBackground3, borderLeft: "1px solid " + tokens.colorNeutralStroke3, borderRight: "1px solid " + tokens.colorNeutralStroke3, ":hover": { backgroundColor: tokens.colorBrandBackground2 } },
  editor: { height: "62vh", minHeight: "320px" },
  queueList: { display: "grid", gap: "8px" },
  queueRow: { display: "grid", gap: "4px", padding: "10px", border: "1px solid " + tokens.colorNeutralStroke2, borderRadius: tokens.borderRadiusMedium },
  queueHead: { display: "flex", alignItems: "center", gap: "8px" },
  queueName: { flex: 1, minWidth: 0, whiteSpace: "nowrap", overflow: "hidden", textOverflow: "ellipsis", fontWeight: tokens.fontWeightSemibold },
  queueMeta: { color: tokens.colorNeutralForeground3, fontSize: tokens.fontSizeBase200 },
  syncGrid: { display: "grid", gap: "10px" },
  plan: { padding: "10px", borderRadius: tokens.borderRadiusMedium, backgroundColor: tokens.colorNeutralBackground3, display: "grid", gap: "4px" },
});

type Side = "local" | "remote";
type Clip = { side: Side; entries: FileEntry[]; mode: "copy" | "cut"; project?: string };
type MenuState = { x: number; y: number; side: Side; entry: FileEntry | null } | null;
type RenameState = { side: Side; path: string; name: string; original: string } | null;
type EditorState = {
  open: boolean; side: Side; entry: FileEntry | null; content: string; hash: string; size: number;
  loading: boolean; saving: boolean; error: string;
};

const SAFE = (name: string) => !!name && name !== "." && name !== ".." && !/[\\/:\0]/.test(name) && !/[ .]$/.test(name);

function joinPath(side: Side, dir: string, name: string): string {
  if (!SAFE(name)) throw new Error("文件名无法安全保存：" + name);
  return side === "remote" ? (dir ? dir + "/" + name : name) : dir.replace(/[\\/]+$/, "") + "\\" + name;
}

function localCrumbs(path: string): Crumb[] {
  const normalized = (path || "").replace(/\//g, "\\").replace(/\\+$/, "");
  if (!normalized) return [];
  const parts = normalized.split("\\").filter(Boolean);
  const crumbs: Crumb[] = [];
  let current = "";
  for (const part of parts) {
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

function relativeTo(root: string, target: string): string | null {
  const base = root.replace(/\\/g, "/").replace(/\/+$/, "");
  const path = target.replace(/\\/g, "/").replace(/\/+$/, "");
  if (path === base) return "";
  if (!path.startsWith(base + "/")) return null;
  return path.slice(base.length + 1);
}

export default function FilesPage({ onOpenTerminal }: { onOpenTerminal?: (hostKey: string, project: string, dir: string) => void }) {
  const styles = useStyles();
  const state = useAppState();
  const { notify, ask } = useShell();
  const queue = useFileQueue();

  const [roots, setRoots] = useState<FileRoot[]>([]);
  const [localPath, setLocalPath] = useState("");
  const [localListing, setLocalListing] = useState<FileListing | null>(null);
  const [loadingLocal, setLoadingLocal] = useState(false);
  const [localSearch, setLocalSearch] = useState("");
  const [remotePath, setRemotePath] = useState("");
  const [remoteListing, setRemoteListing] = useState<FileListing | null>(null);
  const [loadingRemote, setLoadingRemote] = useState(false);
  const [remoteSearch, setRemoteSearch] = useState("");
  const [remoteProject, setRemoteProject] = useState("");
  const [remoteHost, setRemoteHost] = useState("");
  const [selection, setSelection] = useState<Record<Side, string[]>>({ local: [], remote: [] });
  const [history, setHistory] = useState<Record<Side, { items: string[]; index: number }>>({ local: { items: [], index: -1 }, remote: { items: [], index: -1 } });
  const [split, setSplit] = useState(() => { const saved = Number(localStorage.getItem("lps.files.split")); return saved >= 0.2 && saved <= 0.8 ? saved : 0.5; });
  const [menu, setMenu] = useState<MenuState>(null);
  const [rename, setRename] = useState<RenameState>(null);
  const [clip, setClip] = useState<Clip | null>(null);
  const [dropTarget, setDropTarget] = useState("");
  const [queueOpen, setQueueOpen] = useState(false);
  const [syncOpen, setSyncOpen] = useState(false);
  const [syncMode, setSyncMode] = useState<"quick" | "transaction">("quick");
  const [syncDirection, setSyncDirection] = useState<"push" | "pull">("push");
  const [syncMirror, setSyncMirror] = useState(false);
  const [syncSnapshot, setSyncSnapshot] = useState(false);
  const [syncPlan, setSyncPlan] = useState<api.QuickSyncPlan | null>(null);
  const [syncBusy, setSyncBusy] = useState(false);
  const [syncError, setSyncError] = useState("");
  const [editor, setEditor] = useState<EditorState>({ open: false, side: "local", entry: null, content: "", hash: "", size: 0, loading: false, saving: false, error: "" });

  const drag = useRef<{ side: Side; entries: FileEntry[]; project?: string; copy: boolean } | null>(null);
  const last = useRef<Record<Side, number>>({ local: -1, remote: -1 });
  const anchor = useRef<Record<Side, number>>({ local: -1, remote: -1 });
  const seqLocal = useRef(0);
  const seqRemote = useRef(0);

  const localEntries = sortEntries(localListing, localSearch);
  const remoteEntries = sortEntries(remoteListing, remoteSearch);
  const peerProjects = state.peer?.projects || [];
  const activeRemoteProject = peerProjects.find((project) => project.id === remoteProject);
  const remoteWritable = !!activeRemoteProject?.file_write;
  const busy = state.busy || state.receiving;

  useEffect(() => {
    void api.fileRoots().then((list) => {
      setRoots(list);
      const preferred = list.find((root) => root.kind === "project") || list[0];
      if (preferred) void loadLocal(preferred.path);
    }).catch((error) => notify(String(error), "error"));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  useEffect(() => {
    if (!state.peer) { setRemoteListing(null); setRemoteProject(""); return; }
    setRemoteHost(state.peer.id);
    const first = state.peer.projects?.[0]?.id || "";
    setRemoteProject(first);
    if (first) void loadRemote(first, "", true);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [state.peer?.id]);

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
    last.current[side] = -1;
    anchor.current[side] = -1;
    if (side === "local") setLocalSearch("");
    else setRemoteSearch("");
  }

  async function loadLocal(path: string, record = true) {
    const seq = ++seqLocal.current;
    setLoadingLocal(true);
    try {
      const listing = await api.localFiles(path);
      if (seq !== seqLocal.current) return;
      setLocalListing(listing);
      setLocalPath(listing.path);
      if (record) pushHistory("local", listing.path);
      resetSelection("local");
    } catch (error) {
      if (seq === seqLocal.current) notify(String(error), "error");
    } finally {
      if (seq === seqLocal.current) setLoadingLocal(false);
    }
  }

  async function loadRemote(project: string, path: string, record = true) {
    if (!project) { setRemoteListing(null); return; }
    const seq = ++seqRemote.current;
    setLoadingRemote(true);
    try {
      const listing = await api.remoteFiles(project, path);
      if (seq !== seqRemote.current) return;
      setRemoteListing(listing);
      setRemotePath(listing.path);
      if (record) pushHistory("remote", listing.path);
      resetSelection("remote");
    } catch (error) {
      if (seq === seqRemote.current) notify(String(error), "error");
    } finally {
      if (seq === seqRemote.current) setLoadingRemote(false);
    }
  }

  function navigate(side: Side, path: string, record = true) {
    if (side === "local") void loadLocal(path, record);
    else void loadRemote(remoteProject, path, record);
  }

  function selectEntry(side: Side, index: number, event: ReactMouseEvent) {
    const entries = side === "local" ? localEntries : remoteEntries;
    if (!entries[index]) return;
    const paths = entries.map((entry) => entry.path);
    const chosen = paths[index];
    setSelection((current) => {
      const selected = current[side];
      let next: string[];
      if (event.shiftKey && last.current[side] >= 0) {
        const start = Math.max(0, Math.min(last.current[side], index));
        const end = Math.min(paths.length - 1, Math.max(last.current[side], index));
        next = paths.slice(start, end + 1);
      } else if (event.ctrlKey || event.metaKey) {
        next = selected.includes(chosen) ? selected.filter((path) => path !== chosen) : [...selected, chosen];
      } else {
        next = [chosen];
      }
      return { ...current, [side]: next };
    });
    last.current[side] = index;
    if (!event.shiftKey) anchor.current[side] = index;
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
    if (!isTextFile(entry)) { notify("该文件不是支持的文本类型，可下载后用外部编辑器打开"); return; }
    if (entry.size > 2 * 1024 * 1024) { notify("文本文件超过 2 MiB，请下载后编辑"); return; }
    setEditor({ open: true, side, entry, content: "", hash: "", size: entry.size, loading: true, saving: false, error: "" });
    try {
      const file = side === "local" ? await api.readLocalText(entry.path) : await api.readRemoteText(remoteProject, entry.path);
      setEditor((current) => ({ ...current, content: file.content, hash: file.hash, loading: false }));
    } catch (error) {
      setEditor((current) => ({ ...current, loading: false, error: String(error) }));
    }
  }

  async function saveEditor() {
    const current = editor;
    if (!current.entry) return;
    setEditor({ ...current, saving: true, error: "" });
    try {
      if (current.side === "local") await api.writeLocalText(current.entry.path, current.content, current.hash);
      else await api.writeRemoteText(remoteProject, current.entry.path, current.content, current.hash);
      notify("已保存 " + current.entry.name, "success");
      setEditor({ ...current, saving: false, open: false });
      if (current.side === "local") void loadLocal(localPath, false); else void loadRemote(remoteProject, remotePath, false);
    } catch (error) {
      setEditor({ ...current, saving: false, error: String(error) });
    }
  }

  function canWrite(side: Side) { return side === "local" || remoteWritable; }

  function startRename(side: Side, entry: FileEntry) {
    if (!canWrite(side)) { notify("该共享目录不可写，不能写入"); return; }
    setMenu(null);
    setRename({ side, path: entry.path, name: entry.name, original: entry.name });
  }

  async function commitRename() {
    const current = rename;
    if (!current) return;
    setRename(null);
    const name = current.name.trim();
    if (!name || name === current.original) return;
    try {
      if (current.side === "local") await api.localRename(current.path, name);
      else await api.remoteFileOp(remoteProject, "rename", current.path, name);
      if (current.side === "local") void loadLocal(localPath, false); else void loadRemote(remoteProject, remotePath, false);
    } catch (error) {
      notify(String(error).includes("Access is denied") ? "无法重命名：文件被占用或没有权限" : String(error), "error");
    }
  }

  async function createFolder(side: Side) {
    if (!canWrite(side)) { notify("该共享目录不可写，不能写入"); return; }
    const listing = side === "local" ? localListing : remoteListing;
    const taken = new Set((listing?.entries || []).map((entry) => entry.name.toLowerCase()));
    let name = "新建文件夹";
    for (let index = 2; taken.has(name.toLowerCase()); index += 1) name = "新建文件夹 (" + index + ")";
    const base = side === "local" ? localPath : remotePath;
    try {
      if (side === "local") await api.localMkdir(base, name);
      else await api.remoteFileOp(remoteProject, "mkdir", base ? base + "/" + name : name);
      if (side === "local") await loadLocal(base, false); else await loadRemote(remoteProject, base, false);
      const path = side === "remote" ? (base ? base + "/" + name : name) : base.replace(/[\\/]+$/, "") + "\\" + name;
      setRename({ side, path, name, original: name });
    } catch (error) {
      notify(String(error), "error");
    }
  }

  function deleteSelected(side: Side) {
    const entries = selectedEntries(side);
    if (!entries.length) return;
    if (!canWrite(side)) { notify("该共享目录不可写，不能写入"); return; }
    const message = side === "local" ? "将 " + entries.length + " 项移到回收站？" : "永久删除对端的 " + entries.length + " 项？此操作不可撤销。";
    ask("删除", message, () => {
      void (async () => {
        try {
          for (const entry of entries) {
            if (side === "local") await api.localDelete(entry.path);
            else await api.remoteFileOp(remoteProject, "delete", entry.path);
          }
          if (side === "local") void loadLocal(localPath, false); else void loadRemote(remoteProject, remotePath, false);
          notify("已删除 " + entries.length + " 项", "success");
        } catch (error) { notify(String(error), "error"); }
      })();
    });
  }

  function copySelection(side: Side, mode: "copy" | "cut") {
    const entries = selectedEntries(side);
    if (!entries.length) return;
    setClip({ side, entries, mode, project: side === "remote" ? remoteProject : undefined });
    setMenu(null);
    notify("已" + (mode === "cut" ? "剪切" : "复制") + " " + entries.length + " 项", "success");
  }

  async function runTransferEntry(sourceSide: Side, mode: "copy" | "cut", entry: FileEntry, targetSide: Side, targetDir: string, targetProject: string, sourceProject?: string) {
    const destination = joinPath(targetSide, targetDir, entry.name);
    if (sourceSide === targetSide) {
      if (targetSide === "local") {
        if (mode === "cut") await api.localMove(entry.path, destination); else await api.localCopy(entry.path, destination);
      } else if (sourceProject && sourceProject !== targetProject) {
        await api.remoteTransfer(sourceProject, entry.path, targetProject, destination, mode === "cut");
      } else if (mode === "cut") await api.remoteMove(targetProject, entry.path, destination);
      else await api.remoteCopy(targetProject, entry.path, destination);
    } else if (sourceSide === "local") {
      if (entry.dir) await api.uploadPath(targetProject, targetDir, entry.path, true);
      else await api.uploadFile(targetProject, destination, entry.path, true);
      if (mode === "cut") await api.localDelete(entry.path);
    } else {
      const remoteSource = sourceProject || targetProject;
      if (entry.dir) await api.downloadPath(remoteSource, entry.path, targetDir, true, true);
      else await api.downloadFile(remoteSource, entry.path, destination, true);
      if (mode === "cut") await api.remoteFileOp(remoteSource, "delete", entry.path);
    }
  }

  function transferItems(sourceSide: Side, mode: "copy" | "cut", entries: FileEntry[], targetSide: Side, targetDir: string, sourceProject?: string) {
    if (!entries.length) return;
    if (targetSide === "remote" && !remoteProject) { notify("请先连接设备"); return; }
    if (targetSide === "remote" && !remoteWritable) { notify("该共享目录不可写，不能写入"); return; }
    for (const entry of entries) {
      fileQueue.enqueue((mode === "cut" ? "移动 " : "复制 ") + entry.name, async () => {
        await runTransferEntry(sourceSide, mode, entry, targetSide, targetDir, remoteProject, sourceProject);
        if (sourceSide === "local" || targetSide === "local") void loadLocal(localPath, false);
        if (sourceSide === "remote" || targetSide === "remote") void loadRemote(remoteProject, remotePath, false);
      });
    }
  }

  function pasteClipboard(side: Side) {
    const current = clip;
    setMenu(null);
    if (!current || !current.entries.length) return;
    const targetDir = side === "local" ? localPath : remotePath;
    ask(current.mode === "cut" ? "移动" : "复制", (current.mode === "cut" ? "移动 " : "复制 ") + current.entries.length + " 项到当前目录？同名项会报错。", () => {
      if (current.side === "remote" && side === "remote" && current.project && current.project !== remoteProject) {
        if (!remoteWritable) { notify("该共享目录不可写，不能写入"); return; }
        for (const entry of current.entries) {
          const destination = targetDir ? targetDir + "/" + entry.name : entry.name;
          fileQueue.enqueue((current.mode === "cut" ? "移动 " : "复制 ") + entry.name, async () => {
            await api.remoteTransfer(current.project || "", entry.path, remoteProject, destination, current.mode === "cut");
            void loadRemote(remoteProject, remotePath, false);
          });
        }
        if (current.mode === "cut") setClip(null);
        return;
      }
      transferItems(current.side, current.mode, current.entries, side, targetDir, current.project);
      if (current.mode === "cut") setClip(null);
    });
  }

  function uploadSelection() {
    const entries = selectedEntries("local");
    if (!entries.length) { notify("请先选择要上传的文件"); return; }
    transferItems("local", "copy", entries, "remote", remotePath);
  }

  function downloadSelection() {
    const entries = selectedEntries("remote");
    if (!entries.length) { notify("请先选择要下载的文件"); return; }
    transferItems("remote", "copy", entries, "local", localPath);
  }

  function startDrag(side: Side, entry: FileEntry, event: ReactDragEvent) {
    let entries = selectedEntries(side);
    if (!entries.some((item) => item.path === entry.path)) entries = [entry];
    drag.current = { side, entries, project: side === "remote" ? remoteProject : undefined, copy: event.ctrlKey };
    event.dataTransfer.effectAllowed = "copyMove";
    event.dataTransfer.setData("text/plain", entry.name);
  }

  function dropOn(side: Side, entry: FileEntry | null) {
    const current = drag.current;
    setDropTarget("");
    if (!current) return;
    if (entry && !entry.dir) { notify("请拖到目录或空白处"); return; }
    const targetDir = entry ? entry.path : side === "local" ? localPath : remotePath;
    const mode = current.side === side ? (current.copy ? "copy" : "cut") : "copy";
    drag.current = null;
    if (mode === "cut" && current.side === side) ask("移动", "移动 " + current.entries.length + " 项到 " + targetDir + "？", () => transferItems(current.side, mode, current.entries, side, targetDir, current.project));
    else transferItems(current.side, mode, current.entries, side, targetDir, current.project);
  }

  function openSyncDialog() {
    if (!remoteProject) { notify("请先连接设备并选择对端项目"); return; }
    setSyncOpen(true);
    setSyncMode("quick");
    setSyncPlan(null);
    setSyncError("");
    setSyncSnapshot(!!state.snapshot_available);
  }

  async function runQuickSync() {
    if (!remoteProject) return;
    setSyncBusy(true);
    setSyncError("");
    try {
      const plan = await api.quickSyncPreview(remoteProject, localPath, remotePath, syncDirection, syncMirror);
      setSyncPlan(plan);
    } catch (error) {
      setSyncError(String(error));
    } finally {
      setSyncBusy(false);
    }
  }

  async function confirmQuickSync() {
    if (!syncPlan) return;
    setSyncBusy(true);
    try {
      await api.quickSync(remoteProject, localPath, remotePath, syncDirection, syncMirror);
      notify("快速同步完成", "success");
      setSyncOpen(false);
      void loadLocal(localPath, false);
      void loadRemote(remoteProject, remotePath, false);
    } catch (error) {
      setSyncError(String(error));
    } finally {
      setSyncBusy(false);
    }
  }

  function runTransactionalSync() {
    const project = state.projects.find((item) => relativeTo(item.path, localPath) !== null);
    if (!project) { setSyncError("请先在本机项目目录内选择要同步的文件夹"); return; }
    const rel = relativeTo(project.path, localPath);
    const remoteRel = remotePath.replace(/\\/g, "/").replace(/^\/+|\/+$/g, "");
    if (rel !== remoteRel) { setSyncError("请先让对端进入对应目录：" + (rel || "项目根目录")); return; }
    setSyncOpen(false);
    void runCommand({ action: "prepare", kind: "project", project: project.id, remote: remoteProject, direction: syncDirection, mirror: syncMirror, snapshot: syncSnapshot && (syncDirection === "pull" || state.snapshot_available), selections: rel ? [rel] : [] });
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
        {side === "local" ? <MenuItem icon={<ArrowUpload24Regular />} disabled={!remoteProject || !remoteWritable || !entries.length} onClick={() => { setMenu(null); transferItems("local", "copy", entries, "remote", remotePath); }}>上传到对端</MenuItem> : null}
        {side === "remote" ? <MenuItem icon={<ArrowDownload24Regular />} disabled={!entries.length} onClick={() => { setMenu(null); transferItems("remote", "copy", entries, "local", localPath); }}>下载到本机</MenuItem> : null}
        {entry ? <MenuItem icon={<Copy24Regular />} onClick={() => copySelection(side, "copy")}>复制</MenuItem> : null}
        {entry ? <MenuItem onClick={() => copySelection(side, "cut")}>剪切</MenuItem> : null}
        <MenuItem icon={<ClipboardPaste24Regular />} disabled={!clip || !writable} onClick={() => pasteClipboard(side)}>粘贴</MenuItem>
        <MenuDivider />
        <MenuItem icon={<FolderAdd24Regular />} disabled={!writable} onClick={() => { setMenu(null); void createFolder(side); }}>新建文件夹</MenuItem>
        {entry ? <MenuItem icon={<Rename24Regular />} disabled={!writable} onClick={() => startRename(side, entry)}>重命名</MenuItem> : null}
        {entry ? <MenuItem icon={<Delete24Regular />} disabled={!writable} onClick={() => { setMenu(null); deleteSelected(side); }}>删除</MenuItem> : null}
        {entry && onOpenTerminal ? <MenuItem icon={<DocumentText24Regular />} onClick={() => { setMenu(null); onOpenTerminal(state.peer?.id || remoteHost, remoteProject, entry.dir ? entry.path : parentRemotePath(entry.path)); }}>在终端中打开</MenuItem> : null}
        <MenuDivider />
        <MenuItem icon={<ArrowClockwise24Regular />} onClick={() => { setMenu(null); if (side === "local") void loadLocal(localPath, false); else void loadRemote(remoteProject, remotePath, false); }}>刷新</MenuItem>
      </MenuList>
    );
  }

  const remoteReady = !!remoteProject && !!state.peer;
  const localCanBack = history.local.index > 0;
  const localCanForward = history.local.index < history.local.items.length - 1;
  const remoteCanBack = history.remote.index > 0;
  const remoteCanForward = history.remote.index < history.remote.items.length - 1;
  const pendingQueue = queue.tasks.filter((task) => task.status === "pending" || task.status === "running").length;

  return (
    <div className={styles.root}>
      <div className={styles.bar}>
        <Text className={styles.title}>文件</Text>
        <Badge appearance="tint" color={state.peer ? "success" : "subtle"}>{state.peer ? state.peer.name : "未连接"}</Badge>
        <span className={styles.grow} />
        <Button icon={<ArrowSync24Regular />} onClick={openSyncDialog} disabled={!remoteReady}>快速同步</Button>
        <Button icon={<ArrowClockwise24Regular />} onClick={() => { if (remoteReady) { void loadLocal(localPath, false); void loadRemote(remoteProject, remotePath, false); } else void loadLocal(localPath, false); }}>刷新</Button>
        <Button size="small" onClick={() => setQueueOpen(true)}>
          队列{pendingQueue ? <Badge size="small" appearance="filled" color="brand" style={{ marginInlineStart: 6 }}>{pendingQueue}</Badge> : null}
        </Button>
      </div>

      <div className={styles.panes}>
        <div className={styles.paneWrap} style={{ flex: "0 0 " + (split * 100).toFixed(3) + "%" }}>
          <FilePane
            side="local" label="本机" listing={localListing} entries={localEntries} selection={selection.local}
            loading={loadingLocal} search={localSearch} onSearch={setLocalSearch}
            crumbs={localCrumbs(localPath)} onCrumb={(path) => navigate("local", path)}
            onBack={() => { const target = history.local.items[history.local.index - 1]; if (target !== undefined) { setHistory((current) => ({ ...current, local: { ...current.local, index: current.local.index - 1 } })); navigate("local", target, false); } }}
            onForward={() => { const target = history.local.items[history.local.index + 1]; if (target !== undefined) { setHistory((current) => ({ ...current, local: { ...current.local, index: current.local.index + 1 } })); navigate("local", target, false); } }}
            onUp={() => { if (localListing?.parent) navigate("local", localListing.parent); }}
            canBack={localCanBack} canForward={localCanForward}
            onRefresh={() => void loadLocal(localPath, false)}
            canWrite canPaste={!!clip}
            onNewFolder={() => void createFolder("local")}
            onPaste={() => pasteClipboard("local")}
            onUpload={uploadSelection} transferCount={selectedEntries("local").length}
            onSelect={(index, event) => selectEntry("local", index, event)}
            onSelectPaths={(paths, additive) => selectPaths("local", paths, additive)}
            onOpen={(entry) => void openEntry(entry, "local")}
            onContextMenu={(entry, event) => setMenu({ x: event.clientX, y: event.clientY, side: "local", entry })}
            onDragStart={(entry, event) => startDrag("local", entry, event)}
            onDrop={(entry) => dropOn("local", entry)}
            onFolderHover={(path) => setDropTarget(path)}
            dropTarget={dropTarget}
            emptyHint="选择左侧目录，或把文件拖到对端"
            headerExtra={
              roots.length ? (
                <Select size="small" value={localPath} onChange={(event) => navigate("local", event.target.value)} aria-label="本机根目录">
                  {roots.map((root) => <option key={root.id} value={root.path}>{root.kind === "project" ? "项目 · " + root.name : root.name}</option>)}
                </Select>
              ) : null
            }
          />
        </div>

        <div className={styles.splitter} onPointerDown={(event) => {
          const container = (event.currentTarget.parentElement as HTMLElement | null);
          if (!container) return;
          const rect = container.getBoundingClientRect();
          const move = (moveEvent: PointerEvent) => {
            const ratio = Math.min(0.8, Math.max(0.2, (moveEvent.clientX - rect.left) / rect.width));
            setSplit(ratio);
          };
          const up = () => { window.removeEventListener("pointermove", move); window.removeEventListener("pointerup", up); document.body.style.cursor = ""; };
          document.body.style.cursor = "col-resize";
          window.addEventListener("pointermove", move);
          window.addEventListener("pointerup", up);
        }} />

        <div className={styles.paneWrap} style={{ flex: 1 }}>
          {remoteReady ? (
            <FilePane
              side="remote" label="对端" listing={remoteListing} entries={remoteEntries} selection={selection.remote}
              loading={loadingRemote} search={remoteSearch} onSearch={setRemoteSearch}
              crumbs={remoteCrumbs(remotePath)} onCrumb={(path) => navigate("remote", path)}
              onBack={() => { const target = history.remote.items[history.remote.index - 1]; if (target !== undefined) { setHistory((current) => ({ ...current, remote: { ...current.remote, index: current.remote.index - 1 } })); navigate("remote", target, false); } }}
              onForward={() => { const target = history.remote.items[history.remote.index + 1]; if (target !== undefined) { setHistory((current) => ({ ...current, remote: { ...current.remote, index: current.remote.index + 1 } })); navigate("remote", target, false); } }}
              onUp={() => { if (remoteListing?.parent !== undefined && remoteListing.parent !== "") navigate("remote", remoteListing.parent); }}
              canBack={remoteCanBack} canForward={remoteCanForward}
              onRefresh={() => void loadRemote(remoteProject, remotePath, false)}
              canWrite={remoteWritable} canPaste={!!clip}
              onNewFolder={() => void createFolder("remote")}
              onPaste={() => pasteClipboard("remote")}
              onDownload={downloadSelection} transferCount={selectedEntries("remote").length}
              onSelect={(index, event) => selectEntry("remote", index, event)}
              onSelectPaths={(paths, additive) => selectPaths("remote", paths, additive)}
              onOpen={(entry) => void openEntry(entry, "remote")}
              onContextMenu={(entry, event) => setMenu({ x: event.clientX, y: event.clientY, side: "remote", entry })}
              onDragStart={(entry, event) => startDrag("remote", entry, event)}
              onDrop={(entry) => dropOn("remote", entry)}
              onFolderHover={(path) => setDropTarget(path)}
              dropTarget={dropTarget}
              emptyHint={remoteWritable ? "把本机文件拖到这里即可上传" : "该共享目录为只读，可下载但不可写入"}
              headerExtra={
                <Select size="small" value={remoteProject} onChange={(event) => { setRemoteProject(event.target.value); void loadRemote(event.target.value, "", true); }} aria-label="对端项目">
                  {peerProjects.map((project) => <option key={project.id} value={project.id}>{project.name}{project.file_write ? " · 可写" : ""}</option>)}
                </Select>
              }
            />
          ) : (
            <div style={{ display: "grid", placeItems: "center", height: "100%", color: tokens.colorNeutralForeground3, textAlign: "center", gap: 6 }}>
              <Text weight="semibold">未连接对端</Text>
              <Text size={200}>先在主机总览连接设备，再回来浏览对端文件。</Text>
            </div>
          )}
        </div>
      </div>

      <Menu open={!!menu} onOpenChange={(_, data) => { if (!data.open) setMenu(null); }}>
        <MenuTrigger disableButtonEnhancement>
          <span style={{ position: "fixed", left: menu?.x || 0, top: menu?.y || 0, width: 1, height: 1 }} />
        </MenuTrigger>
        <MenuPopover>{contextItems()}</MenuPopover>
      </Menu>

      {rename ? (
        <Dialog open onOpenChange={(_, data) => { if (!data.open) setRename(null); }}>
          <DialogSurface style={{ maxWidth: 420 }}>
            <DialogBody>
              <DialogTitle>重命名</DialogTitle>
              <DialogContent>
                <Input value={rename.name} autoFocus onChange={(_, data) => setRename({ ...rename, name: data.value })}
                  onKeyDown={(event) => { if (event.key === "Enter") void commitRename(); if (event.key === "Escape") setRename(null); }} />
              </DialogContent>
              <DialogActions>
                <Button appearance="secondary" onClick={() => setRename(null)}>取消</Button>
                <Button appearance="primary" onClick={() => void commitRename()}>保存</Button>
              </DialogActions>
            </DialogBody>
          </DialogSurface>
        </Dialog>
      ) : null}

      <Dialog open={editor.open} onOpenChange={(_, data) => { if (!data.open) setEditor({ ...editor, open: false }); }}>
        <DialogSurface style={{ maxWidth: 980, width: "92vw" }}>
          <DialogBody>
            <DialogTitle>{editor.entry?.name || "编辑文件"} <Badge size="small" appearance="outline">{editor.side === "local" ? "本机" : "对端"}</Badge></DialogTitle>
            <DialogContent>
              {editor.loading ? <Spinner label="正在读取文件" /> : (
                <div className={styles.editor}>
                  <CodeEditor value={editor.content} readOnly={editor.side === "remote" && !remoteWritable} dark={document.documentElement.dataset.theme === "dark"}
                    onChange={(value) => setEditor((current) => ({ ...current, content: value }))} onSave={() => void saveEditor()} />
                </div>
              )}
              {editor.error ? <MessageBar intent="error" style={{ marginTop: 8 }}>{editor.error}</MessageBar> : null}
              <Text size={200} style={{ color: tokens.colorNeutralForeground3 }}>{formatBytes(editor.size)} · Ctrl+S 保存</Text>
            </DialogContent>
            <DialogActions>
              <Button appearance="secondary" onClick={() => setEditor({ ...editor, open: false })}>关闭</Button>
              <Button appearance="primary" icon={<Save24Regular />} disabled={editor.loading || editor.saving || (editor.side === "remote" && !remoteWritable)} onClick={() => void saveEditor()}>保存</Button>
            </DialogActions>
          </DialogBody>
        </DialogSurface>
      </Dialog>

      <OverlayDrawer open={queueOpen} onOpenChange={(_, data) => setQueueOpen(data.open)} position="end">
        <DrawerHeader><DrawerHeaderTitle>文件传输 <Button appearance="subtle" icon={<Dismiss24Regular />} onClick={() => setQueueOpen(false)} aria-label="关闭" /></DrawerHeaderTitle></DrawerHeader>
        <DrawerBody>
          <div style={{ display: "flex", gap: 6, marginBottom: 10, flexWrap: "wrap" }}>
            <Button size="small" icon={<Pause24Regular />} disabled={queue.paused} onClick={() => fileQueue.pause()}>暂停</Button>
            <Button size="small" icon={<Play24Regular />} disabled={!queue.paused} onClick={() => fileQueue.resume()}>继续</Button>
            <Button size="small" onClick={() => void fileQueue.cancelCurrent()}>取消当前</Button>
            <Button size="small" onClick={() => void fileQueue.cancelAll()}>全部取消</Button>
            <Button size="small" onClick={() => fileQueue.clear()}>清理已完成</Button>
          </div>
          <div className={styles.queueList}>
            {queue.tasks.length === 0 ? <Text>当前没有文件任务。</Text> : queue.tasks.map((task: QueueTask) => (
              <div key={task.id} className={styles.queueRow}>
                <div className={styles.queueHead}>
                  <Text className={styles.queueName}>{task.label}</Text>
                  <Badge size="small" appearance="tint" color={task.status === "running" ? "brand" : task.status === "failed" ? "danger" : task.status === "done" ? "success" : "subtle"}>{task.status}</Badge>
                  {task.status === "failed" ? <Button size="small" onClick={() => fileQueue.retry(task)}>重试</Button> : null}
                </div>
                {task.error ? <Text className={styles.queueMeta}>{task.error}</Text> : null}
              </div>
            ))}
          </div>
          {queue.paused ? <MessageBar intent="warning" style={{ marginTop: 10 }}>队列已暂停</MessageBar> : null}
        </DrawerBody>
      </OverlayDrawer>

      <Dialog open={syncOpen} onOpenChange={(_, data) => setSyncOpen(data.open)}>
        <DialogSurface style={{ maxWidth: 620 }}>
          <DialogBody>
            <DialogTitle>同步当前目录</DialogTitle>
            <DialogContent>
              <div className={styles.syncGrid}>
                <TabList selectedValue={syncMode} onTabSelect={(_, data) => setSyncMode(data.value as "quick" | "transaction")}>
                  <Tab value="quick">快速同步</Tab>
                  <Tab value="transaction">事务同步</Tab>
                </TabList>
                <Field label="方向">
                  <Select value={syncDirection} onChange={(event) => { setSyncDirection(event.target.value as "push" | "pull"); setSyncPlan(null); }}>
                    <option value="push">本机 → 对端</option><option value="pull">对端 → 本机</option>
                  </Select>
                </Field>
                <Switch checked={syncMirror} onChange={(_, data) => { setSyncMirror(data.checked); setSyncPlan(null); }} label="镜像（删除目标端多余内容）" />
                {syncMode === "transaction" ? <Switch checked={syncSnapshot} onChange={(_, data) => setSyncSnapshot(data.checked)} label="使用一致性快照" /> : null}
                {syncMode === "quick" ? <Text size={200} style={{ color: tokens.colorNeutralForeground3 }}>快速同步直接覆盖当前目录，不生成事务与备份；适合同目录的小批量整理。</Text> : <Text size={200} style={{ color: tokens.colorNeutralForeground3 }}>事务同步会生成变更清单、备份与可回滚记录。</Text>}
                {syncPlan ? (
                  <div className={styles.plan}>
                    <Text weight="semibold">计划：{syncPlan.copy_files} 个文件，{formatBytes(syncPlan.copy_bytes)}</Text>
                    {syncPlan.deletes.length ? <Text size={200}>删除 {syncPlan.deletes.length} 项：{syncPlan.deletes.slice(0, 5).join("、")}{syncPlan.deletes.length > 5 ? "…" : ""}</Text> : <Text size={200}>没有需要删除的项。</Text>}
                  </div>
                ) : null}
                {syncError ? <MessageBar intent="error">{syncError}</MessageBar> : null}
              </div>
            </DialogContent>
            <DialogActions>
              <Button appearance="secondary" onClick={() => setSyncOpen(false)}>取消</Button>
              {syncMode === "quick" && !syncPlan ? <Button appearance="primary" disabled={syncBusy || !localPath} onClick={() => void runQuickSync()}>{syncBusy ? "正在计算" : "预览"}</Button> : null}
              {syncMode === "quick" && syncPlan ? <Button appearance="primary" disabled={syncBusy} onClick={() => void confirmQuickSync()}>{syncBusy ? "同步中" : "确认同步"}</Button> : null}
              {syncMode === "transaction" ? <Button appearance="primary" onClick={runTransactionalSync}>继续到清单</Button> : null}
            </DialogActions>
          </DialogBody>
        </DialogSurface>
      </Dialog>
    </div>
  );
}