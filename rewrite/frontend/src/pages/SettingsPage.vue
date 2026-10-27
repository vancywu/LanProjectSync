<script setup lang="ts">
import { onMounted } from "vue";
import { usePage } from "../composables/usePage";
import * as api from "../api";
const { s, page, active, settings, settingsDirty, showCode, backupProject, localLabel, editor, ask, command, saveSettings, copyCode, clearLogs, human } = usePage();
defineProps<{ embedded?: boolean }>();

onMounted(() => {
  void api.logs().then((list) => { s.logs = list; }).catch(() => {});
});
</script>

<template>
  <section v-show="embedded || page === 'settings'" class="settings-page">
    <div class="settings-area settings-layout-grid">

      <section class="settings-block device-block">
        <div class="settings-block-head"><h2>设备</h2></div>
        <div class="settings-form-grid">
          <label class="setting-field"><span>设备名称</span><input v-model="settings.name" @input="settingsDirty = true" /></label>
          <label class="setting-field"><span>配对码</span><span class="inline-control"><input v-model="settings.code" :type="showCode ? 'text' : 'password'" @input="settingsDirty = true" /><button @click="copyCode">复制</button><button @click="showCode = !showCode">{{ showCode ? "隐藏" : "显示" }}</button></span></label>
          <div class="setting-field setting-fingerprint">
            <span>本机证书指纹</span>
            <small class="fingerprint-value" :title="s.fingerprint || ''">{{ s.fingerprint || "尚未生成" }}</small>
          </div>
        </div>
        <p class="settings-hint">首次连接会记住对端指纹（TOFU），之后指纹变化会被拒绝。两端指纹应当不同；如果对端显示的本机指纹与此处不一致，说明中间有人在转发流量。</p>
      </section>

      <section class="settings-block transfer-block">
        <div class="settings-block-head"><h2>同步与传输</h2></div>
        <div class="settings-options-grid">
          <label class="setting-field"><span>历史备份</span><select v-model="settings.backup_enabled" @change="settingsDirty = true"><option :value="false">关闭</option><option :value="true">开启</option></select></label>
          <label class="setting-field"><span>同步检查</span><select v-model="settings.full_check" @change="settingsDirty = true"><option :value="false">快速检查</option><option :value="true">完整校验</option></select></label>
          <label class="setting-field"><span>并行传输</span><select v-model="settings.parallel" @change="settingsDirty = true"><option v-for="n in 32" :key="n" :value="n">{{ n }}</option></select></label>
          <label class="setting-field"><span>传输端口</span><input v-model.number="settings.port" type="number" @input="settingsDirty = true" /></label>
        </div>
        <div class="settings-block-footer"><button @click="command({ action: 'open-browser' })">打开网页版</button><span class="settings-spacer"></span><button class="primary" :disabled="active || !settingsDirty" @click="saveSettings">保存设置</button></div>
      </section>

      <section v-if="s.sync_authorizations?.length" class="settings-block authorization-block">
        <div class="settings-block-head"><h2>项目自动批准</h2><span>仅对已授权设备和项目生效</span></div>
        <div v-for="grant in s.sync_authorizations" :key="grant.id" class="settings-list-row"><div class="setting-copy"><strong>{{ grant.name }}</strong><small>{{ grant.project }}</small></div><button @click="ask('撤销自动批准', '该设备后续同步此项目需手动批准', () => command({ action: 'revoke-sync-authorization', id: grant.id }))">撤销</button></div>
      </section>

      <section class="settings-block projects-block">
        <div class="settings-block-head"><h2>项目</h2><button :disabled="active" @click="command({ action: 'add-project' })">添加项目</button></div>
        <div v-for="p in s.projects" :key="p.id" class="settings-list-row"><div class="setting-copy"><strong>{{ p.name }}</strong><small :title="p.path">{{ p.path }}</small></div><div class="setting-actions"><button :disabled="active" @click="editor(p.id)">管理</button><button :disabled="active" @click="ask('移除项目', '项目文件会保留', () => command({ action: 'remove-project', id: p.id }))">移除</button></div></div>
      </section>

      <section class="settings-block cleanup-block">
        <div class="settings-block-head"><h2>数据清理</h2></div>
        <div class="settings-block-footer settings-cleanup-row"><label class="setting-select"><span>清理范围</span><select v-model="backupProject"><option value="">所有项目</option><option v-for="p in s.projects" :key="p.id" :value="p.id">{{ localLabel(p) }}</option></select></label><button :disabled="active" @click="ask('清理备份', '清理后无法恢复旧版本', () => command({ action: 'clear-backups', project: backupProject }))">清理备份</button><span class="settings-spacer"></span><button class="danger" :disabled="active" @click="ask('清空软件数据', s.terminal?.sessions.some(t => t.state === 'running') ? '会结束本机终端并清除设置和历史，保留项目文件' : '清除设置、终端授权和历史，保留项目文件', () => command({ action: 'reset-data' }))">恢复初始状态</button></div>
      </section>

      <details class="settings-block settings-logs">
        <summary><strong>日志</strong><span>查看、导出或清空</span></summary>
        <div class="settings-block-footer"><button :disabled="active" @click="command({ action: 'export-diagnostics' })">导出诊断</button><span class="settings-spacer"></span><button @click="ask('清空日志', '清除已保存的活动日志', clearLogs)">清空日志</button></div>
        <pre>{{ s.logs.join("\n") }}</pre>
      </details>
    </div>
  </section>
</template>
