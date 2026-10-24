<script setup lang="ts">
import { computed } from "vue";
import type { State } from "../api";
import Button from "../components/ui/Button.vue";

const props = defineProps<{ open: boolean; state: State }>();
const emit = defineEmits<{
  close: [];
  end: [id: string];
  endAll: [];
  approve: [id: string];
  reject: [id: string];
  revoke: [id: string];
}>();

const local = computed(() => props.state.terminal);
const sessions = computed(() => local.value?.sessions ?? []);
const running = computed(() => sessions.value.filter((session) => session.state === "running").length);
const requests = computed(() => local.value?.requests ?? []);
const grants = computed(() => local.value?.grants ?? []);

function time(value?: number) {
  if (!value) return "";
  const date = new Date(value * 1000);
  return date.toLocaleString("zh-CN", {
    month: "2-digit",
    day: "2-digit",
    hour: "2-digit",
    minute: "2-digit",
    hour12: false,
  });
}

function stateLabel(state: string) {
  return state === "running" ? "运行中" : "已结束";
}
</script>

<template>
  <Teleport to="body">
    <div v-if="open" class="overlay" @click.self="emit('close')">
      <section class="dialog hosted-dialog" role="dialog" aria-modal="true" aria-label="本机托管终端">
        <header class="hosted-head">
          <div>
            <h2>本机托管终端</h2>
            <p>其他设备连接到这台电脑后打开的终端。结束会话会立即断开对方，但不会影响你自己的终端标签。</p>
          </div>
          <button class="hosted-close" type="button" aria-label="关闭" @click="emit('close')">×</button>
        </header>

        <section class="hosted-section">
          <div class="hosted-title">
            <strong>托管会话</strong>
            <span>{{ sessions.length }} 个 · {{ running }} 个运行中</span>
          </div>
          <div v-if="!sessions.length" class="hosted-empty">当前没有本机托管的终端。</div>
          <ul v-else class="hosted-list">
            <li v-for="session in sessions" :key="session.id">
              <div class="hosted-main">
                <strong>{{ session.name || "未知设备" }}</strong>
                <span class="hosted-meta">
                  {{ session.shell || "shell" }}
                  <template v-if="session.project"> · {{ session.project }}</template>
                  <template v-if="session.cols && session.rows"> · {{ session.cols }}×{{ session.rows }}</template>
                </span>
              </div>
              <span class="hosted-state" :class="session.state">{{ stateLabel(session.state) }}</span>
              <span class="hosted-time">{{ time(session.created) }}</span>
              <Button variant="outline" size="sm" @click="emit('end', session.id)">{{ session.state === "running" ? "结束" : "移除" }}</Button>
            </li>
          </ul>
        </section>

        <section v-if="requests.length" class="hosted-section">
          <div class="hosted-title">
            <strong>待审批申请</strong>
            <span>{{ requests.length }} 个</span>
          </div>
          <ul class="hosted-list">
            <li v-for="request in requests" :key="request.id">
              <div class="hosted-main">
                <strong>{{ request.name || "未知设备" }}</strong>
                <span class="hosted-meta">{{ request.device || "等待确认" }}</span>
              </div>
              <span class="hosted-time">{{ time(request.created) }}</span>
              <Button variant="ghost" size="sm" @click="emit('reject', request.id)">拒绝</Button>
              <Button size="sm" @click="emit('approve', request.id)">允许</Button>
            </li>
          </ul>
        </section>

        <section v-if="grants.length" class="hosted-section">
          <div class="hosted-title">
            <strong>已授权设备</strong>
            <span>{{ grants.length }} 台</span>
          </div>
          <ul class="hosted-list">
            <li v-for="grant in grants" :key="grant.id">
              <div class="hosted-main">
                <strong>{{ grant.name || "未知设备" }}</strong>
                <span class="hosted-meta">{{ grant.device || "已记住登录" }}</span>
              </div>
              <Button variant="outline" size="sm" @click="emit('revoke', grant.id)">撤销授权</Button>
            </li>
          </ul>
        </section>

        <footer class="hosted-foot">
          <span class="hosted-hint">结束全部会同时断开所有远端终端。</span>
          <Button variant="ghost" @click="emit('close')">关闭</Button>
          <Button variant="destructive" :disabled="!running" @click="emit('endAll')">全部结束</Button>
        </footer>
      </section>
    </div>
  </Teleport>
