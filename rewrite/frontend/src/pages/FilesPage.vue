<script setup lang="ts">
import { computed, defineAsyncComponent, inject, nextTick, onMounted, onUnmounted, ref, watch } from "vue";
import { usePage } from "../composables/usePage";
import type { Workspace } from "../composables/useWorkspace";
import AppIcon from "../components/AppIcon.vue";
import Button from "../components/ui/Button.vue";
import Dialog from "../components/ui/Dialog.vue";
import Input from "../components/ui/Input.vue";
import Breadcrumb from "../components/ui/Breadcrumb.vue";
import EmptyState from "../components/ui/EmptyState.vue";
import ContextMenu from "../components/ContextMenu.vue";
import type { MenuItem } from "../components/ContextMenu.vue";
import { fileRoots, localFiles, remoteFiles, localMkdir, localRename, localDelete, remoteFileOp, uploadFile, downloadFile, uploadPath, downloadPath, readLocalText, writeLocalText, readRemoteText, writeRemoteText, localCopy, localMove, remoteCopy, remoteMove, remoteTransfer, quickSyncPreview, quickSync, cancelFileTransfer, type FileEntry, type FileListing, type FileRoot } from "../api";

const CodeEditor = defineAsyncComponent(() => import("../components/ui/CodeEditor.vue"));
const { s, page, human, notify, active, command } = usePage();
const workspace = inject<Workspace | null>("workspace", null);
const browserMode = typeof window !== "undefined" && !(window as any).go;

function openHostTerminal() {
  if (!s.peer) return;
  const device = s.devices.find((item) => item.id === s.peer?.id);
  void workspace?.openTerminal({
    key: s.peer.id,
    name: s.peer.name,
    address: device?.address || "",
    online: true,
  });
}
const roots = ref<FileRoot[]>([]);
const localPath = ref("");
const localListing = ref<FileListing | null>(null);
const localSelection = ref<string[]>([]);
const remoteProject = ref("");
const remotePath = ref("");
const remoteListing = ref<FileListing | null>(null);
const remoteSelection = ref<string[]>([]);
const loadingLocal = ref(false);
const loadingRemote = ref(false);
const transferring = ref(false);
type QueueTask = { id: number; label: string; status: "pending" | "running" | "done" | "failed"; error?: string; run: () => Promise<void> };
const queue = ref<QueueTask[]>([]);
const queueRunning = ref(false);
const queuePaused = ref(false);
let queueSeq = 0;
const editor = ref<{ side: "local" | "remote"; path: string; name: string; content: string; original: string; hash: string; saving: boolean } | null>(null);
const clipboard = ref<{ side: "local" | "remote"; project?: string; mode: "copy" | "cut"; entries: FileEntry[] } | null>(null);
const drag = ref<{ side: "local" | "remote"; project?: string; entries: FileEntry[]; copy: boolean } | null>(null);
const dragOver = ref("");
const activeSide = ref<"local" | "remote">("local");
const localListEl = ref<HTMLElement | null>(null);
const remoteListEl = ref<HTMLElement | null>(null);
const marqueeBox = ref<{ left: number; top: number; width: number; height: number } | null>(null);
let marqueeState: { side: "local" | "remote"; startX: number; startY: number; base: string[] } | null = null;
const queueOpen = ref(false);
const searchLocal = ref("");
const searchRemote = ref("");
const activeSearch = computed({
  get: () => (activeSide.value === "local" ? searchLocal.value : searchRemote.value),
  set: (value: string) => {
    if (activeSide.value === "local") searchLocal.value = value;
    else searchRemote.value = value;
  },
});
const historyLocal = ref<string[]>([]);
const historyLocalIndex = ref(-1);
const historyRemote = ref<string[]>([]);
const historyRemoteIndex = ref(-1);
const renaming = ref<{ side: "local" | "remote"; path: string; name: string; original: string } | null>(null);
const syncOpen = ref(false);
const syncMode = ref<"project" | "quick">("project");
const syncDirection = ref("push");
const syncMirror = ref(false);
const syncSnapshot = ref(false);
const menu = ref<{ x: number; y: number; side: "local" | "remote"; entry: FileEntry | null } | null>(null);
const textExtensions = new Set(["txt", "md", "py", "js", "ts", "json", "yaml", "yml", "toml", "ini", "cfg", "sh", "ps1", "c", "h", "cpp", "java", "go", "rs", "sql", "csv", "log"]);
let localLast = -1;
let remoteLast = -1;
let localAnchor = -1;
let remoteAnchor = -1;

async function loadLocal(path: string, record = true) {
  if (!path || loadingLocal.value) return;
  loadingLocal.value = true;
  try {
    localListing.value = await localFiles(path);
    localPath.value = localListing.value.path;
    localSelection.value = [];
    localLast = -1;
    if (record && historyLocal.value[historyLocalIndex.value] !== localListing.value.path) {
      historyLocal.value = [...historyLocal.value.slice(0, historyLocalIndex.value + 1), localListing.value.path].slice(-60);
      historyLocalIndex.value = historyLocal.value.length - 1;
    }
  } catch (e) {
    notify(String(e));
  } finally {
    loadingLocal.value = false;
  }
}

async function loadRemote(path: string, record = true) {
  if (!remoteProject.value || loadingRemote.value) return;
  loadingRemote.value = true;
  try {
    remoteListing.value = await remoteFiles(remoteProject.value, path);
    remotePath.value = remoteListing.value.path;
    remoteSelection.value = [];
    remoteLast = -1;
    if (record && historyRemote.value[historyRemoteIndex.value] !== remoteListing.value.path) {
      historyRemote.value = [...historyRemote.value.slice(0, historyRemoteIndex.value + 1), remoteListing.value.path].slice(-60);
      historyRemoteIndex.value = historyRemote.value.length - 1;
    }
  } catch (e) {
    notify(String(e));
  } finally {
    loadingRemote.value = false;
  }
}

function fileIcon(entry: FileEntry): string {
  if (entry.dir) return "folder";
  const ext = entry.name.toLowerCase().split(".").pop() || "";
  if (["png", "jpg", "jpeg", "gif", "webp", "svg", "bmp", "ico"].includes(ext)) return "image";
  if (["zip", "rar", "7z", "tar", "gz"].includes(ext)) return "archive";
  if (["js", "ts", "json", "py", "go", "rs", "c", "cpp", "h", "java", "html", "css", "sh", "ps1", "yml", "yaml", "toml"].includes(ext)) return "code";
  if (["txt", "md", "log", "pdf", "doc", "docx", "xls", "xlsx", "ppt", "pptx"].includes(ext)) return "file-text";
  return "file";
}

function sortEntries(listing: FileListing | null, search: string) {
  const keyword = search.trim().toLowerCase();
  const entries = (listing?.entries || []).filter((entry) => !keyword || entry.name.toLowerCase().includes(keyword));
  return [...entries].sort((a, b) => {
    if (a.dir !== b.dir) return a.dir ? -1 : 1;
    return a.name.localeCompare(b.name, "zh-CN", { numeric: true });
  });
}

const localEntries = computed(() => sortEntries(localListing.value, searchLocal.value));
const remoteEntries = computed(() => sortEntries(remoteListing.value, searchRemote.value));

const GRID_MIN = 96;
const GRID_GAP = 2;
const TILE_H = 94;
const GRID_PAD = 8;
const localScroll = ref(0);
const remoteScroll = ref(0);
const localViewport = ref({ width: 0, height: 0 });
const remoteViewport = ref({ width: 0, height: 0 });

function gridWindow(total: number, scroll: number, viewport: { width: number; height: number }) {
  const width = viewport.width || 600;
  const columns = Math.max(1, Math.floor((width - GRID_PAD * 2 + GRID_GAP) / (GRID_MIN + GRID_GAP)));
  const rowHeight = TILE_H + GRID_GAP;
  const rows = Math.ceil(total / columns);
  const offset = Math.max(0, scroll - GRID_PAD);
  const first = Math.max(0, Math.floor(offset / rowHeight) - 2);
  const visible = Math.ceil((viewport.height || 600) / rowHeight) + 4;
  const last = Math.min(rows, first + visible);
  return {
    columns,
    start: Math.min(total, first * columns),
    end: Math.min(total, last * columns),
    top: first * rowHeight,
    bottom: Math.max(0, (rows - last) * rowHeight),
  };
}

const localWindow = computed(() => gridWindow(localEntries.value.length, localScroll.value, localViewport.value));
const remoteWindow = computed(() => gridWindow(remoteEntries.value.length, remoteScroll.value, remoteViewport.value));
const localVisibleEntries = computed(() => localEntries.value.slice(localWindow.value.start, localWindow.value.end));
const remoteVisibleEntries = computed(() => remoteEntries.value.slice(remoteWindow.value.start, remoteWindow.value.end));

function trackScroll(side: "local" | "remote", event: Event) {
  const value = (event.target as HTMLElement).scrollTop;
  if (side === "local") localScroll.value = value;
  else remoteScroll.value = value;
}
function resetScroll(side: "local" | "remote") {
  const list = side === "local" ? localListEl.value : remoteListEl.value;
  if (list) list.scrollTop = 0;
  if (side === "local") localScroll.value = 0;
  else remoteScroll.value = 0;
}

watch([localPath, searchLocal], () => resetScroll("local"));
watch([remotePath, remoteProject, searchRemote], () => resetScroll("remote"));

const localRootPath = computed(() => {
  const path = localPath.value.toLowerCase().replace(/\\+$/, "");
  return (
    roots.value
      .filter((root) => {
        const base = root.path.toLowerCase().replace(/\\+$/, "");
        return path === base || path.startsWith(base + "\\");
      })
      .sort((a, b) => b.path.length - a.path.length)[0]?.path || ""
  );
});
function switchLocalRoot(event: Event) {
  const path = (event.target as HTMLSelectElement).value;
  if (path) void navigateLocal(path);
}

