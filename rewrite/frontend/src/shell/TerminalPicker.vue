<script setup lang="ts">
import { computed, ref, watch } from "vue";
import type { State } from "../api";
import type { Workspace } from "../composables/useWorkspace";
import AppIcon from "../components/AppIcon.vue";
import Button from "../components/ui/Button.vue";
import Dialog from "../components/ui/Dialog.vue";
import EmptyState from "../components/ui/EmptyState.vue";

const props = defineProps<{
  open: boolean;
  state: State;
  workspace: Workspace;
  initialHost?: string;
}>();
const emit = defineEmits<{ close: [] }>();

type PickerProject = { id: string; name: string };
type PickerHost = {
  id: string;
  name: string;
  address: string;
  projects: PickerProject[];
  connected: boolean;
  online: boolean;
  favorite: boolean;
};

const hostId = ref("");
const projectId = ref("");
const nameInput = ref("");
const nameTouched = ref(false);
const submitting = ref(false);

function mergeProjects(current: PickerProject[], incoming: PickerProject[]): PickerProject[] {
  const merged = new Map(current.map((project) => [project.id, project]));
  for (const project of incoming) {
    if (project?.id && !merged.has(project.id)) merged.set(project.id, { id: project.id, name: project.name || project.id });
  }
  return [...merged.values()];
}

const hosts = computed<PickerHost[]>(() => {
  const now = Date.now() / 1000;
  const found = new Map<string, PickerHost>();
  const add = (host: PickerHost) => {
    const existing = found.get(host.id);
    if (!existing) {
      found.set(host.id, { ...host, projects: mergeProjects([], host.projects) });
      return;
    }
    existing.name = existing.name || host.name;
    existing.address = existing.address || host.address;
    existing.projects = mergeProjects(existing.projects, host.projects);
    existing.connected = existing.connected || host.connected;
    existing.online = existing.online || host.online;
    existing.favorite = existing.favorite || host.favorite;
  };

  for (const connection of props.state.connections || []) {
    if (!connection.id) continue;
    add({
      id: connection.id,
      name: connection.name || connection.address,
      address: connection.address || "",
      projects: (connection.projects || []).map((project) => ({ id: project.id, name: project.name })),
      connected: true,
      online: true,
      favorite: false,
    });
  }
  for (const device of props.state.devices || []) {
    const id = device.id || device.address;
    if (!id) continue;
    if (!device.verified && !device.connected) continue;
    add({
      id,
      name: device.name || device.address,
      address: device.address || "",
      projects: [],
      connected: !!device.connected,
      online: !!device.connected || now - (device.seen || 0) < 14,
      favorite: !!device.favorite,
    });
  }
  if (props.state.peer?.id) {
    add({
      id: props.state.peer.id,
      name: props.state.peer.name || props.state.peer.id,
      address: "",
      projects: (props.state.peer.projects || []).map((project) => ({ id: project.id, name: project.name })),
      connected: true,
      online: true,
      favorite: false,
    });
  }
  return [...found.values()].sort((a, b) => {
    if (a.connected !== b.connected) return a.connected ? -1 : 1;
    if (a.online !== b.online) return a.online ? -1 : 1;
    if (a.favorite !== b.favorite) return a.favorite ? -1 : 1;
    return a.name.localeCompare(b.name, "zh-CN");
  });
});

const current = computed(
  () => hosts.value.find((host) => host.id === hostId.value || host.address === hostId.value) || null,
);
const hostOptions = computed(() => hosts.value.map((host) => ({ value: host.id, label: hostLabel(host) })));
const projectOptions = computed(() =>
  (current.value?.projects || []).map((project) => ({ value: project.id, label: project.name })),
);
const currentProject = computed(
  () => current.value?.projects.find((project) => project.id === projectId.value) || null,
);
const autoName = computed(() => currentProject.value?.name || current.value?.name || "");
const namePlaceholder = computed(() => autoName.value || "自动命名");
const nameHint = computed(() => {
  if (nameTouched.value) return "清空则使用远端项目名；同名终端会自动追加编号。";
  if (currentProject.value) return "当前显示自动名称，可直接修改；同名终端会自动追加编号。";
  return "未选择项目时使用对端默认项目名；同名终端会自动追加编号。";
});

watch(
  () => props.open,
  (open) => {
    if (open) resetSelection();
  },
  { immediate: true },
);
watch(hostId, (id, previous) => {
  if (id === previous) return;
  const host = hosts.value.find((item) => item.id === id || item.address === id);
  if (!host?.projects?.some((project) => project.id === projectId.value)) {
    projectId.value = host?.projects?.[0]?.id || "";
  }
  nameTouched.value = false;
  nameInput.value = autoName.value;
});
watch(projectId, (id, previous) => {
  if (id === previous) return;
  if (!nameTouched.value) nameInput.value = autoName.value;
});
watch(projectOptions, (options) => {
  if (!options.some((option) => option.value === projectId.value)) {
    projectId.value = options[0]?.value || "";
  }
});
watch(hosts, (list) => {
  if (!props.open) return;
  if (!list.some((host) => host.id === hostId.value || host.address === hostId.value)) resetSelection();
});

