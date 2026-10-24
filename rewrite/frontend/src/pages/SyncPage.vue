<script setup lang="ts">
import { computed } from "vue";
import { usePage } from "../composables/usePage";
import AppIcon from "../components/AppIcon.vue";
import Button from "../components/ui/Button.vue";
import Select from "../components/ui/Select.vue";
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
  snapshotSync,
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
  autoForm,
  autoForLocal,
  autoNextText,
  saveAuto,
  runAuto,
  removeAuto,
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

const localOptions = computed(() => s.projects.map((p) => ({ value: p.id, label: localLabel(p) })));
const remoteOptions = computed(() => (s.peer?.projects || []).map((p) => ({ value: p.id, label: remoteLabel(p) })));
const steps = ["选择项目", "核对清单", "执行同步"];
const step = computed(() => {
  if (active.value) return 3;
  if (review.value || ready.value) return 2;
  return 1;
});

function autoErrorHint(message: string) {
  const text = (message || "").toLowerCase();
  if (text.includes("管理员") || text.includes("权限") || text.includes("access is denied")) {
    return "检查目标目录权限，或重启并在 UAC 中选择“是”。";
  }
  if (text.includes("连接") || text.includes("network") || text.includes("timeout") || text.includes("i/o")) {
    return "检查两台设备网络、防火墙和默认端口 47831；必要时重新连接。";
  }
  if (text.includes("版本") || text.includes("不支持")) {
    return "两端升级到同一版本后重试。";
  }
  if (text.includes("占用") || text.includes("使用中")) {
    return "关闭占用目标文件的程序，然后在历史页重试失败文件。";
  }
  return "可在历史页查看失败文件并重试；诊断包位于设置页。";
}
</script>

