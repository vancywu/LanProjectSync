<script setup lang="ts">
import { onMounted, onUnmounted, ref, watch } from "vue";
import { usePage } from "../composables/usePage";
import FileTreeNode from "../components/FileTreeNode.vue";
import { fileRoots, localFiles, remoteFiles, localMkdir, localRename, localDelete, remoteFileOp, uploadFile, downloadFile, uploadPath, downloadPath, readLocalText, writeLocalText, readRemoteText, writeRemoteText, localCopy, localMove, remoteCopy, remoteMove, remoteTransfer, quickSyncPreview, quickSync, cancelFileTransfer, type FileEntry, type FileListing, type FileRoot } from "../api";

const { s, page, human, notify, active, command } = usePage();
const roots = ref<FileRoot[]>([]);
const localRoot = ref("");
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
const transferMessage = ref("");
type QueueTask = { id: number; label: string; status: "pending" | "running" | "done" | "failed"; error?: string; run: () => Promise<void> };
const queue = ref<QueueTask[]>([]);
const queueRunning = ref(false);
const queuePaused = ref(false);
let queueSeq = 0;
const editor = ref<{ side: "local" | "remote"; path: string; name: string; content: string; original: string; hash: string; saving: boolean } | null>(null);
const clipboard = ref<{ side: "local" | "remote"; project?: string; mode: "copy" | "cut"; entries: FileEntry[] } | null>(null);
const drag = ref<{ side: "local" | "remote"; project?: string; entries: FileEntry[]; copy: boolean } | null>(null);
const dragOver = ref("");
const focusedSide = ref<"local" | "remote">("local");
const syncOpen = ref(false);
const syncMode = ref<"project" | "quick">("project");
const syncDirection = ref("push");
const syncMirror = ref(false);
const syncSnapshot = ref(false);
const menu = ref<{ x: number; y: number; side: "local" | "remote"; entry: FileEntry | null } | null>(null);
const textExtensions = new Set(["txt", "md", "py", "js", "ts", "json", "yaml", "yml", "toml", "ini", "cfg", "sh", "ps1", "c", "h", "cpp", "java", "go", "rs", "sql", "csv", "log"]);
let localLast = -1;
let remoteLast = -1;

async function loadLocal(path: string) {
  if (!path || loadingLocal.value) return;
  loadingLocal.value = true;
  try {
    localListing.value = await localFiles(path);
    localPath.value = localListing.value.path;
    localSelection.value = [];
    localLast = -1;
  } catch (e) {
    notify(String(e));
  } finally {
    loadingLocal.value = false;
  }
}

async function loadRemote(path: string) {
  if (!remoteProject.value || loadingRemote.value) return;
  loadingRemote.value = true;
  try {
    remoteListing.value = await remoteFiles(remoteProject.value, path);
    remotePath.value = remoteListing.value.path;
    remoteSelection.value = [];
    remoteLast = -1;
  } catch (e) {
    notify(String(e));
  } finally {
    loadingRemote.value = false;
  }
}

function chooseRoot(root: FileRoot) {
  localRoot.value = root.path;
  void loadLocal(root.path);
}

function remoteTreeLoad(projectId: string) {
  return (path: string) => remoteFiles(projectId, path);
}

function remoteTreeOpen(projectId: string, path: string) {
  remoteProject.value = projectId;
  void loadRemote(path);
}

function upLocal() {
  if (localListing.value?.parent) void loadLocal(localListing.value.parent);
}

function upRemote() {
  if (remoteListing.value?.parent !== undefined && remoteListing.value.parent !== "") {
    void loadRemote(remoteListing.value.parent);
  }
}

function selectEntry(entries: FileEntry[], index: number, event: MouseEvent, side: "local" | "remote") {
  focusedSide.value = side;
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
  if (side === "local") localLast = index;
  else remoteLast = index;
}

function openEntry(entry: FileEntry, side: "local" | "remote") {
  if (entry.dir) {
    if (side === "local") void loadLocal(entry.path);
    else void loadRemote(entry.path);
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
    notify("该共享目录未开启完全控制，不能保存");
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
    notify("已保存");
    if (current.side === "local") await loadLocal(localPath.value);
    else await loadRemote(remotePath.value);
  } catch (e) {
    current.saving = false;
    notify(String(e));
  }
}

