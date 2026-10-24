<script setup lang="ts">
import {reactive,ref,watch,computed} from 'vue';
import * as api from './api';
import type {State,NetworkProfile} from './api';
const props=defineProps<{state:State}>();const emit=defineEmits<{notice:[text:string]}>();
const form=reactive<NetworkProfile>({enabled:false,ssid:'HNPI-STU',url:'http://192.168.0.123',username:'',service:'',user_selector:'',password_selector:'',submit_selector:''});
const password=ref(''),busy=ref(false),dirty=ref(false),confirmClear=ref(false);
const current=computed(()=>props.state.network_auth);
watch(current,v=>{if(v&&!dirty.value){for(const key of Object.keys(form) as (keyof NetworkProfile)[])Object.assign(form,{[key]:v[key]});}},{immediate:true});
async function action(op:string){
 if(busy.value)return;busy.value=true;
 try{
  if((op==='check'||op==='open')&&dirty.value){emit('notice','请先保存网络设置');return}
  await api.action({action:'network',campus:{op,profile:{...form},password:password.value}});
  if(op==='save'){password.value='';dirty.value=false;emit('notice',form.enabled?'已保存，每天 06:05 自动检查并认证':'网络设置已保存')}
  if(op==='clear'){dirty.value=false;password.value='';confirmClear.value=false;emit('notice','网络配置和定时任务已清除')}
  if(op==='check'||op==='open')emit('notice',op==='open'?'正在打开认证页':'正在检查网络');
 }catch(e){emit('notice',e instanceof Error?e.message:String(e))}finally{busy.value=false}
}
</script>
<template>
 <div class="network-panel">
  <div class="card network-status"><div><h2>{{current?.result.message||'网络状态'}}</h2><small>{{current?.result.checked?new Date(current.result.checked*1000).toLocaleString():'检查联网状态，需要时自动登录校园网'}}</small></div><span :class="['network-badge',{online:current?.result.state==='online'}]">{{current?.enabled?'每天 06:05':'手动认证'}}</span></div>
  <form class="card" @submit.prevent="action('save')" @input="dirty=true">
   <div class="network-heading"><h2>认证设置</h2><label class="network-switch"><input type="checkbox" v-model="form.enabled" :disabled="busy">每天 06:05 自动检查并认证</label></div>
   <div class="network-fields">
    <label>Wi-Fi 名称<input v-model="form.ssid" maxlength="32" placeholder="有线网络可留空" :disabled="busy"></label>
    <label>认证地址<input v-model="form.url" type="url" required placeholder="http://192.168.0.123" :disabled="busy"></label>
    <label>校园账号<input v-model="form.username" autocomplete="username" :disabled="busy"></label>
    <label>密码<input v-model="password" type="password" autocomplete="new-password" :placeholder="current?.has_password?'已保存，留空保留原密码':'输入校园网密码'" :disabled="busy"></label>
   </div>
   <details class="network-advanced"><summary>高级设置</summary><div class="network-fields">
    <label>服务选项<input v-model="form.service" placeholder="运营商或服务名称，可留空"></label>
    <label>账号选择器<input v-model="form.user_selector" placeholder="自动识别"></label>
    <label>密码选择器<input v-model="form.password_selector" placeholder="自动识别"></label>
    <label>登录按钮选择器<input v-model="form.submit_selector" placeholder="自动识别"></label>
   </div></details>
   <div class="network-actions"><button class="primary" :disabled="busy" type="submit">{{busy?'处理中…':'保存设置'}}</button><button type="button" :disabled="busy" @click="action('check')">检查并认证</button><button type="button" :disabled="busy" @click="action('open')">打开认证页</button><button type="button" class="quiet" :disabled="busy" @click="confirmClear=true">清除配置</button></div>
   <small class="network-hint">定时任务在当前 Windows 用户登录后执行，退出软件后仍有效；密码由 Windows 加密保存</small>
  </form>
  <small class="network-source">认证脚本来自 <a href="https://github.com/Ye9137/CampusConnect" target="_blank" rel="noreferrer">CampusConnect</a> · Ye9137 · MIT</small>
  <div v-if="confirmClear" class="overlay" @click.self="confirmClear=false"><div class="dialog"><h2>清除网络配置</h2><p>删除账号密码和每日定时任务</p><footer><button @click="confirmClear=false">取消</button><button class="primary" :disabled="busy" @click="action('clear')">清除</button></footer></div></div>
 </div>
</template>
<style scoped>
.network-panel{display:flex;flex-direction:column;gap:16px}.network-panel .card{margin-bottom:0}.network-status,.network-heading{display:flex;align-items:center;justify-content:space-between;gap:16px}.network-panel h2{margin:0;font-size: 19px}.network-status small{display:block;margin-top:8px;color:var(--muted)}.network-badge{padding:8px 12px;border-radius:8px;background:var(--muted);white-space:nowrap;color:var(--accent-strong)}.network-badge.online{background:var(--accent-soft)}.network-switch{display:flex;align-items:center;gap:8px;font-size: 15.5px}.network-switch input{width:16px;height:16px;min-height:0;margin:0}.network-fields{display:grid;grid-template-columns:1fr 1fr;gap:18px;margin-top:24px}.network-fields label{display:flex;flex-direction:column;gap:8px}.network-fields input{width:100%;margin:0}.network-advanced{margin-top:24px}.network-advanced summary{cursor:pointer;color:var(--muted)}.network-actions{display:flex;flex-wrap:wrap;gap:10px;margin-top:24px}.network-actions .quiet{margin-left:auto}.network-hint{display:block;margin-top:18px;color:var(--muted);line-height:1.6}.network-source{color:var(--muted);padding:0 4px}.network-source a{color:var(--accent-strong)}@media(max-width:850px){.network-heading{align-items:flex-start;flex-direction:column}}@media(max-width:650px){.network-fields{grid-template-columns:1fr}.network-status{align-items:flex-start;flex-direction:column}}
</style>

