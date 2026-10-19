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
      <section v-show="page === 'sync'">
        <div class="card">
          <div class="card-head">
            <h2>项目</h2>
            <button
              :disabled="active"
              @click="command({ action: 'add-project' })"
            >
              <img src="/icons/folder-plus.svg" alt="" />添加项目
            </button>
          </div>
          <label>本机项目</label
          ><select v-model="local" :disabled="active || !s.projects.length">
            <option v-if="!s.projects.length" value="">先添加项目</option>
            <option v-for="p in s.projects" :key="p.id" :value="p.id">
              {{ localLabel(p) }}
            </option></select
          ><label>另一台设备的项目</label
          ><select
            v-model="remote"
            :disabled="active || !s.peer?.projects.length"
          >
            <option value="" disabled>
              {{ s.peer?.projects.length ? "选择对端项目" : "先连接设备" }}
            </option>
            <option
              v-for="p in s.peer?.projects || []"
              :key="p.id"
              :value="p.id"
            >
              {{ remoteLabel(p) }}
            </option>
          </select>
          <div class="sync-options">
            <div class="segments">
              <button
                :class="{ selected: direction === 'push' }"
                :disabled="active"
                @click="direction = 'push'"
              >
                发送到另一台</button
              ><button
                :class="{ selected: direction === 'pull' }"
                :disabled="active"
                @click="direction = 'pull'"
              >
                从另一台取回
              </button>
            </div>
            <label class="check"
              ><input
                v-model="mirror"
                type="checkbox"
                :disabled="active"
              />移除目标端多余内容</label
            >
          </div>
          <button class="primary wide" :disabled="!ready" @click="prepare">
            检查并同步
          </button>
		  <button v-if="s.peer" class="wide" @click="page='terminal'">打开远程终端</button>
        </div>
      </section>
</template>