<template>
      <section v-show="page === 'sync'" class="sync-page">
        <div class="sync-bar">
          <div class="sync-bar-title">
            <AppIcon name="sync" :size="15" />
            <strong>项目同步</strong>
            <span class="sync-peer">{{ s.peer ? "已连接 " + s.peer.name : "未连接主机" }}</span>
          </div>
          <div class="sync-bar-actions">
            <Button v-if="s.peer" variant="outline" @click="page = 'terminal'">终端</Button>
            <Button variant="default" :disabled="!ready" @click="prepare">检查并同步</Button>
          </div>
        </div>
        <div class="steps" aria-label="同步步骤">
          <div
            v-for="(label, index) in steps"
            :key="label"
            class="step"
            :class="{ active: step === index + 1, done: step > index + 1 }"
          >
            <span class="step-index">{{ index + 1 }}</span>
            <span>{{ label }}</span>
          </div>
        </div>
        <div class="sync-scroll"><div class="sync-wrap">
        <div v-if="!s.projects.length || !s.peer" class="card welcome-card">
          <div class="card-head">
            <div>
              <h2>三步开始同步</h2>
              <small>添加项目、连接另一台设备，然后检查并同步。</small>
            </div>
          </div>
          <ol>
            <li :class="{ done: s.projects.length > 0 }">
              <span>添加本机项目文件夹</span>
              <button v-if="!s.projects.length" :disabled="active" @click="command({ action: 'add-project' })">添加项目</button>
              <span v-else class="welcome-done">已完成</span>
            </li>
            <li :class="{ done: s.peer }">
              <span>连接实验室/另一台设备</span>
              <button v-if="!s.peer" :disabled="active" @click="modal = 'connect'">连接设备</button>
              <span v-else class="welcome-done">已连接 {{ s.peer.name }}</span>
            </li>
            <li :class="{ done: s.snapshot_available }">
              <span>一致性快照需要管理员权限</span>
              <span v-if="s.snapshot_available" class="welcome-done">管理员权限已就绪</span>
              <span v-else class="welcome-hint">重启并在 UAC 中选择“是”，或继续使用普通同步</span>
            </li>
          </ol>
        </div>
        <div class="card">
          <div class="card-head">
            <h2>项目</h2>
            <Button variant="outline" size="sm" :disabled="active" @click="command({ action: 'add-project' })">
              <AppIcon name="plus" :size="14" />添加项目
            </Button>
          </div>
          <label>本机项目</label>
          <Select
            v-model="local"
            :options="localOptions"
            :disabled="active || !s.projects.length"
            placeholder="先添加项目"
          />
          <label>另一台设备的项目</label>
          <Select
            v-model="remote"
            :options="remoteOptions"
            :disabled="active || !s.peer?.projects.length"
            placeholder="先连接设备"
          />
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
            <label class="check">
              <input
                v-model="snapshotSync"
                type="checkbox"
                :disabled="active || (direction === 'push' && !s.snapshot_available)"
              />一致性快照（实验继续写入时可安全同步）</label
            >
            <small v-if="snapshotSync && direction === 'push'">需要以管理员身份运行；同步读取快照，不要求暂停实验。修改和新增文件会在下一次快照同步中体现。</small>
            <small v-if="snapshotSync && direction === 'pull'">由对端创建源快照；对端必须以管理员身份运行。</small>
            <small v-if="!s.snapshot_available && direction === 'push'">当前不是管理员权限，无法创建快照；重启并在 UAC 提示中选择“是”即可。</small>
            <div v-if="s.snapshot?.length" class="snapshot-bar">
              <span>待处理快照 {{ s.snapshot.length }} 个</span>
              <span v-if="s.snapshot_storage?.used || s.snapshot_storage?.max" class="snapshot-storage">
                卷影占用 {{ human(s.snapshot_storage.used) }}
                <template v-if="s.snapshot_storage.max"> / {{ human(s.snapshot_storage.max) }}</template>
              </span>
              <button class="quiet" :disabled="active" @click="ask('清理过期快照', '只删除超过 7 天且不属于续传会话的快照，确定继续？', () => command({ action: 'discard-stale-snapshots' }))">清理7天前</button>
              <span v-for="snap in s.snapshot" :key="snap.id" class="snapshot-item">
                {{ snap.project }}
                <small>{{ new Date(snap.created * 1000).toLocaleString() }}</small>
                <button class="quiet" :disabled="active" @click="command({ action: 'discard-snapshot', id: snap.id })">删除</button>
              </span>
            </div>
          </div>
        </div>
        <div v-if="local && (s.peer || autoForLocal)" class="card">
          <div class="card-head">
            <div>
              <h2>自动同步</h2>
              <small v-if="autoForLocal?.enabled">
                {{ autoForm.watch ? "目录变化时自动运行" : "按计划自动运行" }}
                <span v-if="autoNextText"> · 下次 {{ autoNextText }}</span>
              </small>
              <small v-else>让两台设备在后台保持一致，无需反复点检查</small>
            </div>
            <span v-if="autoForLocal?.last_error" class="error-text">上次失败</span>
          </div>
          <label class="check">
            <input v-model="autoForm.enabled" type="checkbox" :disabled="active || !s.peer" />
            启用自动同步（使用当前项目和设备）
          </label>
          <div class="settings-grid">
            <div>
              <label>运行方式</label>
              <select v-model="autoForm.schedule" :disabled="active || !autoForm.enabled">
                <option value="off">仅在目录变化时</option>
                <option value="15m">每 15 分钟</option>
                <option value="1h">每小时</option>
                <option value="daily">每天固定时间</option>
              </select>
            </div>
            <div v-if="autoForm.schedule === 'daily'">
              <label>每天时间</label>
              <input v-model="autoForm.time" type="time" :disabled="active || !autoForm.enabled" />
            </div>
            <div>
              <label>同步方向</label>
              <select v-model="autoForm.direction" :disabled="active || !autoForm.enabled">
                <option value="push">发送到另一台</option>
                <option value="pull">从另一台取回</option>
                <option value="both">双向（保留冲突副本）</option>
              </select>
            </div>
          </div>
          <label class="check">
            <input v-model="autoForm.watch" type="checkbox" :disabled="active || !autoForm.enabled" />
            项目目录变化时也自动同步
          </label>
          <label v-if="autoForm.direction !== 'push'" class="check">
            <input v-model="autoForm.conflict_keep" type="checkbox" :disabled="active || !autoForm.enabled" />
            覆盖本机文件前保留一份冲突副本
          </label>
          <footer>
            <button class="primary" :disabled="active || !s.peer" @click="saveAuto">保存自动同步</button>
            <button :disabled="active || !autoForLocal" @click="runAuto">立即运行一次</button>
            <button v-if="autoForLocal" :disabled="active" @click="removeAuto">关闭</button>
          </footer>
          <template v-if="autoForLocal?.last_error">
            <small class="error-text">{{ autoForLocal.last_error }}</small>
            <small class="auto-hint">{{ autoErrorHint(autoForLocal.last_error) }}</small>
          </template>
          <small v-else-if="autoForLocal?.last_result">上次：{{ autoForLocal.last_result }}</small>
          <small v-if="autoForm.direction === 'both'">双向同步先取回对端版本，再发送本机独有文件；发现两边都有改动时会保留本机副本，可在“历史”页恢复。</small>
          <small>首次运行需要在对端点一次“批准”，勾选“始终允许”后即可全自动；自动同步在软件运行时生效。</small>
        </div>
        </div></div>
      </section>
