"""Authenticated TLS service, discovery and approval-bound transfers."""
import datetime
from concurrent.futures import ThreadPoolExecutor, as_completed
import gzip
import io
import hashlib
import hmac
import http.client
import json
import os
import re
import secrets
import shutil
import socket
import ssl
import threading
import time
import uuid
from contextlib import contextmanager
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from urllib.parse import urlsplit, parse_qs, quote
from .core import (ScanManifest, SyncError, canonical, atomic_json, scan, scope, equivalent, ManifestCache,
                   validate_plan, safe_path, summary, apply, digest_file,
                   prepare_backups, transfer_stage_dir, transfer_stage_path, is_link,
                   build_plan, scan_selected_file, scan_selected_directory, relative, staged_identity, staged_path_cached)

PORT = 47831
DISCOVERY_PORT = 47832
CHUNK = 1024 * 1024
MAX_PARALLEL_FILES = 16
DEFAULT_PARALLEL_FILES = 16
PARALLEL_FILE_THRESHOLD = 4
FILE_TRANSFER_TIMEOUT = 1800
FILE_TRANSFER_RETRIES = 3
JSON_LIMIT = 64 * 1024 * 1024
JOB_WIRE_LIMIT = 256 * 1024 * 1024
JOB_JSON_LIMIT = 512 * 1024 * 1024
BATCH_FILE_MAX = 256 * 1024
BATCH_BYTES = 8 * 1024 * 1024
BATCH_FILES = 256
BATCH_WIRE_LIMIT = BATCH_BYTES + 1024 * 1024
STREAM_DIGEST = '0' * 64
TERMINAL = {'complete', 'rejected', 'cancelled', 'failed', 'expired'}
CONNECTION_TTL = 12
HEARTBEAT_INTERVAL = 4
DISCOVERY_REPLY_INTERVAL = 2

def _same_root(left, right):
    return os.path.normcase(os.path.realpath(Path(left).absolute())) == os.path.normcase(os.path.realpath(Path(right).absolute()))

def register_transfer_stage(data, job_id, root, plan, kind='project'):
    """Create a recoverable same-volume staging folder inside the project root."""
    root = Path(root).absolute()
    if not root.is_dir() or is_link(root):
        raise SyncError('项目目录不可写入')
    stage_dir = transfer_stage_dir(root, job_id)
    if stage_dir.exists() or stage_dir.is_symlink():
        raise SyncError('传输暂存目录已存在，请清理后重试')
    required = summary(plan)['bytes']
    if shutil.disk_usage(root).free < required + 16 * CHUNK:
        raise SyncError('项目所在磁盘空间不足')
    metadata = Path(data) / 'staging' / job_id
    metadata.mkdir(parents=True, exist_ok=True)
    atomic_json(metadata / 'external.json', {'job_id': job_id, 'root': str(root), 'kind': kind})
    try:
        stage_dir.mkdir()
    except Exception:
        shutil.rmtree(metadata, ignore_errors=True)
        raise
    return stage_dir

def cleanup_transfer_stage(data, job_id, expected_root=None, allowed_roots=None):
    """Remove only a registered staging folder whose root is trusted by the caller."""
    metadata = Path(data) / 'staging' / job_id
    manifest = metadata / 'external.json'
    if not manifest.is_file():
        return False
    try:
        record = json.loads(manifest.read_text('utf-8'))
        if not isinstance(record, dict):
            return False
        root_text = record.get('root')
        if record.get('job_id') != job_id or not isinstance(root_text, str):
            return False
        if expected_root is not None and not _same_root(root_text, expected_root):
            return False
        if allowed_roots is not None and not any(_same_root(root_text, candidate) for candidate in allowed_roots):
            return False
        folder = transfer_stage_dir(root_text, job_id)
        if not _same_root(folder.parent, root_text):
            return False
        if folder.is_symlink():
            folder.unlink()
        elif folder.exists():
            if is_link(folder): folder.unlink()
            else: shutil.rmtree(folder)
        return True
    except (OSError, ValueError, TypeError, SyncError):
        return False

def cleanup_stale_transfer_stages(data, projects):
    """Clean interrupted transfers left by a previous app run."""
    staging = Path(data) / 'staging'
    if not staging.is_dir():
        return
    allowed_roots = [p.get('path') for p in projects.values() if isinstance(p, dict) and p.get('path')]
    for metadata in staging.iterdir():
        if not metadata.is_dir() or not re.fullmatch(r'[0-9a-f]{32}', metadata.name):
            continue
        external_manifest = metadata / 'external.json'
        record = None
        if external_manifest.is_file() and not external_manifest.is_symlink():
            try: record = json.loads(external_manifest.read_text('utf-8'))
            except (OSError, ValueError): pass
        if (isinstance(record, dict) and record.get('kind') in ('single-file', 'single-directory')
                and isinstance(record.get('root'), str)):
            allowed_roots.append(record['root'])
        cleaned = cleanup_transfer_stage(data, metadata.name, allowed_roots=allowed_roots)
        if external_manifest.exists() and not cleaned:
            # Keep the recovery pointer if the project is no longer registered or cannot be trusted.
            continue
        # No request can still be active during service startup; app-local staging is disposable.
        shutil.rmtree(metadata, ignore_errors=True)
        backup_folder = Path(data) / 'backups' / metadata.name
        if not (backup_folder / 'journal.json').exists():
            shutil.rmtree(backup_folder, ignore_errors=True)
    backups = Path(data) / 'backups'
    if backups.is_dir():
        for folder in backups.iterdir():
            if folder.is_dir() and re.fullmatch(r'[0-9a-f]{32}', folder.name) and not (folder / 'journal.json').exists():
                shutil.rmtree(folder, ignore_errors=True)

def configured_parallel_files(value, default=DEFAULT_PARALLEL_FILES):
    if type(value) is not int:
        value=default
    return max(1,min(MAX_PARALLEL_FILES,value))

def merge_rules(*groups):
    rules=[]
    for group in groups:
        if not isinstance(group,list) or any(not isinstance(p,str) or len(p)>512 for p in group):
            raise SyncError('排除规则无效')
        rules.extend(group)
    rules=list(dict.fromkeys(rules))
    if len(rules)>256: raise SyncError('排除规则最多 256 条')
    return rules

def discovery_identity(packet,key,own_id,now=None):
    if not isinstance(packet,dict) or not isinstance(packet.get('data'),dict): return None
    msg=packet['data']; now=time.time() if now is None else now
    if not (isinstance(msg.get('id'),str) and 1<=len(msg['id'])<=64 and isinstance(msg.get('name'),str) and 1<=len(msg['name'])<=80
            and isinstance(msg.get('port'),int) and 1024<=msg['port']<=65535 and isinstance(msg.get('time'),(int,float))): return None
    if not abs(now-msg['time'])<20 or msg['id']==own_id: return None
    proof=packet.get('mac','')
    verified=isinstance(proof,str) and hmac.compare_digest(proof,hmac.new(key,canonical(msg),hashlib.sha256).hexdigest())
    return dict(msg,verified=verified,reply=msg.get('reply') is True)

def discovery_packet(config,key,reply=False,now=None):
    message={'id':config['id'],'name':config['name'],'port':config['port'],
             'time':int(time.time() if now is None else now)}
    if reply: message['reply']=True
    proof=hmac.new(key,canonical(message),hashlib.sha256).hexdigest()
    return canonical({'data':message,'mac':proof})

def connection_active(record,now=None):
    now=time.time() if now is None else now
    seen=record.get('connection_seen')
    return (isinstance(seen,(int,float)) and bool(record.get('connection_session'))
            and 0 <= now-seen < CONNECTION_TTL)

def mac(key, text):
    return hmac.new(key, text.encode('utf-8'), hashlib.sha256).hexdigest()

def key_for(code):
    return hashlib.sha256(('LanProjectSync-v1:' + code.strip()).encode()).digest()