type Crumb = { label: string; path: string };
function localCrumbs(): Crumb[] {
  const normalized = (localPath.value || "").replace(/\//g, "\\").replace(/\\+$/, "");
  if (!normalized) return [];
  const parts = normalized.split("\\").filter(Boolean);
  const crumbs: Crumb[] = [];
  let current = "";
  for (const part of parts) {
    current = current ? current + "\\" + part : part + "\\";
    crumbs.push({ label: part === parts[0] ? part : part, path: current });
  }
  return crumbs;
}
function remoteCrumbs(): Crumb[] {
  const normalized = (remotePath.value || "").replace(/^\/+|\/+$/g, "");
  if (!normalized || normalized === ".") return [];
  const crumbs: Crumb[] = [];
  let current = "";
  for (const part of normalized.split("/")) {
    current = current ? current + "/" + part : part;
    crumbs.push({ label: part, path: current });
  }
  return crumbs;
}
function navigateLocal(path: string) {
  activeSide.value = "local";
  void loadLocal(path, true);
}
function navigateRemote(project: string, path: string) {
  activeSide.value = "remote";
  remoteProject.value = project;
  void loadRemote(path, true);
}
const savedSplit = Number(typeof localStorage !== "undefined" ? localStorage.getItem("lps.files.split") : "");
const splitRatio = ref(savedSplit >= 0.2 && savedSplit <= 0.8 ? savedSplit : 0.5);
const splitStyle = computed(() => ({ flex: "0 0 " + (splitRatio.value * 100).toFixed(3) + "%" }));
function dragSplit(event: PointerEvent) {
  const container = (event.currentTarget as HTMLElement).parentElement;
  if (!container) return;
  const rect = container.getBoundingClientRect();
  const move = (moveEvent: PointerEvent) => {
    const ratio = (moveEvent.clientX - rect.left) / rect.width;
    splitRatio.value = Math.min(0.8, Math.max(0.2, ratio));
  };
  const up = () => {
    window.removeEventListener("pointermove", move);
    window.removeEventListener("pointerup", up);
    document.body.style.cursor = "";
    try {
      localStorage.setItem("lps.files.split", String(splitRatio.value));
    } catch {}
  };
  document.body.style.cursor = "col-resize";
  window.addEventListener("pointermove", move);
  window.addEventListener("pointerup", up);
}

function backLocal() {
  if (historyLocalIndex.value <= 0) return;
  historyLocalIndex.value--;
  void loadLocal(historyLocal.value[historyLocalIndex.value], false);
}
function forwardLocal() {
  if (historyLocalIndex.value >= historyLocal.value.length - 1) return;
  historyLocalIndex.value++;
  void loadLocal(historyLocal.value[historyLocalIndex.value], false);
}
function backRemote() {
  if (historyRemoteIndex.value <= 0) return;
  historyRemoteIndex.value--;
  void loadRemote(historyRemote.value[historyRemoteIndex.value], false);
}
function forwardRemote() {
  if (historyRemoteIndex.value >= historyRemote.value.length - 1) return;
  historyRemoteIndex.value++;
  void loadRemote(historyRemote.value[historyRemoteIndex.value], false);
}

function upLocal() {
  if (localListing.value?.parent) void loadLocal(localListing.value.parent);
}

function upRemote() {
  if (remoteListing.value?.parent !== undefined && remoteListing.value.parent !== "") {
    void loadRemote(remoteListing.value.parent);
  }
}

function marqueeSelection(side: "local" | "remote") {
  return side === "local" ? localSelection : remoteSelection;
}

function startMarquee(event: MouseEvent, side: "local" | "remote") {
  if (event.button !== 0) return;
  const target = event.target as HTMLElement | null;
  if (!target || target.closest(".exp-tile, button, input, select, label, .pane-empty-state")) return;
  const list = side === "local" ? localListEl.value : remoteListEl.value;
  if (!list) return;
  const rect = list.getBoundingClientRect();
  if (event.clientX > rect.right - 16 || event.clientY > rect.bottom - 16) return;
  activeSide.value = side;
  const additive = event.ctrlKey || event.metaKey;
  const current = marqueeSelection(side);
  marqueeState = {
    side,
    startX: event.clientX,
    startY: event.clientY,
    base: additive ? [...current.value] : [],
  };
  if (!additive) current.value = [];
  marqueeBox.value = { left: event.clientX, top: event.clientY, width: 0, height: 0 };
  window.addEventListener("mousemove", moveMarquee);
  window.addEventListener("mouseup", endMarquee, { once: true });
  event.preventDefault();
}

function moveMarquee(event: MouseEvent) {
  if (!marqueeState) return;
  const { side, startX, startY, base } = marqueeState;
  const left = Math.min(startX, event.clientX);
  const top = Math.min(startY, event.clientY);
  const width = Math.abs(event.clientX - startX);
  const height = Math.abs(event.clientY - startY);
  marqueeBox.value = { left, top, width, height };
  const list = side === "local" ? localListEl.value : remoteListEl.value;
  if (!list) return;
  const hits: string[] = [];
  list.querySelectorAll<HTMLElement>(".exp-tile[data-path]").forEach((tile) => {
    const rect = tile.getBoundingClientRect();
    if (rect.right < left || rect.left > left + width || rect.bottom < top || rect.top > top + height) return;
    const path = tile.dataset.path;
    if (path) hits.push(path);
  });
  marqueeSelection(side).value = Array.from(new Set([...base, ...hits]));
}

function endMarquee() {
  marqueeState = null;
  marqueeBox.value = null;
  window.removeEventListener("mousemove", moveMarquee);
}

function selectEntry(entries: FileEntry[], index: number, event: MouseEvent, side: "local" | "remote") {  activeSide.value = side;
  const selected = side === "local" ? localSelection : remoteSelection;
  const last = side === "local" ? localLast : remoteLast;
  const all = entries.map((entry) => entry.path);
  if (event.shiftKey && last >= 0) {
    const start = Math.min(last, index);
    const end = Math.max(last, index);
    selected.value = all.slice(start, end + 1);
  } else if (event.ctrlKey || event.metaKey) {
    selected.value = selected.value.includes(all[index])
      ? selected.value.filter((path) => path !== all[index])
      : [...selected.value, all[index]];
  } else {
    selected.value = [all[index]];
  }
  if (side === "local") {
    localLast = index;
    if (!event.shiftKey) localAnchor = index;
  } else {
    remoteLast = index;
    if (!event.shiftKey) remoteAnchor = index;
  }
}

function openEntry(entry: FileEntry, side: "local" | "remote") {
  activeSide.value = side;
  if (entry.dir) {
    if (side === "local") void loadLocal(entry.path, true);
    else void loadRemote(entry.path, true);
    return;
  }
  void openFile(entry, side);
}

function isTextFile(entry: FileEntry) {
  const ext = entry.name.toLowerCase().split(".").pop() || "";
  return textExtensions.has(ext);
}

async function openFile(entry: FileEntry, side: "local" | "remote") {
  if (!isTextFile(entry)) {
    notify("该文件不是支持的文本类型，可下载后用外部编辑器打开");
    return;
  }
  if (entry.size > 2 * 1024 * 1024) {
    notify("文本文件超过 2 MiB，请下载后编辑");
    return;
  }
  try {
    const file = side === "local" ? await readLocalText(entry.path) : await readRemoteText(remoteProject.value, entry.path);
    editor.value = {
      side,
      path: entry.path,
      name: entry.name,
      content: file.content,
      original: file.content,
      hash: file.hash,
      saving: false,
    };
  } catch (e) {
    notify(String(e));
  }
}

function editorDirty() {
  return !!editor.value && editor.value.content !== editor.value.original;
}

function closeEditor() {
  if (!editor.value) return;
  if (editorDirty() && !window.confirm("放弃未保存的修改？")) return;
  editor.value = null;
}

async function saveEditor() {
  const current = editor.value;
  if (!current || current.saving) return;
  if (current.side === "remote" && !remoteWritable()) {
    notify("该共享目录不可写，不能保存");
    return;
  }
  if (current.content === current.original) return;
  current.saving = true;
  try {
    if (current.side === "local") await writeLocalText(current.path, current.content, current.hash);
    else await writeRemoteText(remoteProject.value, current.path, current.content, current.hash);
    const file = current.side === "local" ? await readLocalText(current.path) : await readRemoteText(remoteProject.value, current.path);
    current.content = file.content;
    current.original = file.content;
    current.hash = file.hash;
    current.saving = false;
    if (current.side === "local") await loadLocal(localPath.value, false);
    else await loadRemote(remotePath.value, false);
  } catch (e) {
    current.saving = false;
    notify(String(e));
  }
}

function remoteWritable() {
  return !!remoteProject.value && !!s.peer;
}

function openMenu(side: "local" | "remote", entry: FileEntry | null, event: MouseEvent) {
  menu.value = { x: event.clientX, y: event.clientY, side, entry };
}

function canWrite(side: "local" | "remote") {
  return side === "local" || remoteWritable();
}

function refreshSide(side: "local" | "remote") {
  menu.value = null;
  if (side === "local") void loadLocal(localPath.value, false);
  else void loadRemote(remotePath.value, false);
}

function selectedEntries(side: "local" | "remote") {
  const listing = side === "local" ? localListing.value : remoteListing.value;
  const selected = side === "local" ? localSelection.value : remoteSelection.value;
  return (listing?.entries || []).filter((entry) => selected.includes(entry.path));
}

function remoteTarget(name: string) {
  return remotePath.value ? `${remotePath.value}/${name}` : name;
}

function localTarget(name: string) {
  return `${localPath.value.replace(/[\\/]+$/, "")}\\${name}`;
}

function enqueueTransfer(label: string, run: () => Promise<void>) {
  queue.value.push({ id: ++queueSeq, label, status: "pending", run });
  void drainQueue();
}

async function drainQueue() {
  if (queueRunning.value || queuePaused.value) return;
  queueRunning.value = true;
  transferring.value = true;
  try {
    while (!queuePaused.value) {
      const task = queue.value.find((item) => item.status === "pending");
      if (!task) break;
      task.status = "running";
      try {
        await task.run();
        task.status = "done";
      } catch (e) {
        task.status = "failed";
        task.error = String(e);
      }
    }
  } finally {
    queueRunning.value = false;
    transferring.value = false;
    await loadLocal(localPath.value, false);
    if (remoteProject.value) await loadRemote(remotePath.value, false);
  }
}

function pauseQueue() {
  queuePaused.value = true;
}

function resumeQueue() {
  queuePaused.value = false;
  void drainQueue();
}

async function cancelQueueCurrent() {
  queuePaused.value = true;
  await cancelFileTransfer();
}

function clearQueue() {
  queue.value = queue.value.filter((task) => task.status === "pending" || task.status === "running");
}

async function uploadEntries(entries: FileEntry[]) {
  if (!remoteProject.value) {
    notify("请先连接设备");
    return;
  }
  if (!remoteWritable()) {
    notify("该共享目录不可写，不能上传");
    return;
  }
  if (!entries.length) return;
  if (!window.confirm(`上传 ${entries.length} 项到 ${remotePath.value || "共享根"}？同名文件会覆盖。`)) return;
  const project = remoteProject.value;
  const base = remotePath.value;
  for (const entry of entries) {
    enqueueTransfer(`上传 ${entry.name}`, async () => {
      if (entry.dir) await uploadPath(project, base, entry.path, true);
      else await uploadFile(project, base ? `${base}/${entry.name}` : entry.name, entry.path, true);
    });
  }
  queueOpen.value = true;
}

async function downloadEntries(entries: FileEntry[]) {
  if (!remoteProject.value) {
    notify("请先连接设备");
    return;
  }
  if (!entries.length) return;
  if (!window.confirm(`下载 ${entries.length} 项到 ${localPath.value}？同名文件会覆盖。`)) return;
  const project = remoteProject.value;
  const localBase = localPath.value;
  for (const entry of entries) {
    enqueueTransfer(`下载 ${entry.name}`, async () => {
      if (entry.dir) await downloadPath(project, entry.path, localBase, true, true);
      else await downloadFile(project, entry.path, targetJoin("local", localBase, entry.name), true);
    });
  }
  queueOpen.value = true;
}

function uploadSelected() {
  void uploadEntries(selectedEntries("local"));
}

function downloadSelected() {
  void downloadEntries(selectedEntries("remote"));
}

function uploadOne(entry: FileEntry) {
  menu.value = null;
  void uploadEntries([entry]);
}

function downloadOne(entry: FileEntry) {
  menu.value = null;
  void downloadEntries([entry]);
}

function copySelection(side: "local" | "remote", mode: "copy" | "cut", entry?: FileEntry | null) {
  let entries = selectedEntries(side);
  if (entry && !entries.some((item) => item.path === entry.path)) entries = [entry];
  if (!entries.length) return;
  clipboard.value = { side, project: side === "remote" ? remoteProject.value : undefined, mode, entries: entries.map((item) => ({ ...item })) };
  menu.value = null;
}

async function pasteClipboard(side: "local" | "remote") {
  const clip = clipboard.value;
  menu.value = null;
  if (!clip || !clip.entries.length) return;
  const targetDir = side === "local" ? localPath.value : remotePath.value;
  if (!window.confirm(`${clip.mode === "cut" ? "移动" : "复制"} ${clip.entries.length} 项到当前目录？同名项会报错。`)) return;
  if (clip.side === "remote" && side === "remote" && clip.project && clip.project !== remoteProject.value) {
    if (!remoteWritable()) {
      notify("该共享目录不可写，不能写入");
      return;
    }
    const targetProject = remoteProject.value;
    const sourceProject = clip.project || "";
    const mode = clip.mode;
    const remoteBase = remotePath.value;
    for (const entry of clip.entries) {
      const destination = remoteBase ? `${remoteBase}/${entry.name}` : entry.name;
      enqueueTransfer(`${mode === "cut" ? "移动" : "复制"} ${entry.name}`, () =>
        remoteTransfer(sourceProject, entry.path, targetProject, destination, mode === "cut"),
      );
    }
    if (clip.mode === "cut") clipboard.value = null;
    return;
  }
  await transferItems(clip.side, clip.mode, clip.entries, side, targetDir, clip.project);
  if (clip.mode === "cut") clipboard.value = null;
}

function targetJoin(side: "local" | "remote", dir: string, name: string) {
  return side === "remote" ? (dir ? `${dir}/${name}` : name) : `${dir.replace(/[\\/]+$/, "")}\\${name}`;
}

function startDrag(side: "local" | "remote", entry: FileEntry, event: DragEvent) {
  let entries = selectedEntries(side);
  if (!entries.some((item) => item.path === entry.path)) entries = [entry];
  drag.value = { side, project: side === "remote" ? remoteProject.value : undefined, entries: entries.map((item) => ({ ...item })), copy: event.ctrlKey };
  if (event.dataTransfer) {
    event.dataTransfer.effectAllowed = "copyMove";
    event.dataTransfer.setData("text/plain", entry.name);
  }
}

async function dropOn(side: "local" | "remote", entry: FileEntry | null) {
  const current = drag.value;
  dragOver.value = "";
  if (!current) return;
  if (entry && !entry.dir) {
    notify("请拖到目录或空白处");
    return;
  }
  const targetDir = entry ? entry.path : side === "local" ? localPath.value : remotePath.value;
  const mode = current.side === side ? (current.copy ? "copy" : "cut") : "copy";
  drag.value = null;
  if (mode === "cut" && !window.confirm(`移动 ${current.entries.length} 项到 ${targetDir}？`)) return;
  await transferItems(current.side, mode, current.entries, side, targetDir, current.project);
}

async function runTransferEntry(
  sourceSide: "local" | "remote",
  mode: "copy" | "cut",
  entry: FileEntry,
  targetSide: "local" | "remote",
  targetDir: string,
  targetProject: string,
  sourceProject?: string,
) {
  const destination = targetJoin(targetSide, targetDir, entry.name);
  if (sourceSide === targetSide) {
    if (targetSide === "local") {
      if (mode === "cut") await localMove(entry.path, destination);
      else await localCopy(entry.path, destination);
    } else {
      if (sourceProject && sourceProject !== targetProject) {
        await remoteTransfer(sourceProject, entry.path, targetProject, destination, mode === "cut");
      } else if (mode === "cut") await remoteMove(targetProject, entry.path, destination);
      else await remoteCopy(targetProject, entry.path, destination);
    }
  } else if (sourceSide === "local") {
    if (entry.dir) await uploadPath(targetProject, targetDir, entry.path, true);
    else await uploadFile(targetProject, destination, entry.path, true);
    if (mode === "cut") await localDelete(entry.path);
  } else {
    const remoteSource = sourceProject || targetProject;
    if (entry.dir) await downloadPath(remoteSource, entry.path, targetDir, true, true);
    else await downloadFile(remoteSource, entry.path, destination, true);
    if (mode === "cut") await remoteFileOp(remoteSource, "delete", entry.path);
  }
}

function transferItems(
  sourceSide: "local" | "remote",
  mode: "copy" | "cut",
  entries: FileEntry[],
  targetSide: "local" | "remote",
  targetDir: string,
  sourceProject?: string,
) {
  if (!entries.length) return;
  if (targetSide === "remote" && !remoteProject.value) {
    notify("请先连接设备");
    return;
  }
  if (targetSide === "remote" && !remoteWritable()) {
    notify("该共享目录不可写，不能写入");
    return;
  }
  const targetProject = remoteProject.value;
  for (const entry of entries) {
    enqueueTransfer(`${mode === "cut" ? "移动" : "复制"} ${entry.name}`, () =>
      runTransferEntry(sourceSide, mode, entry, targetSide, targetDir, targetProject, sourceProject),
    );
  }
}

function focusRenameInput() {
  void nextTick(() => {
    const input = document.querySelector<HTMLInputElement>(".rename-input");
    input?.focus();
    input?.select();
  });
}
const activePaths = computed(() => (activeSide.value === "local" ? localSelection.value : remoteSelection.value));
const activeEntryList = computed(() => selectedEntries(activeSide.value));
const canPaste = computed(() => !!clipboard.value?.entries.length);
const queuePending = computed(() => queue.value.filter((task) => task.status === "pending").length);
const queueFailed = computed(() => queue.value.filter((task) => task.status === "failed").length);
const queueDone = computed(() => queue.value.filter((task) => task.status === "done").length);
const transferPercent = computed(() => {
  const transfer = s.file_transfer;
  const total = transfer.file_total > 0 ? transfer.file_total : transfer.total;
  const done = transfer.file_total > 0 ? transfer.file_done : transfer.done;
  if (!total || total <= 0) return 0;
  return Math.min(100, Math.round((done / total) * 100));
});
function queueStateLabel(status: QueueTask["status"]) {
  if (status === "running") return "进行中";
  if (status === "done") return "完成";
  if (status === "failed") return "失败";
  return "等待";
}
function retryQueueTask(task: QueueTask) {
  task.status = "pending";
  task.error = undefined;
  queuePaused.value = false;
  void drainQueue();
}

function beginRename(side: "local" | "remote", entry: FileEntry) {
  if (!canWrite(side)) {
    notify("该共享目录不可写，不能写入");
    return;
  }
  menu.value = null;
  renaming.value = { side, path: entry.path, name: entry.name, original: entry.name };
  focusRenameInput();
}

async function commitRename() {
  const current = renaming.value;
  if (!current) return;
  renaming.value = null;
  const name = current.name.trim();
  if (!name || name === current.original) return;
  const listing = current.side === "local" ? localListing.value : remoteListing.value;
  if (listing?.entries.some((entry) => entry.path !== current.path && entry.name.toLowerCase() === name.toLowerCase())) {
    notify("同名文件或文件夹已存在");
    renaming.value = current;
    focusRenameInput();
    return;
  }
  try {
    if (current.side === "local") await localRename(current.path, name);
    else await remoteFileOp(remoteProject.value, "rename", current.path, name);
    if (current.side === "local") await loadLocal(localPath.value, false);
    else await loadRemote(remotePath.value, false);
  } catch (e) {
    const text = String(e).replace(/^Error: /, "");
    notify(text.includes("Access is denied") ? "无法重命名：文件被占用或没有权限" : text);
  }
}

function cancelRename() {
  renaming.value = null;
}

function openSelected(side: "local" | "remote") {
  const entry = selectedEntries(side)[0];
  if (entry) openEntry(entry, side);
}

function selectAll(side: "local" | "remote") {
  const entries = side === "local" ? localEntries.value : remoteEntries.value;
  if (side === "local") localSelection.value = entries.map((entry) => entry.path);
  else remoteSelection.value = entries.map((entry) => entry.path);
}

async function createFolder(side: "local" | "remote") {
  if (!canWrite(side)) {
    notify("该共享目录不可写，不能写入");
    return;
  }
  const listing = side === "local" ? localListing.value : remoteListing.value;
  const taken = new Set((listing?.entries || []).map((entry) => entry.name.toLowerCase()));
  let name = "新建文件夹";
  for (let index = 2; taken.has(name.toLowerCase()); index++) name = `新建文件夹 (${index})`;
  const base = side === "local" ? localPath.value : remotePath.value;
  try {
    if (side === "local") {
      await localMkdir(base, name);
    } else {
      await remoteFileOp(remoteProject.value, "mkdir", base ? `${base}/${name}` : name);
    }
    if (side === "local") await loadLocal(localPath.value, false);
    else await loadRemote(remotePath.value, false);
    const path = side === "local" ? localTarget(name) : remoteTarget(name);
    renaming.value = { side, path, name, original: name };
    focusRenameInput();
  } catch (e) {
    notify(String(e));
  }
}

async function deleteSelected(side: "local" | "remote") {
  const entries = selectedEntries(side);
  if (!entries.length) return;
  if (!canWrite(side)) {
    notify("该共享目录不可写，不能写入");
    return;
  }
  const message =
    side === "local"
      ? `将 ${entries.length} 项移到回收站？`
      : `永久删除对端的 ${entries.length} 项？此操作不可撤销。`;
  if (!window.confirm(message)) return;
  try {
    for (const entry of entries) {
      if (side === "local") await localDelete(entry.path);
      else await remoteFileOp(remoteProject.value, "delete", entry.path);
    }
    if (side === "local") await loadLocal(localPath.value, false);
    else await loadRemote(remotePath.value, false);
  } catch (e) {
    notify(String(e));
  }
}

function copyActive(mode: "copy" | "cut") {
  copySelection(activeSide.value, mode);
}
function pasteActive() {
  void pasteClipboard(activeSide.value);
}
function renameActive() {
  const entry = activeEntryList.value[0];
  if (entry) beginRename(activeSide.value, entry);
}
function deleteActive() {
  void deleteSelected(activeSide.value);
}
function newFolderActive() {
  void createFolder(activeSide.value);
}
const menuItems = computed<MenuItem[]>(() => {
  const current = menu.value;
  if (!current) return [];
  const entry = current.entry;
  const side = current.side;
  const items: MenuItem[] = [];
  if (entry) {
    items.push({
      label: entry.dir ? "打开" : "编辑",
      icon: entry.dir ? "folder-open" : "file-text",
      action: () => {
        openEntry(entry, side);
        menu.value = null;
      },
    });
    if (side === "local" && remoteProject.value && remoteWritable()) {
      items.push({ label: "上传到对端", icon: "upload", action: () => uploadOne(entry) });
    }
    if (side === "remote") {
      items.push({ label: "下载到本地", icon: "download", action: () => downloadOne(entry) });
    }
    items.push({ separator: true });
    items.push({ label: "复制", icon: "copy", shortcut: "Ctrl+C", action: () => copySelection(side, "copy", entry) });
    items.push({ label: "剪切", icon: "cut", shortcut: "Ctrl+X", action: () => copySelection(side, "cut", entry) });
    items.push({ label: "重命名", icon: "edit", shortcut: "F2", disabled: !canWrite(side), action: () => beginRename(side, entry) });
    items.push({ label: "删除", icon: "trash", shortcut: "Delete", danger: true, disabled: !canWrite(side), action: () => void deleteSelected(side) });
    items.push({ separator: true });
    items.push({
      label: "复制路径",
      icon: "copy",
      action: () => {
        const full = side === "local" ? entry.path : entry.path;
        navigator.clipboard?.writeText(full).catch(() => {});
        menu.value = null;
      },
    });
    if (entry.dir && side === "local") {
      items.push({ label: "同步此文件夹", icon: "sync", action: () => { openSyncDialog(); menu.value = null; } });
    }
  } else {
    items.push({ label: "新建文件夹", icon: "folder-plus", action: () => void createFolder(side) });
    if (clipboard.value?.entries.length) {
      items.push({ label: "粘贴", icon: "paste", shortcut: "Ctrl+V", action: () => void pasteClipboard(side) });
    }
    items.push({ separator: true });
    if (s.peer) {
      items.push({ label: "同步此目录", icon: "sync", action: () => { openSyncDialog(); menu.value = null; } });
      items.push({ label: "打开终端", icon: "terminal", action: () => { openHostTerminal(); menu.value = null; } });
    }
    items.push({ label: "刷新", icon: "refresh", action: () => refreshSide(side) });
  }
  return items;
});

function selectIndex(side: "local" | "remote", index: number, extend = false) {
  const entries = side === "local" ? localEntries.value : remoteEntries.value;
  if (!entries.length) return;
  const target = Math.max(0, Math.min(entries.length - 1, index));
  const selection = side === "local" ? localSelection : remoteSelection;
  const anchor = side === "local" ? localAnchor : remoteAnchor;
  if (extend && anchor >= 0) {
    const start = Math.min(anchor, target);
    const end = Math.max(anchor, target);
    selection.value = entries.slice(start, end + 1).map((entry) => entry.path);
  } else {
    selection.value = [entries[target].path];
    if (side === "local") localAnchor = target;
    else remoteAnchor = target;
  }
  if (side === "local") localLast = target;
  else remoteLast = target;
  activeSide.value = side;
  const list = side === "local" ? localListEl.value : remoteListEl.value;
  const windowInfo = side === "local" ? localWindow.value : remoteWindow.value;
  if (list) {
    const rowHeight = TILE_H + GRID_GAP;
    const row = Math.floor(target / windowInfo.columns);
    const top = GRID_PAD + row * rowHeight;
    if (top < list.scrollTop + GRID_PAD || top + TILE_H > list.scrollTop + list.clientHeight - GRID_PAD) {
      list.scrollTop = Math.max(0, top - list.clientHeight / 2 + TILE_H / 2);
      if (side === "local") localScroll.value = list.scrollTop;
      else remoteScroll.value = list.scrollTop;
    }
  }
  void nextTick(() => {
    const tile = Array.from(list?.querySelectorAll<HTMLElement>(".exp-tile") || []).find(
      (node) => node.dataset.path === entries[target].path,
    );
    tile?.scrollIntoView({ block: "nearest" });
  });
}

function moveSelection(side: "local" | "remote", delta: number, extend = false) {
  const entries = side === "local" ? localEntries.value : remoteEntries.value;
  if (!entries.length) return;
  const selection = side === "local" ? localSelection : remoteSelection;
  let index = side === "local" ? localLast : remoteLast;
  if (index < 0) index = entries.findIndex((entry) => selection.value.includes(entry.path));
  if (index < 0) index = delta > 0 ? -1 : 0;
  selectIndex(side, index + delta, extend);
}

function onKeydown(event: KeyboardEvent) {
  if (page.value !== "files" || editor.value) return;
  const target = event.target as HTMLElement | null;
  if (target && ["INPUT", "TEXTAREA", "SELECT"].includes(target.tagName)) return;
  const side = activeSide.value;
  const ctrl = event.ctrlKey || event.metaKey;
  if (!ctrl) {
    if (event.key === "ArrowDown" || event.key === "ArrowRight") {
      moveSelection(side, 1, event.shiftKey);
      event.preventDefault();
    } else if (event.key === "ArrowUp" || event.key === "ArrowLeft") {
      moveSelection(side, -1, event.shiftKey);
      event.preventDefault();
    } else if (event.key === "Home") {
      selectIndex(side, 0, event.shiftKey);
      event.preventDefault();
    } else if (event.key === "End") {
      const entries = side === "local" ? localEntries.value : remoteEntries.value;
      selectIndex(side, entries.length - 1, event.shiftKey);
      event.preventDefault();
    } else if (event.key === "Enter") {
      openSelected(side);
      event.preventDefault();
    } else if (event.key === "Backspace") {
      if (side === "local") upLocal();
      else upRemote();
      event.preventDefault();
    } else if (event.key === "F2") {
      renameActive();
      event.preventDefault();
    } else if (event.key === "Delete") {
      deleteActive();
      event.preventDefault();
    } else if (event.key === "Escape") {
      if (renaming.value) cancelRename();
      else if (side === "local") localSelection.value = [];
      else remoteSelection.value = [];
    }
    return;
  }
  if (event.key.toLowerCase() === "a") {
    selectAll(side);
    event.preventDefault();
  } else if (event.key.toLowerCase() === "c") {
    copyActive("copy");
    event.preventDefault();
  } else if (event.key.toLowerCase() === "x") {
    copyActive("cut");
    event.preventDefault();
  } else if (event.key.toLowerCase() === "v" && clipboard.value) {
    pasteActive();
    event.preventDefault();
  }
}

let localResizeObserver: ResizeObserver | null = null;
let remoteResizeObserver: ResizeObserver | null = null;
function observeList(side: "local" | "remote") {
  const list = side === "local" ? localListEl.value : remoteListEl.value;
  if (!list) return null;
  const update = () => {
    const viewport = { width: list.clientWidth, height: list.clientHeight };
    if (side === "local") localViewport.value = viewport;
    else remoteViewport.value = viewport;
  };
  update();
  const observer = new ResizeObserver(update);
  observer.observe(list);
  return observer;
}

onMounted(() => {
  window.addEventListener("keydown", onKeydown);
  localResizeObserver = observeList("local");
  remoteResizeObserver = observeList("remote");
});
onUnmounted(() => {
  window.removeEventListener("keydown", onKeydown);
  localResizeObserver?.disconnect();
  remoteResizeObserver?.disconnect();
  endMarquee();
});

function relativeTo(root: string, target: string) {
  const base = root.replace(/\\/g, "/").replace(/\/+$/, "");
  const path = target.replace(/\\/g, "/").replace(/\/+$/, "");
  if (path === base) return "";
  if (!path.startsWith(base + "/")) return null;
  return path.slice(base.length + 1);
}

function currentLocalProject() {
  let best: { id: string; name: string; path: string } | null = null;
  for (const project of s.projects || []) {
    const rel = relativeTo(project.path, localPath.value);
    if (rel === null) continue;
    if (!best || project.path.length > best.path.length) best = project;
  }
  return best;
}

function openSyncDialog() {
  syncOpen.value = true;
  syncSnapshot.value = !!s.snapshot_available;
  syncMirror.value = false;
}

async function runSync() {
  if (transferring.value) return;
  if (!remoteProject.value) {
    notify("请先选择对端项目");
    return;
  }
  if (syncMode.value === "quick") {
    if (syncDirection.value === "push" && !remoteWritable()) {
      notify("该共享目录不可写，不能上传");
      return;
    }
    transferring.value = true;
    try {
      const plan = await quickSyncPreview(remoteProject.value, localPath.value, remotePath.value, syncDirection.value, syncMirror.value);
      const deletes = plan.deletes.length ? `；删除 ${plan.deletes.length} 项（${plan.deletes.slice(0, 5).join("、")}）${plan.deletes.length > 5 ? "…" : ""}` : "";
      const message = `快速同步：${plan.copy_files} 个文件，${human(plan.copy_bytes)}${deletes}。\n\n直接覆盖当前目录，不生成同步事务/备份；镜像删除不可撤销（本机删除进回收站）。继续？`;
      if (!window.confirm(message)) return;
      await quickSync(remoteProject.value, localPath.value, remotePath.value, syncDirection.value, syncMirror.value);
      notify("快速同步完成");
      await loadLocal(localPath.value, false);
      await loadRemote(remotePath.value, false);
      syncOpen.value = false;
    } catch (e) {
      notify(String(e));
    } finally {
      transferring.value = false;
    }
    return;
  }
  const project = currentLocalProject();
  if (!project) {
    notify("请先在本机项目目录内选择要同步的文件夹");
    return;
  }
  const rel = relativeTo(project.path, localPath.value);
  if (rel === null) {
    notify("当前目录不在项目内");
    return;
  }
  const remoteRel = remotePath.value.replace(/\\/g, "/").replace(/^\/+|\/+$/g, "");
  if (remoteRel !== rel) {
    notify(`请先让对端进入对应目录：${rel || "项目根目录"}`);
    return;
  }
  syncOpen.value = false;
  command({
    action: "prepare",
    kind: "project",
    project: project.id,
    remote: remoteProject.value,
    direction: syncDirection.value,
    mirror: syncMirror.value,
    snapshot: syncSnapshot.value && (syncDirection.value === "pull" || s.snapshot_available),
    selections: rel ? [rel] : [],
  });
}

onMounted(async () => {
  try {
    roots.value = await fileRoots();
  } catch (e) {
    notify(String(e));
    return;
  }
  const preferred = roots.value.find((root) => root.kind === "project") || roots.value[0];
  if (preferred) {
    await loadLocal(preferred.path);
  }
  if (s.peer?.projects.length) {
    remoteProject.value = s.peer.projects[0].id;
    await loadRemote("");
  }
});

watch(
  () => s.peer?.id,
  async () => {
    remoteListing.value = null;
    remotePath.value = "";
    remoteSelection.value = [];
    if (s.peer?.projects.length) {
      remoteProject.value = s.peer.projects[0].id;
      await loadRemote("");
    } else {
      remoteProject.value = "";
    }
  },
);
</script>

<template>
  <section v-show="page === 'files'" class="explorer files-page">
    <div class="exp-commandbar">
      <div class="relative w-full max-w-[320px]">
        <AppIcon name="search" :size="15" class="pointer-events-none absolute left-3 top-1/2 -translate-y-1/2 text-muted-foreground" />
        <Input
          v-model="activeSearch"
          class="h-9 pl-9 pr-9"
          :placeholder="activeSide === 'local' ? '搜索本机文件夹' : '搜索对端文件夹'"
          spellcheck="false"
        />
        <button
          v-if="activeSearch"
          class="absolute right-2 top-1/2 grid size-6 -translate-y-1/2 place-items-center rounded text-muted-foreground hover:bg-secondary hover:text-foreground"
          @click="activeSearch = ''"
        >
          <AppIcon name="x" :size="12" />
        </button>
      </div>
      <span class="cmd-grow"></span>
      <Button variant="ghost" size="icon" :class="queueOpen ? 'bg-secondary' : ''" title="传输队列" @click="queueOpen = !queueOpen">
        <AppIcon name="activity" :size="16" />
        <span v-if="queue.length" class="text-xs">{{ queuePending || queue.length }}</span>
      </Button>
    </div>
    <div class="exp-body">
      <div class="exp-panes">
        <section class="exp-pane" :class="{ active: activeSide === 'local' }" :style="splitStyle" @mousedown="activeSide = 'local'">
          <header class="pane-head">
            <AppIcon name="laptop" :size="16" class="pane-icon" />
            <select class="root-select" :value="localRootPath" title="切换本机位置" @change="switchLocalRoot">
              <option v-for="root in roots" :key="root.id" :value="root.path">{{ root.name }}</option>
            </select>
            <div class="pane-nav">
              <button :disabled="historyLocalIndex <= 0" title="后退" @click="backLocal"><AppIcon name="chevron-left" :size="16" /></button>
              <button :disabled="historyLocalIndex >= historyLocal.length - 1" title="前进" @click="forwardLocal"><AppIcon name="chevron-right" :size="16" /></button>
              <button :disabled="!localListing?.parent" title="上一级" @click="upLocal"><AppIcon name="arrow-up" :size="16" /></button>
            </div>
            <div class="pane-crumbs" :title="localPath">
              <Breadcrumb :items="localCrumbs()" :max="4" @navigate="navigateLocal" />
            </div>
          </header>

          <div
            ref="localListEl"
            class="pane-list"
            tabindex="0"
            @scroll.passive="trackScroll('local', $event)"
            @mousedown="startMarquee($event, 'local')"
            @contextmenu.prevent="openMenu('local', null, $event)"
            @dragover.prevent="dragOver = ''"
            @drop.prevent="dropOn('local', null)"
          >
            <div v-if="localWindow.top" class="grid-spacer" :style="{ height: localWindow.top + 'px' }"></div>
            <div
              v-for="(entry, index) in localVisibleEntries"
              :key="entry.path"
              class="exp-tile"
              :data-path="entry.path"
              :class="{ selected: localSelection.includes(entry.path), 'drop-target': dragOver === entry.path }"
              draggable="true"
              @click="selectEntry(localEntries, localWindow.start + index, $event, 'local')"
              @dblclick="openEntry(entry, 'local')"
              @contextmenu.prevent.stop="openMenu('local', entry, $event)"
              @dragstart="startDrag('local', entry, $event)"
              @dragover.prevent.stop="dragOver = entry.path"
              @dragleave="dragOver = ''"
              @drop.prevent.stop="dropOn('local', entry)"
            >
              <AppIcon :name="fileIcon(entry)" :size="38" :class="{ 'folder-icon': entry.dir }" />
              <input
                v-if="renaming && renaming.side === 'local' && renaming.path === entry.path"
                v-model="renaming.name"
                class="rename-input"
                spellcheck="false"
                @click.stop
                @keydown.enter.prevent="commitRename"
                @keydown.esc.prevent="cancelRename"
                @blur="commitRename"
              />
              <span v-else class="entry-name" :title="entry.name">{{ entry.name }}</span>
              <small v-if="!entry.dir" class="tile-meta">{{ human(entry.size) }}</small>
            </div>
            <div v-if="localWindow.bottom" class="grid-spacer" :style="{ height: localWindow.bottom + 'px' }"></div>
            <div v-if="!localEntries.length && !loadingLocal" class="pane-empty-wrap">
              <EmptyState compact icon="folder" :title="searchLocal ? '没有匹配项' : '此文件夹为空'" :description="searchLocal ? '换个关键词试试' : '拖入文件，或从右侧复制过来'" />
            </div>
          </div>
          <div v-if="loadingLocal" class="pane-loading"><span class="mini-spin"></span>正在读取…</div>
        </section>

        <div class="pane-divider" role="separator" aria-orientation="vertical" aria-label="调整两侧宽度" @pointerdown.prevent="dragSplit"></div>

        <section class="exp-pane" :class="{ active: activeSide === 'remote' }" @mousedown="activeSide = 'remote'">
          <header class="pane-head">
            <AppIcon name="server" :size="16" class="pane-icon" />
            <select v-if="s.peer?.projects.length" class="root-select" v-model="remoteProject" title="切换对端项目" @change="loadRemote('', true)">
              <option v-for="project in s.peer.projects" :key="project.id" :value="project.id">{{ project.name }}</option>
            </select>
            <span v-else class="pane-peer">{{ s.peer ? "未共享目录" : "未连接" }}</span>
            <div class="pane-nav">
              <button :disabled="historyRemoteIndex <= 0" title="后退" @click="backRemote"><AppIcon name="chevron-left" :size="16" /></button>
              <button :disabled="historyRemoteIndex >= historyRemote.length - 1" title="前进" @click="forwardRemote"><AppIcon name="chevron-right" :size="16" /></button>
              <button :disabled="!remotePath" title="上一级" @click="upRemote"><AppIcon name="arrow-up" :size="16" /></button>
            </div>
            <div class="pane-crumbs" :title="remotePath || '共享根'">
              <Breadcrumb :items="remoteCrumbs()" :max="4" @navigate="loadRemote($event, true)" />
            </div>
          </header>

          <div
            ref="remoteListEl"
            class="pane-list"
            tabindex="0"
            @scroll.passive="trackScroll('remote', $event)"
            @mousedown="startMarquee($event, 'remote')"
            @contextmenu.prevent="openMenu('remote', null, $event)"
            @dragover.prevent="dragOver = ''"
            @drop.prevent="dropOn('remote', null)"
          >
            <template v-if="s.peer && remoteProject">
              <div
                v-for="(entry, index) in remoteVisibleEntries"
                :key="entry.path"
                class="exp-tile"
                :data-path="entry.path"
                :class="{ selected: remoteSelection.includes(entry.path), 'drop-target': dragOver === entry.path }"
                draggable="true"
                @click="selectEntry(remoteEntries, remoteWindow.start + index, $event, 'remote')"
                @dblclick="openEntry(entry, 'remote')"
                @contextmenu.prevent.stop="openMenu('remote', entry, $event)"
                @dragstart="startDrag('remote', entry, $event)"
                @dragover.prevent.stop="dragOver = entry.path"
                @dragleave="dragOver = ''"
                @drop.prevent.stop="dropOn('remote', entry)"
              >
                <AppIcon :name="fileIcon(entry)" :size="38" :class="{ 'folder-icon': entry.dir }" />
                <input
                  v-if="renaming && renaming.side === 'remote' && renaming.path === entry.path"
                  v-model="renaming.name"
                  class="rename-input"
                  spellcheck="false"
                  @click.stop
                  @keydown.enter.prevent="commitRename"
                  @keydown.esc.prevent="cancelRename"
                  @blur="commitRename"
                />
                <span v-else class="entry-name" :title="entry.name">{{ entry.name }}</span>
                <small v-if="!entry.dir" class="tile-meta">{{ human(entry.size) }}</small>
              </div>
              <div v-if="remoteWindow.bottom" class="grid-spacer" :style="{ height: remoteWindow.bottom + 'px' }"></div>
              <div v-if="!remoteEntries.length && !loadingRemote" class="pane-empty-wrap">
                <EmptyState compact icon="server" :title="searchRemote ? '没有匹配项' : '此文件夹为空'" :description="searchRemote ? '换个关键词试试' : '从左侧选择文件上传到这里'" />
              </div>
            </template>
            <div v-else-if="!s.peer" class="pane-empty">尚未连接对端</div>
            <div v-else class="pane-empty">对方尚未共享目录</div>
          </div>
          <div v-if="loadingRemote" class="pane-loading"><span class="mini-spin"></span>正在读取…</div>
        </section>
      </div>
    </div>

    <div v-if="queueOpen || s.file_transfer.active" class="exp-queue">
      <header class="queue-head">
        <div class="queue-title">
          <AppIcon name="activity" :size="14" />
          <strong>传输队列</strong>
          <span class="queue-count">{{ queue.length }}</span>
          <span v-if="queuePending" class="queue-chip">{{ queuePending }} 等待</span>
          <span v-if="queueFailed" class="queue-chip danger">{{ queueFailed }} 失败</span>
        </div>
        <span class="cmd-grow"></span>
        <Button v-if="queueRunning && !queuePaused" variant="ghost" size="sm" @click="pauseQueue">暂停</Button>
        <Button v-if="queuePaused" variant="ghost" size="sm" @click="resumeQueue">继续</Button>
        <Button v-if="queueDone || queueFailed" variant="ghost" size="sm" @click="clearQueue">清理已完成</Button>
        <Button variant="ghost" size="icon" class="size-7" title="关闭" @click="queueOpen = false">
          <AppIcon name="x" :size="14" />
        </Button>
      </header>
      <div v-if="s.file_transfer.active" class="queue-active">
        <div class="queue-file">
          <strong>{{ s.file_transfer.op }}</strong>
          <span>{{ s.file_transfer.current }}</span>
        </div>
        <div class="queue-bar"><i :style="{ width: transferPercent + '%' }"></i></div>
        <span class="queue-percent">{{ transferPercent }}%</span>
        <Button variant="outline" size="sm" @click="cancelQueueCurrent">取消</Button>
      </div>
      <div class="queue-list">
        <div v-for="task in queue" :key="task.id" class="queue-task" :class="task.status">
          <span class="queue-state" :class="task.status">{{ queueStateLabel(task.status) }}</span>
          <span class="queue-label">{{ task.label }}</span>
          <small v-if="task.error" class="queue-error" :title="task.error">{{ task.error }}</small>
          <Button v-if="task.status === 'failed'" variant="ghost" size="sm" @click="retryQueueTask(task)">重试</Button>
        </div>
        <EmptyState
          v-if="!queue.length && !s.file_transfer.active"
          compact
          icon="activity"
          title="暂无传输任务"
          description="上传、下载或删除文件后，任务会出现在这里。"
        />
      </div>
    </div>

    <footer class="exp-status">
      <span>{{ activePaths.length ? "已选择 " + activePaths.length + " 项" : (activeSide === "local" ? localEntries.length : remoteEntries.length) + " 个项目" }}</span>
      <span class="cmd-grow"></span>
      <span class="exp-status-path">{{ activeSide === "local" ? localPath : remotePath || "共享根" }}</span>
    </footer>

    <ContextMenu :open="!!menu" :x="menu?.x || 0" :y="menu?.y || 0" :items="menuItems" @close="menu = null" />
    <div
      v-if="marqueeBox"
      class="marquee-box"
      :style="{ left: marqueeBox.left + 'px', top: marqueeBox.top + 'px', width: marqueeBox.width + 'px', height: marqueeBox.height + 'px' }"
    ></div>

    <Dialog
      :open="!!editor"
      :title="editor?.name || ''"
      :description="editor ? `${editor.side === 'local' ? '本机' : '对端'} · ${editor.path}` : ''"
      class="h-[min(720px,86vh)] w-[min(920px,92vw)] p-5"
      @update:open="(value: boolean) => { if (!value) closeEditor(); }"
    >
      <template v-if="editor">
        <CodeEditor v-model="editor.content" :readonly="editor.saving" @save="saveEditor" />
        <footer class="flex items-center gap-2">
          <small v-if="editorDirty()" class="text-amber-11">未保存</small>
          <small v-else class="text-muted-foreground">Ctrl+S 保存</small>
          <span class="flex-1"></span>
          <Button variant="outline" @click="closeEditor">关闭</Button>
          <Button :disabled="editor.saving || !editorDirty() || (editor.side === 'remote' && !remoteWritable())" @click="saveEditor">
            {{ editor.saving ? "保存中…" : "保存" }}
          </Button>
        </footer>
      </template>
    </Dialog>

    <Dialog
      :open="syncOpen"
      title="同步当前目录"
      description="项目同步会生成计划并等待审批；快速同步直接覆盖目标目录。"
      class="w-[min(520px,92vw)]"
      @update:open="(value: boolean) => { if (!value) syncOpen = false; }"
    >
      <div class="grid gap-2">
        <label class="text-sm text-muted-foreground">同步方式</label>
        <select v-model="syncMode">
          <option value="project">项目同步（事务 / 备份 / 可审批）</option>
          <option value="quick">快速同步（任意目标，直接覆盖）</option>
        </select>
        <label class="text-sm text-muted-foreground">方向</label>
        <select v-model="syncDirection">
          <option value="push">本机 → 对端</option>
          <option value="pull">对端 → 本机</option>
        </select>
        <label class="flex items-center gap-2 text-sm text-foreground">
          <input v-model="syncMirror" type="checkbox" />镜像（删除目标多余项，执行前显示预览）
        </label>
        <label v-if="syncMode === 'project'" class="flex items-center gap-2 text-sm text-foreground">
          <input v-model="syncSnapshot" type="checkbox" />使用一致性快照
        </label>
        <p class="text-xs leading-6 text-muted-foreground">
          {{ syncMode === "project" ? "项目同步要求两侧进入相同相对目录；执行前会生成同步计划并等待审批。" : "快速同步不提供回滚；镜像删除本机项会进入回收站，远端删除不可恢复。" }}
        </p>
      </div>
      <footer class="flex justify-end gap-2">
        <Button variant="outline" @click="syncOpen = false">取消</Button>
        <Button :disabled="transferring" @click="runSync">进入预览</Button>
      </footer>
    </Dialog>
  </section>
</template>

<style scoped>


.explorer {
  flex: 1;
  min-width: 0;
  min-height: 0;
  display: flex;
  flex-direction: column;
  background: var(--bg);
  overflow: hidden;
}
.exp-commandbar {
  height: 50px;
  flex: 0 0 50px;
  display: flex;
  align-items: center;
  gap: 2px;
  padding: 0 8px;
  background: var(--surface);
  border-bottom: 1px solid var(--line);
  overflow-x: auto;
  overflow-y: hidden;
}
.cmd {
  height: 32px;
  min-height: 0;
  padding: 0 8px;
  gap: 6px;
  border-radius: 4px;
  background: transparent;
  border: 1px solid transparent;
  color: var(--text-2);
  font-size: 13px;
  flex: 0 0 auto;
}
.cmd:hover:not(:disabled) {
  background: var(--line-soft);
  border-color: var(--line-strong);
  color: var(--text);
}
.cmd.on {
  background: var(--accent-soft);
  border-color: var(--accent-line);
  color: var(--accent-strong);
}
.cmd.icon-only {
  width: 28px;
  padding: 0;
}
.cmd-sep {
  width: 1px;
  height: 18px;
  margin: 0 4px;
  background: var(--line-strong);
}
.cmd-grow {
  flex: 1;
}
.exp-body {
  flex: 1;
  min-height: 0;
  display: flex;
}
.exp-body.nav-hidden .exp-nav {
  display: none;
}
.exp-nav {
  width: 220px;
  flex: 0 0 220px;
  overflow: auto;
  padding: 8px 6px;
  background: var(--surface-2);
  border-right: 1px solid var(--line);
}
.nav-group {
  margin-bottom: 10px;
}
.nav-heading {
  padding: 5px 8px 4px;
  color: var(--muted-foreground);
  font-size: 13px;
}
.nav-item {
  width: 100%;
  height: 31px;
  min-height: 0;
  padding: 0 8px;
  justify-content: flex-start;
  gap: 7px;
  border-radius: 4px;
  background: transparent;
  color: var(--text-2);
  font-size: 13px;
  text-align: left;
}
.nav-item span {
  overflow: hidden;
  white-space: nowrap;
  text-overflow: ellipsis;
}
.nav-item:hover {
  background: var(--surface-3);
  color: var(--text);
}
.nav-item.active {
  background: var(--surface-3);
  color: var(--text);
  box-shadow: inset 2px 0 0 var(--accent);
}
.nav-empty {
  padding: 6px 10px;
  color: var(--muted-2);
  font-size: 13px;
  line-height: 1.6;
}
.exp-panes {
  flex: 1;
  min-width: 0;
  min-height: 0;
  display: flex;
}
.exp-pane {
  flex: 1;
  min-width: 0;
  min-height: 0;
  display: flex;
  flex-direction: column;
  background: var(--surface);
  position: relative;
}
.exp-pane.active .pane-head {
  background: var(--surface-2);
}
.pane-divider {
  width: 1px;
  flex: 0 0 1px;
  background: var(--line);
}
.pane-head {
  height: 40px;
  flex: 0 0 40px;
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 0 10px;
  border-bottom: 1px solid var(--line-soft);
  background: var(--surface);
}
.pane-title {
  display: flex;
  align-items: center;
  gap: 7px;
  min-width: 0;
  color: var(--text);
  font-size: 13.5px;
}
.pane-title strong {
  font-weight: 600;
}
.pane-sub {
  color: var(--muted-foreground);
  font-size: 13px;
  overflow: hidden;
  white-space: nowrap;
  text-overflow: ellipsis;
}
.pane-head-actions {
  margin-left: auto;
  display: flex;
  align-items: center;
  gap: 6px;
}
.pane-head-actions select {
  height: 24px;
  width: auto;
  max-width: 180px;
  font-size: 13px;
  padding: 0 24px 0 7px;
}
.pane-badge {
  padding: 1px 7px;
  border-radius: 3px;
  background: var(--surface-3);
  border: 1px solid var(--line-strong);
  color: var(--muted-foreground);
  font-size: 12.5px;
  white-space: nowrap;
}
.pane-badge.writable {
  background: var(--accent-soft);
  border-color: var(--accent-line);
  color: var(--accent-strong);
}
.pane-toolbar {
  height: 40px;
  flex: 0 0 40px;
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 0 8px;
  border-bottom: 1px solid var(--surface-3);
  background: var(--surface-2);
}
.pane-nav {
  display: flex;
  gap: 1px;
}
.pane-nav button {
  width: 28px;
  height: 28px;
  min-height: 0;
  padding: 0;
  border-radius: 4px;
  background: transparent;
  color: var(--muted-foreground);
}
.pane-nav button:hover:not(:disabled) {
  background: var(--line-soft);
  color: var(--text);
}
.pane-nav button:disabled {
  opacity: 0.3;
}
.crumbs {
  flex: 1;
  min-width: 0;
  height: 28px;
  display: flex;
  align-items: center;
  gap: 1px;
  padding: 0 6px;
  overflow-x: auto;
  overflow-y: hidden;
  scrollbar-width: none;
  border: 1px solid var(--line);
  border-radius: 4px;
  background: var(--surface);
}
.crumb-root {
  color: var(--muted-2);
  flex: 0 0 auto;
  margin-right: 2px;
}
.crumbs button {
  min-height: 0;
  height: 20px;
  padding: 0 5px;
  border-radius: 3px;
  background: transparent;
  color: var(--text-2);
  font-size: 13px;
  overflow: hidden;
  white-space: nowrap;
  text-overflow: ellipsis;
  flex: 0 0 auto;
  max-width: 130px;
}
.crumbs button:hover {
  background: var(--line-soft);
  color: var(--text);
}
.crumb-sep {
  color: var(--muted-foreground);
  flex: 0 0 auto;
}
/* tile view styles are defined at the end of this file */

.pane-empty {
  padding: 40px 0;
  text-align: center;
  color: var(--muted-2);
  font-size: 13px;
}
.pane-empty-state {
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 7px;
  height: 100%;
  color: var(--muted-foreground);
  font-size: 13px;
}
.pane-empty-state strong {
  color: var(--text-2);
  font-size: 14px;
  font-weight: 500;
}
.pane-empty-state span {
  color: var(--muted-foreground);
}
.pane-foot {
  height: 28px;
  flex: 0 0 28px;
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 0 10px;
  border-top: 1px solid var(--line-soft);
  background: var(--surface-2);
  color: var(--muted-foreground);
  font-size: 12.5px;
  white-space: nowrap;
}
.pane-foot-grow {
  flex: 1;
}
.pane-path {
  overflow: hidden;
  white-space: nowrap;
  text-overflow: ellipsis;
  max-width: 55%;
  font-family: "Cascadia Mono", Consolas, monospace;
  color: var(--muted-2);
}
.pane-loading {
  position: absolute;
  inset: 34px 0 25px;
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 8px;
  background: #ffffffcc;
  color: var(--muted-foreground);
  font-size: 13px;
}
.mini-spin {
  width: 14px;
  height: 14px;
  border-radius: 50%;
  border: 2px solid var(--line-strong);
  border-top-color: var(--accent);
  animation: exp-spin 0.8s linear infinite;
}
@keyframes exp-spin {
  to {
    transform: rotate(360deg);
  }
}
.exp-queue {
  flex: 0 0 auto;
  max-height: 240px;
  display: flex;
  flex-direction: column;
  background: var(--card);
  border-top: 1px solid var(--border);
}
.queue-head {
  height: 38px;
  flex: 0 0 38px;
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 0 10px 0 12px;
  border-bottom: 1px solid var(--border);
}
.queue-title {
  display: flex;
  align-items: center;
  gap: 6px;
  color: var(--foreground);
  font-size: var(--text-sm);
}
.queue-title strong {
  font-weight: 600;
}
.queue-count {
  display: grid;
  place-items: center;
  min-width: 18px;
  height: 18px;
  padding: 0 5px;
  border-radius: 999px;
  background: var(--secondary);
  color: var(--muted-foreground);
  font-size: 10.5px;
  font-variant-numeric: tabular-nums;
}
.queue-chip {
  padding: 1px 6px;
  border-radius: 999px;
  background: color-mix(in srgb, var(--primary) 10%, transparent);
  color: var(--primary);
  font-size: 10.5px;
}
.queue-chip.danger {
  background: color-mix(in srgb, var(--destructive) 12%, transparent);
  color: var(--destructive);
}
.queue-active {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 8px 12px;
  border-bottom: 1px solid var(--border);
  background: var(--background);
}
.queue-file {
  display: flex;
  flex-direction: column;
  width: 220px;
  min-width: 0;
}
.queue-file strong {
  font-size: var(--text-xs);
  color: var(--foreground);
}
.queue-file span {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: 10.5px;
  color: var(--muted-foreground);
}
.queue-bar {
  flex: 1;
  height: 6px;
  overflow: hidden;
  border-radius: 999px;
  background: var(--secondary);
}
.queue-bar i {
  display: block;
  height: 100%;
  border-radius: inherit;
  background: var(--primary);
  transition: width 160ms ease;
}
.queue-percent {
  width: 36px;
  text-align: right;
  font-size: 10.5px;
  color: var(--muted-foreground);
  font-variant-numeric: tabular-nums;
}
.queue-list {
  overflow: auto;
  padding: 4px 6px;
}
.queue-task {
  display: flex;
  align-items: center;
  gap: 8px;
  min-height: 30px;
  padding: 2px 6px;
  border-radius: 6px;
  font-size: var(--text-sm);
}
.queue-task:hover {
  background: var(--secondary);
}
.queue-state {
  flex: 0 0 auto;
  padding: 1px 6px;
  border-radius: 999px;
  background: var(--secondary);
  color: var(--muted-foreground);
  font-size: 10.5px;
}
.queue-state.running,
.queue-state.done {
  background: color-mix(in srgb, var(--primary) 11%, transparent);
  color: var(--primary);
}
.queue-state.failed {
  background: color-mix(in srgb, var(--destructive) 12%, transparent);
  color: var(--destructive);
}
.queue-label {
  flex: 1;
  overflow: hidden;
  white-space: nowrap;
  text-overflow: ellipsis;
}
.queue-error {
  max-width: 38%;
  overflow: hidden;
  white-space: nowrap;
  text-overflow: ellipsis;
  color: var(--destructive);
  font-size: 10.5px;
}
.exp-status {
  height: 28px;
  flex: 0 0 28px;
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 0 10px;
  border-top: 1px solid var(--line);
  background: var(--surface);
  color: var(--muted-foreground);
  font-size: 12.5px;
  white-space: nowrap;
}
.exp-status-detail {
  overflow: hidden;
  white-space: nowrap;
  text-overflow: ellipsis;
  color: var(--muted-foreground);
  max-width: 55%;
}
.exp-status-side {
  color: var(--muted-foreground);
}
.exp-status-path {
  overflow: hidden;
  white-space: nowrap;
  text-overflow: ellipsis;
  max-width: 38%;
  font-family: "Cascadia Mono", Consolas, monospace;
  color: var(--muted-2);
}
@media (max-width: 1320px) {
  .pane-columns,
  .exp-row {
    grid-template-columns: minmax(140px, 1fr) 108px 70px;
  }
  .pane-columns .col-type,
  .exp-row .col-type {
    display: none;
  }
}
@media (max-width: 1120px) {
  .exp-nav {
    width: 168px;
    flex-basis: 168px;
  }
  .pane-columns,
  .exp-row {
    grid-template-columns: minmax(120px, 1fr) 68px;
  }
  .pane-columns .col-modified,
  .exp-row .col-modified {
    display: none;
  }
  .pane-search {
    display: none;
  }
}

/* Icon tile view */
.pane-list {
  flex: 1;
  min-height: 0;
  overflow: auto;
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(112px, 1fr));
  align-content: start;
  gap: 4px;
  padding: 14px;
}
.exp-tile {
  height: 108px;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: flex-start;
  gap: 4px;
  padding: 9px 6px 6px;
  border: 1px solid transparent;
  border-radius: 5px;
  color: var(--text-2);
  font-size: 13.5px;
  cursor: default;
  user-select: none;
  text-align: center;
}
.exp-tile:hover {
  background: var(--surface-3);
  border-color: var(--border);
}
.exp-tile.selected {
  background: var(--selected);
  border-color: var(--accent-line);
  color: var(--text);
}
.exp-tile.drop-target {
  background: var(--accent-soft);
  border-color: var(--accent);
}
.exp-tile > svg {
  width: 40px;
  height: 40px;
  flex: 0 0 auto;
  color: var(--icon);
}
.exp-tile > svg.folder-icon {
  color: var(--folder);
}
.exp-tile .entry-name {
  width: 100%;
  max-height: 2.7em;
  overflow: hidden;
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  line-height: 1.3;
  word-break: break-all;
}
.tile-meta {
  color: var(--muted-foreground);
  font-size: 12.5px;
}
.exp-tile.selected .tile-meta {
  color: var(--info);
}
.exp-tile .rename-input {
  width: 100%;
  height: 22px;
  font-size: 13px;
  text-align: center;
}
.exp-search {
  width: 250px;
  flex: 0 0 250px;
  height: 34px;
  display: flex;
  align-items: center;
  gap: 6px;
  margin: 0 4px 0 8px;
  padding: 0 10px;
  border: 1px solid var(--line);
  border-radius: 6px;
  background: var(--surface);
  color: var(--muted-foreground);
}
.exp-search:focus-within {
  border-color: var(--accent-line);
}
.exp-search input {
  flex: 1;
  min-width: 0;
  height: 100%;
  padding: 0;
  border: 0;
  background: transparent;
  color: var(--text);
  font-size: 14px;
}
.exp-search button {
  width: 16px;
  height: 16px;
  min-height: 0;
  padding: 0;
  background: transparent;
  color: var(--muted-2);
}
.marquee-box {
  position: fixed;
  z-index: 900;
  border: 1px solid var(--info);
  border-radius: 2px;
  background: #2563eb24;
  pointer-events: none;
}
.pane-list {
  user-select: none;
}

