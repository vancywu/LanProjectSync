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
    <div class="sync-scroll">
      <header class="sync-heading">
        <div><span class="page-eyebrow">PROJECT WORKFLOW</span><h1>项目同步</h1><p>选择两端项目，预览差异后再开始传输</p></div>
        <Button class="sync-primary" :disabled="!ready" @click="prepare"><AppIcon name="sync" :size="15" />检查并同步</Button>
      </header>

      <div class="sync-layout">
        <main class="sync-main">
          <section class="sync-card project-flow">
            <header class="sync-card-head"><span class="sync-card-icon"><AppIcon name="folder-open" :size="16" /></span><div><h2>同步项目</h2><p>选择要同步的项目和传输方向</p></div></header>

            <div v-if="!s.projects.length || !s.peer" class="sync-welcome">
              <div class="welcome-mark"><AppIcon :name="!s.projects.length ? 'folder-plus' : 'network'" :size="18" /></div>
              <div><strong>{{ !s.projects.length ? '先添加本机项目' : '连接一台设备后开始' }}</strong><span>{{ !s.projects.length ? '选择项目所在的文件夹' : '在同一局域网内自动发现，或输入对方地址' }}</span></div>
              <Button v-if="!s.projects.length" variant="outline" size="sm" :disabled="active" @click="command({ action: 'add-project' })">添加项目</Button>
              <Button v-else variant="outline" size="sm" :disabled="active" @click="modal = 'connect'">连接设备</Button>
            </div>

            <div class="project-pair">
              <div class="project-select-block">
                <label for="local-project">本机项目</label>
                <Select id="local-project" v-model="local" :options="localOptions" :disabled="active || !s.projects.length" placeholder="选择一个项目" />
                <small v-if="local">{{ localLabel(s.projects.find((item) => item.id === local)!) }}</small>
              </div>
              <span class="pair-arrow"><AppIcon name="chevron-right" :size="17" /></span>
              <div class="project-select-block">
                <label for="remote-project">对端项目</label>
                <Select id="remote-project" v-model="remote" :options="remoteOptions" :disabled="active || !s.peer?.projects.length" :placeholder="s.peer ? '对方没有可同步项目' : '连接设备后选择'" />
                <small>{{ s.peer?.name || '尚未连接设备' }}</small>
              </div>
            </div>

            <div class="direction-box">
              <div><strong>传输方向</strong><small>每次同步只按选定方向覆盖目标端</small></div>
              <div class="segments" role="group" aria-label="同步方向">
                <button :class="{ selected: direction === 'push' }" :disabled="active" @click="direction = 'push'"><AppIcon name="upload" :size="14" />发送到对端</button>
                <button :class="{ selected: direction === 'pull' }" :disabled="active" @click="direction = 'pull'"><AppIcon name="download" :size="14" />从对端取回</button>
              </div>
            </div>

            <details class="sync-advanced">
              <summary><AppIcon name="settings" :size="14" />高级选项</summary>
              <div class="advanced-options">
                <label class="option-row"><input v-model="mirror" type="checkbox" :disabled="active" /><span><strong>镜像同步</strong><small>删除目标端多余内容，操作前会单独确认</small></span></label>
                <label class="option-row"><input v-model="snapshotSync" type="checkbox" :disabled="active || (direction === 'push' && !s.snapshot_available)" /><span><strong>一致性快照</strong><small>适合训练或程序仍在写入项目时同步</small></span></label>
                <small v-if="snapshotSync && direction === 'push' && !s.snapshot_available" class="inline-hint">创建快照需要以管理员身份运行</small>
                <small v-else-if="snapshotSync && direction === 'pull'" class="inline-hint">对端需要以管理员身份运行</small>
                <div v-if="s.snapshot?.length" class="snapshot-bar">
                  <div class="snapshot-head"><strong>待处理快照 {{ s.snapshot.length }}</strong><span v-if="s.snapshot_storage?.used">占用 {{ human(s.snapshot_storage.used) }}<template v-if="s.snapshot_storage.max"> / {{ human(s.snapshot_storage.max) }}</template></span><button class="quiet" :disabled="active" @click="ask('清理过期快照','只删除超过 7 天且不属于续传会话的快照，确定继续？',()=>command({action:'discard-stale-snapshots'}))">清理过期</button></div>
                  <div v-for="snap in s.snapshot" :key="snap.id" class="snapshot-item"><span>{{ snap.project }}<small>{{ new Date(snap.created * 1000).toLocaleString() }}</small></span><button class="quiet" :disabled="active" @click="command({ action: 'discard-snapshot', id: snap.id })">删除</button></div>
                </div>
              </div>
            </details>

            <footer class="sync-card-footer"><span>{{ ready ? `将${direction === 'push' ? '发送到' : '从'} ${s.peer?.name || '对端'} 同步` : '选择两端项目并连接设备后即可检查' }}</span><Button class="sync-primary mobile-primary" :disabled="!ready" @click="prepare"><AppIcon name="sync" :size="15" />检查并同步</Button></footer>
          </section>

          <details class="sync-card auto-card">
            <summary class="auto-summary"><span class="sync-card-icon"><AppIcon name="activity" :size="16" /></span><span><strong>自动同步</strong><small>{{ autoForLocal?.enabled ? (autoForm.watch ? '目录变化时自动运行' : '按计划自动运行') : '按计划或目录变化自动保持项目一致' }}<template v-if="autoForLocal?.enabled && autoNextText"> · 下次 {{ autoNextText }}</template></small></span><i :class="{ enabled: autoForLocal?.enabled }"></i></summary>
            <div class="auto-content">
              <label class="option-row"><input v-model="autoForm.enabled" type="checkbox" :disabled="active || !s.peer" /><span><strong>启用自动同步</strong><small>使用当前选中的项目和设备</small></span></label>
              <div class="auto-grid">
                <label><span>运行频率</span><select v-model="autoForm.schedule" :disabled="active || !autoForm.enabled"><option value="off">仅目录变化时</option><option value="15m">每 15 分钟</option><option value="1h">每小时</option><option value="daily">每天固定时间</option></select></label>
                <label v-if="autoForm.schedule === 'daily'"><span>运行时间</span><input v-model="autoForm.time" type="time" :disabled="active || !autoForm.enabled" /></label>
                <label><span>同步方向</span><select v-model="autoForm.direction" :disabled="active || !autoForm.enabled"><option value="push">发送到对端</option><option value="pull">从对端取回</option><option value="both">双向同步</option></select></label>
              </div>
              <label class="option-row"><input v-model="autoForm.watch" type="checkbox" :disabled="active || !autoForm.enabled" /><span><strong>监视项目目录</strong><small>文件变化后自动启动同步</small></span></label>
              <label v-if="autoForm.direction !== 'push'" class="option-row"><input v-model="autoForm.conflict_keep" type="checkbox" :disabled="active || !autoForm.enabled" /><span><strong>保留冲突副本</strong><small>覆盖本机文件前先保留原版本</small></span></label>
              <div class="auto-actions"><Button :disabled="active || !s.peer" @click="saveAuto">保存设置</Button><Button variant="outline" :disabled="active || !autoForLocal" @click="runAuto">立即运行一次</Button><Button v-if="autoForLocal" variant="ghost" :disabled="active" @click="removeAuto">关闭自动同步</Button></div>
              <p v-if="autoForLocal?.last_error" class="auto-error">{{ autoForLocal.last_error }}<small>{{ autoErrorHint(autoForLocal.last_error) }}</small></p>
              <p v-else-if="autoForLocal?.last_result" class="auto-result">上次运行：{{ autoForLocal.last_result }}</p>
            </div>
          </details>
        </main>

        <aside class="sync-aside">
          <section class="aside-card connection-card">
            <div class="aside-title"><span class="aside-icon"><AppIcon name="network" :size="15" /></span><strong>设备连接</strong></div>
            <template v-if="s.peer"><div class="connection-device"><i></i><span><strong>{{ s.peer.name }}</strong><small>已配对设备</small></span><span class="connection-check"><AppIcon name="check" :size="13" /></span></div><Button variant="outline" class="aside-action" @click="page = 'terminal'"><AppIcon name="terminal" :size="14" />打开远程终端</Button></template>
            <template v-else><p class="aside-description">连接对端后即可选择项目并开始同步</p><Button variant="outline" class="aside-action" @click="modal = 'connect'">连接设备</Button></template>
          </section>
          <section class="aside-card project-count-card"><div class="aside-title"><span class="aside-icon"><AppIcon name="folder-open" :size="15" /></span><strong>可用项目</strong></div><div class="project-counts"><span><strong>{{ s.projects.length }}</strong><small>本机</small></span><span><strong>{{ s.peer?.projects.length || 0 }}</strong><small>对端</small></span></div><p>{{ local ? '当前已选择本机项目' : '添加项目后可在两台设备间同步' }}</p></section>
          <div class="sync-note"><AppIcon name="info" :size="14" /><span>同步前会展示差异清单，对端批准后才会写入文件</span></div>
        </aside>
      </div>
    </div>
  </section>