function remoteWritable() {
  return !!s.peer?.projects.find((project) => project.id === remoteProject.value)?.file_write;
}

function openMenu(side: "local" | "remote", entry: FileEntry | null, event: MouseEvent) {
  menu.value = { x: event.clientX, y: event.clientY, side, entry };
}

function canWrite(side: "local" | "remote") {
  return side === "local" || remoteWritable();
}

function refreshSide(side: "local" | "remote") {
  menu.value = null;
  if (side === "local") void loadLocal(localPath.value);
  else void loadRemote(remotePath.value);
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
      transferMessage.value = task.label;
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
    transferMessage.value = "";
    await loadLocal(localPath.value);
    if (remoteProject.value) await loadRemote(remotePath.value);
  }
}

function pauseQueue() {
  queuePaused.value = true;
  notify("当前任务完成后暂停队列");
}

function resumeQueue() {
  queuePaused.value = false;
  void drainQueue();
}

async function cancelQueueCurrent() {
  queuePaused.value = true;
  await cancelFileTransfer();
  notify("已取消当前传输；队列已暂停");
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
    notify("该共享目录未开启完全控制，不能上传");
    return;
  }
  if (!entries.length) return;
  if (!window.confirm(`上传 ${entries.length} 项到 ${remotePath.value || "共享根"}？同名文件会被覆盖。`)) return;
  const project = remoteProject.value;
  const base = remotePath.value;
  for (const entry of entries) {
    enqueueTransfer(`上传 ${entry.name}`, async () => {
      if (entry.dir) await uploadPath(project, base, entry.path, true);
      else await uploadFile(project, base ? `${base}/${entry.name}` : entry.name, entry.path, true);
    });
  }
  notify(`已加入 ${entries.length} 个上传任务`);
}

async function downloadEntries(entries: FileEntry[]) {
  if (!remoteProject.value) {
    notify("请先连接设备");
    return;
  }
  if (!entries.length) return;
  if (!window.confirm(`下载 ${entries.length} 项到 ${localPath.value}？同名文件会被覆盖。`)) return;
  const project = remoteProject.value;
  const localBase = localPath.value;
  for (const entry of entries) {
    enqueueTransfer(`下载 ${entry.name}`, async () => {
      if (entry.dir) await downloadPath(project, entry.path, localBase, true, true);
      else await downloadFile(project, entry.path, targetJoin("local", localBase, entry.name), true);
    });
  }
  notify(`已加入 ${entries.length} 个下载任务`);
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
  notify(`${mode === "copy" ? "已复制" : "已剪切"} ${entries.length} 项`);
}

