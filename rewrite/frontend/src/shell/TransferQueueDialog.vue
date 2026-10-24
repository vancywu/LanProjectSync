<script setup lang="ts">
import { computed } from "vue";
import type { State, Job } from "../api";
import { cancelFileTransfer } from "../api";
import { usePage } from "../composables/usePage";
import { cancelLocalAll, cancelLocalCurrent, localQueue, localQueuePaused, pauseLocalQueue, resumeLocalQueue, retryLocalTask } from "../composables/useTransferQueue";
import Button from "../components/ui/Button.vue";
import Dialog from "../components/ui/Dialog.vue";
import EmptyState from "../components/ui/EmptyState.vue";
import TransferRow from "../components/TransferRow.vue";

const props = defineProps<{ open: boolean; state: State }>();
const emit = defineEmits<{ close: [] }>();
const { command } = usePage();

const jobs = computed(() =>
  (props.state.jobs || []).filter(
    (job: Job) => job.progress && job.progress.total > 0 && job.progress.phase !== "idle" && job.progress.phase !== "done",
  ),
);
const transfer = computed(() => props.state.file_transfer);
const active = computed(() => jobs.value.length > 0 || transfer.value.active || localQueue.value.length > 0);
const paused = computed(() => localQueuePaused.value || jobs.value.some((job) => job.state === "paused"));

function jobTitle(job: Job) {
  return job.name || job.kind || "传输任务";
}
function jobRemaining(job: Job) {
  return job.progress.speed > 0 && job.progress.total > job.progress.done
    ? Math.round((job.progress.total - job.progress.done) / job.progress.speed)
    : 0;
}
function pauseAll() {
  pauseLocalQueue();
  for (const job of jobs.value) void command({ action: "pause-job", id: job.id }).catch(() => undefined);
  void command({ action: "pause-transfer" }).catch(() => undefined);
}
function resumeAll() {
  resumeLocalQueue();
  for (const job of jobs.value) void command({ action: "resume-job", id: job.id }).catch(() => undefined);
  void command({ action: "resume-transfer" }).catch(() => undefined);
}
function cancelCurrent() {
  cancelLocalCurrent();
  void cancelFileTransfer().catch(() => undefined);
  void command({ action: "cancel-transfer" }).catch(() => undefined);
}
function cancelAll() {
  cancelLocalAll();
  void cancelFileTransfer().catch(() => undefined);
  void command({ action: "cancel" }).catch(() => undefined);
}
function togglePause() {
  if (paused.value) resumeAll();
  else pauseAll();
}
function statusText(status: string) {
  if (status === "running") return "进行中";
  if (status === "done") return "完成";
  if (status === "failed") return "失败";
  return "等待";
}
</script>

<template>
  <Dialog :open="open" title="传输队列" description="同步、发送与文件传输共用同一队列" class="w-[min(640px,94vw)]" @update:open="(value: boolean) => { if (!value) emit('close'); }">
    <div v-if="active" class="queue-body">
      <TransferRow
        v-if="transfer.active"
        :title="transfer.op || '文件传输'"
        :subtitle="transfer.current || '准备中'"
        :done="transfer.file_done"
        :total="transfer.file_total"
        :speed="transfer.speed"
        :remaining="transfer.remaining"
      />
      <TransferRow
        v-for="job in jobs"
        :key="job.id"
        :title="jobTitle(job)"
        :subtitle="job.progress.phase + ' · ' + job.state"
        :done="job.progress.done"
        :total="job.progress.total"
        :speed="job.progress.speed"
        :remaining="jobRemaining(job)"
      />
      <div v-for="task in localQueue" :key="task.id" class="local-task" :class="task.status">
        <div class="local-task-head">
          <strong>{{ task.label }}</strong>
          <span>{{ statusText(task.status) }}</span>
        </div>
        <small v-if="task.error" class="local-task-error">{{ task.error }}</small>
        <Button v-if="task.status === 'failed'" variant="outline" size="sm" @click="retryLocalTask(task)">重试</Button>
      </div>
    </div>
    <EmptyState v-else compact icon="activity" title="暂无传输任务" description="同步或发送文件后会显示在这里" />
    <footer class="queue-footer">
      <div class="queue-ops">
        <Button variant="outline" size="sm" @click="togglePause">{{ paused ? "继续" : "暂停" }}</Button>
        <Button variant="outline" size="sm" @click="cancelCurrent">取消</Button>
        <Button variant="outline" size="sm" @click="pauseAll">全部暂停</Button>
        <Button variant="outline" size="sm" @click="cancelAll">全部取消</Button>
      </div>
      <Button variant="outline" @click="emit('close')">关闭</Button>
    </footer>
  </Dialog>
</template>

<style scoped>
.queue-body {
  display: flex;
  flex-direction: column;
  gap: 10px;
  max-height: 60vh;
  overflow: auto;
}
.local-task {
  padding: 10px 12px;
  border: 1px solid var(--border);
  border-radius: 4px;
  background: var(--card);
}
.local-task-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
}
.local-task-head strong { font-size: 13px; font-weight: 600; }
.local-task-head span { color: var(--muted-foreground); font-size: 12px; }
.local-task-error {
  display: block;
  margin: 4px 0 6px;
  color: var(--destructive);
  font-size: 11px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.queue-footer {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  margin-top: 12px;
}
.queue-ops { display: flex; flex-wrap: wrap; gap: 6px; }
</style>