/* simplified two-pane layout */
.exp-body,
.exp-panes {
  flex: 1;
  min-width: 0;
  min-height: 0;
  display: flex;
}
.pane-head {
  height: 50px;
  flex: 0 0 50px;
  padding: 0 12px;
  gap: 8px;
  background: var(--surface);
}
.exp-pane.active .pane-head {
  background: var(--surface-2);
}
.pane-icon {
  color: var(--muted-foreground);
  flex: 0 0 auto;
}
.root-select {
  width: auto;
  min-width: 96px;
  max-width: 158px;
  height: 32px;
  padding: 0 26px 0 9px;
  font-size: 13.5px;
  border: 1px solid var(--line);
  border-radius: 6px;
  background: var(--surface);
  color: var(--text);
  flex: 0 1 auto;
}
.pane-peer {
  color: var(--muted-foreground);
  font-size: 13.5px;
  white-space: nowrap;
}
.pane-nav {
  display: flex;
  gap: 2px;
  flex: 0 0 auto;
}
.pane-nav button {
  width: 30px;
  height: 30px;
  min-height: 0;
  padding: 0;
  border-radius: 5px;
  background: transparent;
  color: var(--muted-foreground);
}
.pane-nav button:hover:not(:disabled) {
  background: var(--surface-3);
  color: var(--text);
}
.crumbs {
  flex: 1;
  min-width: 0;
  height: 32px;
  padding: 0 8px;
  border: 1px solid var(--line);
  border-radius: 6px;
  background: var(--surface);
}
.crumbs button {
  height: 24px;
  font-size: 13px;
}
.pane-badge {
  padding: 3px 9px;
  border-radius: 5px;
  font-size: 12.5px;
  flex: 0 0 auto;
}
.pane-badge.writable {
  background: var(--accent-soft);
  border-color: var(--accent-line);
  color: var(--accent-strong);
}
.pane-list {
  padding: 16px;
  gap: 6px;
}
.exp-tile {
  height: 116px;
  padding: 12px 8px 8px;
  gap: 6px;
}
.exp-tile > svg {
  width: 40px;
  height: 40px;
}
.exp-tile .entry-name {
  font-size: 13px;
}
.tile-meta {
  font-size: 12px;
}

