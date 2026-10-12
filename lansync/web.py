"""Loopback-only browser shell around the existing authenticated sync engine."""
import hmac
import json
import os
import queue
import secrets
import threading
import time
import uuid
import webbrowser
from collections import deque
from concurrent.futures import ThreadPoolExecutor
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from urllib.parse import urlsplit
from .core import (SyncError, atomic_json, scan, scan_file, scan_directory, build_plan,
                   summary, ManifestCache, restore)
from .gui import default_config, migrate_config, approved_transfer_plan, STATES
from .network import (Service, Client, transfer, merge_rules, TERMINAL, PORT,
                      connection_active, CONNECTION_TTL)
from .project_choices import project_path_duplicate
from .favorites import is_favorite, favorite_identifier
from .storage import clear_backups

ASSETS = Path(__file__).parent / 'assets'

class BrowserClient:
    def __init__(self, data, args, picker=None, service=None):
        self.data=Path(data); self.data.mkdir(parents=True,exist_ok=True)
        self.config_path=self.data/'settings.json'
        self.owns_service=service is None
        self.discovery=not args.no_discovery
        self.config=service.config if service else default_config(args)
        if not service and self.config_path.exists():
            self.config.update(json.loads(self.config_path.read_text('utf-8')))
        migrate_config(self.config)
        if not service:
            if args.port: self.config['port']=args.port
            if args.name: self.config['name']=args.name
        self.lock=threading.RLock(); self.stop=threading.Event(); self.cancel=threading.Event()
        self.client=None; self.peer=None; self.session=None; self.address=''
        self.connection_generation=0; self.last_seen=0; self.busy=False
        self.remote_progress={}; self.relay=None; self.progress={}; self.message=''; self.error=''; self.preview=None; self.scan_pair=None
        self.job_summaries={}; self.logs=deque(maxlen=200); self.picker=picker; self.active_job=None
        self.cache=service.scan_cache if service else ManifestCache(self.data/'scan-cache.sqlite3')
        self.service=service or Service(self.data,self.config,self.notify,discovery=not args.no_discovery,scan_cache=self.cache)
        self.previous_notify=service.notify if service else None
        self.desktop=None
        if service:
            def notify(kind,value):
                self.previous_notify(kind,value); self.notify(kind,value)
            service.notify=notify
        self.save()
        threading.Thread(target=self.heartbeat,daemon=True,name='lps-web-heartbeat').start()

    def save(self):
        atomic_json(self.config_path,self.config)
        if getattr(self,'desktop',None) and self.picker:
            self.picker.submit(lambda:(self.desktop.refresh_projects(),self.desktop.refresh_projects_page()))
    def log(self,text):
        with self.lock: self.logs.append({'time':time.strftime('%H:%M:%S'),'text':str(text)})
    def notify(self,kind,value):
        if kind=='peer-progress':
            with self.lock:
                if value['phase']=='idle': self.remote_progress.pop(value['task_id'],None)
                else: self.remote_progress[value['task_id']]=value; self.progress=dict(value)
        elif kind=='peer-stage':
            with self.lock: self.progress=dict(value)
        elif kind in ('scan-progress','apply-progress'):
            with self.lock:
                self.progress=dict(value)
        elif kind=='peer-connected' and value.get('session'):
            with self.lock:
                if self.client or self.busy: return
            try: self.background('正在连接设备',lambda:self.connect(f"{value['host']}:{value['port']}",False,value['session']))
            except SyncError: pass
        elif kind=='peer-disconnected':
            with self.lock:
                if self.peer and self.peer['id']==value['id'] and self.session==value['session']:
                    self.disconnect(False)
        elif kind=='update' and not self.busy:
            with self.service.lock: job=self.service.jobs.get(value,{})
            if job.get('state') in TERMINAL:
                self.message=job.get('message',''); self.log(self.message)
        elif kind=='incoming': self.log('收到新的传输申请')

    def sync_desktop_connection(self):
        if not self.desktop or not self.picker: return
        client,peer,session,address=self.client,self.peer,self.session,self.address
        generation=self.connection_generation
        self.desktop_sync_pending=True
        def update():
            try:
                if generation!=self.connection_generation or self.desktop.busy: return
                app=self.desktop; app.client=client; app.peer_info=peer; app.connection_session=session
                app.connection_target=(client.host,client.port) if client else None
                app.connection_last_seen=time.monotonic() if client else 0
                app.connection_last_ping=0; app.connection_ping_running=False; app.connection_ping_failures=0
                app.address.set(address); app.clear_remote_options(); app.invalidate()
                if client: app.remember_connected_peer(address,peer)
                app.connected_visual(); app.update_work_state(); app.device_signature=None; app.refresh_devices()
            finally: self.desktop_sync_pending=False
        self.picker.submit(update)

    def identity(self,announce=False,connected=True):
        return {'id':self.config['id'],'name':self.config['name'],'port':self.service.port,
                'announce':announce,'session':self.session,'connected':connected}

    def disconnect(self,notify=True):
        with self.lock:
            client=self.client; identity=self.identity(False,False)
            self.client=None; self.peer=None; self.session=None; self.preview=None; self.scan_pair=None
            self.connection_generation+=1; self.message='连接已断开'
        self.sync_desktop_connection()
        if client and notify:
            def send():
                try: client.call('GET','/info',identity,timeout=3)
                except Exception: pass
            threading.Thread(target=send,daemon=True).start()

    def connect(self,address,announce=True,session=None):
        host,sep,port=address.strip().partition(':')
        try: port=int(port) if sep else PORT
        except ValueError: raise SyncError('设备地址无效')
        if not host or not 1024<=port<=65535: raise SyncError('设备地址无效')
        if self.client: self.disconnect()
        client=Client(host,port,self.config['code']); new_session=session or uuid.uuid4().hex
        identity={'id':self.config['id'],'name':self.config['name'],'port':self.service.port,
                  'announce':announce,'session':new_session,'connected':True}
        info=client.info(identity,timeout=10)
        if info['id']==self.config['id']: raise SyncError('请选择另一台设备')
        with self.lock:
            self.client=client; self.peer=info; self.session=new_session; self.address=f'{host}:{port}'
            self.last_seen=time.monotonic(); self.connection_generation+=1
            self.preview=None; self.scan_pair=None
            self.config['peers']=list(dict.fromkeys([self.address]+self.config.get('peers',[])))[:12]
            self.config.setdefault('device_names',{})[self.address]=info['name']
            self.config.setdefault('device_ids',{})[self.address]=info['id']; self.save()
        self.sync_desktop_connection()
        self.log('已连接 '+info['name'])

    def heartbeat(self):
        while not self.stop.wait(4):
            with self.lock:
                client,session,generation=self.client,self.session,self.connection_generation
                address=self.address
            if not client: continue
            try:
                host,_,port=address.partition(':'); probe=Client(host,int(port),self.config['code'])
                probe.fingerprint=client.fingerprint
                info=probe.info(self.identity(),timeout=3)
                with self.lock:
                    if generation==self.connection_generation:
                        self.last_seen=time.monotonic(); self.peer=info
            except Exception:
                with self.lock:
                    if generation==self.connection_generation and time.monotonic()-self.last_seen>=CONNECTION_TTL:
                        self.disconnect(False)

    def background(self,label,fn):
        with self.lock:
            if self.busy or (self.desktop and self.desktop.busy): raise SyncError('当前任务尚未结束')
            self.busy=True; self.error=''; self.message=label; self.progress={}; self.cancel.clear()
        def work():
            try:
                if self.client and label in ('正在检查文件','正在申请对端批准'):
                    from .progress import ProgressRelay
                    with ProgressRelay(self.client,self.service,lambda p:self.notify('peer-stage',p)) as relay:
                        self.relay=relay; relay.publish('request' if '批准' in label else 'walk')
                        try: fn()
                        finally: self.relay=None
                else: fn()
                with self.lock:
                    if self.message==label: self.message='操作完成'
            except Exception as error:
                with self.lock: self.error=str(error); self.message='操作未完成'
                self.log(str(error))
            finally:
                with self.lock: self.busy=False
        threading.Thread(target=work,daemon=True,name='lps-web-task').start()

    def scan_progress(self,phase,done,total,path):
        if self.relay: self.relay.publish(phase,done,total,path)
        with self.lock: self.progress={'phase':phase,'done':done,'total':total,'path':path}
    def transfer_progress(self,done,total,path,speed,phase='transfer'):
        if self.relay: self.relay.publish(phase,done,total,path,speed)
        with self.lock: self.progress={'phase':phase,'done':done,'total':total,'path':path,'speed':speed}

    def choose(self,kind):
        if not self.picker: raise SyncError('文件选择窗口不可用')
        return self.picker(kind)

    def prepare(self,value):
        if not self.client or not self.peer: raise SyncError('请先连接设备')
        kind=value.get('kind','project'); client=self.client
        if kind in ('file','directory'):
            path=self.choose(kind)
            if not path: self.message='已取消选择'; return
            fn=scan_file if kind=='file' else scan_directory
            options={'cancel':self.cancel,'metadata_only':client.fast_send}
            if kind=='directory': options.update(workers=self.config['parallel_files'],cache=self.cache,progress=self.scan_progress)
            source=fn(path,**options); name=Path(path).name
            plan=build_plan(source,{},[name]); project={'path':str(Path(path).absolute().parent),'excludes':[]}
            pid=rid=None; direction='push'; pair=None
        else:
            pid=value.get('project'); rid=value.get('remote'); direction=value.get('direction','push')
            if direction not in ('push','pull'): raise SyncError('同步方向无效')
            project=self.config['projects'].get(pid)
            remote=next((p for p in self.peer['projects'] if p['id']==rid),None)
            if not project or not remote: raise SyncError('请选择两端项目')
            project=self.service.project(pid)
            rules=merge_rules(project.get('excludes',[]),remote.get('excludes',[])); project=dict(project,excludes=rules)
            key=(pid,rid,direction,client)
            if value.get('reuse_scan') is True and self.scan_pair and self.scan_pair[0]==key:
                local,remote_manifest=self.scan_pair[1:]
            else:
                with ThreadPoolExecutor(max_workers=2) as pool:
                    a=pool.submit(scan,project['path'],rules,self.cancel,self.config['parallel_files'],self.cache,self.scan_progress)
                    b=pool.submit(client.manifest,rid,rules)
                    local,remote_manifest=a.result(),b.result()
                self.scan_pair=(key,local,remote_manifest)
            source,target=(local,remote_manifest) if direction=='push' else (remote_manifest,local)
            plan=build_plan(source,target,value.get('selections') or [''],bool(value.get('mirror')))
            path=None; pair=key
        rows={action['path']:action for action in plan['actions']}
        if kind=='project':
            for action in plan['actions']:
                parent=action['path'].rpartition('/')[0]
                while parent:
                    rows.setdefault(parent,{'path':parent,'op':'scope','after':{'kind':'dir'}})
                    parent=parent.rpartition('/')[0]
        display_rows=[rows[name] for name in sorted(rows)]
        for name in getattr(source,'skipped_names',[]): self.log('已跳过 Windows 保留名称：'+name)
        with self.lock:
            self.preview={'id':uuid.uuid4().hex,'kind':kind,'plan':plan,'project':project,'pid':pid,'rid':rid,
                          'direction':direction,'path':path,'client':client,'pair':pair,'summary':summary(plan),'rows':display_rows}
            self.message='请确认传输内容' if plan['actions'] else '所选内容已同步'

    def send(self,preview_id):
        preview=self.preview
        if not preview or preview['id']!=preview_id or preview['client'] is not self.client:
            raise SyncError('预览已失效，请重新检查')
        client=preview['client']; plan=preview['plan']; project=preview['project']; path=preview['path']
        if not plan['actions']: raise SyncError('所选内容已同步')
        lock_keys=[preview['pid']] if preview['pid'] else self.service._standalone_path_locks(Path(path).parent,Path(path).name)
        with self.service.lock:
            if any(key in self.service.project_locks for key in lock_keys): raise SyncError('该内容正在处理中')
            self.service.project_locks.update(lock_keys)
        job_id=None
        try:
            request={'direction':preview['direction'],'plan':plan,'excludes':project.get('excludes',[]),
                     'requester':self.config['name'],'requester_id':self.config['id'],'request_id':uuid.uuid4().hex}
            if preview['kind']=='file': request.update(kind='single-file',filename=Path(path).name,fast_send=client.fast_send)
            elif preview['kind']=='directory': request.update(kind='single-directory',directory_name=Path(path).name,fast_send=client.fast_send)
            else: request['project']=preview['rid']
            job_id=client.call('POST','/jobs',request,timeout=1800,cancel=self.cancel)['id']
            self.active_job=(client,job_id); self.message='等待对端批准'; self.scan_progress('approval',0,0,''); deadline=time.monotonic()+610
            while time.monotonic()<deadline:
                if self.cancel.wait(1): raise SyncError('操作已取消')
                state=client.call('GET',f'/jobs/{job_id}',cancel=self.cancel)
                if state['state']=='approved': break
                if state['state'] in TERMINAL: raise SyncError(state['message'])
            else: raise SyncError('等待对端批准超时')
            self.message='正在传输'
            result=transfer(client,job_id,approved_transfer_plan(plan,state.get('copy_paths'),state.get('skip_paths')),
                            preview['direction'],project['path'],self.data,state['grant'],project.get('excludes',[]),
                            self.cancel,self.transfer_progress,self.config['parallel_files'],scan_cache=self.cache)
            self.message=result['message']; self.log(result['message']); self.preview=None; self.scan_pair=None
        except Exception:
            if job_id:
                try: client.call('POST',f'/jobs/{job_id}/cancel',timeout=5)
                except Exception: pass
            raise
        finally:
            self.active_job=None
            with self.service.lock: self.service.project_locks.difference_update(lock_keys)

    def cached_summary(self,job):
        cached=self.job_summaries.get(job['id'])
        if not cached or cached[0] is not job['plan']:
            cached=(job['plan'],summary(job['plan'])); self.job_summaries[job['id']]=cached
        return cached[1]

    def snapshot(self):
        with self.service.lock:
            self.remote_progress={k:v for k,v in self.remote_progress.items() if time.monotonic()-v['seen']<20}
            self.job_summaries={key:value for key,value in self.job_summaries.items() if key in self.service.jobs}
            peers=[dict(d,address=f"{d['host']}:{d['port']}",online=time.time()-d.get('seen',0)<CONNECTION_TTL)
                   for d in self.service.discovered.values()]
            for address in self.config.get('peers',[]):
                if not any(d['address']==address for d in peers):
                    peers.append({'address':address,'name':self.config.get('device_names',{}).get(address,address),'online':False})
            for d in peers:
                d['connected']=bool(self.peer and (d.get('id')==self.peer['id'] or d['address']==self.address))
                d['favorite']=is_favorite(self.config.get('favorites',[]),d['address'],d,self.config.get('device_ids',{}))
            jobs=[{'id':j['id'],'state':j['state'],'state_text':STATES.get(j['state'],j['state']),
                   'requester':j.get('requester','另一台设备'),'kind':j.get('kind'),'direction':j['direction'],
                   'name':j.get('filename') or j.get('directory_name') or self.config['projects'].get(j.get('project'),{}).get('name','项目'),
                   'summary':self.cached_summary(j),'message':j['message'],'progress':j.get('apply_progress')}
                  for j in list(self.service.jobs.values())[-100:]]
            backups=[]
            for record in sorted((self.data/'backups').glob('*/journal.json'),reverse=True)[:100]:
                try:
                    journal=json.loads(record.read_text('utf-8'))
                    backups.append({'id':record.parent.name,'root':journal['root'],'state':journal['state'],'time':journal['time']})
                except (OSError,ValueError,KeyError,SyncError): continue
            return {'name':self.config['name'],'projects':[dict(p,id=pid) for pid,p in self.config['projects'].items()],
                    'devices':peers,'peer':self.peer,'address':self.address,
                    'receiving':bool(self.remote_progress) or any(j['state'] in ('approved','transferring','applying','checking') for j in jobs),'busy':self.busy,'progress':dict(self.progress),
                    'message':self.message,'error':self.error,'preview':self.preview_info(), 'jobs':jobs,'backups':backups,
                    'parallel':self.config.get('parallel_files',16),'code':self.config['code'],'logs':list(self.logs)}

    def preview_info(self):
        if not self.preview: return None
        plan=self.preview['plan']
        return {'id':self.preview['id'],'kind':self.preview['kind'],'summary':self.preview['summary'],'count':len(plan['actions'])}

    def idle(self):
        if self.busy or (self.desktop and self.desktop.busy) or self.service.project_locks or any(j['state'] not in TERMINAL for j in self.service.jobs.values()):
            raise SyncError('请先完成当前任务和待处理申请')

    def command(self,action,value):
        if action=='cancel':
            self.cancel.set()
            if not self.busy:
                for job in list(self.service.jobs.values()):
                    if job['state'] not in TERMINAL: self.service.cancel(job['id'])
            if self.active_job:
                client,jid=self.active_job
                threading.Thread(target=lambda:client.call('POST',f'/jobs/{jid}/cancel',timeout=5),daemon=True).start()
            return
        if action=='cancel-job': self.service.cancel(value['id']); return
        if action=='reject': self.service.cancel(value['id'],reject=True); return
        if action=='approve':
            def approve():
                job=self.service.jobs[value['id']]
                destination=self.choose('directory') if job.get('kind') in ('single-file','single-directory') else None
                if job.get('kind') in ('single-file','single-directory') and not destination: return
                self.service.approve(job['id'],destination)
            self.background('正在准备接收',approve); return
        with self.lock:
            if self.busy: raise SyncError('当前任务尚未结束')
            if action=='connect': self.background('正在连接设备',lambda:self.connect(value['address'])); return
            if action=='disconnect': self.disconnect(); return
            if action=='discard-preview': self.preview=None; return
            if action=='stop-web':
                self.idle(); threading.Thread(target=self.close,daemon=True).start(); return
            if action=='prepare': self.preview=None; self.background('正在检查文件',lambda:self.prepare(value)); return
            if action=='send': self.background('正在申请对端批准',lambda:self.send(value['id'])); return
            if action=='favorite':
                favorites=self.config.setdefault('favorites',[]); address=value['address']
                device=next((d for d in self.service.discovered.values() if f"{d['host']}:{d['port']}"==address),{})
                if self.peer and address==self.address: device=self.peer
                ids=self.config.setdefault('device_ids',{}); key=favorite_identifier(address,device)
                if is_favorite(favorites,address,device,ids):
                    remove={address,key}
                    if device.get('id'): remove.update(a for a,pid in ids.items() if pid==device['id'])
                    self.config['favorites']=[item for item in favorites if item not in remove]
                else: favorites.append(key)
                self.save(); return
            if action=='add-project':
                def add():
                    path=self.choose('directory')
                    if not path: return
                    if project_path_duplicate(path,self.config['projects'].values()): raise SyncError('该项目已添加')
                    self.config['projects'][uuid.uuid4().hex]={'name':Path(path).name,'path':str(Path(path).resolve()),'excludes':[]}
                    self.save(); self.scan_pair=None
                self.background('选择项目文件夹',add); return
            if action=='remove-project':
                self.idle(); self.config['projects'].pop(value['id'],None); self.save(); self.scan_pair=None; self.preview=None; return
            if action=='settings':
                self.idle(); name=str(value.get('name','')).strip(); parallel=int(value.get('parallel',16))
                code=str(value.get('code',self.config['code'])).strip()
                if not name or len(name)>80 or not 1<=parallel<=16 or not 16<=len(code)<=128: raise SyncError('设置无效')
                if code!=self.config['code'] and not self.owns_service: raise SyncError('请在桌面设置中修改配对码')
                if code!=self.config['code']:
                    self.disconnect(); self.service.close(); self.config['code']=code
                    self.service=Service(self.data,self.config,self.notify,discovery=self.discovery,scan_cache=self.cache)
                self.config.update(name=name,parallel_files=parallel,parallel_files_custom=True); self.save(); return
            if action=='clear-backups':
                self.idle(); project=self.config['projects'].get(value.get('project'))
                if value.get('project') and not project: raise SyncError('项目已移除，请重新选择')
                self.background('正在清理备份',lambda:clear_backups(self.data,project['path'] if project else None)); return
            if action=='restore':
                self.idle(); name=value['id']
                if not isinstance(name,str) or len(name)!=32 or any(c not in '0123456789abcdef' for c in name): raise SyncError('备份编号无效')
                self.background('正在恢复备份',lambda:restore(self.data/'backups'/name/'journal.json')); self.scan_pair=None; return
        raise SyncError('操作无效')

    def close(self):
        if self.stop.is_set(): return
        if self.owns_service: self.disconnect()
        self.cancel.set(); self.stop.set()
        if self.owns_service: self.service.close()
        elif self.previous_notify: self.service.notify=self.previous_notify

