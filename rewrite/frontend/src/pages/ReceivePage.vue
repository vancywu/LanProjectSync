<script setup lang="ts">
import { usePage } from "../composables/usePage";
import type { Job } from "../api";
import AppIcon from "../components/AppIcon.vue";
import Button from "../components/ui/Button.vue";
import EmptyState from "../components/ui/EmptyState.vue";

const { page, jobs, human, command, reviewJob, states, phases } = usePage();

function isWaiting(job: Job) {
  return ["waiting", "resume-waiting"].includes(job.state);
}
function directionLabel(job: Job) {
  if (job.kind !== "project") return "独立文件";
  return job.direction === "push" ? "对端写入本机" : "对端取回本机";
}
function description(job: Job) {
  if (job.kind !== "project") {
    return "对端申请发送" + (job.kind === "single-file" ? "文件" : "文件夹") + "到本机";
  }
  return job.direction === "push" ? "对端内容将覆盖本机项目" : "对端申请取回本机项目内容";
}
function percent(job: Job) {
  const progress = job.progress;
  if (!progress || !progress.total) return 0;
  return Math.min(100, Math.round((progress.done / progress.total) * 100));
}
function when(value?: number) {
  if (!value) return "";
  return new Date(value * 1000).toLocaleString("zh-CN", { hour12: false });
}
</script>

<template>
  <section v-show="page === 'receive'" class="receive-page">
    <header class="page-head">
      <div class="head-title">
        <AppIcon name="inbox" :size="15" />
        <strong>接收申请</strong>
        <span class="count">{{ jobs.length }} 个任务</span>
      </div>
      <p>来自局域网设备的同步与文件发送请求。批准前不会修改本机文件。</p>
    </header>

    <EmptyState
      v-if="!jobs.length"
      icon="inbox"
      title="暂无接收申请"
      description="当另一台设备向你发送项目或文件时，会出现在这里。"
    />

    <div v-else class="request-list">
      <article v-for="job in jobs" :key="job.id" class="request-card" :class="job.state">
        <header class="request-head">
          <span class="status" :class="job.state">{{ states[job.state] || job.state }}</span>
          <div class="request-title">
            <strong>{{ job.name }}</strong>
            <span>{{ job.requester || "对端设备" }} · {{ directionLabel(job) }}</span>
          </div>
          <span v-if="job.created" class="request-time">{{ when(job.created) }}</span>
        </header>

        <p class="request-desc">{{ description(job) }}</p>

        <div class="request-summary">
          <div><strong>{{ job.summary.copy }}</strong><span>文件</span></div>
          <div><strong>{{ human(job.summary.bytes) }}</strong><span>数据量</span></div>
          <div v-if="job.summary.delete"><strong>{{ job.summary.delete }}</strong><span>移除项</span></div>
        </div>

        <div v-if="job.progress && !['waiting', 'paused'].includes(job.state)" class="request-progress">
          <div class="bar"><i :style="{ width: percent(job) + '%' }"></i></div>
          <span>
            {{ phases[job.progress.phase] || states[job.state] }}
            <template v-if="job.progress.phase === 'transfer'">
              · {{ human(job.progress.done) }} / {{ human(job.progress.total) }}
              <template v-if="job.progress.speed"> · {{ human(job.progress.speed) }}/s</template>
            </template>
          </span>
        </div>

        <footer class="request-actions">
          <Button
            variant="outline"
            size="sm"
            @click="command({ action: isWaiting(job) ? 'reject' : 'cancel-job', id: job.id })"
          >
            {{ isWaiting(job) ? "拒绝" : "取消" }}
          </Button>
          <Button size="sm" @click="reviewJob(job)">查看{{ isWaiting(job) ? "并确认" : "详情" }}</Button>
          <Button
            v-if="['approved', 'transferring'].includes(job.state)"
            variant="outline"
            size="sm"
            @click="command({ action: 'pause-job', id: job.id })"
          >
            暂停
          </Button>
          <Button
            v-if="job.state === 'paused' && job.can_resume"
            variant="outline"
            size="sm"
            @click="command({ action: 'resume-job', id: job.id })"
          >
            继续
          </Button>
          <span v-if="job.state === 'paused' && !job.can_resume" class="muted">对方暂停，等待对方继续</span>
        </footer>
      </article>
    </div>
  </section>