/* simplified, low-chrome surfaces */
.exp-commandbar {
  border-bottom: 0;
  background: var(--surface-2);
}
.exp-search,
.root-select,
.crumbs {
  border-color: transparent;
  background: var(--surface-3);
}
.exp-search:focus-within,
.root-select:focus,
.crumbs:focus-within {
  background: var(--surface);
  border-color: var(--accent-line);
}
.pane-head {
  border-bottom: 1px solid var(--surface-3);
  background: var(--surface);
}
.exp-pane.active .pane-head {
  background: var(--surface-2);
}
.exp-status {
  border-top: 0;
  background: transparent;
}
.exp-tile:hover {
  border-color: transparent;
  background: var(--surface-3);
}
.exp-tile.selected {
  border-color: transparent;
  background: var(--selected);
}
.pane-list > .pane-empty,
.pane-list > .pane-empty-state {
  grid-column: 1 / -1;
  width: 100%;
}
.pane-head,
.exp-pane.active .pane-head {
  background: transparent;
  border-bottom: 1px solid var(--surface-3);
}
.root-select,
.crumbs {
  border: 0;
  background: transparent;
}
.root-select {
  font-weight: 600;
  color: var(--text);
  padding-left: 2px;
}
.crumbs button {
  color: var(--text-2);
}
.exp-search {
  border: 0;
  background: var(--surface-3);
}
.exp-search:focus-within {
  background: var(--surface);
  box-shadow: 0 0 0 1px var(--accent-line);
}
.pane-crumbs {
  flex: 1 1 auto;
  min-width: 0;
  display: flex;
}
.pane-crumbs :deep(.ui-crumbs) {
  width: 100%;
  height: 32px;
  padding: 0 4px;
  border: 0;
  background: transparent;
}