async function pasteClipboard(side: "local" | "remote") {
  const clip = clipboard.value;
  menu.value = null;
  if (!clip || !clip.entries.length) return;
  const targetDir = side === "local" ? localPath.value : remotePath.value;
  if (!window.confirm(`${clip.mode === "cut" ? "移动" : "复制"} ${clip.entries.length} 项到当前目录？同名项会报错。`)) return;
  if (clip.side === "remote" && side === "remote" && clip.project && clip.project !== remoteProject.value) {
    if (!remoteWritable()) {
      notify("目标共享目录未开启完全控制");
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
    notify(`已加入 ${clip.entries.length} 个远端复制任务`);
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
    notify("该共享目录未开启完全控制，不能写入");
    return;
  }
  const targetProject = remoteProject.value;
  for (const entry of entries) {
    enqueueTransfer(`${mode === "cut" ? "移动" : "复制"} ${entry.name}`, () =>
      runTransferEntry(sourceSide, mode, entry, targetSide, targetDir, targetProject, sourceProject),
    );
  }
}

async function newFolder(side: "local" | "remote") {  menu.value = null;
  if (!canWrite(side)) {
    notify("该共享目录未开启文件写入");
    return;
  }
  const name = window.prompt("新建文件夹名称");
  if (!name) return;
  try {
    if (side === "local") await localMkdir(localPath.value, name);
    else await remoteFileOp(remoteProject.value, "mkdir", remotePath.value ? `${remotePath.value}/${name}` : name);
    side === "local" ? await loadLocal(localPath.value) : await loadRemote(remotePath.value);
  } catch (e) {
    notify(String(e));
  }
}

async function renameEntry(side: "local" | "remote", entry: FileEntry) {
  menu.value = null;
  if (!canWrite(side)) {
    notify("该共享目录未开启文件写入");
    return;
  }
  const name = window.prompt("重命名为", entry.name);
  if (!name || name === entry.name) return;
  try {
    if (side === "local") await localRename(entry.path, name);
    else await remoteFileOp(remoteProject.value, "rename", entry.path, name);
    side === "local" ? await loadLocal(localPath.value) : await loadRemote(remotePath.value);
  } catch (e) {
    notify(String(e));
  }
}

async function deleteEntry(side: "local" | "remote", entry: FileEntry) {
  menu.value = null;
  if (!canWrite(side)) {
    notify("该共享目录未开启文件写入");
    return;
  }
  if (!window.confirm(side === "local" ? `确定将 ${entry.name} 移到回收站？` : `确定永久删除对端的 ${entry.name}？此操作不可撤销。`)) return;
  try {
    if (side === "local") await localDelete(entry.path);
    else await remoteFileOp(remoteProject.value, "delete", entry.path);
    side === "local" ? await loadLocal(localPath.value) : await loadRemote(remotePath.value);
  } catch (e) {
    notify(String(e));
  }
}

function onKeydown(event: KeyboardEvent) {
  if (page.value !== "files" || editor.value) return;
  const target = event.target as HTMLElement | null;
  if (target && ["INPUT", "TEXTAREA", "SELECT"].includes(target.tagName)) return;
  if (!(event.ctrlKey || event.metaKey)) return;
  const side = focusedSide.value;
  if (event.key.toLowerCase() === "a") {
    const listing = side === "local" ? localListing.value : remoteListing.value;
    if (!listing) return;
    const paths = listing.entries.map((entry) => entry.path);
    if (side === "local") localSelection.value = paths;
    else remoteSelection.value = paths;
    event.preventDefault();
  } else if (event.key.toLowerCase() === "c") {
    copySelection(side, "copy");
    event.preventDefault();
  } else if (event.key.toLowerCase() === "x") {
    copySelection(side, "cut");
    event.preventDefault();
  } else if (event.key.toLowerCase() === "v" && clipboard.value) {
    void pasteClipboard(side);
    event.preventDefault();
  }
}

onMounted(() => {
  window.addEventListener("keydown", onKeydown);
});
onUnmounted(() => {
  window.removeEventListener("keydown", onKeydown);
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
      notify("目标共享目录未开启完全控制，不能上传");
      return;
    }
    transferring.value = true;
    try {
      const plan = await quickSyncPreview(remoteProject.value, localPath.value, remotePath.value, syncDirection.value, syncMirror.value);
      const deletes = plan.deletes.length ? `；删除 ${plan.deletes.length} 项（${plan.deletes.slice(0, 5).join("、")}${plan.deletes.length > 5 ? "…" : ""}）` : "";
      const message = `快速同步：${plan.copy_files} 个文件，${human(plan.copy_bytes)}${deletes}。\n\n直接覆盖目标，不生成同步事务/备份；镜像删除不可撤销（本机删除进回收站）。继续？`;
      if (!window.confirm(message)) return;
      await quickSync(remoteProject.value, localPath.value, remotePath.value, syncDirection.value, syncMirror.value);
      notify("快速同步完成");
      await loadLocal(localPath.value);
      await loadRemote(remotePath.value);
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
    notify("请先在本机项目目录内选择要同步的目录");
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
    localRoot.value = preferred.path;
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
  <section v-show="page === 'files'" class="files-page">
    <div class="card">
      <div class="card-head">
        <div>
          <h2>文件</h2>
          <small>左侧本机完整文件树；右侧为对端授权共享根。当前为只读浏览。</small>
        </div>
        <button :disabled="active || loadingLocal" @click="loadLocal(localPath)">刷新本机</button>
        <button :disabled="active || loadingRemote || !remoteProject" @click="loadRemote(remotePath)">刷新对端</button>
        <button :disabled="active || !s.peer || !remoteProject" @click="openSyncDialog">同步此目录</button>
      </div>

      <div class="files-grid">
        <div class="file-pane">
          <div class="file-pane-head">
            <strong>本机</strong>
            <span>
              <button class="quiet" :disabled="!localListing?.parent" @click="upLocal">上一级</button>
              <button class="quiet" :disabled="!localSelection.length || transferring || !remoteProject || !remoteWritable()" @click="uploadSelected">上传选中</button>
              <button class="quiet" :disabled="!localPath" @click="newFolder('local')">新建文件夹</button>
            </span>
          </div>
          <select v-model="localRoot" :disabled="active" @change="chooseRoot(roots.find((r) => r.path === localRoot)!)">
            <option v-for="root in roots" :key="root.id" :value="root.path">{{ root.name }}</option>
          </select>
          <small class="file-path">{{ localPath || "选择位置" }}</small>
          <div class="file-tree">
            <FileTreeNode
              v-for="root in roots"
              :key="root.id"
              :label="root.name"
              :path="root.path"
              :load="localFiles"
              :open="loadLocal"
            />
          </div>
          <div v-if="loadingLocal" class="empty">正在读取…</div>
          <div v-else-if="localListing" class="file-list" @contextmenu.prevent="openMenu('local', null, $event)" @dragover.prevent="dragOver = ''" @drop.prevent="dropOn('local', null)">
            <div class="file-head"><span>名称</span><span>大小</span><span>修改时间</span></div>
            <div
              v-for="(entry, index) in localListing.entries"
              :key="entry.path"
              class="file-row"
              :class="{ selected: localSelection.includes(entry.path), directory: entry.dir, 'drag-over': dragOver === entry.path }"
              draggable="true"
              @click="selectEntry(localListing.entries, index, $event, 'local')"
              @dblclick="openEntry(entry, 'local')"
              @contextmenu.prevent.stop="openMenu('local', entry, $event)"
              @dragstart="startDrag('local', entry, $event)"
              @dragover.prevent.stop="dragOver = entry.path"
              @dragleave="dragOver = ''"
              @drop.prevent.stop="dropOn('local', entry)"
            >
              <span class="file-name">{{ entry.dir ? "📁" : "📄" }} {{ entry.name }}</span>
              <span>{{ entry.dir ? "—" : human(entry.size) }}</span>
              <span>{{ entry.modified ? new Date(entry.modified * 1000).toLocaleString() : "" }}</span>
            </div>
            <div v-if="!localListing.entries.length" class="empty">空目录</div>
            <small v-if="localListing.truncated" class="file-warning">目录过大，仅显示前 2000 项</small>
          </div>
          <div v-else class="empty">选择一个位置</div>
        </div>

        <div class="file-pane">
          <div class="file-pane-head">
            <strong>对端共享 <small>{{ remoteWritable() ? "完全控制" : "只读" }}</small></strong>
            <span>
              <button class="quiet" :disabled="!remoteListing?.parent" @click="upRemote">上一级</button>
              <button class="quiet" :disabled="!remoteSelection.length || transferring || !remoteProject" @click="downloadSelected">下载选中</button>
              <button class="quiet" :disabled="!remoteProject || !remoteWritable()" @click="newFolder('remote')">新建文件夹</button>
            </span>
          </div>
          <select v-model="remoteProject" :disabled="active || !s.peer?.projects.length" @change="loadRemote('')">
            <option v-if="!s.peer?.projects.length" value="">先连接设备</option>
            <option v-for="project in s.peer?.projects || []" :key="project.id" :value="project.id">{{ project.name }}</option>
          </select>
          <small class="file-path">{{ remotePath || "共享根目录" }}</small>
          <div v-if="s.peer?.projects.length" class="file-tree">
            <FileTreeNode
              v-for="project in s.peer.projects"
              :key="project.id"
              :label="project.name"
              path=""
              :load="remoteTreeLoad(project.id)"
              :open="(path) => remoteTreeOpen(project.id, path)"
            />
          </div>
          <div v-if="!s.peer" class="empty">先连接另一台设备</div>
          <div v-else-if="loadingRemote" class="empty">正在读取…</div>
          <div v-else-if="remoteListing" class="file-list" @contextmenu.prevent="openMenu('remote', null, $event)" @dragover.prevent="dragOver = ''" @drop.prevent="dropOn('remote', null)">
            <div class="file-head"><span>名称</span><span>大小</span><span>修改时间</span></div>
            <div
              v-for="(entry, index) in remoteListing.entries"
              :key="entry.path"
              class="file-row"
              :class="{ selected: remoteSelection.includes(entry.path), directory: entry.dir, 'drag-over': dragOver === entry.path }"
              draggable="true"
              @click="selectEntry(remoteListing.entries, index, $event, 'remote')"
              @dblclick="openEntry(entry, 'remote')"
              @contextmenu.prevent.stop="openMenu('remote', entry, $event)"
              @dragstart="startDrag('remote', entry, $event)"
              @dragover.prevent.stop="dragOver = entry.path"
              @dragleave="dragOver = ''"
              @drop.prevent.stop="dropOn('remote', entry)"
            >
              <span class="file-name">{{ entry.dir ? "📁" : "📄" }} {{ entry.name }}</span>
              <span>{{ entry.dir ? "—" : human(entry.size) }}</span>
              <span>{{ entry.modified ? new Date(entry.modified * 1000).toLocaleString() : "" }}</span>
            </div>
            <div v-if="!remoteListing.entries.length" class="empty">空目录</div>
            <small v-if="remoteListing.truncated" class="file-warning">目录过大，仅显示前 2000 项</small>
          </div>
          <div v-else class="empty">对方尚未授权共享目录</div>
        </div>
      </div>
      <div v-if="s.file_transfer?.active" class="file-progress">
        <span>{{ s.file_transfer.op }} {{ s.file_transfer.current }}</span>
        <progress
          :value="s.file_transfer.file_total > 0 ? s.file_transfer.file_done : s.file_transfer.done"
          :max="s.file_transfer.file_total > 0 ? s.file_transfer.file_total : s.file_transfer.total || Math.max(s.file_transfer.done, 1)"
        ></progress>
        <small v-if="s.file_transfer.file_total > 0">
          {{ human(s.file_transfer.file_done) }} / {{ human(s.file_transfer.file_total) }}
        </small>
        <small v-else>
          {{ s.file_transfer.done }}<template v-if="s.file_transfer.total"> / {{ s.file_transfer.total }}</template>
          项 · {{ human(s.file_transfer.bytes) }}
        </small>
        <button class="quiet" @click="cancelQueueCurrent">取消</button>
      </div>
      <div v-if="queue.length" class="transfer-queue">
        <div class="transfer-queue-head">
          <strong>传输队列</strong>
          <small>{{ queue.filter((task) => task.status === "pending").length }} 待处理</small>
          <span class="grow"></span>
          <button v-if="queueRunning && !queuePaused" class="quiet" @click="pauseQueue">暂停</button>
          <button v-if="queuePaused" class="quiet" @click="resumeQueue">继续</button>
          <button class="quiet" @click="clearQueue">清理已完成</button>
        </div>
        <div v-for="task in queue" :key="task.id" class="transfer-queue-item" :class="task.status">
          <span class="grow">{{ task.label }}</span>
          <small>{{ task.status === "pending" ? "等待" : task.status === "running" ? "进行中" : task.status === "done" ? "完成" : "失败" }}</small>
          <small v-if="task.error" class="transfer-error" :title="task.error">{{ task.error }}</small>
        </div>
      </div>
      <small v-if="transferMessage" class="file-warning">{{ transferMessage }}</small>
      <small>双击目录进入；右键可新建、重命名、删除；选中文件后可上传/下载。传输队列、目录批量、拖拽、编辑和目录同步仍在后续切片。</small>
    </div>
    <div v-if="menu" class="file-menu-overlay" @click="menu = null" @contextmenu.prevent="menu = null"></div>
    <div v-if="menu" class="file-context" :style="{ left: menu.x + 'px', top: menu.y + 'px' }" @click.stop>
      <button v-if="!menu.entry" @click="newFolder(menu.side)">新建文件夹</button>
      <button v-if="!menu.entry && clipboard" @click="pasteClipboard(menu.side)">粘贴</button>
      <button v-if="menu.entry?.dir" @click="openEntry(menu.entry, menu.side); menu = null">打开</button>
      <button v-if="menu.entry && !menu.entry.dir" @click="openEntry(menu.entry, menu.side); menu = null">编辑</button>
      <button v-if="menu.entry" @click="copySelection(menu.side, 'copy', menu.entry)">复制</button>
      <button v-if="menu.entry" @click="copySelection(menu.side, 'cut', menu.entry)">剪切</button>
      <button v-if="menu.entry && !menu.entry.dir && menu.side === 'local'" :disabled="!remoteProject || !remoteWritable()" @click="uploadOne(menu.entry)">上传到对端</button>
      <button v-if="menu.entry && !menu.entry.dir && menu.side === 'remote'" @click="downloadOne(menu.entry)">下载到本机</button>
      <button v-if="menu.entry" :disabled="!canWrite(menu.side)" @click="renameEntry(menu.side, menu.entry)">重命名</button>
      <button v-if="menu.entry" :disabled="!canWrite(menu.side)" @click="deleteEntry(menu.side, menu.entry)">删除</button>
      <button @click="refreshSide(menu.side)">刷新</button>
    </div>
    <div v-if="editor" class="file-editor-overlay" @click.self="closeEditor">
      <div class="file-editor">
        <div class="card-head">
          <div>
            <h2>{{ editor.name }}</h2>
            <small>{{ editor.side === "local" ? "本机" : "对端" }} · {{ editor.path }}</small>
          </div>
          <button class="icon" aria-label="关闭" @click="closeEditor">×</button>
        </div>
        <textarea
          v-model="editor.content"
          spellcheck="false"
          :readonly="editor.saving"
          @keydown.ctrl.s.prevent="saveEditor"
        ></textarea>
        <footer>
          <small v-if="editorDirty()">未保存</small>
          <small v-else>Ctrl+S 保存</small>
          <button @click="closeEditor">关闭</button>
          <button class="primary" :disabled="editor.saving || !editorDirty() || (editor.side === 'remote' && !remoteWritable())" @click="saveEditor">
            {{ editor.saving ? "保存中…" : "保存" }}
          </button>
        </footer>
      </div>
    </div>
    <div v-if="syncOpen" class="file-editor-overlay" @click.self="syncOpen = false">
      <div class="sync-dialog">
        <div class="card-head">
          <div>
            <h2>同步当前目录</h2>
            <small v-if="syncMode === 'project'">项目同步：本机项目根内的相对目录 → 对端项目内同相对路径。</small>
            <small v-else>快速同步：直接以当前本机目录和当前对端目录为目标，支持任意目标路径。</small>
          </div>
          <button class="icon" aria-label="关闭" @click="syncOpen = false">×</button>
        </div>
        <label>同步方式</label>
        <select v-model="syncMode">
          <option value="project">项目同步（事务/备份/可审批）</option>
          <option value="quick">快速同步（任意目标，直接覆盖）</option>
        </select>
        <label>方向</label>
        <select v-model="syncDirection">
          <option value="push">本机 → 对端</option>
          <option value="pull">对端 → 本机</option>
        </select>
        <label class="check"><input v-model="syncMirror" type="checkbox" /> 镜像（删除目标多余项，执行前会显示预览）</label>
        <label class="check" v-if="syncMode === 'project'"><input v-model="syncSnapshot" type="checkbox" /> 使用一致性快照</label>
        <small v-if="syncMode === 'project'">项目同步要求两侧进入相同相对目录；执行前会生成同步计划并审批。</small>
        <small v-else>快速同步不生成事务/备份，不提供回滚；镜像删除本机项会进入回收站，远端删除不可恢复。</small>
        <footer>
          <button @click="syncOpen = false">取消</button>
          <button class="primary" :disabled="transferring" @click="runSync">进入预览</button>
        </footer>
      </div>
    </div>
  </section>
</template>