class BrowserServer(ThreadingHTTPServer):
    daemon_threads=True
    def __init__(self,model,port=0):
        self.model=model; self.token=secrets.token_urlsafe(32)
        super().__init__(('127.0.0.1',port),BrowserHandler)
        self.origin=f'http://127.0.0.1:{self.server_port}'
        self.url=self.origin+'/#'+self.token

class BrowserHandler(BaseHTTPRequestHandler):
    def log_message(self,*args): pass
    def setup(self):
        super().setup(); self.connection.settimeout(10)
    def valid_host(self):
        return self.headers.get('Host')==self.server.origin.removeprefix('http://')
    def allowed(self):
        origin=self.headers.get('Origin')
        return self.valid_host() and (not origin or origin==self.server.origin) and hmac.compare_digest(
            self.headers.get('X-LPS-Token','').encode('utf-8'),self.server.token.encode('utf-8'))
    def reply(self,status,body,kind='application/json; charset=utf-8'):
        if not isinstance(body,bytes): body=json.dumps(body,ensure_ascii=False).encode('utf-8')
        self.send_response(status); self.send_header('Content-Type',kind); self.send_header('Content-Length',str(len(body)))
        self.send_header('Cache-Control','no-store'); self.send_header('X-Content-Type-Options','nosniff')
        self.send_header('Content-Security-Policy',"default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self'; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'")
        self.end_headers(); self.wfile.write(body)
    def do_GET(self):
        if not self.valid_host(): self.reply(403,{'error':'访问被拒绝'}); return
        path=urlsplit(self.path).path
        if path=='/favicon.ico': self.reply(204,b'','image/x-icon'); return
        try:
            if path.startswith('/api/'):
                if not self.allowed(): self.reply(403,{'error':'请从软件重新打开网页版'}); return
                if path=='/api/state': self.reply(200,self.server.model.snapshot()); return
                if path=='/api/incoming':
                    from urllib.parse import parse_qs
                    query=parse_qs(urlsplit(self.path).query); page=max(0,int(query.get('page',['0'])[0]))
                    with self.server.model.service.lock:
                        job=self.server.model.service.jobs[query.get('id',[''])[0]]
                        actions=job['plan']['actions']
                        self.reply(200,{'actions':actions[page*100:(page+1)*100],'total':len(actions)})
                    return
                if path=='/api/changes':
                    value=self.server.model.preview
                    if not value: self.reply(200,{'actions':[],'total':0}); return
                    from urllib.parse import parse_qs
                    query=parse_qs(urlsplit(self.path).query); page=max(0,int(query.get('page',['0'])[0]))
                    rows=value['rows']; self.reply(200,{'actions':rows[page*100:(page+1)*100],'total':len(rows)}); return
            assets={'/':'web/index.html','/app.js':'web/app.js','/style.css':'web/style.css'}
            if path in assets:
                kinds={'/':'text/html; charset=utf-8','/app.js':'text/javascript; charset=utf-8','/style.css':'text/css; charset=utf-8'}
                self.reply(200,(ASSETS/assets[path]).read_bytes(),kinds[path]); return
            if path.startswith('/icons/') and path.endswith('.svg'):
                name=path.removeprefix('/icons/')
                if '/' not in name and '\\' not in name and (ASSETS/'lucide'/name).is_file():
                    self.reply(200,(ASSETS/'lucide'/name).read_bytes(),'image/svg+xml'); return
            self.reply(404,{'error':'页面不存在'})
        except (SyncError,ValueError,KeyError) as error: self.reply(400,{'error':str(error)})
        except Exception: self.reply(500,{'error':'操作失败，请重试'})
    def do_POST(self):
        if not self.allowed():
            # Drain a bounded request body before closing so the rejection is
            # delivered reliably instead of an unread-body TCP reset
            try:
                length=int(self.headers.get('Content-Length','0'))
                if 0<length<=2*1024*1024: self.rfile.read(length)
            except (ValueError,OSError): pass
            self.reply(403,{'error':'访问被拒绝'}); return
        if urlsplit(self.path).path!='/api/action': self.reply(404,{}); return
        try:
            if self.headers.get('Content-Type','').split(';')[0]!='application/json': raise SyncError('请求格式无效')
            length=int(self.headers.get('Content-Length','0'))
            if not 0<length<=2*1024*1024: raise SyncError('请求大小无效')
            value=json.loads(self.rfile.read(length))
            self.server.model.command(value['action'],value.get('value',{})); self.reply(200,{'ok':True})
        except (SyncError,ValueError,KeyError,TypeError) as error: self.reply(400,{'error':str(error)})
        except Exception: self.reply(500,{'error':'操作失败，请重试'})

