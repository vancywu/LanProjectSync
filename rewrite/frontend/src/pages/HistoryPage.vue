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
      <section v-show="page === 'history'">
        <div class="card">
          <div class="card-head">
            <h2>传输记录</h2>
            <button
              :disabled="active || !terminal.length"
              @click="
                ask(
                  '清空传输记录',
                  '清除已结束的传输记录，不影响项目文件、备份和日志',
                  () => command({ action: 'clear-history' }),
                )
              "
            >
              清空记录
            </button>
          </div>
          <div v-if="!terminal.length" class="empty">暂无记录</div>
          <div v-for="j in terminal" :key="j.id" class="row">
            <div class="grow">
              <strong>{{ j.name }} · {{ states[j.state] }}</strong
              ><small>{{ j.message }}</small>
            </div>
          </div>
        </div>
        <div class="card">
          <h2>可恢复备份</h2>
          <div v-if="!s.backups.length" class="empty">暂无备份</div>
          <div v-for="b in s.backups" :key="b.id" class="row">
            <div class="grow">
              <strong>{{ b.root }}</strong
              ><small
                >{{ new Date(b.time * 1000).toLocaleString() }} ·
                {{ states[b.state] || b.state }}
                {{ b.legacy ? "· 旧版备份" : "" }}</small
              >
            </div>
            <button
              :disabled="
                active || ['restored', 'rolled_back'].includes(b.state)
              "
              @click="
                ask('恢复备份', '恢复到本次传输之前的状态', () =>
                  command({ action: 'restore', id: b.id }),
                )
              "
            >
              恢复
            </button>
          </div>
        </div>
      </section>
</template>