def certificate(folder):
    from cryptography import x509
    from cryptography.x509.oid import NameOID
    from cryptography.hazmat.primitives import hashes, serialization
    from cryptography.hazmat.primitives.asymmetric import rsa
    folder = Path(folder); folder.mkdir(parents=True, exist_ok=True)
    cert, private = folder / 'device.crt', folder / 'device.key'
    if not cert.exists() or not private.exists():
        key = rsa.generate_private_key(public_exponent=65537, key_size=2048)
        name = x509.Name([x509.NameAttribute(NameOID.COMMON_NAME, 'LanProjectSync')])
        now = datetime.datetime.now(datetime.timezone.utc)
        c = (x509.CertificateBuilder().subject_name(name).issuer_name(name).public_key(key.public_key())
             .serial_number(x509.random_serial_number()).not_valid_before(now - datetime.timedelta(days=1))
             .not_valid_after(now + datetime.timedelta(days=3650)).sign(key, hashes.SHA256()))
        private.write_bytes(key.private_bytes(serialization.Encoding.PEM, serialization.PrivateFormat.PKCS8, serialization.NoEncryption()))
        cert.write_bytes(c.public_bytes(serialization.Encoding.PEM))
    der = ssl.PEM_cert_to_DER_cert(cert.read_text('ascii'))
    return cert, private, hashlib.sha256(der).hexdigest()

