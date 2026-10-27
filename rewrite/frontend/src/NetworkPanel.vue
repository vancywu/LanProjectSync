<script setup lang="ts">
import {reactive,ref,watch,computed} from 'vue';
import * as api from './api';
import { formatDateTime } from './lib/format';
import type {State,NetworkProfile} from './api';
const props=defineProps<{state:State}>();const emit=defineEmits<{notice:[text:string]}>();
const form=reactive<NetworkProfile>({enabled:false,mode:'wifi',ssid:'HNPI-STU',url:'http://192.168.0.123',username:'',service:'',user_selector:'',password_selector:'',submit_selector:'',allow_insecure:false});
const password=ref(''),busy=ref(false),dirty=ref(false),confirmClear=ref(false);
const current=computed(()=>props.state.network_auth);
watch(current,v=>{if(v&&!dirty.value){for(const key of Object.keys(form) as (keyof NetworkProfile)[])Object.assign(form,{[key]:v[key]});form.mode=v.mode||(v.ssid?'wifi':'wired');}},{immediate:true});
async function action(op:string){
 if(busy.value)return;busy.value=true;
 try{
  if((op==='check'||op==='open')&&dirty.value){emit('notice','请先保存网络设置');return}
  await api.action({action:'network',campus:{op,profile:{...form},password:password.value}});
  if(op==='save'){password.value='';dirty.value=false;emit('notice',form.enabled?'已保存，每天 06:05 断开重连 Wi-Fi 并认证':'网络设置已保存')}
  if(op==='clear'){dirty.value=false;password.value='';confirmClear.value=false;emit('notice','网络配置和定时任务已清除')}
  if(op==='check'||op==='open')emit('notice',op==='open'?'正在打开认证页':'正在检查网络');
 }catch(e){emit('notice',e instanceof Error?e.message:String(e))}finally{busy.value=false}
}
</script>
<template>
 <div class="network-panel">
  <div class="card network-status"><div><h2>{{current?.result.message||'网络状态'}}</h2><small v-if="current?.result.checked">{{formatDateTime(current.result.checked)}}</small></div></div>
  <form class="card" @submit.prevent="action('save')" @input="dirty=true">
   <div class="network-heading"><h2>认证设置</h2><label class="network-switch"><input type="checkbox" v-model="form.enabled" :disabled="busy">每天 06:05 自动检查并认证</label></div>
   <div class="network-modes">
    <label class="network-mode"><input type="radio" v-model="form.mode" value="wifi" :disabled="busy">Wi-Fi 无线网络</label>
    <label class="network-mode"><input type="radio" v-model="form.mode" value="wired" :disabled="busy">有线网络（以太网）</label>
   </div>
   <div class="network-fields">
    <label v-if="form.mode!=='wired'">Wi-Fi 名称<input v-model="form.ssid" maxlength="32" placeholder="校园 Wi-Fi 名称" :disabled="busy" required></label>
    <div v-else class="network-wired">有线网页认证：插好网线即可，无需 Wi-Fi 名称和定位权限。</div>
    <label>认证地址<input v-model="form.url" type="url" required placeholder="http://192.168.0.123" :disabled="busy"></label>
    <label>校园账号<input v-model="form.username" autocomplete="username" :disabled="busy"></label>
    <label>密码<input v-model="password" type="password" autocomplete="new-password" :placeholder="current?.has_password?'已保存，留空保留原密码':'输入校园网密码'" :disabled="busy"></label>
    <label v-if="form.url.toLowerCase().startsWith('http://')" class="network-insecure"><input v-model="form.allow_insecure" type="checkbox" :disabled="busy">允许不安全 HTTP</label>
   </div>
   <small v-if="form.url.toLowerCase().startsWith('http://')" class="network-hint">HTTP 会明文传输校园网密码，仅在学校认证页不支持 HTTPS 时勾选。</small>
   <details class="network-advanced"><summary>高级设置</summary><div class="network-fields">
    <label>服务选项<input v-model="form.service" placeholder="运营商或服务名称，可留空"></label>
    <label>账号选择器<input v-model="form.user_selector" placeholder="自动识别"></label>
    <label>密码选择器<input v-model="form.password_selector" placeholder="自动识别"></label>
    <label>登录按钮选择器<input v-model="form.submit_selector" placeholder="自动识别"></label>
   </div></details>
   <div class="network-actions"><button class="primary" :disabled="busy" type="submit">{{busy?'处理中…':'保存设置'}}</button><button type="button" :disabled="busy" @click="action('check')">检查并认证</button><button type="button" :disabled="busy" @click="action('open')">打开认证页</button><button type="button" class="quiet" :disabled="busy" @click="confirmClear=true">清除配置</button></div>
   <small class="network-hint">{{form.mode==='wired'?'有线模式会先确认网线已连接，再打开学校原有的网页认证页；密码由系统加密保存。':'登录 Windows 后自动运行，密码由系统加密保存。'}}</small>
  </form>
  <div v-if="confirmClear" class="overlay" @click.self="confirmClear=false"><div class="dialog"><h2>清除网络配置</h2><p>删除账号密码和每日定时任务</p><footer><button @click="confirmClear=false">取消</button><button class="primary" :disabled="busy" @click="action('clear')">清除</button></footer></div></div>
 </div>
</template>
<style scoped>
.network-panel{display:flex;flex-direction:column;gap:12px}.network-panel .card{margin-bottom:0}.network-status,.network-heading{display:flex;align-items:center;justify-content:space-between;gap:14px}.network-panel h2{margin:0;font-size:19px}.network-status small{display:block;margin-top:6px;color:var(--muted-foreground)}.network-badge{padding:7px 11px;border-radius:8px;background:var(--secondary);white-space:nowrap;color:var(--secondary-foreground)}.network-badge.online{background:var(--accent-soft);color:var(--accent-strong)}.network-switch{display:flex;align-items:center;gap:8px;font-size:16px}.network-switch input{width:16px;height:16px;min-height:0;margin:0}.network-modes{display:flex;flex-wrap:wrap;gap:18px;margin-top:14px;color:var(--foreground)}.network-mode{display:flex;align-items:center;gap:8px}.network-mode input{width:16px;height:16px;min-height:0;margin:0}.network-wired{display:flex;align-items:center;color:var(--muted-foreground);line-height:1.55}.network-modes{display:flex;flex-wrap:wrap;gap:18px;margin-top:14px;color:var(--foreground)}.network-mode{display:flex;align-items:center;gap:8px}.network-mode input{width:16px;height:16px;min-height:0;margin:0}.network-wired{display:flex;align-items:center;color:var(--muted-foreground);line-height:1.55}.network-fields{display:grid;grid-template-columns:1fr 1fr;gap:14px;margin-top:14px}.network-fields label{display:flex;flex-direction:column;gap:7px}.network-fields input{width:100%;margin:0}.network-advanced{margin-top:14px}.network-advanced summary{cursor:pointer;color:var(--muted-foreground)}.network-actions{display:flex;flex-wrap:wrap;gap:8px;margin-top:16px}.network-actions .quiet{margin-left:auto}.network-hint{display:block;margin-top:12px;color:var(--muted-foreground);line-height:1.55}.network-source{color:var(--muted-foreground);padding:0 4px}.network-source a{color:var(--accent-strong)}@media(max-width:850px){.network-heading{align-items:flex-start;flex-direction:column}}@media(max-width:650px){.network-fields{grid-template-columns:1fr}.network-status{align-items:flex-start;flex-direction:column}}
</style>