</template>

<style scoped>
.sync-page {
  flex: 1;
  min-width: 0;
  min-height: 0;
  display: flex;
  flex-direction: column;
  background: var(--background);
  overflow: hidden;
}
.sync-bar {
  height: 48px;
  flex: 0 0 48px;
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 0 20px;
  background: var(--card);
  border-bottom: 1px solid var(--border);
}
.sync-bar-title {
  display: flex;
  align-items: center;
  gap: 8px;
  color: var(--foreground);
  font-size: var(--text-base);
}
.sync-bar-title strong {
  font-weight: 600;
}
.sync-peer {
  color: var(--muted-foreground);
  font-size: var(--text-xs);
}
.sync-bar-actions {
  margin-left: auto;
  display: flex;
  align-items: center;
  gap: 8px;
}
.steps {
  display: flex;
  align-items: center;
  gap: 4px;
  padding: 8px 20px;
  border-bottom: 1px solid var(--border);
  background: var(--background);
}
.step {
  display: flex;
  align-items: center;
  gap: 6px;
  color: var(--muted-foreground);
  font-size: var(--text-xs);
}
.step:not(:last-child)::after {
  content: "";
  width: 28px;
  height: 1px;
  margin: 0 6px;
  background: var(--border);
}
.step-index {
  display: grid;
  place-items: center;
  width: 20px;
  height: 20px;
  border-radius: 50%;
  background: var(--secondary);
  color: var(--muted-foreground);
  font-size: 10.5px;
  font-variant-numeric: tabular-nums;
}
.step.active {
  color: var(--foreground);
}
.step.active .step-index {
  background: var(--primary);
  color: var(--primary-foreground);
}
.step.done .step-index {
  background: color-mix(in srgb, var(--primary) 18%, transparent);
  color: var(--primary);
}
.sync-scroll {
  flex: 1;
  min-height: 0;
  overflow: auto;
  padding: 20px 24px 48px;
}
.sync-wrap {
  display: flex;
  flex-direction: column;
  gap: 12px;
  max-width: 1080px;
  margin: 0 auto;
}
.sync-page .card {
  margin: 0;
  padding: 18px 20px;
  border: 1px solid var(--border);
  border-radius: 12px;
  background: var(--card);
}
.sync-page .card-head {
  align-items: flex-start;
  gap: 12px;
  margin-bottom: 14px;
}
.sync-page .card-head h2,
.sync-page .card > h2 {
  margin: 0;
  font-size: var(--text-base);
  font-weight: 600;
  color: var(--foreground);
}
.sync-page .card-head small {
  display: block;
  margin-top: 3px;
  color: var(--muted-foreground);
  font-size: var(--text-xs);
  line-height: 1.55;
}
.sync-page .card > label {
  display: block;
  margin: 12px 0 6px;
  color: var(--muted-foreground);
  font-size: var(--text-xs);
}
.sync-page .welcome-card {
  background: color-mix(in srgb, var(--primary) 3%, var(--card));
}
.welcome-card ol {
  display: flex;
  flex-direction: column;
  gap: 2px;
  margin: 0;
  padding: 0;
  list-style: none;
}
.welcome-card li {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  min-height: 38px;
  padding: 0 2px;
  border-top: 1px solid var(--border);
  color: var(--muted-foreground);
  font-size: var(--text-sm);
}
.welcome-card li:first-child {
  border-top: 0;
}
.welcome-card li.done {
  color: var(--foreground);
}
.welcome-done {
  color: var(--primary);
  font-size: var(--text-xs);
}
.welcome-hint {
  max-width: 56%;
  text-align: right;
  font-size: var(--text-xs);
}
.sync-page .sync-options {
  display: grid;
  gap: 10px;
  margin: 14px 0 0;
  padding-top: 14px;
  border-top: 1px solid var(--border);
}
.segments {
  display: inline-flex;
  width: fit-content;
  gap: 2px;
  padding: 3px;
  border: 1px solid var(--border);
  border-radius: 9px;
  background: var(--secondary);
}
.segments button {
  min-width: 120px;
  height: 30px;
  border: 0;
  border-radius: 6px;
  background: transparent;
  color: var(--muted-foreground);
  font-size: var(--text-sm);
}
.segments button:hover {
  color: var(--foreground);
}
.segments button.selected {
  background: var(--card);
  color: var(--foreground);
  box-shadow: 0 1px 2px rgb(0 0 0 / 0.08);
}
.check {
  display: flex;
  align-items: center;
  gap: 9px;
  margin: 8px 0;
  color: var(--foreground);
  font-size: var(--text-sm);
  cursor: pointer;
}
.check input[type="checkbox"] {
  -webkit-appearance: none;
  appearance: none;
  position: relative;
  flex: 0 0 32px;
  width: 32px;
  height: 18px;
  margin: 0;
  border: 0;
  border-radius: 999px;
  background: var(--border);
  cursor: pointer;
  transition: background-color 120ms ease;
}
.check input[type="checkbox"]::after {
  content: "";
  position: absolute;
  top: 2px;
  left: 2px;
  width: 14px;
  height: 14px;
  border-radius: 50%;
  background: #fff;
  box-shadow: 0 1px 2px rgb(0 0 0 / 0.2);
  transition: transform 120ms ease;
}
.check input[type="checkbox"]:checked {
  background: var(--primary);
}
.check input[type="checkbox"]:checked::after {
  transform: translateX(14px);
}
.check input[type="checkbox"]:disabled {
  opacity: 0.5;
  cursor: default;
}
.sync-page small {
  display: block;
  color: var(--muted-foreground);
  font-size: var(--text-xs);
  line-height: 1.6;
}
.sync-page .snapshot-bar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
  margin-top: 6px;
  padding: 10px;
  border: 1px solid var(--border);
  border-radius: 8px;
  background: var(--background);
  font-size: var(--text-xs);
}
.snapshot-item {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 2px 7px;
  border: 1px solid var(--border);
  border-radius: 6px;
}
.sync-page .settings-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(180px, 1fr));
  gap: 12px;
  margin: 10px 0;
}
.settings-grid label {
  display: block;
  margin-bottom: 4px;
  color: var(--muted-foreground);
  font-size: var(--text-xs);
}
.settings-grid select,
.sync-page select {
  width: 100%;
  height: 32px;
  padding: 0 10px;
  border: 1px solid var(--border);
  border-radius: 8px;
  background: var(--card);
  color: var(--foreground);
  font-size: var(--text-sm);
}
.sync-page footer {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  margin-top: 14px;
  padding-top: 12px;
  border-top: 1px solid var(--border);
}
.sync-page .error-text {
  color: var(--destructive);
}
.sync-page .auto-hint {
  margin-top: 4px;
}
</style>
