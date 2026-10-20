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
        <div v-if="s.retries?.length" class="card retry-card">
          <div class="card-head">
            <div>
              <h2>未应用文件</h2>
              <small>目标文件被其他程序占用或权限不足；已应用的文件不会回滚</small>
            </div>
          </div>
          <div v-for="r in s.retries" :key="r.id" class="retry-item">
            <div class="retry-summary">
              <strong>{{ r.root }}</strong>
              <small>
                {{ r.count }} 个文件 · {{ new Date(r.updated * 1000).toLocaleString() }}
              </small>
            </div>
            <ul v-if="r.failures.length" class="retry-files">
              <li v-for="f in r.failures.slice(0, 5)" :key="r.id + f.path">
                <span class="path">{{ f.path }}</span>
                <small>{{ f.error }}（{{ f.attempts }} 次尝试）</small>
              </li>
            </ul>
            <small v-if="r.count > 5" class="retry-more">还有 {{ r.count - 5 }} 个文件未展开</small>
            <footer>
              <button class="primary" :disabled="active" @click="command({ action: 'retry-failed', id: r.id })">
                重试失败文件
              </button>
              <button
                :disabled="active"
                @click="
                  ask(
                    '放弃未应用文件',
                    '将删除这些文件的暂存副本，不再重试；已经应用的文件保持不变。',
                    () => command({ action: 'discard-failed', id: r.id }),
                  )
                "
              >
                放弃
              </button>
            </footer>
          </div>
        </div>
        <div v-if="s.resumes?.length" class="card">
          <div class="card-head">
            <div>
              <h2>可续传</h2>
              <small>快照仍保留；继续时只补未完成文件，删除会清理暂存区和快照。</small>
            </div>
          </div>
          <div v-for="r in s.resumes" :key="r.id" class="row">
            <div class="grow">
              <strong>{{ r.project }} → {{ r.remote }}</strong>
              <small>{{ human(r.bytes) }} · {{ r.files }} 个动作 · {{ new Date(r.created * 1000).toLocaleString() }}</small>
            </div>
            <button class="primary" :disabled="active" @click="command({ action: 'resume-transfer-session', id: r.id })">继续传输</button>
            <button :disabled="active" @click="ask('删除续传会话', '将放弃未完成传输，并删除暂存区和一致性快照。', () => command({ action: 'discard-transfer-session', id: r.id }))">删除</button>
          </div>
        </div>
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
        <div v-if="s.conflicts?.length" class="card">
          <div class="card-head">
            <div>
              <h2>冲突版本</h2>
              <small>双向同步覆盖本机文件前保留的版本</small>
            </div>
            <button
              :disabled="active"
              @click="
                ask('清空冲突记录', '只清空记录，不删除 .lps-conflicts 中的副本文件', () =>
                  command({ action: 'conflict-clear' }),
                )
              "
            >
              清空记录
            </button>
          </div>
          <div v-for="c in s.conflicts" :key="c.id" class="row">
            <div class="grow">
              <strong>{{ c.project_name }} · {{ c.path }}</strong>
              <small>
                {{ new Date(c.time * 1000).toLocaleString() }} · {{ human(c.size) }} ·
                {{ c.restored ? "已恢复" : "保留中" }}
              </small>
              <small class="path">{{ c.copy }}</small>
            </div>
            <button
              :disabled="active || c.restored"
              @click="
                ask('恢复冲突版本', '将用这份副本覆盖当前项目文件；若自动同步已开启，可能再次被对端覆盖。建议先关闭自动同步。', () =>
                  command({ action: 'conflict-restore', id: c.id }),
                )
              "
            >
              恢复我的版本
            </button>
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