function resetSelection() {
  submitting.value = false;
  const preferred =
    hosts.value.find((host) => host.id === props.initialHost || host.address === props.initialHost) ||
    hosts.value[0];
  hostId.value = preferred?.id || "";
  projectId.value = preferred?.projects?.[0]?.id || "";
  nameTouched.value = false;
  nameInput.value = autoName.value || preferred?.name || "";
}

function resetAutoName() {
  nameTouched.value = false;
  nameInput.value = autoName.value;
}

function hostLabel(host: PickerHost) {
  const parts: string[] = [];
  if (host.connected) parts.push("已连接");
  else if (!host.online) parts.push("离线");
  if (!host.projects.length) parts.push("无共享项目");
  const name = host.address && host.address !== host.name ? `${host.name} · ${host.address}` : host.name;
  return parts.length ? `${name} · ${parts.join(" · ")}` : name;
}

function confirm() {
  const host = current.value;
  if (!host || submitting.value) return;
  submitting.value = true;
  const project = currentProject.value;
  void props.workspace.openTerminal(
    {
      key: host.id,
      name: host.name,
      address: host.address,
      online: host.online,
    },
    {
      project: project?.id || undefined,
      projectName: project?.name || undefined,
      name: nameTouched.value ? nameInput.value.trim() || undefined : undefined,
      newTab: true,
    },
  );
  emit("close");
}
</script>

<template>
  <Dialog
    :open="open"
    title="打开远程终端"
    description="选择主机和远端项目目录。终端名称默认来自远端项目，重名时会自动追加编号。"
    class="w-[min(540px,92vw)]"
    @update:open="(value: boolean) => { if (!value) emit('close'); }"
  >
    <template v-if="hosts.length">
      <div class="picker-form">
        <label for="terminal-host">主机</label>
        <select id="terminal-host" v-model="hostId" class="picker-select">
          <option v-for="option in hostOptions" :key="option.value" :value="option.value">
            {{ option.label }}
          </option>
        </select>

        <label for="terminal-project">项目目录</label>
        <select id="terminal-project" v-model="projectId" class="picker-select" :disabled="!projectOptions.length">
          <option v-if="!projectOptions.length" value="">使用对端默认目录</option>
          <option v-for="option in projectOptions" :key="option.value" :value="option.value">{{ option.label }}</option>
        </select>
        <p class="picker-hint">
          {{ projectOptions.length ? "终端会打开在所选项目目录中。" : "该主机没有共享项目或尚未连接；终端会使用对端默认目录。" }}
        </p>

        <div class="picker-name-head">
          <label for="terminal-name">终端名称</label>
          <button v-if="nameTouched" type="button" class="picker-auto" @click="resetAutoName">使用自动名称</button>
        </div>
        <input
          id="terminal-name"
          v-model="nameInput"
          class="picker-input"
          maxlength="80"
          spellcheck="false"
          :placeholder="namePlaceholder"
          @input="nameTouched = true"
        />
        <p class="picker-hint">{{ nameHint }}</p>
      </div>
      <footer class="picker-actions">
        <Button variant="outline" @click="emit('close')">取消</Button>
        <Button :disabled="!current || submitting" @click="confirm">
          <AppIcon name="terminal" :size="14" />打开终端
        </Button>
      </footer>
    </template>
    <EmptyState
      v-else
      icon="network"
      title="没有可用的主机"
      description="先在设备总览连接并配对一台设备，再打开远程终端。"
    >
      <Button variant="outline" @click="emit('close')">关闭</Button>
    </EmptyState>
  </Dialog>
</template>

<style scoped>
.picker-form {
  display: flex;
  flex-direction: column;
  gap: 6px;
}
.picker-form label {
  margin-top: 8px;
  color: var(--muted-foreground);
  font-size: var(--text-xs);
}
.picker-select,
.picker-input {
  width: 100%;
  height: 36px;
  padding: 0 10px;
  border: 1px solid var(--border);
  border-radius: 4px;
  background: var(--card);
  color: var(--foreground);
  font-size: 13px;
}
.picker-input {
  font-weight: 500;
}
.picker-select:disabled {
  color: var(--muted-foreground);
  background: var(--secondary);
}
.picker-name-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  margin-top: 8px;
}
.picker-name-head label {
  margin-top: 0;
}
.picker-auto {
  height: 22px;
  min-height: 0;
  padding: 0 6px;
  border: 0;
  border-radius: 4px;
  background: transparent;
  color: var(--primary-text);
  font-size: 11.5px;
}
.picker-auto:hover {
  background: var(--accent-soft);
  color: var(--primary-text);
}
.picker-hint {
  margin: 2px 0 0;
  color: var(--muted-foreground);
  font-size: var(--text-xs);
  line-height: 1.6;
}
.picker-actions {
  display: flex;
  justify-content: flex-end;
  gap: 8px;
  margin-top: 16px;
}
</style>
