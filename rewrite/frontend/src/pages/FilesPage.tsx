import ContextMenu from "@/ui/ContextMenu";
import AppDialog from "@/ui/AppDialog";
import EmptyState from "@/ui/EmptyState";
import PromptDialog from "@/ui/PromptDialog";
import { useEffect, useRef, useState } from "react";
import type { DragEvent as ReactDragEvent, MouseEvent as ReactMouseEvent } from "react";
import {
  Badge, Button, MenuDivider, MenuItem, MenuList, MessageBar, Select, Spinner,
  Text, makeStyles, tokens,
} from "@/ui/fluent";
import {
  ArrowClockwise24Regular, ArrowDownload24Regular, ArrowUpload24Regular,
  ClipboardPaste24Regular, Copy24Regular, Delete24Regular, DocumentText24Regular, FolderAdd24Regular,
  FolderOpen24Regular, Rename24Regular, Save24Regular,
} from "@fluentui/react-icons";
import * as api from "@/api";
import type { FileEntry, FileListing, FileRoot } from "@/api";
import { useAppState } from "@/app/state";
import { fileQueue } from "@/files/queue";
import { useShell } from "@/app/AppProvider";
import { formatBytes } from "@/lib/format";
import { isTextFile, parentRemotePath, sortEntries } from "@/lib/explorer";
import FilePane from "@/files/FilePane";
import type { Crumb } from "@/files/FilePane";
import CodeEditor from "@/files/CodeEditor";
import { STORAGE_KEYS } from "@/lib/constants";

const useStyles = makeStyles({
  root: { display: "flex", flexDirection: "column", height: "100%", minHeight: 0, overflow: "hidden" },
  panes: { flex: 1, display: "flex", minHeight: 0, minWidth: 0, padding: "14px 18px", alignItems: "stretch", overflowX: "auto", overflowY: "hidden" },
  paneWrap: { minWidth: "380px", minHeight: 0, flexShrink: 0, display: "flex", flexDirection: "column", height: "100%" },
  splitter: {
    width: "5px", minWidth: "5px", flexShrink: 0, cursor: "col-resize", touchAction: "none", backgroundColor: tokens.colorNeutralBackground3,
    borderLeft: "1px solid " + tokens.colorNeutralStroke3, borderRight: "1px solid " + tokens.colorNeutralStroke3,
    ":hover": { backgroundColor: tokens.colorBrandBackground2 },
  },
  editor: { height: "58vh", minHeight: "300px" },
  meta: { color: tokens.colorNeutralForeground3, fontSize: tokens.fontSizeBase200 },
});

type Side = "local" | "remote";
type Clip = { side: Side; entries: FileEntry[]; mode: "copy" | "cut"; project?: string };
type MenuState = { x: number; y: number; side: Side; entry: FileEntry | null } | null;
type Prompt = { side: Side; kind: "folder" | "rename"; path?: string; name?: string } | null;
type EditorState = {
  open: boolean; side: Side; entry: FileEntry | null; content: string; hash: string; size: number;
  loading: boolean; saving: boolean; error: string;
};

const MIN_PANE_WIDTH = 380;

