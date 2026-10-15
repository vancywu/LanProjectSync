<script setup lang="ts">
import { ref, watch, onMounted, onUnmounted, nextTick, computed } from 'vue';
import { Terminal } from '@xterm/xterm';
import { FitAddon } from '@xterm/addon-fit';
import { WebglAddon } from '@xterm/addon-webgl';
import '@xterm/xterm/css/xterm.css';
import * as api from './api';
import type { State, TerminalSession, TerminalCommand } from './api';

const props=defineProps<{state:State; visible:boolean; project:string}>();
const emit=defineEmits<{notice:[text:string];connect:[]}>();
const host=ref<HTMLDivElement>();
const approved=ref(false), waiting=ref(''), status=ref(''), busy=ref(false);
const sessions=ref<TerminalSession[]>([]), selected=ref(''), attached=ref(false);
const project=ref(''), shell=ref('powershell'), confirmation=ref(''), confirmID=ref('');
const paste=ref('');
let term:Terminal, fit:FitAddon, observer:ResizeObserver, disposed=false, generation=0;
let offset=0, peerID='', permissionTimer:ReturnType<typeof setTimeout>, listTimer:ReturnType<typeof setTimeout>;
let inputQueue:Uint8Array[]=[]; let writing=false; let inputGeneration=0;
const current=computed(()=>sessions.value.find(v=>v.id===selected.value));
const local=computed(()=>props.state.terminal||{supported:false,requests:[],grants:[],sessions:[]});
const connected=computed(()=>!!props.state.peer);
function notice(e:unknown){emit('notice',e instanceof Error?e.message:String(e))}
function bytesToBase64(b:Uint8Array){let s='';for(const c of b)s+=String.fromCharCode(c);return btoa(s)}
function decode(b:string){return Uint8Array.from(atob(b),c=>c.charCodeAt(0))}
async function call(c:TerminalCommand){return api.terminal(c)}
function detach(){generation++;attached.value=false;inputGeneration++;inputQueue=[];status.value=selected.value?'已断开，会话仍由服务器托管':'';term?.options&&(term.options.disableStdin=true)}
async function requestAccess(){
 if(busy.value)return;busy.value=true;const target=peerID;
 try{const r=await call({op:'request'});if(target!==peerID)return;approved.value=r.state==='approved';waiting.value=r.id||'';
  if(approved.value){status.value='终端已授权';await refresh()}else{status.value='等待对方授权';checkPermission()}
 }catch(e){notice(e)}finally{busy.value=false}
}
function checkPermission(){
 clearTimeout(permissionTimer);if(!waiting.value||disposed||!connected.value)return;
 const target=peerID,id=waiting.value;
 permissionTimer=setTimeout(async()=>{try{const r=await call({op:'permission',id});if(target!==peerID)return;
  if(r.state==='approved'){approved.value=true;waiting.value='';status.value='终端已授权';emit('notice','对方已批准终端访问');await refresh()}
  else if(r.state==='waiting'){checkPermission()}else{waiting.value='';status.value=r.state==='rejected'?'对方已拒绝':'授权申请已失效'}
 }catch{if(target===peerID)checkPermission()}},1500)
}
async function refresh(){
 if(!approved.value||!connected.value)return;
 const target=peerID;const r=await call({op:'list'});if(target!==peerID)return;sessions.value=r.sessions||[];
 if(selected.value&&!sessions.value.some(s=>s.id===selected.value)){detach();selected.value=''}
}
function scheduleList(){clearTimeout(listTimer);if(disposed)return;listTimer=setTimeout(async()=>{if(approved.value&&connected.value){try{await refresh()}catch{/* Poll reports active connection errors */}}scheduleList()},5000)}
function size(){return {cols:Math.max(20,Math.min(300,term?.cols||100)),rows:Math.max(5,Math.min(120,term?.rows||30))}}
async function create(){
 if(busy.value)return;busy.value=true;const target=peerID;
 try{const r=await call({op:'create',project:project.value,shell:shell.value,...size()});if(target!==peerID)return;await refresh();if(r.id)await attach(r.id)}catch(e){notice(e)}finally{busy.value=false}
}
async function attach(id:string){
 detach();selected.value=id;offset=0;await nextTick();fitNow();term.reset();const token=++generation;attached.value=true;term.options.disableStdin=false;status.value='已连接';term.focus();
 void poll(token,id,true);
}
async function poll(token:number,id:string,snapshot:boolean){
 while(!disposed&&token===generation&&attached.value){
  try{
   const r=await call({op:'poll',id,offset,snapshot});if(token!==generation||disposed)return;
   snapshot=false;
   if(r.reset){term.resize(r.cols||100,r.rows||30);term.reset()}
   if(r.data)await new Promise<void>(resolve=>term.write(decode(r.data!),resolve));
   if(token!==generation||disposed)return;offset=r.offset;
   if(r.reset){fitNow();void resizeRemote()}
   if(r.state!=='running'){detach();status.value=`会话已结束 · 退出码 ${r.exit}`;await refresh();return}
  }catch(e){if(token!==generation||disposed)return;detach();status.value='连接中断，服务器会话保留';notice(e);return}
 }
}
function queueInput(b:Uint8Array){
 if(!attached.value)return;
 if(inputQueue.reduce((n,v)=>n+v.length,0)+b.length>256*1024){emit('notice','输入过多，请分批粘贴');return}
 for(let i=0;i<b.length;i+=8192)inputQueue.push(b.slice(i,i+8192));void flushInput();
}
async function flushInput(){
 if(writing)return;writing=true;const token=inputGeneration,id=selected.value;
 try{while(inputQueue.length&&attached.value&&token===inputGeneration){const bytes=inputQueue.shift()!;await call({op:'input',id,data:bytesToBase64(bytes)})}}
 catch(e){if(token===inputGeneration){inputQueue=[];detach();status.value='输入未确认，请重连后检查终端';notice(e)}}
 finally{writing=false;if(inputQueue.length&&attached.value)void flushInput()}
}
let resizeBusy=false,resizeAgain=false;
async function resizeRemote(){
 if(!attached.value||!props.visible)return;
 if(resizeBusy){resizeAgain=true;return}resizeBusy=true;const token=generation,id=selected.value;
 try{await call({op:'resize',id,...size()})}catch(e){if(token===generation)notice(e)}finally{resizeBusy=false;if(resizeAgain){resizeAgain=false;void resizeRemote()}}
}
function fitNow(){
 if(!props.visible||!host.value?.clientWidth||!host.value?.clientHeight)return;
 const dims=fit?.proposeDimensions();
 if(dims)term.resize(Math.max(20,Math.min(300,dims.cols)),Math.max(5,Math.min(120,dims.rows)));
}
async function copySelection(){
 const text=term.getSelection();if(!text)return;
 try{await api.writeLocalClipboard(text)}catch(e){notice(e)}finally{term.focus()}
}
async function pasteClipboard(){
 if(!attached.value)return;
 const token=generation;
 try{const text=await api.readLocalClipboard();if(!disposed&&token===generation&&attached.value){term.paste(text);term.focus()}}catch(e){notice(e)}
}
async function localAction(op:string,id:string){try{await call({op,id});emit('notice',op==='approve'?'已允许终端访问':op==='reject'?'已拒绝终端访问':'操作完成')}catch(e){notice(e)}}
async function confirm(){
 const op=confirmation.value,id=confirmID.value;confirmation.value='';
 if(op==='end'){try{await call({op,id});if(selected.value===id){detach();selected.value=''}await refresh()}catch(e){notice(e)}}
 else await localAction(op,id);
}
function confirmPaste(){const value=paste.value;paste.value='';queueInput(new TextEncoder().encode(value));term.focus()}
watch(()=>props.project,v=>{if(v)project.value=v});
watch(()=>props.state.peer?.id||'',async id=>{
 if(id===peerID)return;peerID=id;detach();selected.value='';sessions.value=[];approved.value=false;waiting.value='';clearTimeout(permissionTimer);status.value='';
 if(id){try{const r=await call({op:'permission'});if(peerID!==id)return;approved.value=r.state==='approved';if(approved.value)await refresh()}catch{/* Older versions display an actionable error when requested */}}
});
watch(()=>props.visible,async v=>{if(v){await nextTick();fitNow();void resizeRemote();if(approved.value)refresh().catch(notice)}});
onMounted(()=>{
 term=new Terminal({fontFamily:'Cascadia Mono, Consolas, monospace',fontSize:14,scrollback:5000,cursorBlink:true,disableStdin:true,allowProposedApi:false,theme:{background:'#102326',foreground:'#e0edeb',cursor:'#65d8c2',selectionBackground:'#35635f'}});
 fit=new FitAddon();term.loadAddon(fit);term.open(host.value!);
 try{const webgl=new WebglAddon();webgl.onContextLoss(()=>webgl.dispose());term.loadAddon(webgl)}catch{/* Canvas renderer remains available */}
 term.parser.registerOscHandler(52,()=>true);
 term.attachCustomKeyEventHandler(event=>{
  if(!event.ctrlKey||!event.shiftKey||event.altKey||event.metaKey||!['KeyC','KeyV'].includes(event.code))return true;
  event.preventDefault();event.stopPropagation();
  if(event.type==='keydown'&&!event.repeat){if(event.code==='KeyC')void copySelection();else void pasteClipboard()}
  return false;
 });
 term.onData(data=>{if(data.length>1&&/[\r\n]/.test(data)&&!data.startsWith('\x1b[200~')){paste.value=data;return}queueInput(new TextEncoder().encode(data))});
 term.onBinary(data=>queueInput(Uint8Array.from(data,c=>c.charCodeAt(0))));
 term.onResize(()=>void resizeRemote());
 observer=new ResizeObserver(()=>{fitNow()});observer.observe(host.value!);scheduleList();
 void document.fonts.ready.then(()=>{if(!disposed)fitNow()});
 project.value=props.project;
 if(props.state.peer){peerID=props.state.peer.id;call({op:'permission'}).then(async r=>{approved.value=r.state==='approved';if(approved.value)await refresh()}).catch(()=>{})}
});
onUnmounted(()=>{disposed=true;detach();clearTimeout(permissionTimer);clearTimeout(listTimer);observer?.disconnect();term?.dispose()});
</script>

