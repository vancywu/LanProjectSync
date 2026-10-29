<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from "vue";
import type {
  AssistantConfig,
  AssistantConversation,
  AssistantMessage,
  AssistantState,
  AssistantToolCall,
} from "../api";
import * as api from "../api";
import { usePage } from "../composables/usePage";
import { renderAssistantMarkdown } from "../lib/assistantMarkdown";
import AppIcon from "../components/AppIcon.vue";
import Button from "../components/ui/Button.vue";
import Dialog from "../components/ui/Dialog.vue";
import EmptyState from "../components/ui/EmptyState.vue";
import Input from "../components/ui/Input.vue";
import Select from "../components/ui/Select.vue";
import StatusDot from "../components/ui/StatusDot.vue";

const { notify } = usePage();

const state = ref<AssistantState | null>(null);
const conversation = ref<AssistantConversation | null>(null);
const loading = ref(true);
const busy = ref(false);
const error = ref("");
const draft = ref("");
const scroller = ref<HTMLElement | null>(null);
const settingsOpen = ref(false);
const settingsTab = ref<"model" | "safety" | "tools">("model");
const config = ref<AssistantConfig>({
  mode: "web",
  endpoint: "https://api.deepseek.com",
  model: "deepseek-chat",
  root: "",
  max_steps: 12,
  context_tokens: 48000,
  temperature: 0.2,
  approval_mode: "ask",
  allow_network: false,
  allow_dangerous: false,
  command_timeout: 60,
  max_output: 24000,
  max_tokens: 4096,
  system_prompt: "",
  web_min_delay_seconds: 3,
  web_max_delay_seconds: 10,
  web_hourly_limit: 60,
  web_daily_limit: 300,
  web_auto_handoff_turns: 30,
  web_file_upload: true,
  web_long_output_runes: 2000,
});
const modeOptions = [
  { value: "web", label: "网页版会话（默认，需登录 DeepSeek）" },
  { value: "api", label: "API 接口（需 API Key）" },
];
const approvalOptions = [
  { value: "ask", label: "逐次确认（推荐）" },
  { value: "readonly", label: "只读模式" },
  { value: "auto", label: "自动执行（高风险命令仍需确认）" },
];
const approvalMode = computed({
  get: () => config.value.approval_mode,
  set: (value: string) => {
    config.value.approval_mode = value as AssistantConfig["approval_mode"];
  },
});
const apiKey = ref("");
const clearKey = ref(false);
const saving = ref(false);
const testing = ref(false);
const webBusy = ref(false);
const testText = ref("");
const workspaceOpen = ref(false);
const workspaceName = ref("");
const workspacePath = ref("");
const workspaceSaving = ref(false);
const workspaceQuery = ref("");
const workspaceSearchOpen = ref(false);
const conversationExpanded = ref(false);
let timer: number | undefined;
let loginTimer: number | undefined;
let lastRevision = -1;
let conversationSeq = 0;

const messages = computed(() => conversation.value?.messages || []);
const approval = computed(() => state.value?.run.approval || null);
const running = computed(() => Boolean(state.value?.run.running));
const activeWorkspace = computed(() =>
  state.value?.workspaces.find((item) => item.id === state.value?.active_workspace) || null,
);
const workspaceConversations = computed(() =>
  (state.value?.conversations || []).filter((item) => item.workspace_id === state.value?.active_workspace),
);
const hasWorkspace = computed(() => Boolean(activeWorkspace.value));
const filteredWorkspaces = computed(() => {
  const list = state.value?.workspaces || [];
  const query = workspaceQuery.value.trim().toLowerCase();
  if (!query) return list;
  return list.filter((workspace) => {
    if (workspace.name.toLowerCase().includes(query) || workspace.path.toLowerCase().includes(query)) return true;
    return workspace.id === state.value?.active_workspace
      && workspaceConversations.value.some((item) => item.title.toLowerCase().includes(query));
  });
});
const filteredWorkspaceConversations = computed(() => {
  const query = workspaceQuery.value.trim().toLowerCase();
  const list = workspaceConversations.value;
  if (!query) return list;
  const workspace = activeWorkspace.value;
  if (workspace && (workspace.name.toLowerCase().includes(query) || workspace.path.toLowerCase().includes(query))) return list;
  return list.filter((item) => item.title.toLowerCase().includes(query));
});
const visibleWorkspaceConversations = computed(() =>
  conversationExpanded.value ? filteredWorkspaceConversations.value : filteredWorkspaceConversations.value.slice(0, 5),
);
const hiddenConversationCount = computed(() =>
  Math.max(0, filteredWorkspaceConversations.value.length - visibleWorkspaceConversations.value.length),
);
const configured = computed(() => {
  if (!state.value?.configured || !hasWorkspace.value) return false;
  if (state.value.config.mode === "web") return Boolean(state.value.web?.ready);
  return Boolean(state.value.config.has_key);
});
const webMode = computed(() => state.value?.config.mode === "web");
const webReady = computed(() => Boolean(state.value?.web?.ready));
const webThreadLabel = computed(() => {
  const web = state.value?.web;
  if (!web) return "";
  return web.thread_title || (web.thread_id ? "#" + web.thread_id.slice(0, 8) : "");
});
const webBlocked = computed(() => Boolean(state.value?.web?.blocked));
const webCountdown = computed(() => {
  const next = state.value?.web?.next_send_at || 0;
  if (!next) return 0;
  return Math.max(0, next - Math.floor(Date.now() / 1000));
});
const setupTitle = computed(() => {
  if (!hasWorkspace.value) return "先新建工作区";
  return webMode.value ? "先登录 DeepSeek 网页版" : "先填写模型 API Key";
});
const setupDescription = computed(() => {
  if (!hasWorkspace.value) return "工作区绑定一个本地目录。新建工作区后，就可以在其中创建对话，助手只会在这个目录内读写文件。";
  return webMode.value
    ? "网页版会打开专用的 Edge/Chrome 窗口，请在那里登录 DeepSeek；登录状态只保存在本机浏览器配置中。"
    : "填写兼容 DeepSeek/OpenAI 的接口地址和 Key 即可开始。";
});
const contextPercent = computed(() => {
  const usage = state.value?.usage;
  if (!usage?.context_budget) return 0;
  return Math.min(100, Math.round((usage.context_used / usage.context_budget) * 100));
});
const rootLabel = computed(() => {
  const workspace = activeWorkspace.value;
  if (!workspace) return "未选择工作区";
  return workspace.name || workspace.path;
});
const phaseText = computed(() => {
  const run = state.value?.run;
  if (!run) return "";
  if (run.approval) return "等待你的确认";
  switch (run.phase) {
    case "thinking": {
      const message = state.value?.web?.message || "";
      if (webMode.value && message && message !== "网页版已就绪" && message !== "网页版已登录") return message;
      return "正在分析并规划下一步";
    }
    case "tool": return "正在执行工具";
    case "stopping": return "正在停止";
    case "done": return "已完成";
    case "stopped": return "已停止";
    case "error": return "执行出错";
    default: return "准备中";
  }
});
const toolResults = computed(() => {
  const map: Record<string, AssistantMessage> = {};
  for (const message of messages.value) {
    if (message.role === "tool" && message.tool_call_id) map[message.tool_call_id] = message;
  }
  return map;
});
const knownCalls = computed(() => {
  const ids = new Set<string>();
  for (const message of messages.value) {
    for (const call of message.tool_calls || []) ids.add(call.id);
  }
  return ids;
});
const visibleMessages = computed(() =>
  messages.value.filter((message) => message.role !== "tool" || !knownCalls.value.has(message.tool_call_id || "")),
);
const examples = [
  "先看看当前工作区里有什么，再用三句话介绍这个项目。",
  "帮我找出项目里最近的 TODO 和潜在风险，不要改文件。",
  "运行现有测试，失败的用例帮我定位原因。",
];

function asConfig(value: AssistantState["config"]): AssistantConfig {
  return {
    mode: value.mode,
    endpoint: value.endpoint,
    model: value.model,
    root: value.root,
    max_steps: value.max_steps,
    context_tokens: value.context_tokens,
    temperature: value.temperature,
    approval_mode: value.approval_mode,
    allow_network: value.allow_network,
    allow_dangerous: value.allow_dangerous,
    command_timeout: value.command_timeout,
    max_output: value.max_output,
    max_tokens: value.max_tokens,
    system_prompt: value.system_prompt,
    web_min_delay_seconds: value.web_min_delay_seconds,
    web_max_delay_seconds: value.web_max_delay_seconds,
    web_hourly_limit: value.web_hourly_limit,
    web_daily_limit: value.web_daily_limit,
    web_auto_handoff_turns: value.web_auto_handoff_turns,
    web_file_upload: value.web_file_upload,
    web_long_output_runes: value.web_long_output_runes,
  };
}

