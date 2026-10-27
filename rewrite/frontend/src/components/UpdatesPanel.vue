<script setup lang="ts">
import { usePage } from "../composables/usePage";

const { s, active, command, updatePreferences, saveUpdatePreferences, updatePercent, human } = usePage();

function reloadFrontend() {
  window.location.reload();
}
</script>

<template>
  <section class="settings-block updates-block updates-panel">
    <div class="settings-block-head">
      <h2>软件更新</h2>
      <span>内核 {{ s.version || "读取中" }} · 界面 {{ s.frontend_version || s.version }}</span>
    </div>
    <div class="update-line">
      <div class="setting-copy">
        <strong>内核</strong>
        <small>{{ s.update.status }}<template v-if="s.update.available"> · 发现 {{ s.update.latest_version }}</template></small>
      </div>
      <div class="setting-actions">
        <button :disabled="s.update.status.includes('正在检查')" @click="command({ action: 'check-updates' })">检查</button>
        <button v-if="s.update.available && !s.update.can_install" :disabled="s.update.status.includes('正在下载')" @click="command({ action: 'download-update' })">{{ s.update.downloaded ? "已下载" : "下载" }}</button>
        <button v-if="s.update.can_install" class="primary" :disabled="active" @click="command({ action: 'install-update' })">安装并重启</button>
        <button v-if="s.update.status.includes('正在下载') || s.update.status.includes('正在检查')" @click="command({ action: 'cancel-update' })">取消</button>
      </div>
    </div>
    <p v-if="s.update.available && s.update.downgrade" class="settings-error">
      该正式版低于当前版本，安装会降级；仅在需要回滚时继续。
    </p>
    <p v-if="s.update.error" class="settings-error">{{ s.update.error }}</p>
    <div v-if="s.update.available && s.update.total > 0" class="settings-update-progress">
      <progress :value="updatePercent" max="100"></progress>
      <small>{{ human(s.update.progress) }} / {{ human(s.update.total) }}</small>
    </div>
    <p v-if="s.update.gitee_available && s.update.source !== 'gitee'" class="settings-note">
      Gitee 正式版 {{ s.update.gitee_version }} 可用
      <button class="text-button" :disabled="active" @click="command({ action: 'use-gitee-update' })">切换到正式版</button>
    </p>
    <div class="update-line frontend-update-line">
      <div class="setting-copy">
        <strong>界面资源</strong>
        <small>{{ s.frontend_update.status }}<template v-if="s.frontend_update.available"> · 发现 {{ s.frontend_update.latest_version }}</template></small>
      </div>
      <div class="setting-actions">
        <button :disabled="s.frontend_update.status.includes('正在检查')" @click="command({ action: 'check-frontend-updates' })">检查</button>
        <button v-if="s.frontend_update.available && !s.frontend_update.can_install" :disabled="s.frontend_update.status.includes('正在下载')" @click="command({ action: 'download-frontend-update' })">{{ s.frontend_update.downloaded ? "已下载" : "下载" }}</button>
        <button v-if="s.frontend_update.can_install" class="primary" @click="command({ action: 'apply-frontend-update' })">应用界面更新</button>
        <button v-if="s.frontend_update.status.includes('正在下载') || s.frontend_update.status.includes('正在检查')" @click="command({ action: 'cancel-frontend-update' })">取消</button>
        <button v-if="s.frontend_reload_required" class="primary" @click="reloadFrontend">重新加载界面</button>
      </div>
    </div>
    <p v-if="s.frontend_update.error" class="settings-error">{{ s.frontend_update.error }}</p>
    <div v-if="s.frontend_update.available && s.frontend_update.total > 0" class="settings-update-progress">
      <progress :value="s.frontend_update.total ? Math.min(100, s.frontend_update.progress / s.frontend_update.total * 100) : 0" max="100"></progress>
      <small>{{ human(s.frontend_update.progress) }} / {{ human(s.frontend_update.total) }}</small>
    </div>
    <p v-if="s.frontend_update.gitee_available && s.frontend_update.source !== 'gitee'" class="settings-note">
      Gitee 界面版本 {{ s.frontend_update.gitee_version }} 可用
      <button class="text-button" @click="command({ action: 'use-gitee-frontend-update' })">切换到正式版</button>
    </p>
    <div class="settings-checks">
      <label><input v-model="updatePreferences.autoCheck" type="checkbox" @change="saveUpdatePreferences" />自动检查内核</label>
      <label><input v-model="updatePreferences.autoDownload" type="checkbox" @change="saveUpdatePreferences" />自动下载内核</label>
    </div>
    <p v-if="s.frontend_reload_required" class="settings-note">界面更新已应用，重新加载后生效；传输与本机服务持续运行</p>
  </section>
</template>

<style scoped>
.updates-panel {
  margin-top: 14px;
  padding: 16px;
}
.updates-panel :deep(.settings-block-head) {
  margin-bottom: 6px;
}
</style>