<template>
 <div class="terminal-panel">
  <div class="card terminal-controls">
   <div class="card-head"><div><h2>{{state.peer?.name || '远程终端'}}</h2><small>{{status || (connected ? '选择项目并打开终端' : '先连接设备')}}</small></div><button v-if="!connected" @click="emit('connect')">连接设备</button><button v-if="connected&&!approved" :disabled="busy||!!waiting" class="primary" @click="requestAccess">{{waiting?'等待授权':'申请终端访问'}}</button></div>
   <div v-if="approved&&connected" class="terminal-tools">
    <select v-model="project" aria-label="终端项目"><option value="">用户主目录</option><option v-for="p in state.peer?.projects||[]" :key="p.id" :value="p.id">{{p.name}}</option></select>
    <select v-model="shell" aria-label="终端类型"><option value="powershell">PowerShell</option><option value="cmd">CMD</option></select>
    <button class="primary" :disabled="busy" @click="create">新建终端</button>
   </div>
   <div v-if="sessions.length" class="terminal-tabs" role="tablist">
    <button v-for="t in sessions" :key="t.id" :class="{selected:t.id===selected}" role="tab" :aria-selected="t.id===selected" @click="attach(t.id)">{{t.name}}<small>{{t.state==='running'?'运行中':'已结束'}}</small></button>
   </div>
  </div>
  <div class="terminal-shell">
   <div class="terminal-toolbar"><span>{{current?.name || '终端'}} <small v-if="attached">已连接</small></span><div v-if="selected"><button title="复制选中文字 · Ctrl + Shift + C" @click="copySelection">复制</button><button title="粘贴本机剪贴板 · Ctrl + Shift + V" :disabled="!attached" @click="pasteClipboard">粘贴</button><button v-if="attached" @click="detach">断开</button><button v-else :disabled="!connected" @click="attach(selected)">重新连接</button><button @click="confirmation='end';confirmID=selected">结束会话</button></div></div>
   <div class="terminal-viewport" :class="{inactive:!selected}"><div ref="host" class="terminal-host"></div></div>
   <div v-if="!selected" class="terminal-empty">{{approved?'新建终端或恢复已有会话':'授权后可操作对端终端'}}</div>
  </div>
  <details v-if="local.requests.length||local.grants.length||local.sessions.length" class="card terminal-management" :open="local.requests.length>0">
   <summary>本机终端访问 <span v-if="local.requests.length">{{local.requests.length}} 个待审批</span></summary>
   <div v-for="r in local.requests" :key="r.id" class="terminal-access-row"><div><b>{{r.name}}</b><small>申请以你的 Windows 用户身份执行命令</small></div><button @click="localAction('reject',r.id)">拒绝</button><button class="primary" @click="confirmation='approve';confirmID=r.id">允许</button></div>
   <div v-for="g in local.grants" :key="g.id" class="terminal-access-row"><div><b>{{g.name}}</b><small>已授权</small></div><button @click="confirmation='revoke';confirmID=g.id">撤销授权</button></div>
   <div v-for="t in local.sessions" :key="t.id" class="terminal-access-row"><div><b>{{t.name}}</b><small>{{t.state==='running'?'本机托管中':'已结束'}}</small></div><button @click="confirmation='end-local';confirmID=t.id">结束会话</button></div>
  </details>
  <div v-if="confirmation||paste" class="overlay" @click.self="confirmation='';paste=''">
   <div class="dialog terminal-confirm" role="dialog" aria-modal="true">
    <h2>{{paste?'粘贴多行命令':confirmation==='approve'?'允许终端访问':confirmation==='revoke'?'撤销终端授权':'结束终端会话'}}</h2>
    <p>{{paste?'粘贴后可能立即执行命令':confirmation==='approve'?'对方可使用你的 Windows 账户操作终端，授权将被记住':confirmation==='revoke'?'将同时结束该设备的所有终端会话':'会停止该会话中的训练和子进程'}}</p>
    <footer><button @click="confirmation='';paste=''">取消</button><button class="primary" @click="paste ? confirmPaste() : confirm()">{{paste?'粘贴':confirmation==='approve'?'允许':'确认'}}</button></footer>
   </div>
  </div>
 </div>