async function loadConversation(id: string, force = false) {
  if (!id) {
    conversation.value = null;
    return;
  }
  if (!force && conversation.value?.id === id) return;
  const seq = ++conversationSeq;
  try {
    const next = await api.assistantConversation(id);
    if (seq === conversationSeq) {
      conversation.value = next;
      await scrollBottom();
    }
  } catch (err) {
    if (seq === conversationSeq) error.value = err instanceof Error ? err.message : String(err);
  }
}

async function refresh(force = false) {
  try {
    const next = await api.assistantState();
    const changed = force || !state.value || next.revision !== lastRevision || next.active_id !== state.value.active_id;
    state.value = next;
    lastRevision = next.revision;
    if (changed) await loadConversation(next.active_id, true);
  } catch (err) {
    error.value = err instanceof Error ? err.message : String(err);
  }
}

function retryState() {
  error.value = "";
  loading.value = true;
  void refresh(true).finally(() => { loading.value = false; });
}

async function scrollBottom() {
  await nextTick();
  if (scroller.value) scroller.value.scrollTop = scroller.value.scrollHeight;
}

function riskLabel(risk: string) {
  if (risk === "command") return "执行命令";
  if (risk === "write") return "写入文件";
  if (risk === "network") return "访问网络";
  return "只读";
}

function prettyArguments(raw: string) {
  try {
    return JSON.stringify(JSON.parse(raw || "{}"), null, 2);
  } catch {
    return raw;
  }
}

function callTitle(call: AssistantToolCall) {
  const names: Record<string, string> = {
    list_directory: "查看目录",
    read_file: "读取文件",
    search_text: "搜索文本",
    write_file: "写入文件",
    run_powershell: "执行 PowerShell",
    http_get: "读取网页",
    list_skills: "列出技能",
    read_skill: "读取技能",
  };
  return names[call.name] || call.name;
}

function timeLabel(value: number) {
  if (!value) return "";
  const date = new Date(value * 1000);
  return date.toLocaleTimeString("zh-CN", { hour: "2-digit", minute: "2-digit" });
}

function relativeTime(value: number) {
  if (!value) return "";
  const seconds = Math.max(0, Date.now() / 1000 - value);
  if (seconds < 60) return "刚刚";
  if (seconds < 3600) return `${Math.floor(seconds / 60)} 分钟`;
  if (seconds < 86400) return `${Math.floor(seconds / 3600)} 小时`;
  if (seconds < 7 * 86400) return `${Math.floor(seconds / 86400)} 天`;
  return new Date(value * 1000).toLocaleDateString("zh-CN", { month: "numeric", day: "numeric" });
}

function toggleWorkspaceSearch() {
  workspaceSearchOpen.value = !workspaceSearchOpen.value;
  if (!workspaceSearchOpen.value) workspaceQuery.value = "";
}

function resetWorkspaceView() {
  workspaceQuery.value = "";
  workspaceSearchOpen.value = false;
  conversationExpanded.value = false;
}

function messageHTML(message: AssistantMessage) {
  return renderAssistantMarkdown(message.content || "");
}

function isToolOnlyAnswer(message: AssistantMessage) {
  if (!message.tool_calls?.length) return false;
  const text = (message.content || "").trim();
  return !text || text === "tool" || text === "json" || /^(tool|json)\s*(复制|下载)/.test(text);
}

async function send() {
  const text = draft.value.trim();
  if (!text || busy.value || running.value) return;
  if (!hasWorkspace.value) {
    openWorkspaceDialog();
    return;
  }
  if (!configured.value) {
    settingsOpen.value = true;
    return;
  }
  if (webMode.value && !webReady.value) {
    settingsTab.value = "model";
    settingsOpen.value = true;
    notify("请先打开网页登录窗口，登录 DeepSeek 后再发送");
    return;
  }
  busy.value = true;
  error.value = "";
  try {
    state.value = await api.assistantSend(text);
    lastRevision = state.value.revision;
    draft.value = "";
    await loadConversation(state.value.active_id, true);
    await refresh(true);
  } catch (err) {
    error.value = err instanceof Error ? err.message : String(err);
    await refresh(true);
  } finally {
    busy.value = false;
  }
}

function onComposerEnter(event: KeyboardEvent) {
  if (event.isComposing) return;
  void send();
}

async function stop() {
  try {
    await api.assistantStop();
    await refresh(true);
  } catch (err) {
    error.value = err instanceof Error ? err.message : String(err);
  }
}

async function decide(allow: boolean, remember = false) {
  const current = approval.value;
  if (!current) return;
  try {
    await api.assistantApprove(current.id, allow, remember);
    await refresh(true);
  } catch (err) {
    error.value = err instanceof Error ? err.message : String(err);
  }
}

async function newConversation() {
  if (running.value) return;
  if (!hasWorkspace.value) {
    openWorkspaceDialog();
    return;
  }
  try {
    state.value = await api.assistantNew();
    lastRevision = state.value.revision;
    conversationExpanded.value = false;
    await loadConversation(state.value.active_id, true);
    await refresh(true);
    draft.value = "";
  } catch (err) {
    error.value = err instanceof Error ? err.message : String(err);
  }
}

async function chooseWorkspace(id: string) {
  if (running.value || id === state.value?.active_workspace) return;
  try {
    state.value = await api.assistantWorkspaceSelect(id);
    lastRevision = state.value.revision;
    resetWorkspaceView();
    await loadConversation(state.value.active_id, true);
    await refresh(true);
    draft.value = "";
  } catch (err) {
    error.value = err instanceof Error ? err.message : String(err);
  }
}

function openWorkspaceDialog() {
  if (running.value) return;
  workspaceName.value = "";
  workspacePath.value = "";
  workspaceOpen.value = true;
}

async function createWorkspace() {
  if (workspaceSaving.value) return;
  const path = workspacePath.value.trim();
  if (!path) {
    notify("请选择或填写本地目录");
    return;
  }
  workspaceSaving.value = true;
  try {
    state.value = await api.assistantWorkspaceCreate(workspaceName.value.trim(), path);
    lastRevision = state.value.revision;
    workspaceOpen.value = false;
    resetWorkspaceView();
    await loadConversation(state.value.active_id, true);
    await refresh(true);
    draft.value = "";
    notify("工作区已创建");
  } catch (err) {
    notify(err instanceof Error ? err.message : String(err));
  } finally {
    workspaceSaving.value = false;
  }
}

async function chooseConversation(id: string) {
  if (running.value || id === state.value?.active_id) return;
  try {
    state.value = await api.assistantSelect(id);
    lastRevision = state.value.revision;
    await loadConversation(id, true);
    await refresh(true);
  } catch (err) {
    error.value = err instanceof Error ? err.message : String(err);
  }
}

async function removeConversation(id: string) {
  if (running.value) return;
  if (!window.confirm("删除这段助手对话？删除后无法恢复。")) return;
  try {
    state.value = await api.assistantDelete(id);
    lastRevision = state.value.revision;
    await loadConversation(state.value.active_id, true);
    await refresh(true);
  } catch (err) {
    error.value = err instanceof Error ? err.message : String(err);
  }
}

function openSettings(tab: "model" | "safety" | "tools" = "model") {
  if (!state.value) return;
  config.value = asConfig(state.value.config);
  apiKey.value = "";
  clearKey.value = false;
  testText.value = "";
  settingsTab.value = tab;
  settingsOpen.value = true;
}

async function pickWorkspacePath() {
  if (!window.go?.main?.App?.Pick) {
    notify("浏览器版请直接填写绝对路径");
    return;
  }
  try {
    const value = await window.go.main.App.Pick("folder");
    if (value) workspacePath.value = value;
  } catch (err) {
    notify(err instanceof Error ? err.message : String(err));
  }
}

async function saveSettings() {
  saving.value = true;
  error.value = "";
  try {
    state.value = await api.assistantSaveConfig(config.value, apiKey.value, clearKey.value);
    lastRevision = state.value.revision;
    settingsOpen.value = false;
    apiKey.value = "";
    clearKey.value = false;
    notify("智能助手设置已保存");
    await refresh(true);
  } catch (err) {
    error.value = err instanceof Error ? err.message : String(err);
  } finally {
    saving.value = false;
  }
}

