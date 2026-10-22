<script setup lang="ts">
import { provide } from "vue";
import type { Job } from "./api";
import { useApp } from "./composables/useApp";
import SyncPage from "./pages/SyncPage.vue";
import FilesPage from "./pages/FilesPage.vue";
import SendPage from "./pages/SendPage.vue";
import ReceivePage from "./pages/ReceivePage.vue";
import HistoryPage from "./pages/HistoryPage.vue";
import SettingsPage from "./pages/SettingsPage.vue";

const app = useApp();
provide("app", app);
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
  projectShareWrite,
  rulesText,
  excludePresets,
  customRule,
  ruleList,
  hasPreset,
  togglePreset,
  addRule,
  removeRule,
  loadingRows,
  pairCode,
  revealPairCode,
  closeModal,
  pairConnect,
  phases,
  displayProgress,
  phase,
  percent,
  remaining,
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
} = app;
</script>

<template>
  <div class="shell">
    <aside>
      <div class="brand"><img src="/icons/folder-sync.svg" alt="" />邻同步</div>
      <nav>
        <button
          v-for="item in nav"
          :key="item[0]"
          :class="{ selected: page === item[0] }"
          @click="page = item[0]"
        >
          <img :src="'/icons/' + item[2] + '.svg'" alt="" /><span>{{
            item[1]
          }}</span
          ><b v-if="item[0] === 'receive' && pending.length">{{
            pending.length
          }}</b>
		  <b v-if="item[0] === 'terminal' && s.terminal?.requests.length">{{s.terminal.requests.length}}</b>
        </button>
      </nav>
      <div class="identity"><i></i>{{ s.name }}<small>局域网直连</small></div>
    </aside>
    <main>
      <header>
        <h1>{{ title }}</h1>
        <span v-if="page !== 'network'" class="connection">{{
          s.peer ? "已连接 · " + s.peer.name : "尚未连接"
        }}</span>
      </header>
      <SyncPage />
      <FilesPage />
      <SendPage />
	  <section v-show="page === 'terminal'">
		<TerminalPanel v-if="terminalVisited" :state="s" :visible="page === 'terminal'" :project="remote" @notice="notify" @connect="modal='connect'" />
	  </section>
	  <section v-if="page === 'network'"><NetworkPanel :state="s" @notice="notify" /></section>
      <div v-show="page === 'sync' || page === 'send'">
        <div class="card-head">
          <h2>附近设备</h2>
          <button @click="modal = 'connect'">
            <img src="/icons/link.svg" alt="" />连接设备
          </button>
        </div>
        <div v-if="!s.devices.length" class="empty">正在寻找设备</div>
        <article
          v-for="d in s.devices"
          :key="d.id || d.address"
          class="device"
          :class="{ connected: d.connected }"
        >
          <img class="device-icon" src="/icons/laptop-minimal.svg" alt="" />
          <div class="grow">
            <strong>{{ d.name }}</strong
            ><small>{{
              d.connected
                ? "已连接"
                : Date.now() / 1000 - d.seen < 12
                  ? d.verified
                    ? "可连接"
                    : "未配对"
                  : "暂时离线"
            }}</small>
          </div>
          <button
            :class="{ primary: d.connected }"
            :disabled="active"
            @click="
              command({
                action: d.connected ? 'disconnect' : 'connect',
                address: d.address,
              })
            "
          >
            {{ d.connected ? "断开" : "连接" }}</button
          ><button @click="command({ action: 'favorite', address: d.address })">
            <img src="/icons/star.svg" alt="" />{{
              d.favorite ? "已收藏" : "收藏"
            }}
          </button>
        </article>
      </div>
      <ReceivePage />
      <HistoryPage />
      <SettingsPage />
    </main>
    <div v-if="active || s.error" class="task-dock">
      <div v-if="progressCollapsed" class="card task task-collapsed">
        <strong>{{ s.error || phase }}</strong>
        <button
          @click="progressCollapsed = false"
          aria-expanded="false"
          aria-label="显示传输进度"
        >
          显示进度
        </button>
      </div>
      <div v-else class="card task">
        <div class="card-head">
          <strong>{{ s.error || phase }}</strong>
          <div class="task-actions">
            <template v-if="activeOutgoing">
              <button
                v-if="['approved', 'transferring'].includes(activeOutgoing.state)"
                @click="command({ action: 'pause-transfer' })"
              >
                暂停
              </button>
              <button
                v-else-if="activeOutgoing.state === 'paused' && s.active_job?.can_resume"
                class="primary"
                @click="command({ action: 'resume-transfer' })"
              >
                继续
              </button>
              <span
                v-else-if="activeOutgoing.state === 'paused'"
                class="task-hint"
                >对方暂停</span
              >
              <button @click="command({ action: 'cancel-transfer' })">
                取消
              </button>
            </template>
            <template v-else-if="activeIncoming">
              <button
                v-if="['approved', 'transferring'].includes(activeIncoming.state)"
                @click="command({ action: 'pause-job', id: activeIncoming.id })"
              >
                暂停
              </button>
              <button
                v-else-if="activeIncoming.state === 'paused' && activeIncoming.can_resume"
                class="primary"
                @click="command({ action: 'resume-job', id: activeIncoming.id })"
              >
                继续
              </button>
              <span
                v-else-if="activeIncoming.state === 'paused'"
                class="task-hint"
                >对方暂停</span
              >
              <button
                @click="command({ action: 'cancel-job', id: activeIncoming.id })"
              >
                取消
              </button>
            </template>
            <button v-else-if="s.busy" @click="command({ action: 'cancel' })">
              取消
            </button>
            <button
              @click="progressCollapsed = true"
              aria-expanded="true"
              aria-label="隐藏传输进度"
            >
              收起
            </button>
          </div>
        </div>
        <progress max="100" :value="percent ?? undefined"></progress>
        <small
          >{{
            displayProgress.phase === "transfer"
              ? human(displayProgress.done) + " / " + human(displayProgress.total)
              : displayProgress.total > 0
                ? displayProgress.done + " / " + displayProgress.total
                : displayProgress.done
                  ? "已检查 " + displayProgress.done + " 项"
                  : ""
          }}<span v-if="displayProgress.speed">
            · {{ human(displayProgress.speed) }}/s</span
          ><span v-if="remaining"> · 剩余 {{ remaining }}</span></small
        >
        <small class="path">{{ displayProgress.path }}</small>
      </div>
    </div>
    <div v-if="toast" class="toast" role="status">{{ toast }}</div>
	<div v-if="terminalApproval" class="overlay" @click.self="terminalApproval=null">
	 <div class="dialog" role="dialog" aria-modal="true">
	  <h2>{{terminalApproval.name}} · 申请终端访问</h2>
	  <p>允许对方以你的 Windows 用户身份执行命令，授权将被记住</p>
	  <footer><button @click="decideTerminal(false)">拒绝</button><button class="primary" @click="decideTerminal(true)">允许</button></footer>
	 </div>
	</div>
    <div v-if="modal" class="overlay" @click.self="closeModal">
      <div class="dialog" role="dialog" aria-modal="true">
        <template v-if="modal === 'connect'"
          ><div class="card-head">
            <h2>连接设备</h2>
            <button class="icon" @click="modal = ''" aria-label="关闭">
              <img src="/icons/x.svg" alt="" />
            </button>
          </div>
          <label>另一台设备的 IP 地址</label
          ><input
            v-model="address"
            placeholder="192.168.1.20:47831"
            @keyup.enter="
              modal = '';
              command({ action: 'connect', address });
            "
          />
          <small>同一局域网通常会自动发现；VPN/跨网段请手动输入对端虚拟 IP:47831。</small>
          <div v-if="s.devices.length" class="quick-addresses">
            <span>最近设备</span>
            <button v-for="d in s.devices" :key="d.id || d.address" type="button" @click="address = d.address">
              {{ d.name }} · {{ d.address }}
            </button>
          </div>
          <footer>
            <button @click="modal = ''">取消</button
            ><button
              class="primary"
              @click="
                modal = '';
                command({ action: 'connect', address });
              "
            >
              连接
            </button>
          </footer></template
        >
        <template v-else-if="modal === 'pairing' && s.pairing">
          <h2>配对设备 · {{ s.pairing.name }}</h2>
          <label for="pair-code">输入对方设置中的配对码</label>
          <div class="input-row">
            <input
              id="pair-code"
              v-model="pairCode"
              :type="revealPairCode ? 'text' : 'password'"
              autocomplete="off"
              spellcheck="false"
              :disabled="s.busy"
              @keyup.enter="pairConnect"
            /><button
              :disabled="s.busy"
              @click="revealPairCode = !revealPairCode"
            >
              {{ revealPairCode ? "隐藏" : "显示" }}
            </button>
          </div>
          <small>配对后将使用相同配对码</small>
          <p
            v-if="s.error && s.error !== '配对码不一致，请输入对方设备的配对码'"
            role="alert"
          >
            {{ s.error }}
          </p>
          <footer>
            <button :disabled="s.busy" @click="closeModal">取消</button
            ><button
              class="primary"
              :disabled="s.busy || pairCode.trim().length < 16"
              @click="pairConnect"
            >
              {{ s.busy ? "正在连接" : "配对并连接" }}
            </button>
          </footer>
        </template>
        <template v-else-if="modal === 'confirm'"
          ><h2>{{ confirmTitle }}</h2>
          <p>{{ confirmText }}</p>
          <footer>
            <button @click="modal = ''">取消</button
            ><button class="primary" @click="confirm">确认</button>
          </footer></template
        >
        <template v-else-if="modal === 'project'"
          ><h2>项目设置</h2>
          <label>项目名称</label><input v-model="projectName" />
          <label class="check">
            <input v-model="projectShareWrite" type="checkbox" />
            在文件面板中允许对端完全控制此项目（写入/重命名/删除）
          </label>
          <small>默认只读。开启后，已配对设备可在文件面板中修改此共享根；终端权限仍需单独授权。</small>
          <label>常见排除项</label>
          <div class="preset-grid">
            <label v-for="preset in excludePresets" :key="preset.label" class="check">
              <input
                type="checkbox"
                :checked="hasPreset(preset)"
                @change="togglePreset(preset)"
              />
              {{ preset.label }}
            </label>
          </div>
          <small>勾选后，这些临时文件、日志或构建目录不会同步。</small>
          <label>额外排除规则</label>
          <div class="input-row">
            <input
              v-model="customRule"
              placeholder="例如 *.bak 或 cache"
              @keyup.enter="addRule"
            />
            <button type="button" @click="addRule">添加</button>
          </div>
          <div v-if="ruleList.length" class="rule-chips">
            <span v-for="rule in ruleList" :key="rule" class="rule-chip">
              {{ rule }}
              <button type="button" aria-label="删除规则" @click="removeRule(rule)">×</button>
            </span>
          </div>
          <details class="advanced-rules">
            <summary>高级：直接编辑规则</summary>
            <textarea v-model="rulesText" rows="5" placeholder="每行一条规则"></textarea>
          </details>
          <footer>
            <button @click="modal = ''">取消</button
            ><button class="primary" @click="editSave">保存</button>
          </footer></template
        >
        <template v-else-if="modal === 'review' && review"
          ><div class="card-head">
            <h2>
              {{ review.name }} · {{ incoming ? "请求详情" : "确认传输" }}
            </h2>
            <button class="icon" @click="modal = ''" aria-label="关闭">
              <img src="/icons/x.svg" alt="" />
            </button>
          </div>
          <p>
            {{ reviewSummary.copy }} 个文件写入 ·
            {{ reviewSummary.mkdir }} 个文件夹 ·
            {{ human(reviewSummary.bytes) }}
            <span v-if="reviewSummary.delete">
              · 移除 {{ reviewSummary.delete }} 项</span
            >
          </p>
          <p v-if="!incoming && review.kind === 'project'" class="scope-help">
            勾选文件夹可包含其中全部变更，也可单独选择文件
          </p>
          <div class="table-scroll">
            <table class="scope-table">
              <colgroup>
                <col
                  v-if="!incoming && review.kind === 'project'"
                  class="scope-select-col"
                />
                <col class="scope-path-col" />
                <col class="scope-action-col" />
                <col class="scope-size-col" />
              </colgroup>
              <thead>
                <tr>
                  <th
                    v-if="!incoming && review.kind === 'project'"
                    class="scope-select-cell"
                  >
                    选择
                  </th>
                  <th>文件夹 / 文件</th>
                  <th class="scope-action-cell">操作</th>
                  <th class="scope-size-cell">大小</th>
                </tr>
              </thead>
              <tbody>
                <tr v-for="r in rows" :key="r.path">
                  <td
                    v-if="!incoming && review.kind === 'project'"
                    class="scope-select-cell"
                  >
                    <input
                      type="checkbox"
                      :checked="isSelected(r.path)"
                      :disabled="!!selectedParent(r.path)"
                      @change="toggle(r.path, r.kind === 'dir')"
                      :aria-label="'选择 ' + r.path"
                    />
                  </td>
                  <td>
                    <div
                      class="scope-row"
                      :class="{ directory: r.kind === 'dir' }"
                      :style="{ paddingLeft: 8 + ((r.depth || 1) - 1) * 16 + 'px' }"
                    >
                      <img
                        :src="
                          r.kind === 'dir'
                            ? '/icons/folder-open.svg'
                            : '/icons/file-text.svg'
                        "
                        alt=""
                      />
                      <span :title="r.path">{{ r.path }}</span>
                      <small v-if="r.kind === 'dir' && r.count">
                        {{ r.count }} 项变更
                      </small>
                    </div>
                  </td>
                  <td class="scope-action-cell">
                    {{ r.op === 'scope' ? '整个文件夹' : actionNames[r.op] }}
                  </td>
                  <td class="scope-size-cell">
                    {{ r.op === "copy" ? human(r.size) : "" }}
                  </td>
                </tr>
              </tbody>
            </table>
          </div>
          <div class="pagination">
            <button
              :disabled="rowPage === 0 || loadingRows"
              @click="
                rowPage--;
                loadRows();
              "
            >
              上一页</button
            ><span
              >{{ rowPage + 1 }} /
              {{ Math.max(1, Math.ceil(totalRows / 100)) }}</span
            ><button
              :disabled="(rowPage + 1) * 100 >= totalRows || loadingRows"
              @click="
                rowPage++;
                loadRows();
              "
            >
              下一页
            </button>
          </div>
          <div v-if="!incoming && review.kind === 'project'" class="row">
            <span>已勾选 {{ selection.size }} 项</span
            ><button :disabled="!selection.size" @click="selected">
              使用所选范围
            </button>
          </div>
          <label v-if="incoming && review.kind === 'project' && (review as Job).state === 'waiting' && (review as Job).can_authorize && !(review as Job).auto_approved" class="check">
			<input v-model="authorizeSync" type="checkbox" />以后自动批准此设备对此项目的同步（含覆盖和移除）
		  </label>
          <label v-if="reviewSummary.delete" class="check"
            ><input
              v-model="deleteOK"
              type="checkbox"
            />确认移除目标端多余内容</label
          >
          <footer>
            <button @click="modal = ''">关闭</button
            ><button
              v-if="!incoming || (['waiting','resume-waiting'].includes((review as Job).state) && !(review as Job).auto_approved)"
              class="primary"
              :disabled="
                (!incoming && active) ||
                (!incoming && selection.size > 0) ||
                (reviewSummary.delete > 0 && !deleteOK) ||
                totalRows === 0
              "
              @click="submit"
            >
              {{ incoming ? "批准并接收" : "申请对端批准" }}
            </button>
          </footer></template
        >
      </div>
    </div>
  </div>
</template>
