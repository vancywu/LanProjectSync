<script setup lang="ts">
import { computed, ref } from "vue";
import { usePage } from "../composables/usePage";
import type { Job } from "../api";
import AppIcon from "../components/AppIcon.vue";
import Button from "../components/ui/Button.vue";
import EmptyState from "../components/ui/EmptyState.vue";

const { s, page, active, terminal, human, command, ask, states } = usePage();

type Filter = "all" | "complete" | "failed" | "cancelled";
const filter = ref<Filter>("all");
const filters: { id: Filter; label: string }[] = [
  { id: "all", label: "全部" },
  { id: "complete", label: "完成" },
  { id: "failed", label: "失败" },
  { id: "cancelled", label: "已取消" },
];
const expanded = ref<string | null>(null);

const history = computed<Job[]>(() => terminal.value ?? []);
const counts = computed(() => ({
  all: history.value.length,
  complete: history.value.filter((job) => job.state === "complete").length,
  failed: history.value.filter((job) => job.state === "failed").length,
  cancelled: history.value.filter((job) => job.state === "cancelled").length,
}));
const filtered = computed(() =>
  filter.value === "all" ? history.value : history.value.filter((job) => job.state === filter.value),
);

function directionLabel(value: string) {
  return value === "push" ? "发送到另一台" : "从另一台取回";
}
function stateLabel(state: string) {
  return states[state] || state;
}
function when(value?: number) {
  if (!value) return "—";
  return new Date(value * 1000).toLocaleString("zh-CN", { hour12: false });
}
function taskHint(job: Job) {
  if (job.state === "failed") return "检查网络、权限、文件占用；可在设置页导出诊断。";
  if (job.state === "cancelled") return "如仍保留可续传会话，可在上方“可续传”继续。";
  if (job.state === "rejected") return "接收端拒绝了本次传输。";
  if (job.state === "complete") return "传输已完成。";
  return "";
}
</script>