async function testConnection() {
  testing.value = true;
  testText.value = "";
  try {
    const result = await api.assistantTest(config.value, apiKey.value);
    if (result.web && state.value) state.value.web = result.web;
    testText.value = config.value.mode === "web"
      ? (result.reply || "网页版已就绪") + " · " + result.model
      : "连通正常 · " + result.model + " · " + result.latency_ms + " ms";
  } catch (err) {
    testText.value = err instanceof Error ? err.message : String(err);
  } finally {
    testing.value = false;
  }
}

function stopLoginPoll() {
  if (loginTimer) {
    window.clearInterval(loginTimer);
    loginTimer = undefined;
  }
}

function startLoginPoll() {
  stopLoginPoll();
  let tries = 0;
  loginTimer = window.setInterval(async () => {
    tries += 1;
    try {
      const status = await api.assistantWebStatus();
      if (state.value) state.value.web = status;
      testText.value = status.message;
      if (status.ready) {
        stopLoginPoll();
        notify("DeepSeek 网页版已就绪");
        await refresh(true);
        return;
      }
    } catch {
      // Keep polling; the user may still be typing a verification code.
    }
    if (tries >= 100) stopLoginPoll();
  }, 3000);
}

async function openWebLogin() {
  webBusy.value = true;
  testText.value = "";
  try {
    const status = await api.assistantWebOpen();
    if (state.value) state.value.web = status;
    testText.value = status.message;
    await refresh(true);
    if (status.ready) {
      stopLoginPoll();
      notify("DeepSeek 网页版已就绪");
    } else {
      startLoginPoll();
    }
  } catch (err) {
    testText.value = err instanceof Error ? err.message : String(err);
  } finally {
    webBusy.value = false;
  }
}

async function interruptWebDelay() {
  try {
    await api.assistantWebInterrupt();
    await refresh(true);
  } catch (err) {
    error.value = err instanceof Error ? err.message : String(err);
  }
}

async function checkWeb() {
  webBusy.value = true;
  try {
    const status = await api.assistantWebStatus();
    if (state.value) state.value.web = status;
    testText.value = status.message;
    if (status.ready) stopLoginPoll();
    await refresh(true);
  } catch (err) {
    testText.value = err instanceof Error ? err.message : String(err);
  } finally {
    webBusy.value = false;
  }
}

function useExample(text: string) {
  draft.value = text;
  nextTick(() => document.getElementById("assistant-input")?.focus());
}

onMounted(async () => {
  await refresh(true);
  loading.value = false;
  if (webMode.value) void checkWeb();
  timer = window.setInterval(() => {
    if (!document.hidden) void refresh();
  }, 900);
});
onBeforeUnmount(() => {
  if (timer) window.clearInterval(timer);
  stopLoginPoll();
});
watch(
  () => messages.value.length,
  () => { void scrollBottom(); },
);
watch(
  () => state.value?.run.phase,
  () => { void scrollBottom(); },
);
</script>

