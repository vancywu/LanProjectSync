import argparse
from concurrent.futures import ThreadPoolExecutor
import json
import logging
from logging.handlers import RotatingFileHandler
import os
from pathlib import Path
import queue
import secrets
import socket
import threading
import time
import tkinter as tk
from tkinter import filedialog, messagebox
import uuid
from .core import (SyncError, atomic_json, scan, scan_file, scan_directory, scan_selected_file,
                   scan_selected_directory, build_plan, restore, ManifestCache)
from .project_choices import project_path_duplicate
from .network import (Service, Client, transfer, PORT, TERMINAL, HEARTBEAT_INTERVAL, CONNECTION_TTL,
                      DEFAULT_PARALLEL_FILES, merge_rules)

STATES = {'waiting':'待审批','checking':'审批校验中','approved':'已批准','transferring':'传输中','applying':'应用中',
          'complete':'已完成','failed':'失败','rejected':'已拒绝','cancelled':'已取消','expired':'已过期'}

def human(size):
    for unit in ('B','KB','MB','GB','TB'):
        if size < 1024: return f'{size:.1f} {unit}'
        size /= 1024
    return f'{size:.1f} PB'

def default_config(args):
    return {'id':uuid.uuid4().hex,'name':args.name or socket.gethostname(),
            'code':secrets.token_hex(12),'port':args.port or PORT,'parallel_files':DEFAULT_PARALLEL_FILES,
            'projects':{},'peers':[]}

def migrate_config(config):
    # Previous releases persisted the old default (4) even when the user never
    # changed the setting. Promote that implicit default once; keep marked choices.
    if config.get('parallel_files') == 4 and config.get('parallel_files_custom') is not True:
        config['parallel_files'] = DEFAULT_PARALLEL_FILES
    return config

def approved_transfer_plan(plan, copy_paths, skip_paths=None):
    """Restrict copy actions to the paths accepted by the receiver."""
    if copy_paths is None and not skip_paths:
        return plan
    allowed = set(copy_paths) if copy_paths is not None else None
    skipped = set(skip_paths or ())
    filtered = dict(plan)
    filtered['actions'] = [action for action in plan['actions']
                           if action['op'] != 'copy' or
                           ((allowed is None or action['path'] in allowed) and action['path'] not in skipped)]
    return filtered