<template>
  <section v-show="page === 'history'" class="history-page">
    <section v-if="s.retries?.length" class="panel">
      <header class="panel-head">
        <div class="panel-title">
          <h2>未应用文件</h2>
          <span class="count">{{ s.retries.length }} 组</span>
        </div>
        <p class="panel-desc">目标文件被其他程序占用或权限不足；已应用的文件不会回滚。</p>
      </header>
      <div v-for="r in s.retries" :key="r.id" class="retry-item">
        <div class="retry-summary">
          <strong>{{ r.root }}</strong>
          <span>{{ r.count }} 个文件 · {{ when(r.updated) }}</span>
        </div>
        <ul v-if="r.failures.length" class="retry-files">
          <li v-for="f in r.failures.slice(0, 5)" :key="r.id + f.path">
            <span class="path">{{ f.path }}</span>
            <span>{{ f.error }}（{{ f.attempts }} 次尝试）</span>
          </li>
        </ul>
        <span v-if="r.count > 5" class="muted">还有 {{ r.count - 5 }} 个文件未展开</span>
        <footer class="row-actions">
          <Button size="sm" :disabled="active" @click="command({ action: 'retry-failed', id: r.id })">重试失败文件</Button>
          <Button
            variant="outline"
            size="sm"
            :disabled="active"
            @click="ask('放弃未应用文件', '将删除这些文件的暂存副本，不再重试；已经应用的文件保持不变。', () => command({ action: 'discard-failed', id: r.id }))"
          >
            放弃
          </Button>
        </footer>
      </div>
    </section>

    <section v-if="s.resumes?.length" class="panel">
      <header class="panel-head">
        <div class="panel-title">
          <h2>可续传</h2>
          <span class="count">{{ s.resumes.length }}</span>
        </div>
        <p class="panel-desc">快照仍保留；继续时只补未完成文件，删除会清理暂存区和快照。</p>
      </header>
      <div v-for="r in s.resumes" :key="r.id" class="resume-row">
        <div class="grow">
          <strong>{{ r.project }} → {{ r.remote }}</strong>
          <span>{{ human(r.bytes) }} · {{ r.files }} 个动作 · {{ when(r.created) }}</span>
        </div>
        <Button size="sm" :disabled="active" @click="command({ action: 'resume-transfer-session', id: r.id })">继续传输</Button>
        <Button
          variant="outline"
          size="sm"
          :disabled="active"
          @click="ask('删除续传会话', '将放弃未完成传输，并删除暂存区和一致性快照。', () => command({ action: 'discard-transfer-session', id: r.id }))"
        >
          删除
        </Button>
      </div>
    </section>

    <section class="panel">
      <header class="panel-head history-head">
        <div class="panel-title">
          <h2>传输记录</h2>
          <span class="count">{{ filtered.length }} / {{ history.length }}</span>
        </div>
        <div class="panel-tools">
          <div class="filters" role="tablist" aria-label="按状态筛选">
            <button
              v-for="item in filters"
              :key="item.id"
              type="button"
              role="tab"
              :aria-selected="filter === item.id"
              :class="{ active: filter === item.id }"
              @click="filter = item.id"
            >
              {{ item.label }}<span>{{ counts[item.id] }}</span>
            </button>
          </div>
          <Button
            variant="outline"
            size="sm"
            :disabled="active || !history.length"
            @click="ask('清空传输记录', '清除已结束的传输记录，不影响项目文件、备份和日志', () => command({ action: 'clear-history' }))"
          >
            清空记录
          </Button>
        </div>
      </header>

      <EmptyState
        v-if="!history.length"
        icon="clock"
        title="暂无传输记录"
        description="完成一次项目同步或文件发送后，记录会出现在这里。"
      />
      <EmptyState
        v-else-if="!filtered.length"
        icon="clock"
        compact
        title="没有匹配的记录"
        description="换一个状态筛选试试。"
      />

      <div v-else class="history-table" role="table">
        <div class="history-row history-head-row" role="row">
          <span>状态</span>
          <span>任务</span>
          <span>方向</span>
          <span>数据量</span>
          <span>时间</span>
          <span></span>
        </div>
        <template v-for="job in filtered" :key="job.id">
          <button
            type="button"
            role="row"
            class="history-row history-item"
            :class="{ open: expanded === job.id }"
            :aria-expanded="expanded === job.id"
            @click="expanded = expanded === job.id ? null : job.id"
          >
            <span class="state" :class="job.state">{{ stateLabel(job.state) }}</span>
            <span class="task">
              <strong>{{ job.name }}</strong>
              <small v-if="job.message">{{ job.message }}</small>
            </span>
            <span class="cell-muted">{{ directionLabel(job.direction) }}</span>
            <span class="cell-muted">{{ human(job.summary?.bytes || 0) }}</span>
            <span class="cell-muted">{{ when(job.created) }}</span>
            <AppIcon name="chevron-right" :size="14" class="chevron" :class="{ open: expanded === job.id }" />
          </button>
          <div v-if="expanded === job.id" class="history-detail">
            <div><span>方向</span><strong>{{ directionLabel(job.direction) }}</strong></div>
            <div><span>发起方</span><strong>{{ job.requester || "本机" }}</strong></div>
            <div><span>文件</span><strong>{{ job.summary?.copy || 0 }} 复制 / {{ job.summary?.mkdir || 0 }} 目录 / {{ job.summary?.delete || 0 }} 删除</strong></div>
            <div><span>数据量</span><strong>{{ human(job.summary?.bytes || 0) }}</strong></div>
            <div><span>开始时间</span><strong>{{ when(job.created) }}</strong></div>
            <div><span>任务 ID</span><code>{{ job.id.slice(0, 12) }}</code></div>
            <p v-if="taskHint(job)" class="task-hint">{{ taskHint(job) }}</p>
          </div>
        </template>
      </div>
    </section>

    <section v-if="s.conflicts?.length" class="panel">
      <header class="panel-head">
        <div class="panel-title">
          <h2>冲突版本</h2>
          <span class="count">{{ s.conflicts.length }}</span>
        </div>
        <div class="panel-tools">
          <Button
            variant="outline"
            size="sm"
            :disabled="active"
            @click="ask('清空冲突记录', '只清空记录，不删除 .lps-conflicts 中的副本文件', () => command({ action: 'conflict-clear' }))"
          >
            清空记录
          </Button>
        </div>
      </header>
      <div v-for="c in s.conflicts" :key="c.id" class="resume-row">
        <div class="grow">
          <strong>{{ c.project_name }} · {{ c.path }}</strong>
          <span>{{ when(c.time) }} · {{ human(c.size) }} · {{ c.restored ? "已恢复" : "保留中" }}</span>
          <span class="path">{{ c.copy }}</span>
        </div>
        <Button
          variant="outline"
          size="sm"
          :disabled="active || c.restored"
          @click="ask('恢复冲突版本', '将用这份副本覆盖当前项目文件；若自动同步已开启，可能再次被对端覆盖。建议先关闭自动同步。', () => command({ action: 'conflict-restore', id: c.id }))"
        >
          恢复我的版本
        </Button>
      </div>
    </section>

    <section class="panel">
      <header class="panel-head">
        <div class="panel-title">
          <h2>可恢复备份</h2>
          <span class="count">{{ s.backups.length }}</span>
        </div>
      </header>
      <EmptyState v-if="!s.backups.length" icon="archive" compact title="暂无备份" description="开启“保留历史备份”后，覆盖前的版本会出现在这里。" />
      <div v-for="b in s.backups" :key="b.id" class="resume-row">
        <div class="grow">
          <strong>{{ b.root }}</strong>
          <span>{{ when(b.time) }} · {{ stateLabel(b.state) }}{{ b.legacy ? " · 旧版备份" : "" }}</span>
        </div>
        <Button
          variant="outline"
          size="sm"
          :disabled="active || ['restored', 'rolled_back'].includes(b.state)"
          @click="ask('恢复备份', '恢复到本次传输之前的状态', () => command({ action: 'restore', id: b.id }))"
        >
          恢复
        </Button>
      </div>
    </section>
  </section>
