<script setup lang="ts">
import { onMounted } from "vue";
import { usePage } from "../composables/usePage";
import * as api from "../api";
defineProps<{ embedded?: boolean }>();
const {
  s,
  page,
  nav,
  title,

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

} = usePage();

onMounted(() => {
  void api
    .logs()
    .then((list) => {
      s.logs = list;
    })
    .catch(() => {});
});
</script>

<template>
      <section v-show="embedded || page === 'settings'">
		<div class="card" v-if="s.sync_authorizations?.length">
		 <h2>项目自动批准</h2>
		 <div v-for="grant in s.sync_authorizations" :key="grant.id" class="card-head">
		  <div><strong>{{grant.name}}</strong><small class="path">{{grant.project}}</small></div>
		  <button @click="ask('撤销自动批准','该设备后续同步此项目需手动批准',()=>command({action:'revoke-sync-authorization',id:grant.id}))">撤销授权</button>
		 </div>
		</div>
        <div class="card">
          <div class="card-head">
            <div>
              <h2>软件更新</h2>
              <small>当前版本 {{ s.version || "读取中" }}</small>
            </div>
            <span>{{ s.update.status }}</span>
          </div>
          <p v-if="s.update.available">
            发现版本 {{ s.update.latest_version }}
            <span v-if="s.update.source === 'lan'"> · 来自局域网 {{ s.update.source_name || "" }}</span>
            <span v-else-if="s.update.source === 'gitee'"> · 来自 Gitee 正式版</span>
          </p>
          <p v-if="s.update.downgrade" class="error-text">
            这是 Gitee 发布的权威版本，安装后会回退到该版本。
          </p>
          <p v-if="s.update.notes">{{ s.update.notes }}</p>
          <p v-if="s.update.error" class="error-text">{{ s.update.error }}</p>
          <div v-if="s.update.gitee_available && s.update.source !== 'gitee'" class="gitee-fallback">
            <small>
              Gitee 权威版本 {{ s.update.gitee_version }} 可用。
              局域网版本可继续使用，也可以切换回 Gitee 正式版。
            </small>
            <button :disabled="active || s.update.status.includes('正在下载')" @click="command({ action: 'use-gitee-update' })">
              使用 Gitee 正式版
            </button>
          </div>
          <div v-if="s.update.available && s.update.total > 0" class="update-progress">
            <progress :value="updatePercent" max="100"></progress>
            <small>{{ human(s.update.progress) }} / {{ human(s.update.total) }}</small>
          </div>
          <div class="update-options">
            <label><input v-model="updatePreferences.autoCheck" type="checkbox" @change="saveUpdatePreferences" />自动检查</label>
            <label><input v-model="updatePreferences.autoDownload" type="checkbox" @change="saveUpdatePreferences" />发现后自动下载</label>
          </div>
          <footer>
            <button :disabled="s.update.status.includes('正在检查')" @click="command({ action: 'check-updates' })">检查更新</button>
            <button v-if="s.update.available && !s.update.can_install" class="primary" :disabled="s.update.status.includes('正在下载')" @click="command({ action: 'download-update' })">{{ s.update.downloaded ? "已下载" : "下载更新" }}</button>
            <button v-if="s.update.can_install" class="primary" :disabled="active" @click="command({ action: 'install-update' })">安装并重启</button>
            <button v-if="s.update.status.includes('正在下载') || s.update.status.includes('正在检查')" @click="command({ action: 'cancel-update' })">取消</button>
          </footer>
        </div>
        <div class="card">
          <h2>设备设置</h2>
          <label>设备名称</label
          ><input v-model="settings.name" @input="settingsDirty = true" /><label
            >配对码</label
          >
          <div class="input-row">
            <input
              v-model="settings.code"
              :type="showCode ? 'text' : 'password'"
              @input="settingsDirty = true"
            /><button @click="copyCode">复制</button
            ><button @click="showCode = !showCode">
              {{ showCode ? "隐藏" : "显示" }}
            </button>
          </div>
          <div class="settings-grid">
            <div>
              <label>保留历史备份</label>
              <select v-model="settings.backup_enabled" @change="settingsDirty = true">
                <option :value="false">关闭（默认）</option>
                <option :value="true">开启</option>
              </select>
              <small>关闭后不保留可手动恢复的旧版本</small>
            </div>
            <div>
              <label>同步检查方式</label>
              <select v-model="settings.full_check" @change="settingsDirty = true">
                <option :value="false">快速检查（推荐）</option>
                <option :value="true">完整内容校验</option>
              </select>
              <small>快速检查比较大小和修改时间，传输仍会校验</small>
            </div>
            <div>
              <label>传输并行数</label
              ><select
                v-model="settings.parallel"
                @change="settingsDirty = true"
              >
                <option v-for="n in 32" :key="n" :value="n">{{ n }} 个</option>
              </select>
              <small>1–32；默认 32；小文件会优先走批次包</small>
            </div>
            <div>
              <label>传输端口</label
              ><input
                v-model.number="settings.port"
                type="number"
                @input="settingsDirty = true"
              />
            </div>
          </div>
          <footer>
            <button class="primary" :disabled="active" @click="saveSettings">
              保存设置
            </button>
          </footer>
        </div>
        <div class="card">
          <div class="card-head">
            <h2>我的项目</h2>
            <button
              :disabled="active"
              @click="command({ action: 'add-project' })"
            >
              添加项目
            </button>
          </div>
          <div v-for="p in s.projects" :key="p.id" class="row">
            <div class="grow">
              <strong>{{ p.name }}</strong
              ><small>{{ p.path }}</small>
            </div>
            <button :disabled="active" @click="editor(p.id)">管理</button
            ><button
              :disabled="active"
              @click="
                ask('移除项目', '项目文件会保留', () =>
                  command({ action: 'remove-project', id: p.id }),
                )
              "
            >
              移除
            </button>
          </div>
        </div>
        <div class="card">
          <h2>备份与软件数据</h2>
          <div class="input-row">
            <select v-model="backupProject">
              <option value="">所有项目</option>
              <option v-for="p in s.projects" :key="p.id" :value="p.id">
                {{ localLabel(p) }}
              </option></select
            ><button
              :disabled="active"
              @click="
                ask('清理备份', '清理后无法恢复旧版本', () =>
                  command({ action: 'clear-backups', project: backupProject }),
                )
              "
            >
              清理备份
            </button>
          </div>
          <footer>
            <button
              :disabled="active"
              @click="command({ action: 'open-browser' })"
            >
              <img src="/icons/monitor.svg" alt="" />打开网页版</button
            ><button
              class="danger"
              :disabled="active"
              @click="
                ask(
                  '清空软件数据',
                  s.terminal?.sessions.some(t=>t.state==='running') ? '会结束本机终端并清除设置和历史，保留项目文件' : '清除设置、终端授权和历史，保留项目文件',
                  () => command({ action: 'reset-data' }),
                )
              "
            >
              恢复初始状态
            </button>
          </footer>
        </div>
        <div class="card">
          <div class="card-head">
            <h2>日志</h2>
            <div>
              <button :disabled="active" @click="command({ action: 'export-diagnostics' })">导出诊断</button>
              <button @click="ask('清空日志', '清除已保存的活动日志', clearLogs)">
                清空日志
              </button>
            </div>
          </div>
          <pre>{{ s.logs.join("\n") }}</pre>
        </div>
      </section>
</template>
