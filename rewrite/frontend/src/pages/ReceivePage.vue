<script setup lang="ts">
import { usePage } from "../composables/usePage";
const {
  s,
  page,
  nav,
  title,
  terminalVisited,
  active,
  progressCollapsed,
  pending,
  activeOutgoing,
  activeIncoming,
  jobs,
  terminal,
  local,
  remote,
  direction,
  mirror,
  terminalApproval,
  decideTerminal,
  ready,
  modal,
  toast,
  address,
  rowPage,
  rows,
  totalRows,
  selection,
  review,
  deleteOK,
  incoming,
  authorizeSync,
  reviewSummary,
  confirmText,
  confirmTitle,
  settings,
  settingsDirty,
  showCode,
  backupProject,
  updatePreferences,
  projectEditor,
  projectName,
  rulesText,
  loadingRows,
  pairCode,
  revealPairCode,
  closeModal,
  pairConnect,
  phases,
  displayProgress,
  phase,
  percent,
  human,
  updatePercent,
  saveUpdatePreferences,
  notify,
  command,
  ask,
  confirm,
  match,
  ingest,
  loadRows,
  reviewJob,
  selectedParent,
  isSelected,
  toggle,
  localLabel,
  remoteLabel,
  prepare,
  selected,
  submit,
  editor,
  editSave,
  copyCode,
  saveSettings,
  clearLogs,
  actionNames,
  states,
  TerminalPanel,
  NetworkPanel,
} = usePage();
</script>

<template>
      <section v-show="page === 'receive'">
        <div v-if="!jobs.length" class="empty">暂无接收申请</div>
        <div v-for="j in jobs" :key="j.id" class="card">
          <div class="card-head">
            <h2>{{ j.name }} · {{ j.requester }}</h2>
            <span>{{ states[j.state] }}</span>
          </div>
          <p>
            {{
              j.kind === "project"
                ? j.direction === "push"
                  ? "对端内容将覆盖本机"
                  : "对端申请取回本机内容"
                : "对端申请发送" +
                  (j.kind === "single-file" ? "文件" : "文件夹")
            }}
          </p>
          <p>
            {{ j.summary.copy }} 个文件 · {{ human(j.summary.bytes)
            }}<span v-if="j.summary.delete">
              · 移除 {{ j.summary.delete }} 项</span
            >
          </p>
          <div v-if="j.progress && !['waiting', 'paused'].includes(j.state)" class="job-progress">
            <progress :value="j.progress.total > 0 ? Math.min(100, 100 * j.progress.done / j.progress.total) : undefined" max="100"></progress>
            <small>{{ phases[j.progress.phase] || states[j.state] }}<span v-if="j.progress.phase === 'transfer'"> · {{ human(j.progress.done) }} / {{ human(j.progress.total) }}<span v-if="j.progress.speed"> · {{ human(j.progress.speed) }}/s</span></span></small>
          </div>
          <footer>
            <button
              @click="
                command({
                  action: ['waiting','resume-waiting'].includes(j.state) ? 'reject' : 'cancel-job',
                  id: j.id,
                })
              "
            >
              {{ ['waiting','resume-waiting'].includes(j.state) ? "拒绝" : "取消" }}</button
            ><button class="primary" @click="reviewJob(j)">
              查看{{ ['waiting','resume-waiting'].includes(j.state) ? "并确认" : "详情" }}
            </button>
            <button
              v-if="['approved', 'transferring'].includes(j.state)"
              @click="command({ action: 'pause-job', id: j.id })"
            >
              暂停
            </button>
            <button
              v-if="j.state === 'paused' && j.can_resume"
              class="primary"
              @click="command({ action: 'resume-job', id: j.id })"
            >
              继续
            </button>
            <small v-if="j.state === 'paused' && !j.can_resume">
              对方暂停，等待对方继续
            </small>
          </footer>
        </div>
      </section>
</template>
