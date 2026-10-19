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
      <section v-show="page === 'send'">
        <div class="card send-actions">
          <button
            :disabled="!s.peer || active"
            @click="command({ action: 'prepare', kind: 'file' })"
          >
            <img src="/icons/file-text.svg" alt="" /><strong
              >发送文件</strong
            ></button
          ><button
            :disabled="!s.peer || active"
            @click="command({ action: 'prepare', kind: 'directory' })"
          >
            <img src="/icons/folder-open.svg" alt="" /><strong
              >发送文件夹</strong
            >
          </button>
        </div>
      </section>
</template>