</template>

<style scoped>
.terminal-panel{display:flex;flex-direction:column;gap:16px;min-width:0}
.terminal-controls{margin-bottom:0}.terminal-controls h2{margin:0 0 6px}.terminal-controls small{color:var(--muted,#647879)}
.terminal-tools{display:grid;grid-template-columns:minmax(160px,1fr) 160px auto;gap:12px;margin-top:18px;align-items:center}.terminal-tools select{margin:0;width:100%}
.terminal-tabs{display:flex;gap:8px;overflow-x:auto;padding-top:16px}.terminal-tabs button{white-space:nowrap;display:flex;gap:10px;align-items:center}.terminal-tabs button.selected{background:#d8eeea;color:#087e70}
.terminal-shell{position:relative;min-width:0;background:#102326;border:1px solid #294446;border-radius:16px;overflow:hidden}.terminal-toolbar{display:flex;justify-content:space-between;align-items:center;padding:10px 16px;color:#e0edeb;border-bottom:1px solid #294446}.terminal-toolbar small{color:#65d8c2;margin-left:12px}.terminal-toolbar>div{display:flex;gap:8px}.terminal-toolbar button{background:#244447;color:#d9eeea;min-height:32px;padding:6px 12px}
.terminal-viewport{box-sizing:border-box;height:clamp(300px,55vh,720px);padding:12px 10px 10px 16px;min-width:0}.terminal-host{height:100%;min-width:0;overflow:hidden}.terminal-viewport.inactive{visibility:hidden}.terminal-empty{position:absolute;inset:52px 0 0;display:grid;place-items:center;color:#96b3b0;pointer-events:none}.terminal-viewport :deep(.xterm){height:100%}.terminal-viewport :deep(.xterm-viewport){border-radius:0}
.terminal-management{margin-bottom:0}.terminal-management summary{cursor:pointer;font-weight:600}.terminal-management summary span{color:#087e70;margin-left:12px}.terminal-access-row{display:flex;gap:12px;align-items:center;padding:16px 0;border-top:1px solid #e1eae8;margin-top:12px}.terminal-access-row>div{flex:1;min-width:0}.terminal-access-row small{display:block;color:#647879;margin-top:6px}.terminal-confirm{max-width:480px}.terminal-confirm p{line-height:1.7;color:#647879}
@media(max-width:700px){.terminal-tools{grid-template-columns:1fr 130px}.terminal-tools button{grid-column:1/-1}.terminal-toolbar{gap:10px;flex-wrap:wrap}.terminal-viewport{height:45vh}}
</style>
