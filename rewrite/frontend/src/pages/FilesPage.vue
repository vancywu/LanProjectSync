<script setup lang="ts">
import { onMounted, ref, watch } from "vue";
import { usePage } from "../composables/usePage";
import { fileRoots, localFiles, remoteFiles, type FileEntry, type FileListing, type FileRoot } from "../api";

const { s, page, human, notify, active } = usePage();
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

function upLocal() {
  if (localListing.value?.parent) void loadLocal(localListing.value.parent);
}

function upRemote() {
  if (remoteListing.value?.parent !== undefined && remoteListing.value.parent !== "") {
    void loadRemote(remoteListing.value.parent);
  }
}

function selectEntry(entries: FileEntry[], index: number, event: MouseEvent, side: "local" | "remote") {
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
  if (!entry.dir) return;
  if (side === "local") void loadLocal(entry.path);
  else void loadRemote(entry.path);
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
      </div>

      <div class="files-grid">
        <div class="file-pane">
          <div class="file-pane-head">
            <strong>本机</strong>
            <button class="quiet" :disabled="!localListing?.parent" @click="upLocal">上一级</button>
          </div>
          <select v-model="localRoot" :disabled="active" @change="chooseRoot(roots.find((r) => r.path === localRoot)!)">
            <option v-for="root in roots" :key="root.id" :value="root.path">{{ root.name }}</option>
          </select>
          <small class="file-path">{{ localPath || "选择位置" }}</small>
          <div v-if="loadingLocal" class="empty">正在读取…</div>
          <div v-else-if="localListing" class="file-list">
            <div class="file-head"><span>名称</span><span>大小</span><span>修改时间</span></div>
            <div
              v-for="(entry, index) in localListing.entries"
              :key="entry.path"
              class="file-row"
              :class="{ selected: localSelection.includes(entry.path), directory: entry.dir }"
              @click="selectEntry(localListing.entries, index, $event, 'local')"
              @dblclick="openEntry(entry, 'local')"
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
            <strong>对端共享</strong>
            <button class="quiet" :disabled="!remoteListing?.parent" @click="upRemote">上一级</button>
          </div>
          <select v-model="remoteProject" :disabled="active || !s.peer?.projects.length" @change="loadRemote('')">
            <option v-if="!s.peer?.projects.length" value="">先连接设备</option>
            <option v-for="project in s.peer?.projects || []" :key="project.id" :value="project.id">{{ project.name }}</option>
          </select>
          <small class="file-path">{{ remotePath || "共享根目录" }}</small>
          <div v-if="!s.peer" class="empty">先连接另一台设备</div>
          <div v-else-if="loadingRemote" class="empty">正在读取…</div>
          <div v-else-if="remoteListing" class="file-list">
            <div class="file-head"><span>名称</span><span>大小</span><span>修改时间</span></div>
            <div
              v-for="(entry, index) in remoteListing.entries"
              :key="entry.path"
              class="file-row"
              :class="{ selected: remoteSelection.includes(entry.path), directory: entry.dir }"
              @click="selectEntry(remoteListing.entries, index, $event, 'remote')"
              @dblclick="openEntry(entry, 'remote')"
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
      <small>第一版文件面板只读；上传、下载、右键、拖拽、编辑和目录同步将在后续切片接入。</small>
    </div>
  </section>
</template>