</template>

<style scoped>
.receive-page {
  display: flex;
  flex-direction: column;
  gap: 14px;
  max-width: 1040px;
}
.page-head {
  display: flex;
  flex-direction: column;
  gap: 4px;
}
.head-title {
  display: flex;
  align-items: center;
  gap: 8px;
  color: var(--foreground);
}
.head-title strong {
  font-size: var(--text-base);
  font-weight: 600;
}
.count {
  padding: 1px 7px;
  border-radius: 999px;
  background: var(--secondary);
  color: var(--muted-foreground);
  font-size: var(--text-2xs);
}
.page-head p {
  margin: 0;
  font-size: var(--text-xs);
  color: var(--muted-foreground);
}
.request-list {
  display: flex;
  flex-direction: column;
  gap: 10px;
}
.request-card {
  display: flex;
  flex-direction: column;
  gap: 10px;
  padding: 16px;
  border: 1px solid var(--border);
  border-radius: 12px;
  background: var(--card);
}
.request-card.waiting,
.request-card.resume-waiting {
  border-color: color-mix(in srgb, var(--amber-9) 36%, var(--border));
}
.request-head {
  display: flex;
  align-items: center;
  gap: 10px;
}
.status {
  flex: 0 0 auto;
  padding: 2px 8px;
  border-radius: 999px;
  background: var(--secondary);
  color: var(--muted-foreground);
  font-size: var(--text-2xs);
}
.status.waiting,
.status.resume-waiting,
.status.paused {
  background: color-mix(in srgb, var(--amber-9) 15%, transparent);
  color: var(--amber-11);
}
.status.approved,
.status.transferring,
.status.checking {
  background: color-mix(in srgb, var(--primary) 13%, transparent);
  color: var(--primary);
}
.status.failed,
.status.rejected {
  background: color-mix(in srgb, var(--destructive) 13%, transparent);
  color: var(--destructive);
}
.request-title {
  display: flex;
  flex-direction: column;
  gap: 1px;
  min-width: 0;
  flex: 1 1 auto;
}
.request-title strong {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: var(--text-sm);
  font-weight: 600;
  color: var(--foreground);
}
.request-title span {
  font-size: var(--text-xs);
  color: var(--muted-foreground);
}
.request-time {
  font-size: var(--text-2xs);
  color: var(--muted-foreground);
  font-variant-numeric: tabular-nums;
}
.request-desc {
  margin: 0;
  font-size: var(--text-sm);
  color: var(--muted-foreground);
}
.request-summary {
  display: flex;
  gap: 22px;
  padding: 10px 12px;
  border: 1px solid var(--border);
  border-radius: 8px;
  background: var(--background);
}
.request-summary div {
  display: flex;
  flex-direction: column;
  gap: 1px;
}
.request-summary strong {
  font-size: var(--text-sm);
  color: var(--foreground);
  font-variant-numeric: tabular-nums;
}
.request-summary span {
  font-size: var(--text-2xs);
  color: var(--muted-foreground);
}
.request-progress {
  display: flex;
  flex-direction: column;
  gap: 4px;
}
.bar {
  height: 6px;
  overflow: hidden;
  border-radius: 999px;
  background: var(--secondary);
}
.bar i {
  display: block;
  height: 100%;
  border-radius: inherit;
  background: var(--primary);
  transition: width 160ms ease;
}
.request-progress span {
  font-size: var(--text-2xs);
  color: var(--muted-foreground);
}
.request-actions {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
  padding-top: 10px;
  border-top: 1px solid var(--border);
}
.muted {
  font-size: var(--text-xs);
  color: var(--muted-foreground);
}
</style>