</template>

<style scoped>
.sync-page { flex: 1; min-width: 0; min-height: 0; display: flex; overflow: hidden; background: var(--background); }
.sync-scroll { flex: 1; min-height: 0; overflow: auto; padding: 28px 34px 72px; }
.sync-heading { width: min(1120px, 100%); display: flex; align-items: flex-end; justify-content: space-between; gap: 18px; margin: 0 auto 22px; }
.page-eyebrow { color: var(--primary-text); font-size: 9px; letter-spacing: .14em; font-weight: 750; }
.sync-heading h1 { margin: 5px 0 3px; color: var(--foreground); font-size: 22px; font-weight: 700; letter-spacing: -.02em; }
.sync-heading p { margin: 0; color: var(--muted-foreground); font-size: 11px; }
.sync-primary { min-height: 38px; padding: 0 15px; background: var(--primary); color: var(--primary-foreground); border-color: var(--primary); font-size: 12px; }
.sync-primary:hover { background: color-mix(in srgb, var(--primary) 88%, #000); color: var(--primary-foreground); }
.sync-primary:disabled { background: var(--secondary); border-color: var(--border); color: var(--muted-foreground); }
.sync-layout { width: min(1120px, 100%); display: grid; grid-template-columns: minmax(0, 1fr) 250px; align-items: start; gap: 16px; margin: 0 auto; }
.sync-main { min-width: 0; display: grid; gap: 14px; }
.sync-card, .aside-card { min-width: 0; border: 1px solid var(--border); border-radius: 14px; background: var(--card); box-shadow: 0 2px 8px rgb(25 55 44 / 2%); }
.project-flow { padding: 20px; }
.sync-card-head { display: flex; align-items: center; gap: 10px; margin-bottom: 18px; }
.sync-card-icon, .aside-icon { width: 34px; height: 34px; display: grid; place-items: center; flex: 0 0 auto; border-radius: 10px; background: var(--accent); color: var(--primary-text); }
.sync-card-head h2 { margin: 0; color: var(--foreground); font-size: 13px; font-weight: 650; }
.sync-card-head p { margin: 3px 0 0; color: var(--muted-foreground); font-size: 10px; }
.sync-welcome { display: flex; align-items: center; gap: 10px; margin-bottom: 16px; padding: 11px 12px; border: 1px solid var(--border); border-radius: 10px; background: var(--background); }
.welcome-mark { width: 29px; height: 29px; display: grid; place-items: center; flex: 0 0 auto; border-radius: 8px; background: var(--accent); color: var(--primary-text); }
.sync-welcome > div:nth-child(2) { min-width: 0; flex: 1; display: flex; flex-direction: column; }
.sync-welcome strong { color: var(--foreground); font-size: 11px; }
.sync-welcome span { color: var(--muted-foreground); font-size: 10px; }
.project-pair { display: grid; grid-template-columns: minmax(0, 1fr) 34px minmax(0, 1fr); align-items: end; gap: 12px; padding: 2px 0 17px; }
.project-select-block { min-width: 0; display: grid; gap: 7px; }
.project-select-block > label { color: var(--secondary-foreground); font-size: 10px; font-weight: 650; }
.project-select-block :deep(button), .project-select-block :deep([role="combobox"]) { width: 100%; min-height: 40px; }
.project-select-block > small { overflow: hidden; color: var(--muted-foreground); font-size: 9px; text-overflow: ellipsis; white-space: nowrap; }
.pair-arrow { width: 32px; height: 32px; display: grid; place-items: center; margin-bottom: 20px; border: 1px solid var(--border); border-radius: 50%; background: var(--background); color: var(--muted-foreground); }
.direction-box { display: flex; align-items: center; justify-content: space-between; gap: 14px; padding: 13px 0; border-top: 1px solid var(--border); border-bottom: 1px solid var(--border); }
.direction-box > div:first-child { display: flex; flex-direction: column; gap: 3px; }
.direction-box strong { color: var(--foreground); font-size: 11px; }
.direction-box small { color: var(--muted-foreground); font-size: 9px; }
.segments { display: flex; gap: 3px; padding: 3px; border: 1px solid var(--border); border-radius: 9px; background: var(--background); }
.segments button { min-height: 32px; display: inline-flex; align-items: center; gap: 7px; padding: 0 10px; border: 1px solid transparent; border-radius: 7px; background: transparent; color: var(--muted-foreground); font-size: 10px; white-space: nowrap; }
.segments button.selected { border-color: var(--border); background: var(--card); color: var(--primary-text); box-shadow: 0 1px 3px rgb(20 40 34 / 7%); }
.sync-advanced { margin-top: 14px; }
.sync-advanced summary { display: inline-flex; align-items: center; gap: 7px; color: var(--secondary-foreground); cursor: pointer; font-size: 10px; font-weight: 600; list-style: none; }
.sync-advanced summary::-webkit-details-marker, .auto-summary::-webkit-details-marker { display: none; }
.sync-advanced[open] summary { margin-bottom: 9px; color: var(--primary-text); }
.advanced-options { display: grid; gap: 5px; padding: 8px 10px; border: 1px solid var(--border); border-radius: 10px; background: var(--background); }
.option-row { display: flex; align-items: flex-start; gap: 9px; padding: 7px 2px; cursor: pointer; }
.option-row > input { width: 14px; height: 14px; flex: 0 0 auto; margin: 2px 0 0; }
.option-row > span { display: flex; flex-direction: column; gap: 2px; }
.option-row strong { color: var(--foreground); font-size: 10px; font-weight: 600; }
.option-row small { color: var(--muted-foreground); font-size: 9px; }
.inline-hint { margin: -2px 0 4px 23px; color: var(--warn) !important; font-size: 9px; }
.snapshot-bar { margin-top: 5px; padding: 9px; border: 1px solid var(--border); border-radius: 8px; background: var(--card); }
.snapshot-head { display: flex; align-items: center; gap: 8px; color: var(--muted-foreground); font-size: 9px; }
.snapshot-head strong { color: var(--foreground); }
.snapshot-head button { margin-left: auto; }
.snapshot-item { display: flex; align-items: center; justify-content: space-between; gap: 8px; padding: 7px 0 0; border-top: 1px solid var(--border); margin-top: 7px; color: var(--foreground); font-size: 9px; }
.snapshot-item span { display: flex; flex-direction: column; }
.snapshot-item small { color: var(--muted-foreground); }
.quiet { min-height: 24px; height: 24px; padding: 0 7px; background: transparent; color: var(--muted-foreground); font-size: 9px; }
.sync-card-footer { display: flex; align-items: center; justify-content: space-between; gap: 12px; margin-top: 15px; padding-top: 13px; border-top: 1px solid var(--border); color: var(--muted-foreground); font-size: 9px; }
.mobile-primary { display: none; }
.auto-card { padding: 0 18px; }
.auto-summary { display: flex; align-items: center; gap: 10px; min-height: 60px; cursor: pointer; list-style: none; }
.auto-summary > span:nth-child(2) { min-width: 0; flex: 1; display: flex; flex-direction: column; gap: 3px; }
.auto-summary strong { color: var(--foreground); font-size: 11px; }
.auto-summary small { overflow: hidden; color: var(--muted-foreground); font-size: 9px; text-overflow: ellipsis; white-space: nowrap; }
.auto-summary > i { width: 7px; height: 7px; border-radius: 50%; background: var(--border); }
.auto-summary > i.enabled { background: var(--primary); }
.auto-content { display: grid; gap: 8px; padding: 8px 0 16px; border-top: 1px solid var(--border); }
.auto-grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(140px, 1fr)); gap: 10px; }
.auto-grid label { display: grid; gap: 5px; color: var(--secondary-foreground); font-size: 9px; }
.auto-grid select, .auto-grid input { width: 100%; }
.auto-actions { display: flex; flex-wrap: wrap; gap: 7px; margin-top: 4px; }
.auto-actions :deep(button) { min-height: 30px; }
.auto-error { color: var(--destructive); font-size: 10px; }
.auto-error small { display: block; margin-top: 4px; color: var(--muted-foreground); }
.auto-result { color: var(--muted-foreground); font-size: 10px; }
.sync-aside { display: grid; align-content: start; gap: 12px; }
.aside-card { padding: 15px; }
.aside-title { display: flex; align-items: center; gap: 8px; color: var(--foreground); font-size: 11px; }
.aside-icon { width: 28px; height: 28px; border-radius: 8px; }
.connection-device { display: flex; align-items: center; gap: 9px; margin: 13px 0; padding: 10px; border-radius: 9px; background: var(--background); }
.connection-device > i { width: 7px; height: 7px; border-radius: 50%; background: var(--primary); }
.connection-device > span:nth-child(2) { min-width: 0; flex: 1; display: flex; flex-direction: column; }
.connection-device strong { overflow: hidden; color: var(--foreground); font-size: 10px; text-overflow: ellipsis; white-space: nowrap; }
.connection-device small { color: var(--muted-foreground); font-size: 9px; }
.connection-check { width: 20px; height: 20px; display: grid; place-items: center; border-radius: 50%; background: var(--accent); color: var(--primary-text); }
.aside-action { width: 100%; min-height: 32px; margin-top: 11px; }
.aside-description { margin: 12px 0 0; color: var(--muted-foreground); font-size: 10px; }
.project-counts { display: flex; gap: 0; margin-top: 14px; padding: 9px 0; border-top: 1px solid var(--border); border-bottom: 1px solid var(--border); }
.project-counts > span { flex: 1; display: flex; flex-direction: column; align-items: center; gap: 2px; }
.project-counts > span + span { border-left: 1px solid var(--border); }
.project-counts strong { color: var(--foreground); font-size: 17px; font-weight: 650; }
.project-counts small { color: var(--muted-foreground); font-size: 9px; }
.project-count-card p { margin: 9px 0 0; color: var(--muted-foreground); font-size: 9px; }
.sync-note { display: flex; align-items: flex-start; gap: 7px; padding: 10px; border-radius: 9px; background: var(--secondary); color: var(--muted-foreground); font-size: 9px; line-height: 1.5; }
.sync-note :deep(svg) { flex: 0 0 auto; margin-top: 1px; color: var(--primary-text); }
@media (max-width: 980px) { .sync-layout { grid-template-columns: 1fr; } .sync-aside { grid-template-columns: repeat(2, minmax(0, 1fr)); } .sync-note { grid-column: 1 / -1; } }
@media (max-width: 680px) { .sync-scroll { padding: 18px 12px 68px; } .sync-heading { align-items: flex-start; } .sync-heading > div { min-width: 0; } .sync-heading > .sync-primary { display: none; } .mobile-primary { display: inline-flex; } .project-pair { grid-template-columns: 1fr; gap: 8px; } .pair-arrow { transform: rotate(90deg); justify-self: center; margin: 0; } .direction-box { align-items: flex-start; flex-direction: column; } .segments { width: 100%; } .segments button { flex: 1; justify-content: center; padding-inline: 6px; } .sync-aside { grid-template-columns: 1fr; } }
</style>
