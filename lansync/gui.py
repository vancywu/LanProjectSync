import argparse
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
from .core import SyncError, atomic_json, scan, build_plan, restore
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

class Controller:
    """Sync orchestration shared with the active desktop shell."""
    def __init__(self, root, data, args):
        self.root, self.data, self.args = root, Path(data), args
        self.data.mkdir(parents=True, exist_ok=True)
        self.config_path = self.data / 'settings.json'
        self.config = default_config(args)
        if self.config_path.exists(): self.config.update(json.loads(self.config_path.read_text('utf-8')))
        if args.port: self.config['port'] = args.port
        if args.name: self.config['name'] = args.name
        self.save()
        self.events = queue.Queue(); self.service = None; self.client = None; self.peer_info = None
        self.connection_session=None; self.connection_target=None; self.connection_last_seen=0
        self.connection_ping_running=False; self.connection_ping_failures=0
        self.busy = False; self.cancel_event = threading.Event(); self.active_job = None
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
            self.service = Service(self.data,self.config,lambda kind,value:self.events.put(('network',kind,value)),discovery=not self.args.no_discovery)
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
            try: self.events.put(('done',callback,fn(),label))
            except Exception as e: self.events.put(('error',str(e),label))
        threading.Thread(target=run,daemon=True).start(); return True

    def pump(self):
        try:
            while True:
                event = self.events.get_nowait(); kind = event[0]
                if kind == 'done':
                    self.busy = False; self.status.set('操作完成')
                    if event[1]: event[1](event[2])
                elif kind == 'error':
                    self.busy = False; self.progress.stop(); self.active_job = None
                    self.status.set(event[1]); self.log(event[2] + '：' + event[1]); messagebox.showerror('操作未完成',event[1])
                elif kind == 'progress':
                    done,total,path,speed = event[1:]
                    self.progress.configure(value=100*done/max(1,total))
                    self.progress_text.set(f'{human(done)} / {human(total)}   ·   {human(speed)}/s   ·   {path}')
                elif kind == 'status': self.status.set(event[1])
                elif kind == 'network':
                    action,value = event[1:]
                    if action == 'incoming':
                        self.refresh_requests(); self.root.bell(); self.tabs.tab(self.requests,pending=1); self.log('收到新的同步申请')
                    elif action == 'update':
                        self.refresh_requests(); self.refresh_backups()
                        if self.service and value in self.service.jobs:
                            j = self.service.jobs[value]; self.log(f'{STATES.get(j["state"])} · {j["message"]}')
                    elif action == 'device': self.refresh_devices()
                    elif action == 'peer-connected':
                        handler=getattr(self,'peer_connected',None)
                        if handler: handler(value)
                        else: self.status.set(f'{value.get("name","另一台设备")} 已连接到本机')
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
        for p in self.config['projects'].values():
            existing = Path(p['path']).resolve()
            if candidate.is_relative_to(existing) or existing.is_relative_to(candidate):
                messagebox.showerror('目录重叠','项目文件夹不能重复或包含'); return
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
            self.render_files(); self.progress_text.set(f'本机 {len(value[0])} 项 · 对端 {len(value[1])} 项')
        self.work('正在检查项目文件…',lambda:(scan(p['path'],rules,self.cancel_event),client.manifest(rid,rules)),scanned)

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

    def submit(self,pid,p,rid,client,plan,direction):
        if not self.service: messagebox.showerror('监听未启动','请检查设置中的连接与网络'); return
        if pid in self.service.project_locks: messagebox.showinfo('项目使用中','该项目正在处理中'); return
        cancel = self.cancel_event
        def run():
            self.service.project(pid)
            with self.service.lock:
                if pid in self.service.project_locks: raise SyncError('该项目正在同步')
                self.service.project_locks.add(pid)
            job_id = None
            try:
                # Recheck local snapshot before sending the approval request.
                from .core import equivalent,scope
                own = plan['source'] if direction=='push' else plan['target']
                if not equivalent(scope(scan(p['path'],p.get('excludes',[]),cancel),plan['selections']),own):
                    raise SyncError('本地内容已变化，请重新扫描')
                response = client.call('POST','/jobs',{'project':rid,'direction':direction,'plan':plan,'excludes':p.get('excludes',[]),'requester':self.config['name'],'requester_id':self.config['id']})
                job_id = response['id']; self.active_job = (client,job_id)
                self.events.put(('status','申请已发出，请在对端确认'))
                deadline = time.monotonic()+610
                while time.monotonic()<deadline:
                    if cancel.wait(1): raise SyncError('申请已取消')
                    state = client.call('GET',f'/jobs/{job_id}')
                    if state['state']=='approved': break
                    if state['state'] in TERMINAL: raise SyncError(state['message'])
                else: raise SyncError('等待对端审批超时')
                self.events.put(('status','对端已批准，正在传输并校验文件…'))
                last_progress=[0.0]
                def report_progress(*values):
                    now=time.monotonic()
                    if values[0]>=values[1] or now-last_progress[0]>=.15:
                        last_progress[0]=now; self.events.put(('progress',*values))
                result = transfer(client,job_id,plan,direction,p['path'],self.data,state['grant'],p.get('excludes',[]),cancel,
                                  report_progress,self.config.get('parallel_files',DEFAULT_PARALLEL_FILES))
                return result
            except Exception:
                if job_id:
                    try: client.call('POST',f'/jobs/{job_id}/cancel',timeout=5)
                    except Exception: pass
                raise
            finally:
                with self.service.lock: self.service.project_locks.discard(pid)
                self.active_job = None
        def completed(result):
            self.progress.configure(value=100); self.status.set(result['message']); self.log(result['message']); self.invalidate(); self.refresh_backups()
            messagebox.showinfo('同步完成',result['message'])
        self.work('正在校验并申请同步…',run,completed)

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
        detail = f'{j.get("requester")} · {j.get("peer", "局域网")}\n项目：{self.service.project(j["project"])["name"]}\n' + ('对端内容将覆盖本机' if incoming else '本机内容将覆盖对端') + f'\n{STATES.get(j["state"])} · {j["message"]}'
        if j['state']=='waiting':
            self.plan_dialog(j['plan'],'审批覆盖申请',detail,'批准本次同步',lambda:self.work('正在校验获批版本…',lambda:self.service.approve(j['id']),lambda _:self.refresh_requests()))
        else: self.plan_dialog(j['plan'],'请求详情',detail,'关闭',lambda:None)


    def refresh_backups(self):
        selected = self.backup_tree.selection(); self.backup_tree.delete(*self.backup_tree.get_children())
        self.backup_records = {}
        for path in sorted((self.data/'backups').glob('*/journal.json'),reverse=True):
            try: j = json.loads(path.read_text('utf-8'))
            except (ValueError,OSError): continue
            iid = path.parent.name; self.backup_records[iid] = (path,j)
            names = {'complete':'可恢复','applying':'中断待检查','restoring':'恢复中断','recovery_required':'需恢复','restored':'已恢复','rolled_back':'已回滚'}
            self.backup_tree.insert('','end',iid=iid,text=j['root'],values=(names.get(j['state'],j['state']),time.strftime('%m-%d %H:%M',time.localtime(j['time'])),len(j['applied'])))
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
        if self.busy or (self.service and any(j['state'] not in TERMINAL for j in self.service.jobs.values())):
            messagebox.showinfo('任务处理中','请先处理待处理的同步任务'); return False
        code,name = self.code_var.get().strip(),self.name_var.get().strip()
        try:
            port = int(self.port_var.get()); assert 1024 <= port <= 65535
            if len(code)<16 or len(code)>128 or not name or not 1024<=port<=65535: raise ValueError()
        except ValueError: messagebox.showerror('设置无效','请检查名称、配对码和端口'); return False
        self.disconnect_active_connection()
        if self.service: self.service.close(); self.service = None
        self.config.update(code=code,name=name,port=port); self.save(); self.client = None; self.peer_info = None
        self.remote_ids = []; self.remote_choice.set(''); self.remote_choice.configure(values=[]); self.peer_text.set('未连接'); self.invalidate(); self.start_service()
        return self.service is not None

    def close(self):
        active = self.busy or (self.service and any(j['state'] not in TERMINAL for j in self.service.jobs.values()))
        if active:
            if messagebox.askyesno('任务尚未结束','取消当前任务和待处理申请后关闭？'):
                self.cancel_current()
                if self.service:
                    for j in list(self.service.jobs): self.service.cancel(j)
            return
        self.disconnect_active_connection()
        if self.service: self.service.close()
        self.close_logger()
        self.root.destroy()

def main():
    parser = argparse.ArgumentParser(description='邻同步 · 局域网项目同步')
    parser.add_argument('--data',help='独立数据目录（测试/便携配置）'); parser.add_argument('--port',type=int)
    parser.add_argument('--name'); parser.add_argument('--no-discovery',action='store_true')
    parser.add_argument('--self-test',metavar='REPORT',help='在临时目录执行隔离诊断，结果写入指定 JSON')
    args = parser.parse_args()
    if args.self_test:
        from .diagnostic import run
        run(args.self_test); return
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