class Service:
    def __init__(self, data, config, notify=lambda *args: None, port=None, discovery=True, scan_cache=None):
        self.data, self.config, self.notify = Path(data), config, notify
        self.scan_cache = scan_cache or ManifestCache(self.data / 'scan-cache.sqlite3')
        self.key = key_for(config['code'])
        self.jobs, self.project_locks, self.nonces = {}, set(), {}
        self.lock = threading.RLock(); self.stop = threading.Event()
        cert, private, self.fingerprint = certificate(self.data)
        cleanup_stale_transfer_stages(self.data, config.get('projects', {}))
        context = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
        context.minimum_version = ssl.TLSVersion.TLSv1_2
        context.load_cert_chain(cert, private)
        service = self
        class Handler(BaseHTTPRequestHandler):
            protocol_version = 'HTTP/1.1'
            def log_message(self, *args): pass
            def handle(self):
                try: super().handle()
                except (ConnectionResetError, BrokenPipeError, ssl.SSLError, TimeoutError):
                    # Clients may close an idle keep-alive TLS socket between files.
                    pass
            def setup(self):
                super().setup()
                self.connection.setsockopt(socket.IPPROTO_TCP,socket.TCP_NODELAY,1)
                self.connection.settimeout(120)
            def do_GET(self): self.handle_api()
            def do_POST(self): self.handle_api()
            def do_PUT(self): self.handle_api()
            def reply(self, status, obj):
                body = canonical(obj)
                large_response = self.headers.get('X-Large-Manifests') == '1' and (
                    self.path.startswith('/manifest/') or self.path.startswith('/jobs/'))
                response_limit = JOB_JSON_LIMIT if large_response else JSON_LIMIT
                wire_limit = JOB_WIRE_LIMIT if large_response else JSON_LIMIT
                if len(body) > response_limit:
                    status = 413
                    body = canonical({'error': '响应清单过大，请缩小范围'})
                encoding = None
                if len(body) >= 4096 and 'gzip' in self.headers.get('Accept-Encoding', '').lower():
                    compressed = gzip.compress(body, compresslevel=1, mtime=0)
                    if len(compressed) < len(body):
                        body = compressed
                        encoding = 'gzip'
                if len(body) > wire_limit:
                    status = 413; encoding = None
                    body = canonical({'error': '响应清单过大，请缩小范围'})
                keep_alive = not self.close_connection and self.headers.get('Connection', '').lower() != 'close'
                self.send_response(status)
                self.send_header('Content-Type', 'application/json; charset=utf-8')
                if encoding:
                    self.send_header('Content-Encoding', encoding)
                self.send_header('Content-Length', str(len(body)))
                nonce = self.headers.get('X-Nonce', '')
                proof = mac(service.key, f'{nonce}|{status}|{hashlib.sha256(body).hexdigest()}|{service.fingerprint}')
                self.send_header('X-Proof', proof)
                self.send_header('Connection', 'keep-alive' if keep_alive else 'close')
                self.end_headers(); self.wfile.write(body)
                self.close_connection = not keep_alive
            def handle_api(self):
                try:
                    ts, nonce = self.headers.get('X-Time', ''), self.headers.get('X-Nonce', '')
                    sha = self.headers.get('X-Digest', '')
                    if abs(time.time() - float(ts)) > 120 or len(nonce) != 32:
                        raise SyncError('认证时间无效，请检查两台设备的系统时间')
                    expected = mac(service.key, f'{self.command}|{self.path}|{ts}|{nonce}|{sha}')
                    if not hmac.compare_digest(expected, self.headers.get('X-Auth', '')):
                        self.reply(403, {'error': '配对码不一致'}); return
                    with service.lock:
                        service.nonces = {k:v for k,v in service.nonces.items() if v > time.time() - 130}
                        if nonce in service.nonces: raise SyncError('拒绝重复请求')
                        service.nonces[nonce] = time.time()
                    length = int(self.headers.get('Content-Length', '0'))
                    if length < 0: raise SyncError('无效请求长度')
                    parsed = urlsplit(self.path); route = parsed.path
                    job_request = self.command == 'POST' and route == '/jobs'
                    if job_request: self.connection.settimeout(FILE_TRANSFER_TIMEOUT)
                    if route.startswith('/jobs/') and route.count('/') == 3 and route.endswith('/file'):
                        # File bodies and responses can take much longer than
                        # the idle/API timeout on slow disks or large projects.
                        self.connection.settimeout(FILE_TRANSFER_TIMEOUT)
                    if self.command == 'PUT' and route.endswith('/file'):
                        service.receive(self, route.split('/')[2], parse_qs(parsed.query).get('path', [''])[0], length, sha)
                        return
                    if self.command == 'PUT' and route.startswith('/jobs/') and route.count('/') == 3 and route.endswith('/batch'):
                        self.connection.settimeout(FILE_TRANSFER_TIMEOUT)
                        service.receive_batch(self,route.split('/')[2],length,sha)
                        return
                    wire_limit = JOB_WIRE_LIMIT if job_request else JSON_LIMIT
                    if length > wire_limit:
                        self.close_connection = True
                        raise SyncError('申请清单过大，请分批发送')
                    body = self.rfile.read(length)
                    if len(body) != length or hashlib.sha256(body).hexdigest() != sha:
                        raise SyncError('请求校验失败')
                    encoding = self.headers.get('Content-Encoding', '').lower()
                    if encoding == 'gzip':
                        with gzip.GzipFile(fileobj=io.BytesIO(body)) as compressed:
                            body = compressed.read((JOB_JSON_LIMIT if job_request else JSON_LIMIT) + 1)
                    elif encoding:
                        raise SyncError('不支持的请求压缩格式')
                    if len(body) > (JOB_JSON_LIMIT if job_request else JSON_LIMIT):
                        raise SyncError('申请清单解压后过大，请分批发送')
                    value = json.loads(body) if body else {}
                    if route == '/info' and self.command == 'GET':
                        service.remember_peer(value, self.client_address[0])
                        self.reply(200, {'version': 1, 'id': service.config['id'], 'name': service.config['name'],
                                         'projects': [{'id': k, 'name': v['name'], 'excludes':v.get('excludes',[])} for k,v in service.config['projects'].items()],
                                         'parallel_files': configured_parallel_files(service.config.get('parallel_files',DEFAULT_PARALLEL_FILES)),
                                         'capabilities': {'idempotent_jobs': True, 'compact_jobs': True,'fast_send':True,'batch_files':True,'phase_progress':True}})
                    elif route == '/progress' and self.command == 'GET':
                        with service.lock: current=dict(getattr(service,'stage_progress',{}))
                        current['age']=max(0,time.monotonic()-current.get('updated',0))
                        self.reply(200,current)
                    elif route == '/progress' and self.command == 'POST':
                        service.accept_progress(value)
                        self.reply(200,{'ok':True})
                    elif route.startswith('/manifest/') and self.command == 'GET':
                        project = service.project(route.split('/')[2])
                        extra=json.loads(parse_qs(parsed.query).get('excludes',['[]'])[0])
                        rules=merge_rules(project.get('excludes',[]),extra)
                        workers=configured_parallel_files(service.config.get('parallel_files',DEFAULT_PARALLEL_FILES))
                        manifest = service.scan_project(project['path'],rules,workers)
                        self.reply(200, {'manifest': manifest, 'skipped_names': getattr(manifest,'skipped_names',[])})
                    elif route == '/jobs' and self.command == 'POST':
                        value['peer'] = self.client_address[0]
                        self.reply(200, service.request(value))
                    elif route.startswith('/jobs/'):
                        bits = route.split('/'); job_id = bits[2]
                        if len(bits) == 3 and self.command == 'GET':
                            self.reply(200, service.status(job_id))
                        elif len(bits) == 4 and bits[3] == 'file' and self.command == 'GET':
                            service.send_file(self, job_id, parse_qs(parsed.query).get('path', [''])[0])
                        elif len(bits) == 4 and bits[3] == 'commit' and self.command == 'POST':
                            service.commit(job_id, self.headers.get('X-Grant', '')); self.reply(200, service.status(job_id))
                        elif len(bits) == 4 and bits[3] == 'finish' and self.command == 'POST':
                            job = service.authorized(job_id, self.headers.get('X-Grant', ''), 'pull')
                            service.finish(job, 'complete', '对端已完成接收'); self.reply(200, service.status(job_id))
                        elif len(bits) == 4 and bits[3] == 'cancel' and self.command == 'POST':
                            service.cancel(job_id); self.reply(200, service.status(job_id))
                        else: self.reply(404, {'error': '接口不存在'})
                    else: self.reply(404, {'error': '接口不存在'})
                except Exception as e:
                    self.close_connection = True
                    try: self.reply(400, {'error': str(e)})
                    except (OSError, ssl.SSLError): pass
        self.server = ThreadingHTTPServer(('0.0.0.0', config.get('port', PORT) if port is None else port), Handler)
        self.server.daemon_threads = True
        self.server.socket = context.wrap_socket(self.server.socket, server_side=True)
        self.port = self.server.server_port
        self.discovered = {}
        threading.Thread(target=self.server.serve_forever, daemon=True).start()
        threading.Thread(target=self.maintenance, daemon=True).start()
        if discovery: threading.Thread(target=self.discovery, daemon=True).start()

    def remember_peer(self, identity, host):
        if not isinstance(identity, dict): return
        peer_id, name, port = identity.get('id'), identity.get('name'), identity.get('port')
        if (not isinstance(peer_id, str) or not 1 <= len(peer_id) <= 64 or peer_id == self.config['id']
                or not isinstance(name, str) or not name.strip() or len(name) > 80
                or type(port) is not int or not 1024 <= port <= 65535): return
        now = time.time()
        announce = identity.get('announce') is True
        session = identity.get('session')
        connected = identity.get('connected')
        valid_session = isinstance(session,str) and 16 <= len(session) <= 64
        with self.lock:
            previous = self.discovered.get(peer_id, {})
            closed = previous.get('closed_sessions', [])
            stale = valid_session and session in closed
            new_session = connected is True and valid_session and previous.get('connection_session') != session
            notify_peer = announce and not stale and (new_session or now - previous.get('connection_notice_at', 0) >= 5)
            notify_disconnect=connected is False and valid_session and previous.get('connection_session')==session
            record = dict(previous, id=peer_id, name=name.strip(), host=host, port=port,
                          seen=now, verified=True)
            if announce and not stale:
                record['connected_at'] = now
                if notify_peer: record['connection_notice_at'] = now
            if connected is True and valid_session and not stale:
                record['connection_session'] = session
                record['connection_seen'] = now
                record['last_connection_at'] = now
                record.pop('connection_ended_at',None)
            elif connected is False and valid_session and previous.get('connection_session') == session:
                record.pop('connection_session',None)
                record.pop('connection_seen',None)
                record['closed_sessions'] = [*closed, session][-16:]
                record['connection_ended_at'] = now
                record['last_connection_at'] = now
            self.discovered[peer_id] = record
        self.notify('device', None)
        if notify_disconnect: self.notify('peer-disconnected',{'id':peer_id,'session':session,'at':now})
        if notify_peer:
            self.notify('peer-connected', {'id': peer_id, 'name': name.strip(), 'host': host, 'port': port,
                                         'session':session if valid_session else None})

    def accept_progress(self,value):
        phases={'walk','files','request','peer-wait','approval','backup','transfer','verify','apply','apply-wait','complete','idle'}
        if (not isinstance(value,dict) or value.get('phase') not in phases
                or not isinstance(value.get('task_id'),str) or not re.fullmatch('[0-9a-f]{32}',value['task_id'])
                or any(type(value.get(k)) is not int or not 0<=value[k]<=2**63-1 for k in ('done','total'))
                or not isinstance(value.get('path',''),str) or len(value.get('path',''))>4096
                or type(value.get('speed',0)) not in (int,float) or not 0<=value.get('speed',0)<=2**63-1):
            raise SyncError('进度信息无效')
        record={key:value.get(key,0 if key=='speed' else '') for key in ('task_id','phase','done','total','path','speed')}
        record['seen']=time.monotonic()
        self.notify('peer-progress',record)

    def stage(self,phase,done=0,total=0,path='',speed=0):
        with self.lock:
            self.stage_progress={'phase':phase,'done':done,'total':total,'path':path,'speed':speed,'updated':time.monotonic()}

    def scan_project(self, root, patterns=(), workers=DEFAULT_PARALLEL_FILES,cancel=None):
        scan_id=uuid.uuid4().hex
        def report(phase,done,total,path):
            self.stage(phase,done,total,path)
            self.notify('scan-progress',{'scan_id':scan_id,'phase':phase,'done':done,'total':total,'path':path})
        try:
            return scan(root,patterns,cancel=cancel,workers=workers,cache=self.scan_cache,progress=report)
        except Exception:
            report('complete',0,0,'')
            raise

    def project(self, project_id):
        project = self.config['projects'].get(project_id)
        if not project: raise SyncError('对端尚未登记该项目')
        for record in (self.data/'backups').glob('*/journal.json'):
            j = json.loads(record.read_text('utf-8'))
            if j['root'] == str(Path(project['path']).absolute()) and j['state'] in ('applying','restoring','recovery_required'):
                raise SyncError('该项目存在中断事务，请先在“历史”中检查并恢复')
        return project

    def request(self, value):
        if value.get('direction') not in ('push','pull'): raise SyncError('方向无效')
        request_id=value.get('request_id')
        if request_id is not None and (not isinstance(request_id,str) or not re.fullmatch(r'[0-9a-f]{32}',request_id)):
            raise SyncError('申请编号无效')
        plan = value['plan']
        if value.get('plan_format') == 'compact-v1':
            if not isinstance(plan, dict) or set(plan) != {'source','target','selections','mirror'}:
                raise SyncError('精简清单格式无效')
            plan = build_plan(plan['source'],plan['target'],plan['selections'],plan['mirror'])
            value = dict(value,plan=plan)
        elif value.get('plan_format') is not None:
            raise SyncError('不支持的申请清单格式')
        fast_send=value.get('fast_send',False)
        if type(fast_send) is not bool or fast_send and (value.get('kind') not in ('single-file','single-directory') or value['direction'] != 'push'):
            raise SyncError('快速发送请求无效')
        validate_plan(plan,allow_deferred=fast_send)
        if not plan['actions']: raise SyncError('无需同步')
        kind=value.get('kind','project')
        if kind == 'single-file':
            if value['direction'] != 'push' or plan['mirror'] or len(plan['selections']) != 1:
                raise SyncError('单文件请求无效')
            name=plan['selections'][0]
            if '/' in name or '\\' in name or set(plan['source']) != {name} or plan['source'][name]['kind'] != 'file' or plan['target']:
                raise SyncError('单文件清单无效')
            if len(plan['actions']) != 1 or plan['actions'][0]['op'] != 'copy':
                raise SyncError('单文件操作无效')
            project=None; rules=[]; root=None
        elif kind == 'single-directory':
            if value['direction'] != 'push' or plan['mirror'] or len(plan['selections']) != 1:
                raise SyncError('目录请求无效')
            name=relative(value.get('directory_name'))
            if ('/' in name or '\\' in name or plan['selections'] != [name] or plan['target']
                    or plan['source'].get(name, {}).get('kind') != 'dir'
                    or any(path != name and not path.startswith(name + '/') for path in plan['source'])):
                raise SyncError('目录清单无效')
            project=None; rules=[]; root=None
        elif kind == 'project':
            project = self.project(value['project'])
            rules=merge_rules(project.get('excludes',[]),value.get('excludes',[]))
            # The receiving side verifies this snapshot when the user approves.
            # Scanning here keeps the POST /jobs connection open for a full walk,
            # then approval immediately repeats the same scan after the wait.
            root=project['path']
        else:
            raise SyncError('请求类型无效')
        with self.lock:
            if request_id:
                existing=next((job for job in self.jobs.values()
                               if job.get('request_id')==request_id
                               and job.get('requester_id')==value.get('requester_id')),None)
                if existing: return {'id':existing['id'],'state':existing['state']}
            if sum(j['state'] not in TERMINAL for j in self.jobs.values()) >= 20:
                raise SyncError('待处理请求过多')
            job_id = uuid.uuid4().hex
            job = dict(value, kind=kind, id=job_id, state='waiting', created=time.time(), touched=time.time(),
                       grant='', message='等待对端人工批准', cancel=threading.Event(), applying=False,
                       busy=0, active_files=set(), lock_owned=False, lock_keys=[], root=root, excludes=rules,
                       apply_progress=None,
                       verified_staged={},
                       copy_names={action['path'] for action in plan['actions'] if action['op']=='copy'})
            job['project']=value.get('project') if kind=='project' else None
            if kind=='single-file': job['filename']=name
            if kind=='single-directory': job['directory_name']=name
            self.jobs[job_id] = job
        self.stage('approval')
        self.notify('incoming', job_id)
        return {'id': job_id, 'state': 'waiting'}

    def status(self, job_id):
        with self.lock:
            job = self.jobs[job_id]
            result = {k: job[k] for k in ('id','state','message','grant','direction','project','created')}
            result['apply_progress'] = dict(job['apply_progress']) if job.get('apply_progress') else None
            if job.get('kind') == 'single-directory' and job['state'] == 'approved':
                path_filter=job.get('approved_filter')
                result.update(path_filter if path_filter is not None else {'copy_paths':list(job['copy_names'])})
            return result

    def _standalone_path_locks(self, root, name):
        target=Path(root).resolve() / name
        target_key='@path:'+os.path.normcase(os.path.realpath(target))
        keys=[target_key]
        for project_id, project in self.config.get('projects',{}).items():
            try: project_root=Path(project['path']).resolve()
            except (KeyError, OSError, TypeError): continue
            if target.is_relative_to(project_root) or project_root.is_relative_to(target):
                keys.append(project_id)
        return list(dict.fromkeys(keys))

    def approve(self, job_id, destination=None):
        job=self.jobs[job_id]
        self.stage('walk')
        def report(phase,done,total,path):
            self.stage(phase,done,total,path)
            self.notify('apply-progress',dict(job_id=job_id,phase=phase,done=done,total=total,path=path))
        single_file=job.get('kind')=='single-file'
        single_directory=job.get('kind')=='single-directory'
        standalone=single_file or single_directory
        if standalone:
            if not isinstance(destination,str) or not destination.strip(): raise SyncError('请选择接收文件夹')
            chosen=Path(destination).expanduser().absolute()
            if not chosen.is_dir() or is_link(chosen): raise SyncError('接收文件夹无效')
            root=chosen.resolve()
            name=job['filename'] if single_file else job['directory_name']
            lock_keys=self._standalone_path_locks(root,name)
            with self.lock:
                if job['state'] != 'waiting': raise SyncError('请求已失效')
                if any(key in self.project_locks for key in lock_keys): raise SyncError('目标位置正在同步，请稍后再试')
                self.project_locks.update(lock_keys)
                job.update(state='checking',root=str(root),lock_keys=lock_keys,lock_owned=True)
            try:
                current=(scan_selected_file(root,name,job['cancel']) if single_file else
                         scan_selected_directory(root,name,cancel=job['cancel'],cache=self.scan_cache,progress=report))
                plan=build_plan(job['plan']['source'],current,[name])
                if not plan['actions']: raise SyncError('目标内容相同，无需传输')
                job['plan']=plan
                job['copy_names']={action['path'] for action in plan['actions'] if action['op']=='copy'}
                if job.get('plan_format') == 'compact-v1' and len(job['copy_names']) > 4096:
                    skipped=[path for path,entry in plan['source'].items()
                             if entry['kind']=='file' and path not in job['copy_names']]
                    if len(skipped) < len(job['copy_names']):
                        job['approved_filter']={'skip_paths':skipped}
                prepare_backups(root,plan,self.data/'backups'/job_id,
                                single_file=single_file,scan_cache=self.scan_cache,scan_progress=report,
                                single_directory=single_directory,cancel=job['cancel'],
                                allow_deferred=job.get('fast_send',False))
                register_transfer_stage(self.data,job_id,root,plan,kind=job['kind'])
                with self.lock:
                    if job['cancel'].is_set(): raise SyncError('请求已取消')
                    job.update(state='approved',grant=secrets.token_hex(32),touched=time.time(),message='已批准，等待传输')
                self.stage('transfer',0,summary(plan)['bytes'])
                self.notify('update',job_id)
            except Exception as e:
                self.finish(job,'failed',str(e)); raise
            return
        with self.lock:
            job = self.jobs[job_id]
            if job['state'] != 'waiting': raise SyncError('请求已失效')
            if job['project'] in self.project_locks: raise SyncError('该项目正在同步，请稍后批准')
            self.project_locks.add(job['project']); job['lock_keys']=[job['project']]; job['lock_owned'] = True; job['state'] = 'checking'
        try:
            expected = job['plan']['target'] if job['direction'] == 'push' else job['plan']['source']
            workers=configured_parallel_files(self.config.get('parallel_files',DEFAULT_PARALLEL_FILES))
            current = scope(self.scan_project(job['root'],job['excludes'],workers,job['cancel']),
                            job['plan']['selections'])
            if not equivalent(current, expected): raise SyncError('审批期间本地文件已变化，请对端重新预览')
            if job['direction'] == 'push':
                prepare_backups(job['root'], job['plan'], self.data / 'backups' / job_id,
                                job['excludes'], scan_cache=self.scan_cache,cancel=job['cancel'],scan_progress=report)
                register_transfer_stage(self.data, job_id, job['root'], job['plan'])
            with self.lock:
                if job['cancel'].is_set(): raise SyncError('请求已取消')
                job.update(state='approved', grant=secrets.token_hex(32), touched=time.time(), message='已批准，等待传输')
            self.stage('transfer',0,summary(job['plan'])['bytes'])
            self.notify('update', job_id)
        except Exception as e:
            self.finish(job, 'failed', str(e)); raise

    def authorized(self, job_id, grant, direction):
        with self.lock:
            job = self.jobs[job_id]
            if job['state'] not in ('approved', 'transferring') or job['direction'] != direction or not grant or not hmac.compare_digest(job['grant'], grant):
                raise SyncError('传输尚未批准，或授权已失效')
            if job['cancel'].is_set(): raise SyncError('操作已取消')
            job['touched'] = time.time()
            return job

    def begin_io(self, job, name):
        with self.lock:
            if job['applying']: raise SyncError('已有操作正在处理该请求')
            if name in job['active_files']: raise SyncError('该文件正在传输')
            job['active_files'].add(name); job['busy'] += 1; job['state'] = 'transferring'

    def end_io(self, job, name):
        with self.lock:
            job['active_files'].discard(name); job['busy'] = max(0,job['busy']-1); job['touched'] = time.time()
            if job['cancel'].is_set() and not job['busy']:
                self.finish(job, 'cancelled', '操作已取消')

    def receive(self, handler, job_id, name, length, sha):
        job = self.authorized(job_id, handler.headers.get('X-Grant',''), 'push')
        expected = job['plan']['source'].get(name)
        if name not in job['copy_names'] or not expected:
            raise SyncError('文件不在获批范围内')
        deferred=job.get('fast_send') is True
        if expected['size'] != length or (sha != STREAM_DIGEST if deferred else expected['sha256'] != sha): raise SyncError('文件与获批版本不一致')
        self.begin_io(job,name)
        temp = None; promoted = False
        try:
            dest = transfer_stage_path(job['root'], name, job_id)
            if shutil.disk_usage(job['root']).free < length + 16 * CHUNK: raise SyncError('项目所在磁盘空间不足')
            dest.parent.mkdir(parents=True, exist_ok=True)
            temp = dest.with_name(dest.name + '.partial'); h = hashlib.sha256(); remaining = length
            with open(temp, 'wb') as f:
                while remaining:
                    if job['cancel'].is_set(): raise SyncError('操作已取消')
                    block = handler.rfile.read(min(CHUNK, remaining))
                    if not block: raise SyncError('传输中断')
                    f.write(block); h.update(block); remaining -= len(block)
            actual=h.hexdigest()
            if not deferred and actual != sha: raise SyncError('文件传输校验失败')
            os.replace(temp, dest); promoted = True
            with self.lock:
                if deferred: expected['sha256']=actual
                if deferred: job['verified_staged'][name]=staged_identity(dest.lstat(),actual)
            handler.reply(200, {'ok': True,'sha256':actual})
        finally:
            if temp and not promoted:
                try: temp.unlink(missing_ok=True)
                except OSError: pass
            self.end_io(job,name)

    def receive_batch(self, handler, job_id, length, sha):
        job=self.authorized(job_id,handler.headers.get('X-Grant',''),'push')
        if not 4 <= length <= BATCH_WIRE_LIMIT: raise SyncError('文件批次大小无效')
        if job['cancel'].is_set(): raise SyncError('操作已取消')
        incoming=io.BytesIO(); remaining=length
        while remaining:
            if job['cancel'].is_set(): raise SyncError('操作已取消')
            block=handler.rfile.read(min(CHUNK,remaining))
            if not block: raise SyncError('传输中断')
            incoming.write(block); remaining-=len(block)
        body=incoming.getvalue()
        if len(body) != length or hashlib.sha256(body).hexdigest() != sha: raise SyncError('文件批次校验失败')
        header_size=int.from_bytes(body[:4],'big')
        if not 0 < header_size <= min(1024*1024,length-4): raise SyncError('文件批次清单无效')
        names=json.loads(body[4:4+header_size]); offset=4+header_size
        if not isinstance(names,list) or not 1 <= len(names) <= BATCH_FILES or len(set(names)) != len(names):
            raise SyncError('文件批次清单无效')
        entries=[]
        for name in names:
            expected=job['plan']['source'].get(name)
            if name not in job['copy_names'] or not expected or expected['size'] > BATCH_FILE_MAX:
                raise SyncError('文件不在获批批次范围内')
            end=offset+expected['size']
            if end > length: raise SyncError('文件批次长度无效')
            content=memoryview(body)[offset:end]; actual=hashlib.sha256(content).hexdigest()
            if not job.get('fast_send') and actual != expected['sha256']: raise SyncError('文件与获批版本不一致')
            entries.append((name,expected,content,actual)); offset=end
        if offset != length: raise SyncError('文件批次含多余数据')
        if shutil.disk_usage(job['root']).free < sum(e[1]['size'] for e in entries) + 16*CHUNK:
            raise SyncError('项目所在磁盘空间不足')
        reserved=[]; parents={}
        try:
            with self.lock:
                self.authorized(job_id,handler.headers.get('X-Grant',''),'push')
                for name in names:
                    self.begin_io(job,name); reserved.append(name)
            for name,expected,content,actual in entries:
                if job['cancel'].is_set(): raise SyncError('操作已取消')
                dest=staged_path_cached(job['root'],job_id,name,parents,create=True)
                temp=dest.with_name(dest.name+'.partial')
                try:
                    if temp.exists() and is_link(temp): raise SyncError('暂存文件不能是链接')
                    with open(temp,'wb') as stream: stream.write(content)
                    os.replace(temp,dest)
                    with self.lock:
                        if job.get('fast_send'): expected['sha256']=actual
                        job['verified_staged'][name]=staged_identity(dest.lstat(),actual)
                finally:
                    temp.unlink(missing_ok=True)
            handler.reply(200,{'ok':True,'files':len(entries)})
        finally:
            for name in reserved: self.end_io(job,name)

    def send_file(self, handler, job_id, name):
        job = self.authorized(job_id, handler.headers.get('X-Grant',''), 'pull')
        expected = job['plan']['source'].get(name)
        if not expected or name not in job['copy_names']:
            raise SyncError('文件不在获批范围内')
        self.begin_io(job,name)
        try:
            path = safe_path(job['root'], name)
            if path.stat().st_size != expected['size'] or digest_file(path) != expected['sha256']:
                raise SyncError('发送端文件已变化，请重新申请')
            handler.send_response(200); handler.send_header('Content-Length', str(expected['size']))
            handler.send_header('X-Proof', mac(self.key, f'{handler.headers.get("X-Nonce", "")}|200|{expected["sha256"]}|{self.fingerprint}'))
            keep_alive=handler.headers.get('Connection','').lower()!='close'
            handler.send_header('Connection','keep-alive' if keep_alive else 'close')
            handler.end_headers(); handler.close_connection = not keep_alive
            with open(path, 'rb') as f:
                while True:
                    if job['cancel'].is_set(): raise SyncError('操作已取消')
                    block = f.read(CHUNK)
                    if not block: break
                    handler.wfile.write(block)
        finally: self.end_io(job,name)

    def commit(self, job_id, grant):
        job = self.authorized(job_id, grant, 'push')
        with self.lock:
            if job['busy'] or job['applying']: raise SyncError('文件仍在传输')
            job['applying'] = True; job['state'] = 'applying'; job['message'] = '正在完成文件校验和写入'
            job['apply_progress'] = {'job_id':job_id,'phase':'apply-wait','done':0,
                                     'total':len(job['plan']['actions']),'path':''}

        def report_progress(phase, done, total, path):
            value={'job_id':job_id,'phase':phase,'done':done,'total':total,'path':path}
            self.stage(phase,done,total,path)
            with self.lock: job['apply_progress']=value
            now=time.monotonic()
            if done == total or now-job.get('last_progress_notice',0) >= .1:
                job['last_progress_notice']=now
                self.notify('apply-progress',value)

        try:
            record = apply(job['root'], job['plan'], self.data / 'staging' / job_id,
                           self.data / 'backups' / job_id, job['excludes'], job['cancel'],
                           lambda n,total,p: report_progress('apply',n,total,p),
                           stage_job_id=job_id, backups_prepared=True, single_file=job.get('kind')=='single-file',
                           scan_cache=self.scan_cache,
                           scan_progress=lambda phase,n,total,p: report_progress(phase,n,total,p),
                           single_directory=job.get('kind')=='single-directory',
                           verified_staged=job['verified_staged'] if job.get('fast_send') else None,
                           fast_directory=job.get('fast_send',False))
            job['record'] = record; self.finish(job, 'complete', '同步完成，旧版本已保留')
        except Exception as e:
            self.finish(job, 'failed', str(e)); raise
        finally: job['applying'] = False

    def finish(self, job, state, message):
        with self.lock:
            job.update(state=state, message=message, grant='')
            if job['lock_owned']:
                self.project_locks.difference_update(job.get('lock_keys',[]) or ([job['project']] if job.get('project') else [])); job['lock_owned'] = False
        self.stage('idle')
        self.notify('update', job['id'])
        if not job['busy']:
            if job['direction'] == 'push':
                cleanup_transfer_stage(self.data, job['id'], expected_root=job['root'])
            shutil.rmtree(self.data / 'staging' / job['id'], ignore_errors=True)
            backup_folder = self.data / 'backups' / job['id']
            if not (backup_folder / 'journal.json').exists():
                shutil.rmtree(backup_folder, ignore_errors=True)

    def cancel(self, job_id, reject=False):
        with self.lock:
            job = self.jobs[job_id]
            if job['state'] in TERMINAL: return
            job['cancel'].set()
            if not job['busy'] and not job['applying'] and job['state'] != 'checking':
                self.finish(job, 'rejected' if reject else 'cancelled', '对端已拒绝' if reject else '操作已取消')

    def maintenance(self):
        while not self.stop.wait(3):
            with self.lock:
                for job in list(self.jobs.values()):
                    limit = 600 if job['state'] == 'waiting' else 1800
                    if job['state'] not in TERMINAL and job['state'] != 'checking' and not job['busy'] and not job['applying'] and time.time() - job['touched'] > limit:
                        job['cancel'].set(); self.finish(job, 'expired', '审批/传输超时，请重新申请')
                # Keep a bounded in-memory request history.
                completed = sorted((j for j in self.jobs.values() if j['state'] in TERMINAL), key=lambda j:j['created'])
                self._prune_completed(completed)

    def _prune_completed(self, completed):
        # Keep the latest result even for a huge job, but bound older manifests
        # by entry count as well as job count
        entries = 0; kept = 0
        for job in reversed(completed):
            plan = job.get('plan', {})
            weight = sum(len(plan.get(key, {})) for key in ('source','target','actions'))
            if kept and (kept >= 200 or entries + weight > 500_000):
                self.jobs.pop(job['id'], None)
            else:
                entries += weight; kept += 1

    def discovery(self):
        udp = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
        self.udp = udp
        try:
            udp.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
            udp.setsockopt(socket.SOL_SOCKET, socket.SO_BROADCAST, 1)
            udp.bind(('', DISCOVERY_PORT)); udp.settimeout(1)
            last = 0; last_replies={}
            while not self.stop.is_set():
                if len(last_replies)>256:
                    cutoff=time.time()-DISCOVERY_REPLY_INTERVAL*4
                    last_replies={host:seen for host,seen in last_replies.items() if seen>=cutoff}
                if time.time() - last > 3:
                    packet=discovery_packet(dict(self.config,port=self.port),self.key)
                    udp.sendto(packet, ('255.255.255.255', DISCOVERY_PORT)); last = time.time()
                try:
                    raw, addr = udp.recvfrom(8192); packet = json.loads(raw)
                    # Discovery exposes only the device identity. Unpaired announcements
                    # can be shown, but authenticated APIs still require the pairing code.
                    msg=discovery_identity(packet,self.key,self.config['id'])
                    if msg:
                        with self.lock:
                            if len(self.discovered)>=100:
                                self.discovered={k:v for k,v in self.discovered.items() if time.time()-v['seen']<12}
                            if len(self.discovered)>=100 and msg['id'] not in self.discovered: continue
                            previous=self.discovered.get(msg['id'],{})
                            self.discovered[msg['id']] = dict(previous, **msg, host=addr[0], seen=time.time())
                        self.notify('device', None)
                        if not msg.get('reply') and time.time()-last_replies.get(addr[0],0)>=DISCOVERY_REPLY_INTERVAL:
                            reply=discovery_packet(dict(self.config,port=self.port),self.key,reply=True)
                            try: udp.sendto(reply,addr); last_replies[addr[0]]=time.time()
                            except OSError: pass
                except (socket.timeout, ValueError, KeyError, TypeError): pass
        except OSError as e:
            self.notify('log', f'自动发现不可用，可手动输入 IP：{e}')
        finally: udp.close()

    def close(self):
        self.stop.set()
        for job in list(self.jobs.values()): self.cancel(job['id'])
        self.server.shutdown(); self.server.server_close()