class Controller:
    """Sync orchestration shared with the active desktop shell."""
    def __init__(self, root, data, args):
        self.root, self.data, self.args = root, Path(data), args
        self.data.mkdir(parents=True, exist_ok=True)
        self.scan_cache = ManifestCache(self.data / 'scan-cache.sqlite3')
        self.config_path = self.data / 'settings.json'
        self.config = default_config(args)
        if self.config_path.exists(): self.config.update(json.loads(self.config_path.read_text('utf-8')))
        migrate_config(self.config)
        if args.port: self.config['port'] = args.port
        if args.name: self.config['name'] = args.name
        self.save()
        self.events = queue.Queue(); self.service = None; self.client = None; self.peer_info = None
        self.connection_session=None; self.connection_target=None; self.connection_last_seen=0
        self.connection_ping_running=False; self.connection_ping_failures=0
        self.busy = False; self.cancel_event = threading.Event(); self.active_job = None
        self._progress_mode = 'determinate'; self.remote_apply_jobs = {}; self.remote_scan_jobs = {}; self.remote_stage_jobs = {}; self.progress_relay=None
        self.local_manifest = self.remote_manifest = None; self.scanned_pair = None; self.scan_exclusions = []
        self.local_ids = []; self.remote_ids = []
        self.setup_logger()
        root.title('邻同步 · LanProjectSync'); root.protocol('WM_DELETE_WINDOW', self.close)
        self.style(); self.layout(); self.refresh_projects(); self.start_service()
        root.after(100, self.pump); root.after(2000, self.periodic)
        root.after(800, self.recovery_notice)

    def save(self): atomic_json(self.config_path, self.config)

    def setup_logger(self):
        self.logfile=self.data/'activity.log'
        self.logger=logging.getLogger('lansync.'+self.config['id']); self.logger.setLevel(logging.INFO)
        self.logger.propagate=False
        for handler in list(self.logger.handlers):
            self.logger.removeHandler(handler); handler.close()
        handler=RotatingFileHandler(self.logfile,maxBytes=5*1024*1024,backupCount=2,encoding='utf-8')
        handler.setFormatter(logging.Formatter('%(asctime)s %(message)s')); self.logger.addHandler(handler)

    def close_logger(self):
        for handler in list(self.logger.handlers):
            self.logger.removeHandler(handler); handler.flush(); handler.close()

    def disconnect_active_connection(self,notify_peer=True):
        client=self.client; session=self.connection_session
        if hasattr(self,'disconnected_sessions') and self.connection_target:
            address=f'{self.connection_target[0]}:{self.connection_target[1]}'
            self.disconnected_sessions[address]=session
            self.pending_reverse_peer=None
        if client and session and notify_peer:
            identity={'id':self.config['id'],'name':self.config['name'],
                      'port':self.service.port if self.service else self.config['port'],
                      'announce':False,'session':session,'connected':False}
            threading.Thread(target=lambda: self._send_disconnect(client,identity),daemon=True).start()
        self.connection_session=None; self.connection_target=None; self.connection_last_seen=0
        self.connection_ping_running=False; self.connection_ping_failures=0

    @staticmethod
    def _send_disconnect(client,identity):
        try: client.info(identity)
        except Exception: pass

    def style(self): raise NotImplementedError

    def layout(self): raise NotImplementedError







    def start_service(self):
        try:
            self.service = Service(self.data,self.config,lambda kind,value:self.events.put(('network',kind,value)),
                                   discovery=not self.args.no_discovery,scan_cache=self.scan_cache)
            self.service_text.set(f'{self.config["name"]} · 监听中 :{self.service.port}')
            try: ips = sorted(set(socket.gethostbyname_ex(socket.gethostname())[2]))
            except OSError: ips = []
            self.network_label.set('本机地址：' + ' / '.join(f'{x}:{self.service.port}' for x in ips if not x.startswith('127.')))
            self.log('监听已启动，加密传输就绪')
        except Exception as e:
            self.service_text.set('监听启动失败'); self.service = None
            messagebox.showerror('启动失败',f'{e}\n请检查端口是否被占用')

    def log(self, text):
        self.logger.info(text); self.logbox.configure(state='normal')
        self.logbox.insert('end',time.strftime('%H:%M:%S  ') + text + '\n'); self.logbox.see('end'); self.logbox.configure(state='disabled')

    def work(self, label, fn, callback=None):
        if self.busy: self.status.set('当前任务尚未结束，请稍候'); return False
        self.busy = True; self.status.set(label); self.cancel_event.clear()
        def run():
            try:
                if self.client and self.service and label in ('正在检查项目文件…','正在读取文件信息…','正在扫描文件夹…','正在申请对端批准…'):
                    from .progress import ProgressRelay
                    with ProgressRelay(self.client,self.service,lambda p:self.events.put(('peer-stage',p))) as relay:
                        self.progress_relay=relay
                        relay.publish('request' if '申请' in label else 'walk')
                        try: result=fn()
                        finally: self.progress_relay=None
                else: result=fn()
                self.events.put(('done',callback,result,label))
            except Exception as e: self.events.put(('error',str(e),label))
        threading.Thread(target=run,daemon=True).start(); return True

    def update_progress(self, phase, done=0, total=0, path='', speed=0):
        if not hasattr(self, 'progress'):
            return
        if phase in ('walk', 'peer-wait', 'request', 'approval', 'apply-wait') or (phase=='verify' and not total) or (phase=='backup' and not total):
            if self._progress_mode != 'indeterminate':
                self.progress.stop(); self.progress.configure(mode='indeterminate'); self.progress.start(12)
                self._progress_mode = 'indeterminate'
            if phase == 'walk':
                self.progress_text.set(f'正在扫描目录 · 已检查 {done} 项' + (f' · {path}' if path else ''))
            elif phase == 'peer-wait':
                self.progress_text.set('本机扫描完成 · 正在获取对端清单')
            elif phase == 'request':
                self.progress_text.set('正在提交同步申请')
            elif phase=='approval': self.progress_text.set('等待对端批准')
            elif phase=='verify': self.progress_text.set('正在校验文件')
            elif phase=='backup': self.progress_text.set('正在准备备份')
            else:
                self.progress_text.set('正在等待对端应用文件')
            return
        if self._progress_mode != 'determinate':
            self.progress.stop(); self.progress.configure(mode='determinate'); self._progress_mode = 'determinate'
        self.progress.configure(value=100 * done / max(1, total))
        if phase == 'files':
            self.progress_text.set(f'正在检查文件 {done}/{total}' + (f' · {path}' if path else ''))
        elif phase == 'verify':
            self.progress_text.set(f'正在校验文件 {done}/{total}' + (f' · {path}' if path else ''))
        elif phase == 'backup':
            self.progress_text.set(f'正在备份旧文件 {done}/{total}' + (f' · {path}' if path else ''))
        elif phase == 'apply':
            self.progress_text.set(f'正在应用文件 {done}/{total}' + (f' · {path}' if path else ''))
            self.status.set('正在应用变更')
        elif phase == 'complete':
            self.progress.configure(value=100)
            self.progress_text.set('差异检查完成')
        elif phase == 'transfer':
            self.progress_text.set(f'{human(done)} / {human(total)}   ·   {human(speed)}/s   ·   {path}')
        else:
            self.progress_text.set(f'正在检查 {done}/{total}' + (f' · {path}' if path else ''))

    def update_peer_apply_progress(self, progress):
        box = getattr(self, 'progress_box', None)
        if box and not box.winfo_manager():
            box.grid(row=1,column=0,sticky='ew',padx=30,pady=(0,16))
        self.update_progress(progress.get('phase', 'apply'), progress.get('done', 0),
                             progress.get('total', 0), progress.get('path', ''))

    def pump(self):
        try:
            started=time.monotonic()
            for _ in range(200):
                if time.monotonic()-started > .015: break
                event = self.events.get_nowait(); kind = event[0]
                if kind == 'done':
                    self.busy = False; self.status.set('操作完成')
                    if event[1]: event[1](event[2])
                elif kind == 'error':
                    self.busy = False; self.progress.stop(); self.progress.configure(mode='determinate',value=0)
                    self._progress_mode = 'determinate'; self.active_job = None
                    self.status.set(event[1]); self.log(event[2] + '：' + event[1]); messagebox.showerror('操作未完成',event[1])
                elif kind == 'peer-stage':
                    p=event[1]
                    self.update_progress(p['phase'],p.get('done',0),p.get('total',0),p.get('path',''),p.get('speed',0))
                elif kind == 'scan-progress':
                    if self.progress_relay: self.progress_relay.publish(event[1],event[2],event[3],event[4])
                    self.update_progress(event[1], event[2], event[3], event[4])
                elif kind == 'progress':
                    done,total,path,speed = event[1:5]
                    phase=event[5] if len(event)>5 else 'transfer'
                    if self.progress_relay: self.progress_relay.publish(phase,done,total,path,speed)
                    self.update_progress(phase,done,total,path,speed)
                elif kind == 'status': self.status.set(event[1])
                elif kind == 'network':
                    action,value = event[1:]
                    if action == 'peer-progress':
                        key=value['task_id']
                        if value['phase']=='idle': self.remote_stage_jobs.pop(key,None)
                        else: self.remote_stage_jobs[key]=value
                        if not self.busy and value['phase']!='idle':
                            box=getattr(self,'progress_box',None)
                            if box: box.grid(row=1,column=0,sticky='ew',padx=30,pady=(0,16))
                            self.update_progress(value['phase'],value['done'],value['total'],value.get('path',''),value.get('speed',0))
                    elif action == 'incoming':
                        self.refresh_requests(); self.root.bell(); self.tabs.tab(self.requests,pending=1); self.log('收到新的同步申请')
                    elif action == 'update':
                        self.refresh_requests(); self.refresh_backups()
                        if self.service and value in self.service.jobs:
                            j = self.service.jobs[value]; self.log(f'{STATES.get(j["state"])} · {j["message"]}')
                            if j['state'] in TERMINAL and value in self.remote_apply_jobs:
                                self.remote_apply_jobs.pop(value, None)
                                if not self.remote_apply_jobs and not self.busy and not self.active_job:
                                    box = getattr(self, 'progress_box', None)
                                    if box and box.winfo_manager(): box.grid_remove()
                    elif action == 'apply-progress':
                        self.remote_apply_jobs[value['job_id']] = value
                        self.update_peer_apply_progress(value)
                        if hasattr(self, 'update_work_state'): self.update_work_state()
                    elif action == 'scan-progress':
                        if value['phase']=='complete': self.remote_scan_jobs.pop(value['scan_id'],None)
                        else: self.remote_scan_jobs[value['scan_id']]=value
                        if not self.busy and value['phase']!='complete':
                            box=getattr(self,'progress_box',None)
                            if box and not box.winfo_manager(): box.grid(row=1,column=0,sticky='ew',padx=30,pady=(0,16))
                            self.update_progress(value['phase'],value['done'],value['total'],value.get('path',''))
                        elif not self.remote_scan_jobs and not self.remote_apply_jobs and not self.busy and not self.active_job:
                            box=getattr(self,'progress_box',None)
                            if box and box.winfo_manager(): box.grid_remove()
                        if hasattr(self, 'update_work_state'): self.update_work_state()
                    elif action == 'device': self.refresh_devices()
                    elif action == 'peer-connected':
                        handler=getattr(self,'peer_connected',None)
                        if handler: handler(value)
                        else: self.status.set(f'{value.get("name","另一台设备")} 已连接到本机')
                    elif action == 'reverse-connected':
                        handler=getattr(self,'reverse_connected',None)
                        if handler: handler(*value)
                    elif action == 'peer-disconnected':
                        handler=getattr(self,'peer_disconnected',None)
                        if handler: handler(value)
                    elif action == 'progress': self.status.set(value)
                    elif action == 'log': self.log(value)
                elif kind == 'peer-heartbeat':
                    handler=getattr(self,'peer_heartbeat_result',None)
                    if handler: handler(*event[1:])
                elif kind == 'reset-complete':
                    self.finish_data_reset(event[1])
                elif kind == 'reset-error':
                    self.finish_data_reset(None,event[1])
        except queue.Empty: pass
        except Exception as e: self.logger.exception('界面事件处理失败'); self.status.set(str(e))
        self.remote_stage_jobs={k:v for k,v in self.remote_stage_jobs.items() if time.monotonic()-v['seen']<20}
        self.root.after(100,self.pump)

    def periodic(self):
        self.refresh_requests(); self.refresh_devices(); self.root.after(3000,self.periodic)


    def refresh_projects(self):
        selected = self.local_choice.current()
        self.local_ids = list(self.config['projects'])
        self.local_choice.configure(values=[self.config['projects'][x]['name'] for x in self.local_ids])
        if self.local_ids: self.local_choice.current(max(0,min(selected,len(self.local_ids)-1)))
        else: self.local_choice.set('')
        self.invalidate()



    def invalidate(self, event=None):
        self.local_manifest = self.remote_manifest = None; self.scanned_pair = None
        self.files.delete(*self.files.get_children()); self.progress_text.set('项目选择已变化，请扫描两端差异')

    def add_project(self):
        if self.busy: return
        path = filedialog.askdirectory(title='选择本地项目根目录')
        if not path: return
        candidate = Path(path).resolve()
        if candidate == candidate.parent or candidate == Path.home() or candidate == Path(os.environ.get('WINDIR','C:/Windows')) or self.data.resolve().is_relative_to(candidate) or candidate.is_relative_to(self.data.resolve()):
            messagebox.showerror('不能登记','请选择有效的项目文件夹'); return
        if project_path_duplicate(candidate,self.config['projects'].values()):
            messagebox.showinfo('项目已添加','这个文件夹已经添加为项目'); return
        for p in self.config['projects'].values():
            existing = Path(p['path']).resolve()
            if candidate.is_relative_to(existing) or existing.is_relative_to(candidate):
                messagebox.showerror('目录重叠','项目文件夹不能互相包含'); return
        name = self.ask_project_name(candidate.name)
        if not name or not name.strip(): return
        self.config['projects'][uuid.uuid4().hex] = {'name':name.strip(),'path':str(candidate),'excludes':[]}
        self.save(); self.refresh_projects(); self.log('登记项目：' + name.strip())



    def connect(self):
        address = self.address.get().strip()
        try:
            host,sep,port = address.partition(':'); port = int(port) if sep else PORT
            if not host or not 1 <= port <= 65535: raise ValueError()
        except ValueError: messagebox.showerror('地址无效','请输入 IP 地址或主机名'); return
        client = Client(host,port,self.config['code'])
        session=uuid.uuid4().hex
        def connected(info):
            if info['id'] == self.config['id']:
                messagebox.showinfo('这是本机','请选择另一台设备'); return
            self.client = client; self.peer_info = info
            self.connection_session=session; self.connection_target=(host,port)
            self.connection_last_seen=time.monotonic(); self.connection_last_ping=time.monotonic(); self.connection_ping_failures=0
            self.peer_text.set(f'已连接 · {info["name"]}'); self.remote_ids = [p['id'] for p in info['projects']]
            self.remote_choice.configure(values=[p['name'] for p in info['projects']])
            if self.remote_ids: self.remote_choice.current(0)
            else: self.remote_choice.set(''); messagebox.showinfo('对端无项目','请先在对端添加项目');
            self.config['peers'] = list(dict.fromkeys([f'{host}:{port}']+self.config.get('peers',[])))[:12]; self.save(); self.invalidate()
            remember=getattr(self,'remember_connected_peer',None)
            if remember: remember(f'{host}:{port}',info)
            self.status.set(f'已连接 {info["name"]}'); self.log(f'连接设备：{info["name"]} ({host}:{port})')
        identity={'id':self.config['id'],'name':self.config['name'],
                  'port':self.service.port if self.service else self.config['port'],
                  'announce':True,'session':session,'connected':True}
        self.work('正在验证对端身份…',lambda:client.info(identity),connected)

    def compare(self):
        try: pid,p = self.local(); rid = self.remote()
        except SyncError as e: messagebox.showinfo('扫描差异',str(e)); return
        client = self.client
        remote_project=next(x for x in self.peer_info['projects'] if x['id']==rid)
        try: rules=merge_rules(p.get('excludes',[]),remote_project.get('excludes',[]))
        except SyncError as e: messagebox.showerror('排除规则',str(e)); return
        def scanned(value):
            self.local_manifest,self.remote_manifest = value; self.scanned_pair = (pid,rid,client); self.scan_exclusions=rules
            for side, manifest in zip(('本机','对端'),value):
                for name in getattr(manifest,'skipped_names',[]):
                    self.log(f'{side}已跳过 Windows 保留名称：{name}')
            self.render_files(); self.progress_text.set(f'本机 {len(value[0])} 项 · 对端 {len(value[1])} 项')
        def scan_pair():
            workers=self.config.get('parallel_files',DEFAULT_PARALLEL_FILES)
            self.events.put(('scan-progress','walk',0,0,''))
            def local_progress(phase,done,total,path):
                self.events.put(('scan-progress',phase,done,total,path))
            with ThreadPoolExecutor(max_workers=2,thread_name_prefix='lps-compare') as pool:
                local=pool.submit(scan,p['path'],rules,self.cancel_event,workers,self.scan_cache,local_progress)
                remote=pool.submit(client.manifest,rid,rules)
                local_result=local.result()
                if not remote.done(): self.events.put(('scan-progress','peer-wait',0,0,''))
                remote_result=remote.result()
                self.events.put(('scan-progress','complete',1,1,''))
                return local_result,remote_result
        self.work('正在检查项目文件…',scan_pair,scanned)

    def send_single_file(self):
        if self.busy: return
        if not self.client or not self.peer_info:
            messagebox.showinfo('发送文件','请先连接另一台设备'); return
        path=filedialog.askopenfilename(parent=self.root,title='选择要发送的文件')
        if not path: return
        client=self.client; peer=dict(self.peer_info)
        def ready(source):
            name=next(iter(source))
            plan=build_plan(source,{},[name])
            detail=f'{Path(path).name} → {peer["name"]}\n对端批准后选择保存文件夹'
            self.plan_dialog(plan,'发送单文件',detail,'申请对端批准',
                lambda:self.submit(None,{'name':'单文件','path':str(Path(path).resolve().parent),'excludes':[]},
                                   None,client,plan,'push',source_file=path))
        self.work('正在读取文件信息…',lambda:scan_file(path,self.cancel_event,metadata_only=getattr(client,'fast_send',False)),ready)

    def send_directory(self):
        if self.busy: return
        if not self.client or not self.peer_info:
            messagebox.showinfo('发送目录','请先连接另一台设备'); return
        path=filedialog.askdirectory(parent=self.root,title='选择要发送的文件夹',mustexist=True)
        if not path: return
        client=self.client; peer=dict(self.peer_info); folder=Path(path).absolute(); name=folder.name
        def ready(source):
            for skipped in getattr(source,'skipped_names',[]):
                self.log(f'已跳过 Windows 保留名称：{skipped}')
            plan=build_plan(source,{},[name])
            files=sum(item['kind']=='file' for item in source.values())
            size=sum(item['size'] for item in source.values() if item['kind']=='file')
            detail=f'{folder.name} → {peer["name"]} · {files} 个文件 · {human(size)}\n对端确认后选择保存位置'
            self.plan_dialog(plan,'发送目录',detail,'申请对端批准',
                lambda:self.submit(None,{'name':folder.name,'path':str(folder.parent),'excludes':[]},
                                   None,client,plan,'push',source_directory=str(folder)))
        workers=self.config.get('parallel_files',DEFAULT_PARALLEL_FILES)
        scan_progress=lambda phase,done,total,child:self.events.put(('scan-progress',phase,done,total,child))
        self.work('正在扫描文件夹…',
                  lambda:scan_directory(folder,cancel=self.cancel_event,workers=workers,
                                        cache=self.scan_cache,progress=scan_progress,
                                        metadata_only=getattr(client,'fast_send',False)),ready)

    def render_files(self):
        if self.local_manifest is None: return
        old_selection = self.files.selection(); self.files.delete(*self.files.get_children())
        local,remote = self.local_manifest,self.remote_manifest
        try:
            src,dst = (local,remote) if self.direction.get()=='push' else (remote,local)
            plan = build_plan(src,dst,[''],self.mirror.get()); action_map = {a['path']:a['op'] for a in plan['actions']}
        except SyncError as e:
            action_map = {}; self.status.set(str(e))
        for name in sorted(set(local)|set(remote),key=lambda x:(x.count('/'),x)):
            parent = name.rpartition('/')[0]; parent = parent if self.files.exists(parent) else ''
            def label(m):
                e = m.get(name)
                return '—' if e is None else '文件夹' if e['kind']=='dir' else human(e['size'])
            action = {'copy':'新增' if name not in dst else '覆盖','mkdir':'创建文件夹','delete':'删除（镜像）'}.get(action_map.get(name),'相同 / 保留')
            self.files.insert(parent,'end',iid=name,text=name.rpartition('/')[2],values=(label(local),label(remote),action),open=name.count('/')<1)
        self.files.selection_set([x for x in old_selection if self.files.exists(x)])


    def preview(self, whole):
        if self.busy: return
        try:
            pid,p = self.local(); rid = self.remote()
            if self.scanned_pair != (pid,rid,self.client): raise SyncError('请先扫描两端差异')
            selections = [''] if whole else list(self.files.selection())
            local,remote = self.local_manifest,self.remote_manifest; direction = self.direction.get()
            src,dst = (local,remote) if direction=='push' else (remote,local)
            plan = build_plan(src,dst,selections,self.mirror.get())
            if not plan['actions']: messagebox.showinfo('无需同步','所选内容已同步'); return
        except SyncError as e: messagebox.showinfo('预览',str(e)); return
        flow='发送到' if direction=='push' else '从对端取回'
        detail = f'{self.config["name"]} / {p["name"]}  {flow}  {self.peer_info["name"]} / {self.remote_choice.get()}\n' + ('将删除目标端多余内容' if plan['mirror'] else '保留目标端多余内容')
        client = self.client
        snapshot_project=dict(p,excludes=list(self.scan_exclusions))
        self.plan_dialog(plan,'确认同步范围',detail,'申请对端批准',lambda:self.submit(pid,snapshot_project,rid,client,plan,direction))

    def submit(self,pid,p,rid,client,plan,direction,source_file=None,source_directory=None):
        if not self.service: messagebox.showerror('监听未启动','请检查设置中的连接与网络'); return
        source_path=source_file or source_directory
        lock_key=pid or ('@source:'+os.path.normcase(os.path.realpath(source_path)))
        lock_keys=[lock_key]
        if source_path:
            selected_path=Path(source_path).resolve()
            for project_id,project in self.config.get('projects',{}).items():
                try: project_root=Path(project['path']).resolve()
                except (KeyError,OSError,TypeError): continue
                if selected_path.is_relative_to(project_root) or project_root.is_relative_to(selected_path):
                    lock_keys.append(project_id)
        if any(key in self.service.project_locks for key in lock_keys):
            messagebox.showinfo('项目使用中','该内容正在处理中'); return
        cancel = self.cancel_event
        def run():
            if pid: self.service.project(pid)
            with self.service.lock:
                if any(key in self.service.project_locks for key in lock_keys): raise SyncError('该内容正在处理中')
                self.service.project_locks.update(lock_keys)
            job_id = None
            try:
                # Submit the manifest already reviewed by the user. File contents
                # are hash-checked while uploading; the receiver revalidates its
                # target when approving the request.
                request={'direction':direction,'plan':plan,'excludes':p.get('excludes',[]),
                         'requester':self.config['name'],'requester_id':self.config['id'],
                         'request_id':uuid.uuid4().hex}
                if source_file:
                    request.update(kind='single-file',filename=Path(source_file).name,
                                   fast_send=getattr(client,'fast_send',False))
                elif source_directory:
                    request.update(kind='single-directory',directory_name=Path(source_directory).name,
                                   fast_send=getattr(client,'fast_send',False))
                else:
                    request['project']=rid
                self.events.put(('scan-progress','request',0,0,''))
                response = client.call('POST','/jobs',request,timeout=1800,cancel=cancel)
                self.events.put(('scan-progress','complete',1,1,''))
                job_id = response['id']; self.active_job = (client,job_id)
                self.events.put(('status','申请已发出，请在对端确认'))
                self.events.put(('scan-progress','approval',0,0,''))
                deadline = time.monotonic()+610
                while time.monotonic()<deadline:
                    if cancel.wait(1): raise SyncError('申请已取消')
                    state = client.call('GET',f'/jobs/{job_id}')
                    if state['state']=='approved': break
                    if state['state'] in TERMINAL: raise SyncError(state['message'])
                else: raise SyncError('等待对端审批超时')
                copy_paths=state.get('copy_paths')
                transfer_plan=approved_transfer_plan(plan,copy_paths,state.get('skip_paths'))
                self.events.put(('status','对端已批准，正在传输并校验文件…'))
                last_progress=[0.0]
                def report_progress(*values):
                    now=time.monotonic()
                    phase=values[4] if len(values)>4 else 'transfer'
                    if phase!='transfer' or values[0]>=values[1] or now-last_progress[0]>=.15:
                        last_progress[0]=now; self.events.put(('progress',*values))
                source_root=Path(source_path).resolve().parent if source_path else p['path']
                result = transfer(client,job_id,transfer_plan,direction,source_root,self.data,state['grant'],p.get('excludes',[]),cancel,
                                  report_progress,self.config.get('parallel_files',DEFAULT_PARALLEL_FILES),
                                  scan_cache=self.scan_cache)
                return result
            except Exception:
                if job_id:
                    try: client.call('POST',f'/jobs/{job_id}/cancel',timeout=5)
                    except Exception: pass
                raise
            finally:
                with self.service.lock: self.service.project_locks.difference_update(lock_keys)
                self.active_job = None
        def completed(result):
            self.progress.configure(value=100); self.status.set(result['message']); self.log(result['message']); self.invalidate(); self.refresh_backups()
            messagebox.showinfo('同步完成',result['message'])
        self.work('正在申请对端批准…',run,completed)

    def cancel_current(self):
        if self.busy:
            self.cancel_event.set(); self.status.set('正在取消并恢复已应用内容')
            if self.active_job:
                client,jid = self.active_job
                def cancel():
                    try: client.call('POST',f'/jobs/{jid}/cancel',timeout=5)
                    except Exception: pass
                threading.Thread(target=cancel,daemon=True).start()


    def selected_request(self):
        selected = self.request_tree.selection()
        if not selected: raise SyncError('请选择一个对端请求')
        return self.service.jobs[selected[0]]

    def review(self):
        try: j = self.selected_request()
        except SyncError as e: messagebox.showinfo('请求',str(e)); return
        incoming = j['direction']=='push'
        single_file=j.get('kind')=='single-file'
        single_directory=j.get('kind')=='single-directory'
        standalone=single_file or single_directory
        if single_file:
            item=j['plan']['source'][j['filename']]
            detail=f'{j.get("requester")} · {j.get("peer", "局域网")}\n单文件：{j["filename"]} · {human(item["size"])}\n先选择保存文件夹，再确认写入范围\n{STATES.get(j["state"])} · {j["message"]}'
        elif single_directory:
            name=j['directory_name']; entries=j['plan']['source']
            files=sum(item['kind']=='file' for item in entries.values())
            size=sum(item['size'] for item in entries.values() if item['kind']=='file')
            detail=f'{j.get("requester")} · {j.get("peer", "局域网")}\n发送目录：{name} · {files} 个文件 · {human(size)}\n接收后选择保存位置\n{STATES.get(j["state"])} · {j["message"]}'
        else:
            detail = f'{j.get("requester")} · {j.get("peer", "局域网")}\n项目：{self.service.project(j["project"])["name"]}\n' + ('对端内容将覆盖本机' if incoming else '本机内容将覆盖对端') + f'\n{STATES.get(j["state"])} · {j["message"]}'
        if j['state']=='waiting':
            def approve():
                if standalone:
                    destination=filedialog.askdirectory(parent=self.root,title='选择接收位置',mustexist=True)
                    if not destination: return
                    name=j['filename'] if single_file else j['directory_name']
                    def prepare():
                        if single_file:
                            current=scan_selected_file(destination,name)
                        else:
                            current=scan_selected_directory(destination,name,
                                workers=self.config.get('parallel_files',DEFAULT_PARALLEL_FILES),
                                cache=self.scan_cache,
                                progress=lambda phase,done,total,path:self.events.put(('scan-progress',phase,done,total,path)))
                        return build_plan(j['plan']['source'],current,[name])
                    def show_destination_plan(plan):
                        if not plan['actions']:
                            messagebox.showinfo('无需接收','目标文件内容相同'); return
                        file_count=sum(entry['kind']=='file' for entry in j['plan']['source'].values())
                        byte_count=sum(entry['size'] for entry in j['plan']['source'].values() if entry['kind']=='file')
                        target_detail=f'{name} → {Path(destination)}\n{j.get("requester", "另一台设备")} · {file_count} 个文件 · {human(byte_count)}'
                        self.plan_dialog(plan,'确认接收目录' if single_directory else '确认接收文件',target_detail,'批准并接收',
                            lambda:self.work('正在准备接收…',lambda:self.service.approve(j['id'],destination),lambda _:self.refresh_requests()))
                    self.work('正在检查保存位置…',prepare,show_destination_plan)
                    return
                self.work('正在校验获批内容…',lambda:self.service.approve(j['id']),lambda _:self.refresh_requests())
            title='接收目录' if single_directory else '接收单文件' if single_file else '接收同步申请'
            self.plan_dialog(j['plan'],title,detail,'选择保存位置' if standalone else '批准本次同步',approve)
        else: self.plan_dialog(j['plan'],'请求详情',detail,'关闭',lambda:None)


    def refresh_backups(self):
        selected = self.backup_tree.selection(); self.backup_tree.delete(*self.backup_tree.get_children())
        self.backup_records = {}
        for path in sorted((self.data/'backups').glob('*/journal.json'),reverse=True):
            try: j = json.loads(path.read_text('utf-8'))
            except (ValueError,OSError): continue
            iid = path.parent.name; self.backup_records[iid] = (path,j)
            names = {'complete':'可恢复','applying':'中断待检查','restoring':'恢复中断','recovery_required':'需恢复','restored':'已恢复','rolled_back':'已回滚'}
            self.backup_tree.insert('','end',iid=iid,text=j['root'],values=(names.get(j['state'],j['state']),time.strftime('%m-%d %H:%M',time.localtime(j['time'])),j.get('applied_count',len(j.get('applied',[])))))
        self.backup_tree.selection_set([x for x in selected if self.backup_tree.exists(x)])

    def restore_backup(self):
        selected = self.backup_tree.selection()
        if not selected: return
        path,j = self.backup_records[selected[0]]
        if self.busy or (self.service and self.service.project_locks): messagebox.showinfo('任务处理中','请先完成当前同步'); return
        if self.service and any(x['state'] not in TERMINAL for x in self.service.jobs.values()): messagebox.showinfo('尚有待处理申请','请先处理待处理申请'); return
        detail = '恢复这次同步前的内容？\n' + j['root']
        if j['state'] in ('applying','restoring','recovery_required'): detail += '\n恢复会覆盖已应用内容，请先备份当前文件'
        if not messagebox.askyesno('恢复备份',detail): return
        def recovered(_):
            self.refresh_backups(); self.invalidate(); self.log('已恢复备份：'+j['root']); messagebox.showinfo('恢复完成','已恢复同步前的内容')
        def run_restore():
            ids = [pid for pid,p in self.config['projects'].items() if Path(p['path']).absolute()==Path(j['root']).absolute()]
            if self.service:
                with self.service.lock:
                    if any(pid in self.service.project_locks for pid in ids): raise SyncError('项目正在同步')
                    self.service.project_locks.update(ids)
            try: return restore(path)
            finally:
                if self.service:
                    with self.service.lock: self.service.project_locks.difference_update(ids)
        self.work('正在恢复备份…',run_restore,recovered)

    def open_backup(self):
        selected = self.backup_tree.selection()
        if selected: os.startfile(self.backup_records[selected[0]][0].parent)

    def recovery_notice(self):
        self.refresh_backups()
        if any(j['state'] in ('applying','restoring','recovery_required') for _,j in self.backup_records.values()):
            messagebox.showwarning('发现中断任务','请到“历史”检查并恢复')

    def apply_settings(self):
        if self.busy or (getattr(self,'browser_model',None) and self.browser_model.busy) or (self.service and (self.service.project_locks or any(j['state'] not in TERMINAL for j in self.service.jobs.values()))):
            messagebox.showinfo('任务处理中','请先处理待处理的同步任务'); return False
        code,name = self.code_var.get().strip(),self.name_var.get().strip()
        try:
            port = int(self.port_var.get()); assert 1024 <= port <= 65535
            if len(code)<16 or len(code)>128 or not name or not 1024<=port<=65535: raise ValueError()
        except ValueError: messagebox.showerror('设置无效','请检查名称、配对码和端口'); return False
        if getattr(self,'browser_model',None):
            self.browser_model.idle(); self.browser_model.close()
        self.disconnect_active_connection()
        if self.service: self.service.close(); self.service = None
        self.config.update(code=code,name=name,port=port); self.save(); self.client = None; self.peer_info = None
        self.remote_ids = []; self.remote_choice.set(''); self.remote_choice.configure(values=[]); self.peer_text.set('未连接'); self.invalidate(); self.start_service()
        return self.service is not None

    def close(self):
        active = self.busy or (getattr(self,'browser_model',None) and self.browser_model.busy) or (self.service and any(j['state'] not in TERMINAL for j in self.service.jobs.values()))
        if active:
            if messagebox.askyesno('任务尚未结束','取消当前任务和待处理申请后关闭？'):
                self.cancel_current()
                if getattr(self,'browser_model',None): self.browser_model.command('cancel',{})
                if self.service:
                    for j in list(self.service.jobs): self.service.cancel(j)
            return
        self.disconnect_active_connection()
        if getattr(self,'browser_model',None):
            self.browser_model.close(); self.browser_server.shutdown(); self.browser_server.server_close()
        if self.service: self.service.close()
        self.close_logger()
        self.root.destroy()

def main():
    parser = argparse.ArgumentParser(description='邻同步 · 局域网项目同步')
    parser.add_argument('--data',help='独立数据目录（测试/便携配置）'); parser.add_argument('--port',type=int)
    parser.add_argument('--name'); parser.add_argument('--no-discovery',action='store_true')
    parser.add_argument('--self-test',metavar='REPORT',help='在临时目录执行隔离诊断，结果写入指定 JSON')
    parser.add_argument('--web',action='store_true',help='使用本机浏览器客户端')
    parser.add_argument('--web-port',type=int,default=0,help='本机网页端口，默认自动分配')
    args = parser.parse_args()
    if args.self_test:
        from .diagnostic import run
        run(args.self_test); return
    if args.web:
        from .web import run
        run(args); return
    try:
        import ctypes
        ctypes.windll.shcore.SetProcessDpiAwareness(1)
    except (AttributeError,OSError): pass
    root = tk.Tk()
    data = args.data or str(Path(os.environ.get('LOCALAPPDATA',Path.home())) / 'LanProjectSync')
    from .modern import ModernApp
    try: ModernApp(root,data,args); root.mainloop()
    except Exception as e:
        messagebox.showerror('邻同步启动失败',str(e)); root.destroy()