/* P2 density pass: tighter explorer grid and a real draggable gutter. */
.pane-divider {
  width: 7px;
  flex: 0 0 7px;
  margin: 0 -3px;
  position: relative;
  z-index: 3;
  background: transparent;
  cursor: col-resize;
}
.pane-divider::after {
  content: "";
  position: absolute;
  top: 0;
  bottom: 0;
  left: 50%;
  width: 1px;
  transform: translateX(-50%);
  background: var(--border);
  transition: background-color 120ms ease, width 120ms ease;
}
.pane-divider:hover::after,
.pane-divider:active::after {
  width: 2px;
  background: var(--primary);
}
.pane-list {
  grid-template-columns: repeat(auto-fill, minmax(96px, 1fr));
  gap: 2px;
  padding: 8px;
}
.exp-tile {
  height: 94px;
  padding: 8px 4px 5px;
  gap: 3px;
  border-radius: 7px;
  font-size: var(--text-sm);
}
.exp-tile > svg {
  width: 30px;
  height: 30px;
}
.exp-tile:hover {
  background: var(--secondary);
  border-color: var(--border);
}
.exp-tile.selected {
  background: color-mix(in srgb, var(--primary) 10%, transparent);
  border-color: color-mix(in srgb, var(--primary) 38%, transparent);
}
.exp-tile.selected .tile-meta {
  color: var(--muted-foreground);
}
.exp-tile .entry-name {
  font-size: var(--text-sm);
  line-height: 1.35;
}
.tile-meta {
  font-size: var(--text-2xs);
}
.pane-empty-wrap,
.grid-spacer {
  grid-column: 1 / -1;
  width: 100%;
}
.pane-list:focus-visible {
  outline: 2px solid var(--ring);
  outline-offset: -2px;
}
.exp-tile {
  content-visibility: auto;
  contain-intrinsic-size: 108px 94px;
}
/* Unified explorer surfaces */
.explorer { background: var(--background); }
.exp-commandbar { height: 54px; flex-basis: 54px; gap: 8px; padding: 0 18px; border-bottom: 1px solid var(--border); background: var(--card); }
.exp-body { padding: 14px; gap: 12px; background: var(--background); }
.exp-panes { gap: 12px; }
.exp-pane { overflow: hidden; border: 1px solid var(--border); border-radius: 12px; background: var(--card); box-shadow: 0 2px 8px rgb(25 55 44 / 2%); }
.pane-head, .exp-pane.active .pane-head { height: 46px; flex-basis: 46px; gap: 7px; padding: 0 10px; border-bottom: 1px solid var(--border); background: var(--card); }
.pane-icon { color: var(--primary-text); }
.root-select { max-width: 145px; height: 30px; min-height: 30px; padding: 0 22px 0 8px; border: 1px solid var(--border); border-radius: 7px; background: var(--background); font-size: 10px; }
.pane-nav { gap: 2px; }
.pane-nav button { width: 27px; height: 27px; min-height: 27px; border-radius: 7px; color: var(--muted-foreground); }
.pane-nav button:hover:not(:disabled) { background: var(--secondary); color: var(--foreground); }
.pane-crumbs { overflow: hidden; border: 1px solid var(--border); border-radius: 7px; background: var(--background); }
.pane-crumbs :deep(.ui-crumbs) { height: 30px; padding: 0 6px; }
.pane-list { flex: 1; min-height: 0; background: var(--card); }
.exp-tile { border: 1px solid transparent; border-radius: 8px; }
.exp-tile:hover { border-color: var(--border); background: var(--background); }
.exp-tile.selected { border-color: color-mix(in srgb, var(--primary) 42%, transparent); background: color-mix(in srgb, var(--primary) 9%, var(--card)); }
.pane-divider { width: 1px; flex-basis: 1px; margin: 0 -6px; }
.exp-status { min-height: 30px; flex: 0 0 30px; padding: 0 16px; border-top: 1px solid var(--border); background: var(--card); color: var(--muted-foreground); font-size: 10px; }
.exp-queue { border: 1px solid var(--border); border-radius: 12px; background: var(--card); box-shadow: var(--shadow); }
.queue-head { min-height: 42px; border-bottom-color: var(--border); }
@media (max-width: 820px) {
  .exp-body { padding: 8px; }
  .exp-panes { flex-direction: column; }
  .exp-pane { min-height: 220px; }
  .pane-divider { width: 100%; height: 1px; flex-basis: 1px; }
}</style>

