class Client:
    def __init__(self, host, port, code):
        self.host, self.port, self.key = host, int(port), key_for(code)
        self.context = ssl.SSLContext(ssl.PROTOCOL_TLS_CLIENT)
        self.context.check_hostname = False; self.context.verify_mode = ssl.CERT_NONE
        self.context.minimum_version = ssl.TLSVersion.TLSv1_2
        self.fingerprint = None
        self.parallel_files=1
        self.idempotent_jobs=False
        self.compact_jobs=False
        self.fast_send=False; self.batch_files=False
        self._call_lock=threading.RLock(); self._reuse_depth=0; self._session_connection=None
        self._connection_count=0

    def worker_copy(self):
        """Create independent HTTP state for one bounded transfer worker."""
        worker=Client.__new__(Client)
        worker.host,worker.port,worker.key=self.host,self.port,self.key
        worker.context=self.context
        worker.fingerprint=self.fingerprint
        worker.parallel_files=self.parallel_files
        worker.idempotent_jobs=self.idempotent_jobs
        worker.compact_jobs=self.compact_jobs
        worker.fast_send=self.fast_send; worker.batch_files=self.batch_files
        worker._call_lock=threading.RLock(); worker._reuse_depth=0
        worker._session_connection=None; worker._connection_count=0
        return worker

    @contextmanager
    def reuse_connection(self):
        with self._call_lock:
            self._reuse_depth+=1
            try: yield self
            finally:
                self._reuse_depth-=1
                if self._reuse_depth==0:
                    conn,self._session_connection=self._session_connection,None
                    if conn: conn.close()

    def call(self,*args,**kwargs):
        with self._call_lock:
            try:
                return self._call_locked(*args,**kwargs)
            except SyncError as error:
                method=args[0] if args else kwargs.get('method')
                route=args[1] if len(args)>1 else kwargs.get('route')
                obj=args[2] if len(args)>2 else kwargs.get('obj')
                safe_retry=(self.idempotent_jobs and method=='POST' and route=='/jobs' and isinstance(obj,dict)
                            and obj.get('request_id')
                            and isinstance(error.__cause__,(OSError,http.client.HTTPException)))
                if not safe_retry: raise
                time.sleep(.2)
                # request_id makes a retry safe if the peer accepted the first
                # POST but the acknowledgement was lost.
                return self._call_locked(*args,**kwargs)

    def _call_locked(self, method, route, obj=None, upload=None, download=None, expected=None, grant='', cancel=None, progress=None, timeout=120,payload=None):
        job_request = method == 'POST' and route == '/jobs'
        compressed_request = False
        if job_request and self.compact_jobs and isinstance(obj,dict) and isinstance(obj.get('plan'),dict):
            plan=obj['plan']
            if type(plan.get('mirror')) is not bool or plan != build_plan(
                    plan['source'],plan['target'],plan['selections'],plan['mirror']):
                raise SyncError('差异计划不一致')
            obj = dict(obj,plan_format='compact-v1',
                       plan={key:obj['plan'][key] for key in ('source','target','selections','mirror')})
        if payload is not None and (upload or obj is not None or not isinstance(payload,bytes)):
            raise SyncError('传输内容无效')
        body = payload if payload is not None else canonical(obj) if obj is not None else b''
        if job_request:
            if len(body) > (JOB_JSON_LIMIT if self.compact_jobs else JSON_LIMIT):
                raise SyncError('申请清单过大，请分批发送' if self.compact_jobs else '对端版本不支持大目录申请，请更新两端软件')
            if self.compact_jobs:
                body = gzip.compress(body,compresslevel=1,mtime=0)
                compressed_request = True
            if len(body) > (JOB_WIRE_LIMIT if self.compact_jobs else JSON_LIMIT):
                raise SyncError('压缩后的申请清单过大，请分批发送')
        deferred=bool(upload and expected.get('sha256') is None)
        if deferred and not self.fast_send: raise SyncError('请更新两端软件以使用快速发送')
        sha = STREAM_DIGEST if deferred else expected['sha256'] if upload else hashlib.sha256(body).hexdigest()
        length = expected['size'] if upload else len(body)
        ts, nonce = str(time.time()), secrets.token_hex(16)
        keep_alive=self._reuse_depth>0
        headers = {'X-Time':ts, 'X-Nonce':nonce, 'X-Digest':sha, 'Accept-Encoding':'gzip', 'X-Large-Manifests':'1',
                   'X-Auth':mac(self.key, f'{method}|{route}|{ts}|{nonce}|{sha}'), 'X-Grant':grant,
                   'Content-Length':str(length), 'Connection':'keep-alive' if keep_alive else 'close'}
        if compressed_request: headers['Content-Encoding']='gzip'
        if upload and Path(upload).stat().st_size!=length:
            raise SyncError('发送文件大小已变化，请重新扫描')
        if keep_alive:
            conn=self._session_connection
            if conn is None:
                conn=http.client.HTTPSConnection(self.host,self.port,timeout=timeout,context=self.context)
                self._session_connection=conn
        else: conn = http.client.HTTPSConnection(self.host, self.port, timeout=timeout, context=self.context)
        temp = None
        completed=False
        try:
            if conn.sock is None:
                conn.timeout=timeout; conn.connect(); self._connection_count+=1
            else: conn.sock.settimeout(timeout)
            cert = hashlib.sha256(conn.sock.getpeercert(binary_form=True)).hexdigest()
            if self.fingerprint and not hmac.compare_digest(self.fingerprint, cert):
                raise SyncError('对端证书改变，请断开后重新连接并核对设备')
            conn.putrequest(method, route, skip_accept_encoding=True)
            for k,v in headers.items(): conn.putheader(k,v)
            conn.endheaders()
            if upload:
                sent = 0; h = hashlib.sha256()
                before=Path(upload).lstat()
                if deferred and (is_link(upload) or before.st_mtime_ns != expected['mtime_ns']):
                    raise SyncError('发送文件已改变，请重新选择')
                with open(upload,'rb') as f:
                    while sent < length:
                        if cancel and cancel.is_set(): raise SyncError('操作已取消')
                        b = f.read(min(CHUNK, length - sent))
                        if not b: raise SyncError('发送文件已改变')
                        conn.send(b); sent += len(b); h.update(b)
                        if progress: progress(len(b))
                    if f.read(1): raise SyncError('发送文件已改变，请重新申请')
                if deferred:
                    if staged_identity(before,None) != staged_identity(Path(upload).lstat(),None):
                        raise SyncError('发送期间文件发生变化，请重新选择')
                elif h.hexdigest() != sha: raise SyncError('发送文件已改变，请重新申请')
            elif body:
                view=memoryview(body)
                for offset in range(0,len(body),CHUNK):
                    if cancel and cancel.is_set(): raise SyncError('操作已取消')
                    conn.send(view[offset:offset+CHUNK])
                    if payload is not None and progress: progress(min(CHUNK,len(body)-offset))
            res = conn.getresponse()
            if download and res.status == 200:
                size = int(res.getheader('Content-Length', '-1'))
                if size != expected['size']: raise SyncError('文件大小与审批记录不一致')
                dest = Path(download); dest.parent.mkdir(parents=True, exist_ok=True)
                temp = dest.with_name(dest.name + '.partial'); h = hashlib.sha256(); done = 0
                with open(temp,'wb') as f:
                    while done < size:
                        if cancel and cancel.is_set(): raise SyncError('操作已取消')
                        b = res.read(min(CHUNK, size - done))
                        if not b: raise SyncError('传输中断')
                        f.write(b); h.update(b); done += len(b)
                        if progress: progress(len(b))
                response_sha = h.hexdigest()
                if response_sha != expected['sha256']: raise SyncError('下载文件 SHA-256 校验失败')
                value = {'ok': True}
            else:
                large_response = route.startswith('/manifest/') or route.startswith('/jobs/')
                response_limit = JOB_JSON_LIMIT if large_response else JSON_LIMIT
                wire_limit = JOB_WIRE_LIMIT if large_response else JSON_LIMIT
                raw = res.read(wire_limit + 1)
                if len(raw) > wire_limit: raise SyncError('响应清单过大')
                response_sha = hashlib.sha256(raw).hexdigest()
                value = None
            proof = mac(self.key, f'{nonce}|{res.status}|{response_sha}|{cert}')
            if not hmac.compare_digest(proof, res.getheader('X-Proof','')):
                raise SyncError('对端身份认证失败，请检查配对码')
            if not download or res.status != 200:
                if res.getheader('Content-Encoding', '').lower() == 'gzip':
                    try:
                        with gzip.GzipFile(fileobj=io.BytesIO(raw)) as compressed:
                            raw = compressed.read(response_limit + 1)
                    except (OSError, EOFError) as e: raise SyncError('对端清单压缩数据无效') from e
                if len(raw) > response_limit: raise SyncError('响应清单解压后过大')
                try: value = json.loads(raw)
                except (ValueError, UnicodeDecodeError) as e: raise SyncError('对端清单格式无效') from e
            if res.status != 200: raise SyncError(value.get('error', f'请求失败 {res.status}'))
            if deferred and value.get('sha256') != h.hexdigest(): raise SyncError('文件传输校验失败')
            self.fingerprint = cert
            if download: os.replace(temp, dest)
            completed=True
            return value
        except (OSError, http.client.HTTPException) as e:
            if keep_alive and self._session_connection is conn: self._session_connection=None
            conn.close()
            route_label=route.split('?',1)[0]
            raise SyncError(f'连接或传输中断（{method} {route_label}）：{e}') from e
        finally:
            if not keep_alive or not completed:
                if keep_alive and self._session_connection is conn: self._session_connection=None
                conn.close()
            if temp and temp.exists(): temp.unlink()

    def info(self, identity=None,timeout=120):
        value=self.call('GET','/info',obj=identity or {},timeout=timeout)
        remote_limit=value.get('parallel_files',1)
        self.parallel_files=min(MAX_PARALLEL_FILES,remote_limit) if type(remote_limit) is int and remote_limit>=1 else 1
        capabilities=value.get('capabilities',{})
        self.idempotent_jobs=isinstance(capabilities,dict) and capabilities.get('idempotent_jobs') is True
        self.compact_jobs=isinstance(capabilities,dict) and capabilities.get('compact_jobs') is True
        self.fast_send=isinstance(capabilities,dict) and capabilities.get('fast_send') is True
        self.batch_files=isinstance(capabilities,dict) and capabilities.get('batch_files') is True
        self.phase_progress=isinstance(capabilities,dict) and capabilities.get('phase_progress') is True
        return value
    def manifest(self, project, excludes=None):
        query='?excludes='+quote(canonical(excludes).decode('utf-8'),safe='') if excludes else ''
        value = self.call('GET', '/manifest/' + project + query, timeout=1800)
        return ScanManifest(value['manifest'], skipped_names=value.get('skipped_names',[]))