class NativePicker:
    def __init__(self,root): self.root=root; self.requests=queue.Queue(); self.root.after(50,self.pump)
    def submit(self,fn): self.requests.put((fn,threading.Event(),[]))
    def __call__(self,kind):
        done=threading.Event(); result=[]; self.requests.put((kind,done,result))
        if not done.wait(600): raise SyncError('文件选择超时')
        if isinstance(result[0],Exception): raise result[0]
        return result[0]
    def pump(self):
        from tkinter import filedialog
        try:
            kind,done,result=self.requests.get_nowait()
            try:
                self.root.attributes('-topmost',True)
                result.append(kind() if callable(kind) else filedialog.askopenfilename(parent=self.root,title='选择要发送的文件') if kind=='file' else
                              filedialog.askdirectory(parent=self.root,title='选择文件夹',mustexist=True))
            except Exception as error: result.append(error)
            finally: self.root.attributes('-topmost',False); done.set()
        except queue.Empty: pass
        self.root.after(50,self.pump)

def open_desktop(app):
    if getattr(app,'browser_server',None): webbrowser.open(app.browser_server.url); return
    picker=NativePicker(app.root)
    model=BrowserClient(app.data,app.args,picker,app.service)
    model.desktop=app
    model.client=app.client; model.peer=app.peer_info; model.session=app.connection_session
    model.address=app.address.get(); model.last_seen=time.monotonic()
    server=BrowserServer(model); app.browser_server=server; app.browser_model=model
    threading.Thread(target=server.serve_forever,daemon=True).start(); webbrowser.open(server.url)
    def watch():
        if model.stop.is_set():
            threading.Thread(target=lambda:(server.shutdown(),server.server_close()),daemon=True).start()
            app.browser_server=None; app.browser_model=None
        else:
            if not model.busy and not getattr(model,'desktop_sync_pending',False) and app.client is not model.client:
                model.client=app.client; model.peer=app.peer_info; model.session=app.connection_session
                model.address=app.address.get(); model.last_seen=time.monotonic(); model.connection_generation+=1
                model.preview=None; model.scan_pair=None
            app.root.after(500,watch)
    app.root.after(500,watch)

def run(args):
    import tkinter as tk
    from tkinter import messagebox
    root=tk.Tk(); root.withdraw(); model=None; server=None
    try:
        data=args.data or str(Path(os.environ.get('LOCALAPPDATA',Path.home()))/'LanProjectSync')
        model=BrowserClient(data,args,NativePicker(root)); server=BrowserServer(model,args.web_port)
        threading.Thread(target=server.serve_forever,daemon=True).start(); webbrowser.open(server.url)
        def watch():
            if model.stop.is_set(): root.quit()
            else: root.after(250,watch)
        root.after(250,watch)
        root.mainloop()
    except Exception as error: messagebox.showerror('网页版启动失败',str(error),parent=root)
    finally:
        if server: server.shutdown(); server.server_close()
        if model: model.close()
        root.destroy()