const SAFE = (name: string) => !!name && name !== "." && name !== ".." && !/[\\/:*?"<>|]/.test(name) && !/[ .]$/.test(name);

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

interface Props {
  onOpenTerminal?: (hostKey: string, project: string, dir: string) => void;
}

export default function FilesPage({ onOpenTerminal }: Props) {
  const styles = useStyles();
  const state = useAppState();
  const { notify, ask } = useShell();

  const [roots, setRoots] = useState<FileRoot[]>([]);
  const [localPath, setLocalPath] = useState("");
  const [localListing, setLocalListing] = useState<FileListing | null>(null);
  const [loadingLocal, setLoadingLocal] = useState(false);
  const [remotePath, setRemotePath] = useState("");
  const [remoteListing, setRemoteListing] = useState<FileListing | null>(null);
  const [loadingRemote, setLoadingRemote] = useState(false);
  const [remoteProject, setRemoteProject] = useState("");
  const [remoteHost, setRemoteHost] = useState("");
  const [selection, setSelection] = useState<Record<Side, string[]>>({ local: [], remote: [] });
  const [history, setHistory] = useState<Record<Side, { items: string[]; index: number }>>({ local: { items: [], index: -1 }, remote: { items: [], index: -1 } });
  const [split, setSplit] = useState(() => {
    try {
      const saved = Number(localStorage.getItem(STORAGE_KEYS.filesSplit));
      return Number.isFinite(saved) && saved > 0 && saved < 1 ? saved : 0.5;
    } catch { return 0.5; }
  });
  const [menu, setMenu] = useState<MenuState>(null);
  const [prompt, setPrompt] = useState<Prompt>(null);
  const [clip, setClip] = useState<Clip | null>(null);
  const [dropTarget, setDropTarget] = useState("");
  const [editor, setEditor] = useState<EditorState>({ open: false, side: "local", entry: null, content: "", hash: "", size: 0, loading: false, saving: false, error: "" });

  const drag = useRef<{ side: Side; entries: FileEntry[]; project?: string; copy: boolean } | null>(null);
  const panesRef = useRef<HTMLDivElement>(null);
  const splitterRef = useRef<HTMLDivElement>(null);
  const [paneAvailableWidth, setPaneAvailableWidth] = useState(0);
  const last = useRef<Record<Side, string | null>>({ local: null, remote: null });
  const seqLocal = useRef(0);
  const seqRemote = useRef(0);

  const localEntries = sortEntries(localListing);
  const remoteEntries = sortEntries(remoteListing);
  const normalizedLocalPath = localPath.replace(/\//g, "\\").replace(/\\+$/, "").toLocaleLowerCase();
  const activeLocalRoot = roots
    .filter((root) => {
      const rootPath = root.path.replace(/\//g, "\\").replace(/\\+$/, "").toLocaleLowerCase();
      return normalizedLocalPath === rootPath || normalizedLocalPath.startsWith(rootPath + "\\");
    })
    .sort((left, right) => right.path.length - left.path.length)[0] || roots[0];
  const peerProjects = state.peer?.projects || [];
  const activeRemoteProject = peerProjects.find((project) => project.id === remoteProject);
  const remoteWritable = !!activeRemoteProject?.file_write;

  useEffect(() => {
    const element = panesRef.current;
    if (!element) return;
    const measure = () => {
      const rect = element.getBoundingClientRect();
      const style = window.getComputedStyle(element);
      const padding = (Number.parseFloat(style.paddingLeft) || 0) + (Number.parseFloat(style.paddingRight) || 0);
      const splitterWidth = splitterRef.current?.getBoundingClientRect().width || 5;
      const width = Math.max(0, Math.floor(rect.width - padding - splitterWidth));
      setPaneAvailableWidth((current) => current === width ? current : width);
    };
    measure();
    const observer = new ResizeObserver(measure);
    observer.observe(element);
    return () => observer.disconnect();
  }, []);

  const leftPaneWidth = paneAvailableWidth >= MIN_PANE_WIDTH * 2
    ? Math.max(MIN_PANE_WIDTH, Math.min(paneAvailableWidth - MIN_PANE_WIDTH, paneAvailableWidth * split))
    : MIN_PANE_WIDTH;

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
    last.current[side] = null;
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

  function selectEntry(side: Side, entry: FileEntry, event: ReactMouseEvent, visiblePaths: string[]) {
    const paths = visiblePaths;
    const chosen = entry.path;
    const previous = last.current[side];
    setSelection((current) => {
      const selected = current[side];
      let next: string[];
      if (event.shiftKey && previous) {
        const start = paths.indexOf(previous);
        const end = paths.indexOf(chosen);
        next = start >= 0 && end >= 0 ? paths.slice(Math.min(start, end), Math.max(start, end) + 1) : [chosen];
      } else if (event.ctrlKey || event.metaKey) {
        next = selected.includes(chosen) ? selected.filter((path) => path !== chosen) : [...selected, chosen];
      } else {
        next = [chosen];
      }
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

  function canWrite(_side: Side) { return true; } // Server enforces file_write permission; UI stays available so users get clear error messages instead of mysteriously disabled buttons.

  async function submitPrompt(value: string) {
    const current = prompt;
    setPrompt(null);
    if (!current) return;
    const side = current.side;
    try {
      if (current.kind === "rename" && current.path) {
        if (current.side === "local") await api.localRename(current.path, value);
        else await api.remoteFileOp(remoteProject, "rename", current.path, value);
      } else {
        const base = side === "local" ? localPath : remotePath;
        if (side === "local") await api.localMkdir(base, value);
        else await api.remoteFileOp(remoteProject, "mkdir", base ? base + "/" + value : value);
      }
      if (side === "local") void loadLocal(localPath, false); else void loadRemote(remoteProject, remotePath, false);
    } catch (error) {
      notify(String(error).includes("Access is denied") ? "操作失败：文件被占用或没有权限" : String(error), "error");
    }
  }

  function startRename(side: Side, entry: FileEntry) {
    if (!canWrite(side)) { notify("该共享目录不可写，不能写入"); return; }
    setMenu(null);
    setPrompt({ side, kind: "rename", path: entry.path, name: entry.name });
  }

  function createFolder(side: Side) {
    if (!canWrite(side)) { notify("该共享目录不可写，不能写入"); return; }
    setMenu(null);
    setPrompt({ side, kind: "folder" });
  }

  function deleteSelected(side: Side) {
    const entries = selectedEntries(side);
    if (!entries.length) return;
    if (!canWrite(side)) { notify("该共享目录不可写，不能写入"); return; }
    const message = side === "local" ? "将 " + entries.length + " 项移到回收站？" : "永久删除对端的 " + entries.length + " 项？此操作不可撤销";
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
    if (entries.length) notify("已加入文件任务", "success");
  }

  function pasteClipboard(side: Side) {
    const current = clip;
    setMenu(null);
    if (!current || !current.entries.length) return;
    const targetDir = side === "local" ? localPath : remotePath;
    ask(current.mode === "cut" ? "移动" : "复制", (current.mode === "cut" ? "移动 " : "复制 ") + current.entries.length + " 项到当前目录？同名项会报错", () => {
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
        <MenuItem icon={<FolderAdd24Regular />} disabled={!writable} onClick={() => createFolder(side)}>新建文件夹</MenuItem>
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
  return (
    <div className={styles.root}>
      <div ref={panesRef} className={styles.panes}>
        <div className={styles.paneWrap} style={{ flex: "0 0 " + leftPaneWidth + "px" }}>
          <FilePane
            side="local" label="本机" listing={localListing} entries={localEntries} selection={selection.local}
            loading={loadingLocal}
            crumbs={localCrumbs(localPath)} onCrumb={(path) => navigate("local", path)}
            onBack={() => { const target = history.local.items[history.local.index - 1]; if (target !== undefined) { setHistory((current) => ({ ...current, local: { ...current.local, index: current.local.index - 1 } })); navigate("local", target, false); } }}
            onForward={() => { const target = history.local.items[history.local.index + 1]; if (target !== undefined) { setHistory((current) => ({ ...current, local: { ...current.local, index: current.local.index + 1 } })); navigate("local", target, false); } }}
            onUp={() => { if (localListing?.parent) navigate("local", localListing.parent); }}
            canBack={localCanBack} canForward={localCanForward}
            onRefresh={() => void loadLocal(localPath, false)}
            canWrite canPaste={!!clip}
            onNewFolder={() => createFolder("local")}
            onPaste={() => pasteClipboard("local")}
            onUpload={uploadSelection} transferCount={selectedEntries("local").length}
            onSelect={(entry, event, paths) => selectEntry("local", entry, event, paths)}
            onSelectPaths={(paths, additive) => selectPaths("local", paths, additive)}
            onOpen={(entry) => void openEntry(entry, "local")}
            onContextMenu={(entry, event) => setMenu({ x: event.clientX, y: event.clientY, side: "local", entry })}
            onDragStart={(entry, event) => startDrag("local", entry, event)}
            onDrop={(entry) => dropOn("local", entry)}
            onFolderHover={(path) => setDropTarget(path)}
            dropTarget={dropTarget}
            emptyHint="双击进入目录，或把文件拖到对端"
            headerExtra={
              roots.length ? (
                <Select className="file-pane-selector" value={activeLocalRoot?.path || ""} onChange={(event) => navigate("local", event.target.value)} aria-label="本机根目录">
                  {roots.map((root) => <option key={root.id} value={root.path}>{root.kind === "project" ? "项目 · " + root.name : root.name}</option>)}
                </Select>
              ) : null
            }
          />
        </div>

        <div
          ref={splitterRef}
          className={styles.splitter}
          role="separator"
          aria-orientation="vertical"
          aria-label="调整本机与对端文件区域宽度"
          tabIndex={0}
          aria-disabled={paneAvailableWidth < MIN_PANE_WIDTH * 2}
          onKeyDown={(event) => {
            if (event.key !== "ArrowLeft" && event.key !== "ArrowRight") return;
            event.preventDefault();
            if (paneAvailableWidth < MIN_PANE_WIDTH * 2) return;
            const delta = event.key === "ArrowLeft" ? -24 : 24;
            const next = Math.max(MIN_PANE_WIDTH, Math.min(paneAvailableWidth - MIN_PANE_WIDTH, leftPaneWidth + delta));
            const ratio = next / paneAvailableWidth;
            setSplit(ratio);
            try { localStorage.setItem(STORAGE_KEYS.filesSplit, String(ratio)); } catch { /* preference is optional */ }
          }}
          onPointerDown={(event) => {
            event.preventDefault();
            const container = (event.currentTarget.parentElement as HTMLElement | null);
            if (!container) return;
            const rect = container.getBoundingClientRect();
            const style = window.getComputedStyle(container);
            const paddingLeft = Number.parseFloat(style.paddingLeft) || 0;
            const paddingRight = Number.parseFloat(style.paddingRight) || 0;
            const available = rect.width - paddingLeft - paddingRight - event.currentTarget.getBoundingClientRect().width;
            if (available < MIN_PANE_WIDTH * 2) return;
            const contentLeft = rect.left + paddingLeft;
            let finalRatio = split;
            const move = (moveEvent: PointerEvent) => {
              const left = Math.max(MIN_PANE_WIDTH, Math.min(available - MIN_PANE_WIDTH, moveEvent.clientX - contentLeft + container.scrollLeft));
              finalRatio = left / available;
              setSplit(finalRatio);
            };
            const up = () => {
              window.removeEventListener("pointermove", move);
              window.removeEventListener("pointerup", up);
              window.removeEventListener("pointercancel", up);
              document.body.style.cursor = "";
              document.body.style.userSelect = "";
              try { localStorage.setItem(STORAGE_KEYS.filesSplit, String(finalRatio)); } catch { /* preference is optional */ }
            };
            document.body.style.cursor = "col-resize";
            document.body.style.userSelect = "none";
            window.addEventListener("pointermove", move);
            window.addEventListener("pointerup", up);
            window.addEventListener("pointercancel", up);
          }}
        />

        <div className={styles.paneWrap} style={{ flex: "1 0 " + MIN_PANE_WIDTH + "px" }}>
          {remoteReady ? (
            <FilePane
              side="remote" label="对端" listing={remoteListing} entries={remoteEntries} selection={selection.remote}
              loading={loadingRemote}
              crumbs={remoteCrumbs(remotePath)} onCrumb={(path) => navigate("remote", path)}
              onBack={() => { const target = history.remote.items[history.remote.index - 1]; if (target !== undefined) { setHistory((current) => ({ ...current, remote: { ...current.remote, index: current.remote.index - 1 } })); navigate("remote", target, false); } }}
              onForward={() => { const target = history.remote.items[history.remote.index + 1]; if (target !== undefined) { setHistory((current) => ({ ...current, remote: { ...current.remote, index: current.remote.index + 1 } })); navigate("remote", target, false); } }}
              onUp={() => { if (remoteListing?.parent !== undefined && remoteListing.parent !== "") navigate("remote", remoteListing.parent); }}
              canBack={remoteCanBack} canForward={remoteCanForward}
              onRefresh={() => void loadRemote(remoteProject, remotePath, false)}
              canWrite={remoteWritable} canPaste={!!clip}
              onNewFolder={() => createFolder("remote")}
              onPaste={() => pasteClipboard("remote")}
              onDownload={downloadSelection} transferCount={selectedEntries("remote").length}
              onSelect={(entry, event, paths) => selectEntry("remote", entry, event, paths)}
              onSelectPaths={(paths, additive) => selectPaths("remote", paths, additive)}
              onOpen={(entry) => void openEntry(entry, "remote")}
              onContextMenu={(entry, event) => setMenu({ x: event.clientX, y: event.clientY, side: "remote", entry })}
              onDragStart={(entry, event) => startDrag("remote", entry, event)}
              onDrop={(entry) => dropOn("remote", entry)}
              onFolderHover={(path) => setDropTarget(path)}
              dropTarget={dropTarget}
              emptyHint={remoteWritable ? "把本机文件拖到这里即可上传" : "该共享目录为只读，可下载但不可写入"}
              headerExtra={
                <Select className="file-pane-selector" value={remoteProject} onChange={(event) => { setRemoteProject(event.target.value); void loadRemote(event.target.value, "", true); }} aria-label="对端项目">
                  {peerProjects.map((project) => <option key={project.id} value={project.id}>{project.name}{project.file_write ? " · 可写" : ""}</option>)}
                </Select>
              }
            />
          ) : (
            <EmptyState icon={<FolderOpen24Regular />} title="未连接对端" text="先在主机总览连接设备，再回来浏览对端文件" />
          )}
        </div>
      </div>

      <ContextMenu at={menu} onClose={() => setMenu(null)}>{contextItems()}</ContextMenu>

      <PromptDialog
        open={!!prompt}
        title={prompt?.kind === "rename" ? "重命名" : "新建文件夹"}
        label="名称"
        initialValue={prompt?.name || "新建文件夹"}
        submitLabel={prompt?.kind === "rename" ? "保存" : "创建"}
        onClose={() => setPrompt(null)}
        onSubmit={(value) => void submitPrompt(value)}
      />

      <AppDialog
        open={editor.open}
        onClose={() => setEditor({ ...editor, open: false })}
        title={<>
          <span>{editor.entry?.name || "编辑文件"}</span>
          <Badge size="small" appearance="outline" style={{ marginInlineStart: 8 }}>{editor.side === "local" ? "本机" : "对端"}</Badge>
        </>}
        size="xlarge"
        footer={<>
          <Text className={styles.meta}>{formatBytes(editor.size)} · Ctrl+S 保存</Text>
          <span style={{ flex: 1 }} />
          <Button appearance="secondary" onClick={() => setEditor({ ...editor, open: false })}>关闭</Button>
          <Button appearance="primary" icon={<Save24Regular />} disabled={editor.loading || editor.saving || (editor.side === "remote" && !remoteWritable)} onClick={() => void saveEditor()}>保存</Button>
        </>}
      >
        {editor.loading ? <Spinner label="正在读取文件" /> : (
          <div className={styles.editor}>
            <CodeEditor value={editor.content} readOnly={editor.side === "remote" && !remoteWritable} dark={document.documentElement.dataset.theme === "dark"}
              onChange={(value) => setEditor((current) => ({ ...current, content: value }))} onSave={() => void saveEditor()} />
          </div>
        )}
        {editor.error ? <MessageBar intent="error">{editor.error}</MessageBar> : null}
      </AppDialog>

    </div>
  );
}