</template>

<style scoped>
.history-page {
  display: flex;
  flex-direction: column;
  gap: 14px;
  max-width: 1120px;
}
.panel {
  border: 1px solid var(--border);
  border-radius: 10px;
  background: var(--card);
  padding: 16px;
}
.panel-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 16px;
  margin-bottom: 12px;
}
.history-head {
  align-items: center;
}
.panel-title {
  display: flex;
  align-items: baseline;
  gap: 8px;
  min-width: 0;
}
.panel-title h2 {
  margin: 0;
  font-size: 14px;
  font-weight: 600;
  color: var(--foreground);
}
.count {
  font-size: var(--text-xs);
  color: var(--muted-foreground);
  font-variant-numeric: tabular-nums;
}
.panel-desc {
  margin: 4px 0 0;
  font-size: var(--text-xs);
  color: var(--muted-foreground);
}
.panel-tools {
  display: flex;
  align-items: center;
  gap: 10px;
  flex-wrap: wrap;
  justify-content: flex-end;
}
.filters {
  display: inline-flex;
  gap: 2px;
  padding: 3px;
  border: 1px solid var(--border);
  border-radius: 8px;
  background: var(--secondary);
}
.filters button {
  height: 26px;
  min-height: 0;
  padding: 0 10px;
  gap: 5px;
  border: 0;
  background: transparent;
  color: var(--muted-foreground);
  font-size: var(--text-xs);
}
.filters button span {
  font-variant-numeric: tabular-nums;
  opacity: 0.7;
}
.filters button.active {
  background: var(--card);
  color: var(--foreground);
  box-shadow: 0 1px 2px rgb(0 0 0 / 0.08);
}
.history-table {
  display: flex;
  flex-direction: column;
}
.history-row {
  display: grid;
  grid-template-columns: 92px minmax(0, 1fr) 130px 100px 160px 18px;
  align-items: center;
  gap: 12px;
  min-height: 44px;
  padding: 6px 8px;
  border-radius: 7px;
  text-align: left;
}
.history-head-row {
  min-height: 30px;
  padding: 0 8px;
  color: var(--muted-foreground);
  font-size: var(--text-2xs);
  letter-spacing: 0.02em;
  text-transform: uppercase;
  border-bottom: 1px solid var(--border);
  border-radius: 0;
}
.history-item {
  width: 100%;
  border: 1px solid transparent;
  background: transparent;
}
.history-item:hover {
  background: var(--secondary);
}
.history-item.open {
  background: var(--secondary);
  border-color: var(--border);
}
.history-item .state {
  justify-self: start;
  padding: 2px 8px;
  border-radius: 999px;
  background: var(--secondary);
  color: var(--muted-foreground);
  font-size: var(--text-2xs);
}
.history-item .state.complete {
  background: color-mix(in srgb, var(--primary) 14%, transparent);
  color: var(--primary);
}
.history-item .state.failed {
  background: color-mix(in srgb, var(--destructive) 14%, transparent);
  color: var(--destructive);
}
.history-item .state.cancelled {
  background: color-mix(in srgb, var(--amber-9) 16%, transparent);
  color: var(--amber-11);
}
.task {
  display: flex;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
}
.task strong {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: var(--text-sm);
  font-weight: 600;
  color: var(--foreground);
}
.task small {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: var(--text-xs);
  color: var(--muted-foreground);
}
.cell-muted {
  font-size: var(--text-xs);
  color: var(--muted-foreground);
}
.chevron {
  color: var(--muted-foreground);
  transition: transform 120ms ease;
}
.chevron.open {
  transform: rotate(90deg);
}
.history-detail {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 10px 18px;
  margin: 4px 8px 10px;
  padding: 12px 14px;
  border: 1px solid var(--border);
  border-radius: 8px;
  background: color-mix(in srgb, var(--foreground) 2%, var(--card));
}
.history-detail div {
  display: flex;
  flex-direction: column;
  gap: 2px;
}
.history-detail span {
  font-size: var(--text-2xs);
  color: var(--muted-foreground);
}
.history-detail strong,
.history-detail code {
  font-size: var(--text-xs);
  color: var(--foreground);
  font-weight: 500;
}
.task-hint {
  grid-column: 1 / -1;
  margin: 0;
  font-size: var(--text-xs);
  color: var(--muted-foreground);
}
.resume-row,
.retry-item {
  padding: 10px 8px;
  border-top: 1px solid var(--border);
}
.resume-row {
  display: flex;
  align-items: center;
  gap: 12px;
}
.resume-row:first-of-type,
.retry-item:first-of-type {
  border-top: 0;
}
.grow {
  display: flex;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
  flex: 1 1 auto;
}
.grow strong {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: var(--text-sm);
  color: var(--foreground);
}
.grow span,
.muted {
  font-size: var(--text-xs);
  color: var(--muted-foreground);
}
.path {
  font-family: "Cascadia Mono", Consolas, monospace;
  overflow: hidden;
  text-overflow: ellipsis;
}
.retry-summary {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: 12px;
}
.retry-summary strong {
  font-size: var(--text-sm);
  color: var(--foreground);
}
.retry-summary span {
  font-size: var(--text-xs);
  color: var(--muted-foreground);
}
.retry-files {
  margin: 8px 0;
  padding: 0;
  list-style: none;
  display: flex;
  flex-direction: column;
  gap: 4px;
}
.retry-files li {
  display: flex;
  gap: 10px;
  font-size: var(--text-xs);
  color: var(--muted-foreground);
}
.row-actions {
  display: flex;
  gap: 8px;
  margin-top: 8px;
}
@media (max-width: 900px) {
  .history-row {
    grid-template-columns: 84px minmax(0, 1fr) 100px 18px;
  }
  .history-row > :nth-child(4),
  .history-row > :nth-child(5) {
    display: none;
  }
  .history-detail {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
}
</style>