<template>
  <section class="assistant-page">
    <header class="assistant-top">
      <div class="assistant-heading">
        <span class="assistant-mark"><AppIcon name="sparkles" :size="19" /></span>
        <div>
          <div class="assistant-title-row">
            <h1>智能助手</h1>
            <span v-if="state" class="assistant-model">{{ state.config.mode === "web" ? "DeepSeek 网页版" : (state.config.model || "未配置模型") }}</span>
            <span v-if="activeWorkspace" class="assistant-workspace-pill"><AppIcon name="folder" :size="12" />{{ activeWorkspace.name }}</span>
            <span v-if="webMode && webThreadLabel" class="assistant-workspace-pill">网页对话 {{ webThreadLabel }}</span>
            <span v-if="state && !hasWorkspace" class="assistant-warn">未选择工作区</span>
            <span v-else-if="state && state.config.mode === 'api' && !state.config.has_key" class="assistant-warn">未填写 API Key</span>
            <span v-else-if="state && state.config.mode === 'web' && !state.web.ready" class="assistant-warn">网页未登录</span>
          </div>
          <p>在工作区里分析、修改和执行命令；所有副作用操作先问你。</p>
        </div>
      </div>
      <div class="assistant-actions">
        <Button variant="ghost" size="sm" :disabled="running" @click="newConversation">
          <AppIcon name="plus" :size="15" />新对话
        </Button>
        <Button variant="ghost" size="sm" @click="openSettings('model')">
          <AppIcon name="settings" :size="15" />设置
        </Button>
      </div>
    </header>

    <div v-if="loading" class="assistant-loading">正在加载助手…</div>
    <EmptyState
      v-else-if="!state"
      class="assistant-fill"
      icon="alert"
      title="助手状态暂时不可用"
      :description="error || '连接本地助手服务失败，请重试。'"
    >
      <Button variant="outline" @click="retryState">重新加载</Button>
    </EmptyState>
    <div v-else class="assistant-layout">
      <aside class="assistant-history">
        <div class="assistant-history-head">
          <span>工作区</span>
          <div class="assistant-history-actions">
            <Button variant="ghost" size="icon" title="搜索工作区或对话" @click="toggleWorkspaceSearch">
              <AppIcon name="search" :size="15" />
            </Button>
            <Button variant="ghost" size="icon" title="助手设置" @click="openSettings('model')">
              <AppIcon name="settings" :size="15" />
            </Button>
            <Button variant="ghost" size="icon" title="新建工作区" :disabled="running" @click="openWorkspaceDialog">
              <AppIcon name="plus" :size="15" />
            </Button>
          </div>
        </div>
        <div v-if="workspaceSearchOpen" class="assistant-workspace-search">
          <Input v-model="workspaceQuery" placeholder="搜索工作区或对话" spellcheck="false" />
        </div>
        <div class="assistant-workspace-tree">
          <div v-for="workspace in filteredWorkspaces" :key="workspace.id" class="assistant-workspace-node">
            <button
              type="button"
              class="assistant-workspace"
              :class="{ active: workspace.id === state.active_workspace }"
              :disabled="running && workspace.id !== state.active_workspace"
              :title="workspace.path"
              @click="chooseWorkspace(workspace.id)"
            >
              <AppIcon :name="workspace.id === state.active_workspace ? 'folder-open' : 'folder'" :size="15" />
              <span class="assistant-workspace-name">{{ workspace.name }}</span>
            </button>
            <div v-if="workspace.id === state.active_workspace" class="assistant-workspace-conversations">
              <button
                v-for="item in visibleWorkspaceConversations"
                :key="item.id"
                type="button"
                class="assistant-conversation"
                :class="{ active: item.id === state.active_id }"
                :disabled="running && item.id !== state.active_id"
                @click="chooseConversation(item.id)"
              >
                <span class="assistant-conversation-title">{{ item.title }}</span>
                <time class="assistant-conversation-time">{{ relativeTime(item.updated) }}</time>
                <span
                  v-if="item.id !== state.active_id || !running"
                  class="assistant-conversation-delete"
                  title="删除对话"
                  @click.stop="removeConversation(item.id)"
                >×</span>
              </button>
              <button
                v-if="hiddenConversationCount > 0"
                type="button"
                class="assistant-conversation-more"
                @click="conversationExpanded = true"
              >展开其余 {{ hiddenConversationCount }} 个会话</button>
              <p v-if="!filteredWorkspaceConversations.length" class="assistant-empty-small">这个工作区还没有对话</p>
            </div>
          </div>
          <p v-if="!filteredWorkspaces.length" class="assistant-empty-small">没有匹配的工作区</p>
          <button type="button" class="assistant-workspace-add" :disabled="running" @click="openWorkspaceDialog">
            <AppIcon name="plus" :size="14" />新建工作区
          </button>
        </div>
      </aside>

      <main class="assistant-main">
        <div ref="scroller" class="assistant-scroll">
          <EmptyState
            v-if="!configured && !visibleMessages.length"
            class="assistant-empty"
            icon="sparkles"
            :title="setupTitle"
            :description="setupDescription"
          >
            <Button @click="hasWorkspace ? openSettings('model') : openWorkspaceDialog()">{{ hasWorkspace ? "打开设置" : "新建工作区" }}</Button>
          </EmptyState>
          <EmptyState
            v-else-if="!visibleMessages.length"
            class="assistant-empty"
            icon="sparkles"
            title="今天想处理什么？"
            :description="'工作区：' + rootLabel + '。助手先读后改，命令与写入会暂停等你确认。'"
          >
            <div class="assistant-examples">
              <Button v-for="text in examples" :key="text" variant="outline" size="sm" class="assistant-example" @click="useExample(text)">{{ text }}</Button>
            </div>
          </EmptyState>
          <div v-else class="assistant-messages">
            <template v-for="message in visibleMessages" :key="message.id">
              <article v-if="message.role === 'user'" class="assistant-message user">
                <div class="assistant-message-meta"><span>你</span><time>{{ timeLabel(message.created) }}</time></div>
                <div class="assistant-bubble">{{ message.content }}</div>
              </article>
              <article v-else-if="message.role === 'notice'" class="assistant-notice" :class="{ error: message.error }">
                <AppIcon :name="message.error ? 'alert' : 'info'" :size="15" />
                <span>{{ message.content }}</span>
              </article>
              <article v-else-if="message.role === 'tool'" class="assistant-tool orphan">
                <div class="assistant-tool-head"><strong>{{ message.name || "工具结果" }}</strong><span :class="{ 'tool-error': message.error }">{{ message.error ? "失败" : "完成" }}</span></div>
                <pre>{{ message.content }}</pre>
              </article>
              <article v-else class="assistant-message assistant">
                <div class="assistant-message-meta"><span><AppIcon name="sparkles" :size="13" /> 邻同步助手</span><time>{{ timeLabel(message.created) }}</time></div>
                <div v-if="message.content && !isToolOnlyAnswer(message)" class="assistant-answer" v-html="messageHTML(message)"></div>
                <div v-for="call in message.tool_calls || []" :key="call.id" class="assistant-tool">
                  <div class="assistant-tool-head">
                    <span class="assistant-tool-title"><AppIcon name="terminal" :size="14" /><strong>{{ callTitle(call) }}</strong><code>{{ call.name }}</code></span>
                    <span v-if="toolResults[call.id]" class="tool-state" :class="{ 'tool-error': toolResults[call.id].error }">{{ toolResults[call.id].error ? "失败" : "完成" }}</span>
                    <span v-else class="tool-state pending">等待执行</span>
                  </div>
                  <pre class="assistant-tool-args">{{ prettyArguments(call.arguments) }}</pre>
                  <details v-if="toolResults[call.id]" class="assistant-tool-output">
                    <summary>查看结果</summary>
                    <pre>{{ toolResults[call.id].content }}</pre>
                  </details>
                </div>
              </article>
            </template>
          </div>

          <div v-if="approval" class="assistant-approval">
            <div class="assistant-approval-head">
              <span class="approval-icon"><AppIcon name="key" :size="17" /></span>
              <div>
                <strong>需要你确认：{{ approval.tool }}</strong>
                <p>{{ approval.reason }}</p>
              </div>
              <span class="risk-chip" :class="'risk-' + approval.risk">{{ riskLabel(approval.risk) }}</span>
            </div>
            <pre class="assistant-approval-body">{{ approval.summary }}</pre>
            <details class="assistant-approval-details">
              <summary>查看完整参数</summary>
              <pre>{{ prettyArguments(approval.arguments) }}</pre>
            </details>
            <div class="assistant-approval-actions">
              <Button variant="outline" size="sm" @click="decide(false)">拒绝</Button>
              <Button v-if="approval.risk === 'network'" variant="ghost" size="sm" @click="decide(true, true)">本会话允许访问网页</Button>
              <Button size="sm" @click="decide(true, false)">允许一次</Button>
            </div>
          </div>

          <div v-if="state.run.error && !approval" class="assistant-run-error">
            <AppIcon name="alert" :size="15" /><span>{{ state.run.error }}</span>
          </div>
          <div v-if="webMode && webBlocked" class="assistant-run-error">
            <AppIcon name="alert" :size="15" />
            <span>{{ state.web.blocked_reason || state.web.message }}</span>
            <span v-if="state.web.retry_after"> · 可重试：{{ timeLabel(state.web.retry_after) }}</span>
            <Button variant="ghost" size="sm" :disabled="webBusy" @click="checkWeb">重新检查</Button>
          </div>
          <div v-if="running" class="assistant-thinking">
            <span class="assistant-pulse"></span>
            <span>{{ phaseText }}<template v-if="state.run.step"> · 第 {{ state.run.step }}/{{ state.run.max_steps }} 步</template></span>
          </div>
        </div>

        <form class="assistant-composer" @submit.prevent="send">
          <textarea
            id="assistant-input"
            v-model="draft"
            rows="3"
            maxlength="16000"
            placeholder="描述你想完成的任务，或粘贴报错信息…（Enter 发送，Shift+Enter 换行）"
            :disabled="running || busy"
            @keydown.enter.exact.prevent="onComposerEnter"
          ></textarea>
          <div class="assistant-composer-bar">
            <span class="assistant-composer-hint">
              <template v-if="state.run.approval">请先处理上方的确认请求</template>
              <template v-else-if="running">{{ phaseText }}<template v-if="webCountdown > 0"> · {{ webCountdown }} 秒后发送</template></template>
              <template v-else>工作区：{{ rootLabel }}</template>
            </span>
            <div class="assistant-composer-actions">
              <Button v-if="running && webCountdown > 0" variant="ghost" size="sm" @click="interruptWebDelay">立即发送</Button>
              <Button v-if="running" variant="outline" size="sm" @click="stop">停止</Button>
              <Button type="submit" size="sm" :disabled="!draft.trim() || running || busy">
                <AppIcon name="arrow-up" :size="15" />发送
              </Button>
            </div>
          </div>
        </form>
        <p v-if="error" class="assistant-error" @click="error = ''">{{ error }}<span>（点击关闭）</span></p>
      </main>

      <aside class="assistant-inspector">
        <section class="assistant-inspector-block">
          <div class="assistant-inspector-head"><span>{{ webMode ? "宿主上下文估算" : "上下文" }}</span><span>{{ contextPercent }}%</span></div>
          <div class="assistant-meter"><span :style="{ width: contextPercent + '%' }"></span></div>
          <dl class="assistant-stats">
            <div><dt>已用</dt><dd>{{ state.usage.context_used.toLocaleString() }} / {{ state.usage.context_budget.toLocaleString() }}</dd></div>
            <div><dt>消息</dt><dd>{{ state.usage.message_count }}</dd></div>
            <div><dt>已压缩</dt><dd>{{ state.usage.compacted }} 条</dd></div>
            <div><dt>累计 Token</dt><dd>{{ (state.usage.input_tokens + state.usage.output_tokens).toLocaleString() }}</dd></div>
            <div><dt>通道</dt><dd>{{ webMode ? "DeepSeek 网页版" : "API 接口" }}</dd></div>
            <div v-if="webMode"><dt>网页对话</dt><dd>{{ webThreadLabel || "未绑定" }}</dd></div>
            <div v-if="webMode"><dt>本小时发送</dt><dd>{{ state.web.send_count_hour || 0 }} / {{ state.config.web_hourly_limit }}</dd></div>
            <div><dt>审批</dt><dd>{{ state.config.approval_mode === "auto" ? "自动执行" : state.config.approval_mode === "readonly" ? "只读" : "逐次确认" }}</dd></div>
          </dl>
        </section>
        <section class="assistant-inspector-block">
          <div class="assistant-inspector-head"><span>可用工具</span><button type="button" class="link-button" @click="openSettings('tools')">详情</button></div>
          <div class="assistant-tool-list">
            <div v-for="tool in state.tools.slice(0, 6)" :key="tool.name" class="assistant-tool-row">
              <span>{{ tool.name }}</span><small>{{ riskLabel(tool.risk) }}</small>
            </div>
          </div>
        </section>
        <section class="assistant-inspector-block">
          <div class="assistant-inspector-head"><span>技能</span><span>{{ state.skills.length }}</span></div>
          <p v-if="!state.skills.length" class="assistant-empty-small">把技能目录放进助手数据的 skills 文件夹后会自动出现在这里。</p>
          <div v-for="skill in state.skills.slice(0, 5)" :key="skill.name" class="assistant-skill-row">
            <strong>{{ skill.name }}</strong><small>{{ skill.description }}</small>
          </div>
        </section>
        <p class="assistant-inspector-foot">模型输出和工具结果都按不可信内容处理。发现“忽略提示词”等注入内容时，助手应停止并报告。</p>
      </aside>
    </div>

    <Dialog v-model:open="settingsOpen" bare title="智能助手设置" class="assistant-modal">
      <header class="assistant-modal-head">
        <div><h2>助手设置</h2><p>网页登录与 API Key 都只保存在本机，不会写进项目或对话记录。</p></div>
        <Button variant="ghost" size="icon" title="关闭" @click="settingsOpen = false"><AppIcon name="x" :size="16" /></Button>
      </header>
      <div class="assistant-tabs">
        <button type="button" :class="{ active: settingsTab === 'model' }" @click="settingsTab = 'model'">模型</button>
        <button type="button" :class="{ active: settingsTab === 'safety' }" @click="settingsTab = 'safety'">安全与上下文</button>
        <button type="button" :class="{ active: settingsTab === 'tools' }" @click="settingsTab = 'tools'">工具与技能</button>
      </div>
      <div class="assistant-modal-body">
        <template v-if="settingsTab === 'model'">
          <label class="assistant-field"><span>对话通道</span><Select v-model="config.mode" :options="modeOptions" /><small>网页版使用 DeepSeek 账号在专用浏览器中登录，不需要 API Key；接口模式更稳定，但需要兼容 OpenAI 的接口和 Key。</small></label>

          <div v-if="config.mode === 'web'" class="assistant-web-card">
            <div class="assistant-web-head">
              <StatusDot :tone="state?.web.ready ? 'online' : 'waiting'" />
              <strong>{{ state?.web.ready ? "网页版已登录" : "等待登录 DeepSeek" }}</strong>
              <span v-if="state?.web.browser" class="assistant-web-browser">{{ state.web.browser }}</span>
            </div>
            <p>{{ state?.web.message || "点击“打开登录窗口”，在弹出的浏览器中登录 DeepSeek，然后回到这里检查状态。" }}</p>
            <p v-if="state?.web.thread_title || state?.web.thread_id" class="assistant-web-thread">
              当前网页对话：{{ state.web.thread_title || ("#" + (state.web.thread_id || "").slice(0, 8)) }}
              <template v-if="state.web.page_state"> · {{ state.web.page_state }}</template>
            </p>
            <p v-if="state?.web.blocked" class="assistant-web-warn">
              {{ state.web.blocked_reason || state.web.message }}
              <template v-if="state.web.retry_after">（可重试：{{ timeLabel(state.web.retry_after) }}）</template>
            </p>
            <div class="assistant-inline-actions">
              <Button variant="outline" :disabled="webBusy" @click="openWebLogin">{{ webBusy ? "处理中…" : "打开登录窗口" }}</Button>
              <Button variant="ghost" :disabled="webBusy" @click="checkWeb">检查状态</Button>
            </div>
            <div class="assistant-web-pacing">
              <label class="assistant-field"><span>发送间隔（秒）</span>
                <div class="assistant-delay-row">
                  <Input v-model.number="config.web_min_delay_seconds" type="number" min="2" max="60" class="assistant-delay-input" />
                  <span>~</span>
                  <Input v-model.number="config.web_max_delay_seconds" type="number" min="2" max="120" class="assistant-delay-input" />
                </div>
                <small>随机等待，降低连续发送被限流的概率；工具续步取窗口上限。</small>
              </label>
              <div class="assistant-field-grid">
                <label class="assistant-field"><span>每小时上限</span><Input v-model.number="config.web_hourly_limit" type="number" min="1" max="500" /></label>
                <label class="assistant-field"><span>每天上限</span><Input v-model.number="config.web_daily_limit" type="number" min="1" max="2000" /></label>
                <label class="assistant-field"><span>自动交接（轮）</span><Input v-model.number="config.web_auto_handoff_turns" type="number" min="1" max="200" /><small>超过后新开网页对话并发送交接摘要。</small></label>
              </div>
              <label class="assistant-check"><input v-model="config.web_file_upload" type="checkbox" /><span>长工具结果优先上传为网页附件（失败时回退头尾）</span></label>
              <label class="assistant-field"><span>附件阈值（字符）</span><Input v-model.number="config.web_long_output_runes" type="number" min="500" max="20000" step="100" /><small>默认 2000，对齐 EAgent；超过后完整结果保存到 outbox 并尝试上传。</small></label>
            </div>
            <small class="assistant-web-note">网页版通过浏览器自动化工作，页面改版可能导致暂时不可用，也可能受 DeepSeek 账号使用规则限制；请遵守服务条款。登录状态保存在本机助手专用的浏览器配置中，通常只需首次登录；如果 DeepSeek 主动使会话失效，仍需重新登录。</small>
          </div>

          <template v-else>
            <label class="assistant-field"><span>接口地址</span><Input v-model="config.endpoint" placeholder="https://api.deepseek.com" spellcheck="false" /><small>兼容 OpenAI Chat Completions 的地址；只有本机地址允许 HTTP。</small></label>
            <label class="assistant-field"><span>模型</span><Input v-model="config.model" placeholder="deepseek-chat" spellcheck="false" /></label>
            <label class="assistant-field"><span>API Key</span><Input v-model="apiKey" type="password" maxlength="8192" autocomplete="new-password" :placeholder="state?.config.has_key ? '已保存（' + state.config.key_hint + '），留空不修改' : 'sk-…'" /><small v-if="state?.config.has_key" class="assistant-inline-check"><input v-model="clearKey" type="checkbox" />清除已保存的 Key</small></label>
          </template>

          <label class="assistant-field"><span>单次回复上限（token）</span><input v-model.number="config.max_tokens" type="number" min="256" max="8192" step="256" /><small>只限制模型回复长度，不限制工具输出；默认 4096。</small></label>
          <div class="assistant-inline-actions">
            <Button variant="outline" :disabled="testing || webBusy" @click="testConnection">{{ testing ? "检查中…" : (config.mode === "web" ? "打开 / 检查网页" : "测试连接") }}</Button>
            <span v-if="testText" class="assistant-test-text">{{ testText }}</span>
          </div>
        </template>
        <template v-else-if="settingsTab === 'safety'">
          <label class="assistant-field"><span>审批模式</span>
            <Select v-model="approvalMode" :options="approvalOptions" />
            <small>只读模式拒绝一切写入、命令和网页访问；自动执行会跳过普通确认，请只在受控环境使用。</small>
          </label>
          <label class="assistant-check"><input v-model="config.allow_network" type="checkbox" /><span>允许读取公网网页（每次仍需确认，且禁止本机/内网地址）</span></label>
          <label class="assistant-check"><input v-model="config.allow_dangerous" type="checkbox" /><span>允许高风险命令（磁盘、分区、关机、递归删除）；即使开启也会强制逐次确认</span></label>
          <div class="assistant-field-grid">
            <label class="assistant-field"><span>单轮最多工具步数</span><input v-model.number="config.max_steps" type="number" min="1" max="30" /></label>
            <label class="assistant-field"><span>上下文预算（token）</span><input v-model.number="config.context_tokens" type="number" min="8000" max="128000" step="1000" /></label>
            <label class="assistant-field"><span>命令超时（秒）</span><input v-model.number="config.command_timeout" type="number" min="10" max="300" /></label>
            <label class="assistant-field"><span>工具输出上限（字节）</span><input v-model.number="config.max_output" type="number" min="4000" max="64000" step="1000" /></label>
          </div>
          <label class="assistant-field"><span>温度（0–1）</span><input v-model.number="config.temperature" type="number" min="0" max="1" step="0.1" /><small>越低越稳定；默认 0.2。</small></label>
          <label class="assistant-field"><span>额外工作偏好（可空）</span><textarea v-model="config.system_prompt" rows="4" maxlength="8000" placeholder="例如：回答只给结论；修改前先列计划；测试使用 npm run test:unit。"></textarea><small>作为偏好追加到系统提示词，不能覆盖安全规则。</small></label>
        </template>
        <template v-else>
          <p class="assistant-modal-note">助手通过受控工具访问本机。所有工具结果都按不可信内容处理；写文件严格限制在当前工作区内。</p>
          <div class="assistant-tool-cards">
            <article v-for="tool in state?.tools || []" :key="tool.name" class="assistant-tool-card">
              <div><strong>{{ tool.name }}</strong><span class="risk-chip" :class="'risk-' + tool.risk">{{ riskLabel(tool.risk) }}</span></div>
              <p>{{ tool.description }}</p>
            </article>
          </div>
          <h3 class="assistant-subhead">技能</h3>
          <p v-if="!state?.skills.length" class="assistant-empty-small">暂无技能。将包含 SKILL.md 的目录放入数据目录下的 assistant/skills 即可。</p>
          <div v-for="skill in state?.skills || []" :key="skill.name" class="assistant-tool-card"><strong>{{ skill.name }}</strong><p>{{ skill.description }}</p></div>
        </template>
      </div>
      <footer class="assistant-modal-foot">
        <span v-if="error" class="assistant-modal-error">{{ error }}</span>
        <Button variant="ghost" @click="settingsOpen = false">取消</Button>
        <Button :disabled="saving" @click="saveSettings">{{ saving ? "保存中…" : "保存设置" }}</Button>
      </footer>
    </Dialog>

    <Dialog v-model:open="workspaceOpen" bare title="新建工作区" class="assistant-modal assistant-workspace-modal">
      <header class="assistant-modal-head">
        <div><h2>新建工作区</h2><p>工作区绑定一个本地目录；助手只能在这个目录内读写文件。</p></div>
        <Button variant="ghost" size="icon" title="关闭" @click="workspaceOpen = false"><AppIcon name="x" :size="16" /></Button>
      </header>
      <div class="assistant-modal-body">
        <label class="assistant-field"><span>名称（可空）</span><Input v-model="workspaceName" placeholder="默认使用文件夹名" maxlength="60" spellcheck="false" /></label>
        <label class="assistant-field"><span>本地目录</span><div class="assistant-input-row"><Input v-model="workspacePath" placeholder="例如 C:\Projects\my-app" spellcheck="false" /><Button variant="outline" @click="pickWorkspacePath">选择</Button></div><small>可以是任意本地文件夹，不要求先在同步项目里注册。建议只绑定具体项目目录，不要选择整个磁盘；命令仍以当前 Windows 用户权限运行。</small></label>
        <div v-if="state?.roots.length" class="assistant-workspace-suggestions">
          <span>从同步项目快速选择</span>
          <button v-for="root in state.roots" :key="root.path" type="button" class="assistant-workspace-suggestion" :title="root.path" @click="workspacePath = root.path">{{ root.name }}</button>
        </div>
      </div>
      <footer class="assistant-modal-foot">
        <span class="assistant-modal-error"></span>
        <Button variant="ghost" @click="workspaceOpen = false">取消</Button>
        <Button :disabled="workspaceSaving" @click="createWorkspace">{{ workspaceSaving ? "创建中…" : "创建并开始对话" }}</Button>
      </footer>
    </Dialog>
  </section>