</template>

<style scoped>
.hosted-dialog {
  width: min(720px, calc(100vw - 48px));
  max-height: min(78vh, 720px);
  display: flex;
  flex-direction: column;
  gap: 0;
  padding: 0;
  overflow: hidden;
  background: var(--card);
  border: 1px solid var(--border);
  border-radius: calc(var(--radius) + 4px);
  box-shadow: 0 24px 64px rgb(0 0 0 / 0.18);
}
.hosted-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 16px;
  padding: 20px 22px 16px;
  border-bottom: 1px solid var(--border);
}
.hosted-head h2 {
  margin: 0;
  font-size: 16px;
  font-weight: 600;
  color: var(--foreground);
}
.hosted-head p {
  margin: 6px 0 0;
  max-width: 54ch;
  font-size: 12.5px;
  line-height: 1.6;
  color: var(--muted-foreground);
}
.hosted-close {
  flex: 0 0 auto;
  width: 30px;
  height: 30px;
  border: 0;
  border-radius: 8px;
  background: transparent;
  color: var(--muted-foreground);
  font-size: 20px;
  line-height: 1;
  cursor: pointer;
}
.hosted-close:hover {
  background: var(--secondary);
  color: var(--foreground);
}
.hosted-section {
  padding: 16px 22px 0;
}
.hosted-section:last-of-type {
  padding-bottom: 4px;
}
.hosted-title {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: 12px;
  margin-bottom: 8px;
}
.hosted-title strong {
  font-size: 12.5px;
  font-weight: 600;
  letter-spacing: 0.01em;
  color: var(--foreground);
}
.hosted-title span {
  font-size: 11.5px;
  color: var(--muted-foreground);
}
.hosted-empty {
  padding: 18px;
  border: 1px dashed var(--border);
  border-radius: var(--radius);
  text-align: center;
  font-size: 12.5px;
  color: var(--muted-foreground);
}
.hosted-list {
  display: flex;
  flex-direction: column;
  gap: 6px;
  margin: 0;
  padding: 0;
  list-style: none;
  max-height: 240px;
  overflow: auto;
}
.hosted-list li {
  display: flex;
  align-items: center;
  gap: 10px;
  min-height: 44px;
  padding: 6px 10px;
  border: 1px solid var(--border);
  border-radius: var(--radius);
  background: var(--background);
}
.hosted-main {
  display: flex;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
  flex: 1 1 auto;
}
.hosted-main strong {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: 12.5px;
  font-weight: 600;
  color: var(--foreground);
}
.hosted-meta {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: 11.5px;
  color: var(--muted-foreground);
}
.hosted-state {
  flex: 0 0 auto;
  padding: 2px 8px;
  border-radius: 999px;
  background: var(--secondary);
  color: var(--muted-foreground);
  font-size: 11px;
}
.hosted-state.running {
  background: color-mix(in srgb, var(--primary) 14%, transparent);
  color: var(--primary);
}
.hosted-time {
  flex: 0 0 auto;
  font-size: 11.5px;
  font-variant-numeric: tabular-nums;
  color: var(--muted-foreground);
}
.hosted-foot {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-top: 16px;
  padding: 14px 22px;
  border-top: 1px solid var(--border);
  background: var(--card);
}
.hosted-hint {
  flex: 1 1 auto;
  font-size: 11.5px;
  color: var(--muted-foreground);
}
</style>