class _AdaptiveTransferLimit:
    """Reduce file-level pressure after a connection fault, then recover gradually."""
    def __init__(self, limit):
        self.maximum=max(1,limit); self.limit=self.maximum
        self.active=0; self.successes=0; self.condition=threading.Condition()

    def acquire(self, cancel=None):
        with self.condition:
            while self.active >= self.limit:
                if cancel and cancel.is_set(): raise SyncError('操作已取消')
                self.condition.wait(.1)
            if cancel and cancel.is_set(): raise SyncError('操作已取消')
            self.active+=1

    def release(self):
        with self.condition:
            self.active=max(0,self.active-1)
            self.condition.notify_all()

    def connection_error(self):
        with self.condition:
            self.limit=max(1,self.limit-1); self.successes=0
            self.condition.notify_all()

    def success(self):
        with self.condition:
            self.successes+=1
            if self.limit < self.maximum and self.successes >= max(2,self.limit//2):
                self.limit+=1; self.successes=0
                self.condition.notify_all()

def transfer(client, job_id, plan, direction, root, data, grant, exclusions=(), cancel=None, progress=None,
             parallel_files=MAX_PARALLEL_FILES, scan_cache=None):
    with client.reuse_connection():
        return _transfer(client,job_id,plan,direction,root,data,grant,exclusions,cancel,progress,
                         parallel_files,scan_cache)

def _transfer(client, job_id, plan, direction, root, data, grant, exclusions=(), cancel=None, progress=None,
              local_parallel_files=MAX_PARALLEL_FILES, scan_cache=None):
    total = summary(plan)['bytes']; done = 0; started = time.monotonic()
    progress_lock=threading.Lock()
    def tick(n, path):
        nonlocal done
        with progress_lock:
            done = max(0, min(total, done + n))
            if progress: progress(done, total, path, done / max(.01, time.monotonic() - started))
    stage = Path(data) / 'staging' / job_id
    backup_folder = Path(data) / 'backups' / job_id
    try:
        if direction == 'pull':
            stage.mkdir(parents=True, exist_ok=True)
            prepare_backups(root, plan, backup_folder, exclusions, scan_cache=scan_cache,cancel=cancel,
                            scan_progress=lambda phase,n,total,p: progress(n,total,p,0,phase) if progress else None)
            register_transfer_stage(data, job_id, root, plan)
        actions=[a for a in plan['actions'] if a['op']=='copy']
        local_limit=configured_parallel_files(local_parallel_files)
        workers=min(local_limit,client.parallel_files,len(actions)) if len(actions)>=PARALLEL_FILE_THRESHOLD else 1
        transfer_limit=_AdaptiveTransferLimit(workers)
        def retryable_file_error(error):
            if isinstance(error.__cause__, (OSError, http.client.HTTPException)):
                return True
            message = str(error)
            return '传输中断' in message or '该文件正在传输' in message

        def send_file(current_client,a):
            if cancel and cancel.is_set(): raise SyncError('操作已取消')
            path = a['path']; route = f'/jobs/{job_id}/file?path={quote(path, safe="")}'
            method = 'PUT' if direction == 'push' else 'GET'
            kwargs = {'expected': a['after'], 'grant':grant, 'cancel':cancel, 'timeout':FILE_TRANSFER_TIMEOUT}
            if direction == 'push': kwargs['upload'] = safe_path(root, path)
            else: kwargs['download'] = transfer_stage_path(root, path, job_id)
            for attempt in range(FILE_TRANSFER_RETRIES + 1):
                attempt_bytes = [0]
                def report_bytes(count, p=path):
                    attempt_bytes[0] += count
                    tick(count, p)
                try:
                    transfer_limit.acquire(cancel)
                    try: current_client.call(method, route, progress=report_bytes, **kwargs)
                    finally: transfer_limit.release()
                    transfer_limit.success()
                    return
                except SyncError as error:
                    if cancel and cancel.is_set(): raise
                    if (attempt >= FILE_TRANSFER_RETRIES or not retryable_file_error(error)
                            or (cancel and cancel.is_set())):
                        raise SyncError(f'文件“{path}”传输失败：{error}') from error
                    if isinstance(error.__cause__, (OSError, http.client.HTTPException)) or '传输中断' in str(error):
                        transfer_limit.connection_error()
                    # Progress from a partial attempt must not be counted again
                    # when the same file is retried.
                    if attempt_bytes[0]: tick(-attempt_bytes[0], path)
                    time.sleep(min(2.0, .25 * (2 ** attempt)) + secrets.randbelow(250) / 1000)

        def prepare_batch(batch):
            contents=[]
            for action in batch:
                if cancel and cancel.is_set(): raise SyncError('操作已取消')
                path=safe_path(root,action['path']); expected=action['after']; before=path.lstat()
                if is_link(path) or before.st_size != expected['size'] or before.st_mtime_ns != expected['mtime_ns']:
                    raise SyncError(f'发送文件已变化：{action["path"]}')
                with open(path,'rb') as stream: content=stream.read(expected['size']+1)
                if len(content) != expected['size'] or staged_identity(before,None) != staged_identity(path.lstat(),None):
                    raise SyncError(f'发送期间文件发生变化：{action["path"]}')
                if expected['sha256'] is not None and hashlib.sha256(content).hexdigest() != expected['sha256']:
                    raise SyncError(f'发送文件已变化：{action["path"]}')
                contents.append(content)
            header=canonical([a['path'] for a in batch])
            if len(header)>1024*1024: raise SyncError('文件批次路径过长')
            return len(header).to_bytes(4,'big')+header+b''.join(contents)

        def send_batch(current_client,batch):
            # Preparation stays within one bounded worker; there is no full-folder archive
            payload=prepare_batch(batch); file_bytes=sum(a['after']['size'] for a in batch)
            for attempt in range(FILE_TRANSFER_RETRIES+1):
                attempt_bytes=[0]; wire_sent=[0]; counted=[0]
                def report_batch(n):
                    wire_sent[0]+=n
                    current=min(file_bytes,file_bytes*wire_sent[0]//len(payload))
                    delta=current-counted[0]; counted[0]=current; attempt_bytes[0]+=delta
                    tick(delta,batch[-1]['path'])
                try:
                    transfer_limit.acquire(cancel)
                    try:
                        current_client.call('PUT',f'/jobs/{job_id}/batch',payload=payload,grant=grant,
                                            cancel=cancel,timeout=FILE_TRANSFER_TIMEOUT,progress=report_batch)
                    finally: transfer_limit.release()
                    transfer_limit.success(); return
                except SyncError as error:
                    if cancel and cancel.is_set(): raise
                    if attempt >= FILE_TRANSFER_RETRIES or not retryable_file_error(error): raise
                    if attempt_bytes[0]: tick(-attempt_bytes[0],batch[-1]['path'])
                    transfer_limit.connection_error()
                    time.sleep(min(2,.25*2**attempt))

        def units():
            batch=[]; size=0; path_size=0
            target_files=min(BATCH_FILES,max(16,(len(actions)+workers*4-1)//(workers*4)))
            for action in actions:
                eligible=(direction=='push' and client.batch_files and action['after']['sha256'] is None
                          and action['after']['size']<=BATCH_FILE_MAX)
                if not eligible:
                    if batch: yield batch; batch=[]; size=0; path_size=0
                    yield action; continue
                length=action['after']['size']
                name_bytes=len(action['path'].encode('utf-8'))*6+8
                if batch and (len(batch)>=target_files or size+length>BATCH_BYTES or path_size+name_bytes>512*1024):
                    yield batch; batch=[]; size=0; path_size=0
                batch.append(action); size+=length; path_size+=name_bytes
            if batch: yield batch
        def send_unit(worker,unit):
            if isinstance(unit,list): send_batch(worker,unit)
            else: send_file(worker,unit)
        if len(actions)>=PARALLEL_FILE_THRESHOLD:
            action_iterator=iter(units()); action_lock=threading.Lock()
            def send_available():
                worker=client.worker_copy()
                with worker.reuse_connection():
                    while True:
                        with action_lock:
                            action=next(action_iterator,None)
                        if action is None: return
                        send_unit(worker,action)
            with ThreadPoolExecutor(max_workers=workers,thread_name_prefix='lansync-file') as pool:
                futures=[pool.submit(send_available) for _ in range(workers)]
                try:
                    for future in as_completed(futures): future.result()
                except Exception:
                    if cancel: cancel.set()
                    for future in futures: future.cancel()
                    raise
        else:
            for unit in units(): send_unit(client,unit)
        if cancel and cancel.is_set(): raise SyncError('操作已取消')
        if direction == 'push':
            try:
                if not progress:
                    return client.call('POST', f'/jobs/{job_id}/commit', grant=grant, timeout=3600)
                commit_client=client.worker_copy(); monitor=client.worker_copy()
                with ThreadPoolExecutor(max_workers=1,thread_name_prefix='lps-commit') as pool:
                    committing=pool.submit(commit_client.call,'POST',f'/jobs/{job_id}/commit',grant=grant,timeout=3600)
                    cancel_sent=False
                    with monitor.reuse_connection():
                        while not committing.done():
                            if cancel and cancel.is_set() and not cancel_sent:
                                cancel_sent=True
                                try: monitor.call('POST',f'/jobs/{job_id}/cancel',timeout=5)
                                except Exception: pass
                            try:
                                state=monitor.call('GET',f'/jobs/{job_id}',timeout=10)
                            except Exception:
                                state=None
                            if state:
                                current=state.get('apply_progress')
                                if current:
                                    progress(current['done'],current['total'],current.get('path',''),0,
                                             current.get('phase','apply'))
                                elif state['state']=='applying':
                                    progress(0,0,'',0,'apply-wait')
                                if state['state'] in TERMINAL:
                                    break
                            if not committing.done(): time.sleep(.2)
                    result=committing.result()
                    final=result.get('apply_progress')
                    if final:
                        progress(final['done'],final['total'],final.get('path',''),0,final.get('phase','apply'))
                    return result
            except Exception:
                try:
                    state = client.call('GET',f'/jobs/{job_id}',timeout=10)
                    if state['state']=='complete': return state
                except Exception: pass
                raise SyncError('未收到完成确认，请在对端查看最终状态后再决定是否重试')
        else:
            apply(root, plan, stage, Path(data) / 'backups' / job_id, exclusions, cancel,
                  lambda n,total,p: progress(n,total,p,0,'apply') if progress else None,
                  stage_job_id=job_id, backups_prepared=True,
                  scan_progress=lambda phase,n,total,p: progress(n,total,p,0,phase) if progress else None)
            # A lost acknowledgement must not undo a successful local commit.
            try: client.call('POST', f'/jobs/{job_id}/finish', grant=grant)
            except Exception: return {'state':'complete', 'message':'本地已完成；对端完成回执未送达'}
            return {'state':'complete', 'message':'同步完成，旧版本已保留'}
    except Exception:
        try: client.call('POST', f'/jobs/{job_id}/cancel', timeout=5)
        except Exception: pass
        raise
    finally:
        if direction == 'pull': cleanup_transfer_stage(data, job_id, expected_root=root)
        shutil.rmtree(stage, ignore_errors=True)
        if not (backup_folder / 'journal.json').exists():
            shutil.rmtree(backup_folder, ignore_errors=True)