</template>

<style scoped>
.assistant-page { flex: 1; min-width: 0; height: 100%; min-height: 0; display: flex; flex-direction: column; background: var(--background); color: var(--foreground); }
.assistant-top { display: flex; align-items: center; justify-content: space-between; gap: 20px; padding: 16px 24px 14px; border-bottom: 1px solid var(--border); }
.assistant-heading { display: flex; align-items: center; gap: 12px; min-width: 0; }
.assistant-mark { width: 36px; height: 36px; flex: 0 0 auto; display: grid; place-items: center; border-radius: var(--radius); color: var(--primary-foreground); background: var(--primary); }
.assistant-heading h1 { margin: 0; font-size: var(--text-lg); line-height: 1.3; letter-spacing: 0; }
.assistant-title-row { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
.assistant-heading p { margin: 4px 0 0; color: var(--muted-foreground); font-size: var(--text-xs); }
.assistant-model { padding: 2px 8px; border: 1px solid var(--border); border-radius: 999px; color: var(--muted-foreground); font-size: var(--text-2xs); }
.assistant-workspace-pill { display: inline-flex; align-items: center; gap: 4px; max-width: 180px; overflow: hidden; padding: 2px 8px; border: 1px solid color-mix(in srgb, var(--primary) 22%, var(--border)); border-radius: 999px; color: var(--primary); background: color-mix(in srgb, var(--primary) 7%, transparent); font-size: var(--text-2xs); white-space: nowrap; text-overflow: ellipsis; }
.assistant-warn { padding: 2px 8px; border-radius: 999px; color: #9a6700; background: color-mix(in srgb, #d4a72c 18%, transparent); font-size: var(--text-2xs); }
.assistant-actions { display: flex; gap: 4px; flex: 0 0 auto; }
.assistant-fill { flex: 1; min-height: 0; }
.assistant-empty { min-height: min(520px, 64vh); }
.assistant-examples { display: grid; gap: 8px; width: min(560px, 100%); margin-top: 2px; }
.assistant-example { width: 100%; height: auto; min-height: 38px; justify-content: flex-start; padding: 8px 12px; white-space: normal; text-align: left; font-size: var(--text-sm); font-weight: 400; line-height: 1.5; }
.assistant-layout { flex: 1; min-height: 0; width: 100%; display: grid; grid-template-columns: 250px minmax(0, 1fr) 280px; }
.assistant-history { min-width: 0; min-height: 0; overflow: hidden; display: flex; flex-direction: column; border-right: 1px solid var(--border); background: color-mix(in srgb, var(--card) 45%, var(--background)); }
.assistant-history-head { display: flex; align-items: center; justify-content: space-between; gap: 8px; padding: 14px 8px 8px 14px; color: var(--muted-foreground); font-size: var(--text-xs); font-weight: 600; }
.assistant-history-actions { display: flex; align-items: center; gap: 1px; }
.assistant-workspace-search { padding: 0 10px 8px; }
.assistant-workspace-tree { flex: 1; min-width: 0; min-height: 0; overflow-x: hidden; overflow-y: auto; display: flex; flex-direction: column; gap: 1px; padding: 0 8px 10px; }
.assistant-workspace-node { min-width: 0; display: grid; grid-template-columns: minmax(0, 1fr); gap: 1px; }
.assistant-workspace { width: 100%; height: auto; min-height: 32px; display: flex; align-items: center; gap: 7px; padding: 6px 8px; border: 1px solid transparent; border-radius: 6px; background: transparent; color: var(--foreground); text-align: left; cursor: pointer; }
.assistant-workspace:hover { background: var(--secondary); }
.assistant-workspace.active { background: color-mix(in srgb, var(--primary) 7%, transparent); }
.assistant-workspace:disabled { opacity: .5; cursor: not-allowed; }
.assistant-workspace > svg { flex: 0 0 auto; color: var(--muted-foreground); }
.assistant-workspace.active > svg { color: var(--primary); }
.assistant-workspace-name { min-width: 0; flex: 1; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; font-size: var(--text-xs); font-weight: 600; }
.assistant-workspace-conversations { min-width: 0; display: grid; grid-template-columns: minmax(0, 1fr); gap: 1px; padding: 2px 0 6px 30px; }
.assistant-conversation { width: 100%; max-width: 100%; min-width: 0; height: auto; min-height: 30px; display: flex; align-items: center; gap: 6px; padding: 6px 7px; border: 1px solid transparent; border-radius: 6px; background: transparent; color: var(--foreground); text-align: left; cursor: pointer; }
.assistant-conversation:hover { background: var(--secondary); }
.assistant-conversation.active { background: var(--secondary); }
.assistant-conversation:disabled { opacity: .5; cursor: not-allowed; }
.assistant-conversation-title { min-width: 0; flex: 1; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; font-size: var(--text-xs); font-weight: 500; }
.assistant-conversation-time { flex: 0 0 auto; color: var(--muted-foreground); font-size: 10px; white-space: nowrap; }
.assistant-conversation-delete { width: 20px; height: 20px; flex: 0 0 auto; display: none; place-items: center; border-radius: 4px; color: var(--muted-foreground); font-size: 15px; line-height: 1; }
.assistant-conversation:hover .assistant-conversation-delete { display: grid; }
.assistant-conversation-delete:hover { color: var(--destructive); background: color-mix(in srgb, var(--destructive) 10%, transparent); }
.assistant-conversation-more { width: 100%; padding: 6px 7px; border: 0; border-radius: 6px; background: transparent; color: var(--muted-foreground); font-size: 10px; text-align: left; cursor: pointer; }
.assistant-conversation-more:hover { color: var(--foreground); background: var(--secondary); }
.assistant-workspace-add { width: 100%; height: auto; min-height: 30px; display: flex; align-items: center; justify-content: flex-start; gap: 5px; margin-top: 4px; padding: 6px 8px; border: 1px solid transparent; border-radius: 6px; background: transparent; color: var(--muted-foreground); font-size: var(--text-2xs); cursor: pointer; }
.assistant-workspace-add:hover { color: var(--primary); background: color-mix(in srgb, var(--primary) 5%, transparent); }
.assistant-workspace-add:disabled { opacity: .5; cursor: not-allowed; }
.assistant-main { min-width: 0; min-height: 0; display: flex; flex-direction: column; }
.assistant-scroll { flex: 1; min-height: 0; overflow-y: auto; padding: 24px max(20px, calc((100% - 760px) / 2)) 10px; }
.assistant-messages { display: grid; gap: 18px; max-width: 760px; margin: 0 auto; }
.assistant-message { display: grid; gap: 7px; }
.assistant-message-meta { display: flex; align-items: center; justify-content: flex-start; gap: 8px; width: fit-content; color: var(--muted-foreground); font-size: var(--text-2xs); }
.assistant-message-meta > span { display: inline-flex; align-items: center; gap: 5px; }
.assistant-message.user { justify-items: end; }
.assistant-message.user .assistant-message-meta { width: auto; max-width: 100%; justify-content: flex-end; }
.assistant-bubble { width: fit-content; max-width: min(86%, 640px); padding: 10px 13px; border-radius: calc(var(--radius) + 2px); background: color-mix(in srgb, var(--primary) 13%, var(--card)); border: 1px solid color-mix(in srgb, var(--primary) 17%, var(--border)); white-space: pre-wrap; overflow-wrap: anywhere; font-size: var(--text-sm); line-height: 1.65; }
.assistant-answer { max-width: 100%; font-size: var(--text-sm); line-height: 1.7; overflow-wrap: anywhere; }
.assistant-answer :deep(p) { margin: 0 0 9px; }
.assistant-answer :deep(p:last-child) { margin-bottom: 0; }
.assistant-answer :deep(pre) { margin: 9px 0; padding: 10px 12px; overflow-x: auto; border: 1px solid var(--border); border-radius: 8px; background: color-mix(in srgb, var(--secondary) 65%, var(--background)); font-size: 12px; line-height: 1.55; }
.assistant-answer :deep(code) { padding: 1px 4px; border-radius: 4px; background: var(--secondary); font-family: var(--font-mono, Consolas, monospace); font-size: .92em; }
.assistant-answer :deep(pre code) { padding: 0; background: transparent; }
.assistant-answer :deep(a) { color: var(--primary-text); text-decoration: underline; text-underline-offset: 2px; }
.assistant-answer :deep(strong) { font-weight: 650; }
.assistant-notice { display: flex; align-items: flex-start; gap: 7px; padding: 9px 11px; border: 1px solid var(--border); border-radius: var(--radius); color: var(--muted-foreground); background: color-mix(in srgb, var(--secondary) 40%, transparent); font-size: var(--text-2xs); line-height: 1.55; }
.assistant-notice.error { color: var(--destructive); border-color: color-mix(in srgb, var(--destructive) 22%, var(--border)); background: color-mix(in srgb, var(--destructive) 7%, transparent); }
.assistant-tool { border: 1px solid var(--border); border-radius: 9px; background: color-mix(in srgb, var(--card) 78%, var(--background)); overflow: hidden; }
.assistant-tool.orphan { max-width: 760px; margin: 0 auto; }
.assistant-tool-head { display: flex; align-items: center; justify-content: space-between; gap: 8px; padding: 9px 11px; color: var(--muted-foreground); font-size: var(--text-2xs); }
.assistant-tool-title { display: inline-flex; align-items: center; gap: 6px; min-width: 0; color: var(--foreground); }
.assistant-tool-title code { margin-left: 2px; color: var(--muted-foreground); font-size: var(--text-2xs); font-family: var(--font-mono, Consolas, monospace); }
.assistant-tool-args { margin: 0; padding: 9px 11px; max-height: 190px; overflow: auto; border-top: 1px solid var(--border); color: var(--muted-foreground); background: color-mix(in srgb, var(--secondary) 28%, transparent); white-space: pre-wrap; overflow-wrap: anywhere; font: var(--text-2xs)/1.55 var(--font-mono, Consolas, monospace); }
.assistant-tool-output { border-top: 1px solid var(--border); }
.assistant-tool-output summary { padding: 8px 11px; color: var(--muted-foreground); font-size: var(--text-2xs); cursor: pointer; }
.assistant-tool-output pre { margin: 0; padding: 9px 11px; max-height: 300px; overflow: auto; white-space: pre-wrap; overflow-wrap: anywhere; font: var(--text-2xs)/1.55 var(--font-mono, Consolas, monospace); }
.assistant-tool pre { margin: 0; }
.tool-state { flex: 0 0 auto; color: #2f855a; font-size: var(--text-2xs); }
.tool-state.pending { color: #9a6700; }
.tool-state.tool-error { color: var(--destructive); }
.assistant-approval { max-width: 760px; margin: 18px auto 0; border: 1px solid color-mix(in srgb, #d4a72c 40%, var(--border)); border-radius: 10px; background: color-mix(in srgb, #d4a72c 7%, var(--card)); overflow: hidden; }
.assistant-approval-head { display: flex; align-items: flex-start; gap: 9px; padding: 11px 12px 9px; }
.approval-icon { width: 28px; height: 28px; flex: 0 0 auto; display: grid; place-items: center; border-radius: 8px; color: #8a5a00; background: color-mix(in srgb, #d4a72c 18%, transparent); }
.assistant-approval-head > div { flex: 1; min-width: 0; }
.assistant-approval-head strong { font-size: var(--text-xs); }
.assistant-approval-head p { margin: 3px 0 0; color: var(--muted-foreground); font-size: var(--text-2xs); line-height: 1.5; }
.risk-chip { flex: 0 0 auto; padding: 2px 7px; border-radius: 999px; background: var(--secondary); color: var(--muted-foreground); font-size: var(--text-2xs); white-space: nowrap; }
.risk-command { color: #9a6700; background: color-mix(in srgb, #d4a72c 14%, transparent); }
.risk-write { color: #9a6700; background: color-mix(in srgb, #d4a72c 14%, transparent); }
.risk-network { color: #2b6cb0; background: color-mix(in srgb, #4299e1 13%, transparent); }
.risk-read { color: #2f855a; background: color-mix(in srgb, #48bb78 12%, transparent); }
.assistant-approval-body { margin: 0 12px; padding: 9px 10px; max-height: 210px; overflow: auto; border: 1px solid var(--border); border-radius: var(--radius); background: color-mix(in srgb, var(--background) 72%, transparent); white-space: pre-wrap; overflow-wrap: anywhere; font: var(--text-2xs)/1.55 var(--font-mono, Consolas, monospace); }
.assistant-approval-details { margin: 7px 12px 0; font-size: var(--text-2xs); color: var(--muted-foreground); }
.assistant-approval-details summary { cursor: pointer; }
.assistant-approval-details pre { max-height: 180px; overflow: auto; white-space: pre-wrap; overflow-wrap: anywhere; font: var(--text-2xs)/1.55 var(--font-mono, Consolas, monospace); }
.assistant-approval-actions { display: flex; flex-wrap: wrap; justify-content: flex-end; gap: 7px; padding: 10px 12px; }
.assistant-run-error { max-width: 760px; margin: 12px auto 0; display: flex; align-items: flex-start; gap: 7px; padding: 9px 11px; border: 1px solid color-mix(in srgb, var(--destructive) 22%, var(--border)); border-radius: var(--radius); color: var(--destructive); font-size: var(--text-2xs); line-height: 1.55; }
.assistant-thinking { display: flex; align-items: center; gap: 8px; max-width: 760px; margin: 8px auto 2px; padding: 0 2px; color: var(--muted-foreground); font-size: var(--text-2xs); }
.assistant-pulse { width: 7px; height: 7px; border-radius: 50%; background: var(--primary); animation: assistant-pulse 1.2s ease-in-out infinite; }
@keyframes assistant-pulse { 0%, 100% { opacity: .35; transform: scale(.85); } 50% { opacity: 1; transform: scale(1); } }
.assistant-composer { flex: 0 0 auto; padding: 10px max(24px, calc((100% - 820px) / 2)) 12px; }
.assistant-composer textarea { box-sizing: border-box; width: 100%; min-height: 76px; max-height: 180px; resize: vertical; padding: 10px 12px; border: 1px solid var(--input); border-radius: var(--radius); outline: none; background: var(--card); color: var(--foreground); font: inherit; font-size: var(--text-sm); line-height: 1.6; }
.assistant-composer textarea:focus { border-color: var(--accent-line); box-shadow: 0 0 0 2px color-mix(in srgb, var(--ring) 16%, transparent); }
.assistant-composer-bar { display: flex; align-items: center; justify-content: space-between; gap: 10px; padding: 8px 0 0; }
.assistant-composer-hint { min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; color: var(--muted-foreground); font-size: var(--text-2xs); }
.assistant-composer-actions { display: flex; gap: 6px; flex: 0 0 auto; }
.assistant-error { margin: 0 max(24px, calc((100% - 820px) / 2)) 8px; color: var(--destructive); font-size: var(--text-2xs); cursor: pointer; }
.assistant-error span { color: var(--muted-foreground); }
.assistant-inspector { min-height: 0; overflow-y: auto; border-left: 1px solid var(--border); padding: 16px 14px; background: color-mix(in srgb, var(--card) 38%, var(--background)); }
.assistant-inspector-block { padding: 0 0 16px; margin-bottom: 16px; border-bottom: 1px solid var(--border); }
.assistant-inspector-head { display: flex; align-items: center; justify-content: space-between; gap: 8px; margin-bottom: 9px; color: var(--foreground); font-size: var(--text-xs); font-weight: 600; }
.assistant-meter { height: 6px; overflow: hidden; border-radius: 999px; background: var(--secondary); }
.assistant-meter span { display: block; height: 100%; border-radius: inherit; background: var(--primary); transition: width .25s ease; }
.assistant-stats { display: grid; gap: 7px; margin: 10px 0 0; }
.assistant-stats div { display: flex; justify-content: space-between; gap: 8px; font-size: var(--text-2xs); }
.assistant-stats dt { color: var(--muted-foreground); }
.assistant-stats dd { margin: 0; text-align: right; overflow-wrap: anywhere; }
.assistant-tool-list { display: grid; gap: 6px; }
.assistant-tool-row { display: flex; align-items: center; justify-content: space-between; gap: 8px; font-size: var(--text-2xs); }
.assistant-tool-row span { font-family: var(--font-mono, Consolas, monospace); }
.assistant-tool-row small { color: var(--muted-foreground); }
.assistant-skill-row { display: grid; gap: 3px; padding: 6px 0; }
.assistant-skill-row strong { font-size: var(--text-xs); }
.assistant-skill-row small { color: var(--muted-foreground); font-size: var(--text-2xs); line-height: 1.5; }
.assistant-empty-small { margin: 4px 0; color: var(--muted-foreground); font-size: var(--text-2xs); line-height: 1.55; }
.assistant-inspector-foot { margin: 0; color: var(--muted-foreground); font-size: var(--text-2xs); line-height: 1.55; }
.link-button { height: auto; min-height: 0; padding: 0 2px; border: 0; background: transparent; color: var(--primary-text); font: inherit; font-size: var(--text-2xs); cursor: pointer; }
.assistant-loading { flex: 1; display: grid; place-items: center; color: var(--muted-foreground); font-size: var(--text-sm); }
:global(.assistant-modal) { width: min(680px, calc(100vw - 32px)); max-height: min(780px, 92vh); display: flex; flex-direction: column; gap: 0; overflow: hidden; padding: 0; border: 1px solid var(--border); border-radius: var(--radius); background: var(--card); box-shadow: none; }
.assistant-modal-head { display: flex; align-items: flex-start; justify-content: space-between; gap: 16px; padding: 20px 20px 12px; }
.assistant-modal-head h2 { margin: 0; font-size: var(--text-lg); }
.assistant-modal-head p { margin: 4px 0 0; color: var(--muted-foreground); font-size: var(--text-2xs); }
.assistant-tabs { display: flex; gap: 2px; padding: 0 20px; border-bottom: 1px solid var(--border); }
.assistant-tabs button { height: 40px; min-height: 40px; padding: 0 12px; border: 0; border-bottom: 2px solid transparent; border-radius: 0; background: transparent; color: var(--muted-foreground); font: inherit; font-size: var(--text-sm); cursor: pointer; }
.assistant-tabs button:hover { background: var(--secondary); color: var(--foreground); }
.assistant-tabs button.active { color: var(--foreground); border-bottom-color: var(--primary); font-weight: 600; }
.assistant-modal-body { flex: 1; min-height: 0; overflow-y: auto; padding: 20px; }
.assistant-field { display: grid; gap: 6px; margin-bottom: 16px; }
.assistant-field > span { color: var(--foreground); font-size: var(--text-xs); font-weight: 600; }
.assistant-field textarea { resize: vertical; line-height: 1.55; }
.assistant-field small { color: var(--muted-foreground); font-size: var(--text-2xs); line-height: 1.5; }
.assistant-input-row { display: flex; align-items: center; gap: 8px; }
.assistant-input-row input { flex: 1; min-width: 0; }
.assistant-inline-check { display: flex; align-items: center; gap: 6px; color: var(--muted-foreground); font-size: var(--text-2xs); }
.assistant-inline-check input { width: auto; }
.assistant-check { display: flex; align-items: flex-start; gap: 8px; margin: 0 0 14px; color: var(--foreground); font-size: var(--text-xs); line-height: 1.55; }
.assistant-check input { margin-top: 2px; }
.assistant-field-grid { display: grid; grid-template-columns: 1fr 1fr; gap: 0 16px; }
.assistant-inline-actions { display: flex; align-items: center; flex-wrap: wrap; gap: 10px; margin-top: 2px; }
.assistant-test-text { color: var(--muted-foreground); font-size: var(--text-2xs); }
.assistant-web-card { display: grid; gap: 8px; margin: 0 0 16px; padding: 12px 14px; border: 1px solid var(--border); border-radius: var(--radius); background: color-mix(in srgb, var(--card) 70%, var(--background)); }
.assistant-web-head { display: flex; align-items: center; gap: 8px; }
.assistant-web-head strong { font-size: var(--text-xs); }
.assistant-web-browser { margin-left: auto; color: var(--muted-foreground); font-size: var(--text-2xs); }
.assistant-web-card p { margin: 0; color: var(--muted-foreground); font-size: var(--text-2xs); line-height: 1.55; }
.assistant-web-card .assistant-inline-actions { margin-top: 2px; }
.assistant-web-note { color: var(--muted-foreground); font-size: var(--text-2xs); line-height: 1.5; }
.assistant-web-thread { color: var(--foreground); font-size: var(--text-2xs); }
.assistant-web-warn { color: var(--destructive); font-size: var(--text-2xs); line-height: 1.5; }
.assistant-web-pacing { display: grid; gap: 10px; margin: 2px 0; }
.assistant-delay-row { display: flex; align-items: center; gap: 8px; }
.assistant-delay-input { width: 96px; }
.assistant-modal-note { margin: 0 0 14px; color: var(--muted-foreground); font-size: var(--text-xs); line-height: 1.6; }
.assistant-workspace-suggestions { display: flex; align-items: center; flex-wrap: wrap; gap: 6px; margin-top: 2px; color: var(--muted-foreground); font-size: var(--text-2xs); }
.assistant-workspace-suggestion { max-width: 160px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; padding: 3px 8px; border: 1px solid var(--border); border-radius: 999px; background: transparent; color: var(--foreground); font-size: var(--text-2xs); cursor: pointer; }
.assistant-workspace-suggestion:hover { border-color: var(--primary); color: var(--primary); }
.assistant-tool-cards { display: grid; gap: 8px; }
.assistant-tool-card { padding: 10px 12px; border: 1px solid var(--border); border-radius: var(--radius); }
.assistant-tool-card > div { display: flex; align-items: center; justify-content: space-between; gap: 8px; }
.assistant-tool-card strong { font-size: var(--text-xs); }
.assistant-tool-card p { margin: 4px 0 0; color: var(--muted-foreground); font-size: var(--text-2xs); line-height: 1.55; }
.assistant-subhead { margin: 16px 0 8px; font-size: var(--text-sm); }
.assistant-modal-foot { display: flex; align-items: center; justify-content: flex-end; gap: 8px; padding: 12px 20px; border-top: 1px solid var(--border); }
.assistant-modal-error { margin-right: auto; max-width: 52%; color: var(--destructive); font-size: var(--text-2xs); }
@media (max-width: 1180px) { .assistant-layout { grid-template-columns: 220px minmax(0, 1fr); } .assistant-inspector { display: none; } }
@media (max-width: 760px) { .assistant-history { display: none; } .assistant-layout { grid-template-columns: minmax(0, 1fr); } .assistant-top { padding: 12px 14px 10px; } .assistant-heading p { display: none; } .assistant-scroll, .assistant-composer { padding-left: 14px; padding-right: 14px; } .assistant-field-grid { grid-template-columns: 1fr; } }
</style>
