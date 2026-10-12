"""Filesystem plans, verified staging and recoverable transactions."""
import fnmatch
import hashlib
import json
import os
import re
import shutil
import sqlite3
import stat
import threading
import time
from concurrent.futures import FIRST_COMPLETED, ThreadPoolExecutor, wait
from pathlib import Path, PurePosixPath

class SyncError(Exception):
    pass

class ReservedNameError(SyncError):
    pass

class ScanManifest(dict):
    def __init__(self, *args, skipped_names=(), **kwargs):
        super().__init__(*args, **kwargs)
        self.skipped_names = list(skipped_names)

_RESERVED_NAMES = {'CON', 'PRN', 'AUX', 'NUL',
                   *[f'{prefix}{digit}' for prefix in ('COM', 'LPT') for digit in '123456789¹²³']}

_TRANSFER_DIR = re.compile(r'\.lps-transfer-([0-9a-f]{32})\Z')

def transfer_stage_dir(root, job_id):
    if not isinstance(job_id, str) or not re.fullmatch(r'[0-9a-f]{32}', job_id):
        raise SyncError('传输任务编号无效')
    return Path(root).absolute() / f'.lps-transfer-{job_id}'

def transfer_stage_path(root, name, job_id):
    folder = transfer_stage_dir(root, job_id)
    if folder.exists() and not folder.is_dir():
        raise SyncError('传输暂存位置无效')
    return safe_path(folder, name)

DEFAULT_SCAN_WORKERS = 16
MAX_SCAN_WORKERS = 16
SCAN_HASH_BATCH_MAX = 64
SCAN_CACHE_PRUNE_EVERY = 32


def _file_metadata(info):
    return (info.st_size, getattr(info, 'st_mtime_ns', int(info.st_mtime * 1_000_000_000)),
            getattr(info, 'st_dev', 0), getattr(info, 'st_ino', 0))


def staged_identity(info, digest):
    return (*_file_metadata(info), info.st_ctime_ns, digest)


def staged_path_cached(root, job_id, name, parents, create=False):
    """Resolve each private staging parent once, checking its identity on reuse."""
    name=relative(name); parent_name,_,filename=name.rpartition('/')
    entry=parents.get(parent_name)
    if entry is None:
        base=transfer_stage_dir(root,job_id)
        parent=safe_path(base,parent_name) if parent_name else base
        if create: parent.mkdir(parents=True,exist_ok=True)
        info=parent.lstat()
        if _is_link_stat(info) or not stat.S_ISDIR(info.st_mode): raise SyncError('暂存目录无效')
        entry=(parent,info.st_dev,info.st_ino); parents[parent_name]=entry
    else:
        parent=entry[0]; info=parent.lstat()
        if _is_link_stat(info) or not stat.S_ISDIR(info.st_mode) or (info.st_dev,info.st_ino)!=entry[1:]:
            raise SyncError('暂存目录已变化，请重新发送')
    return parent/filename


def _is_link_stat(info):
    return stat.S_ISLNK(info.st_mode) or bool(getattr(info, 'st_file_attributes', 0) & 0x400)


class ManifestCache:
    """Persistent per-file SHA-256 cache, invalidated by filesystem metadata changes."""
    def __init__(self, path):
        self.path = Path(path)
        self._lock = threading.RLock()
        self._entries = {}
        self._loaded = set()
        self._schema_ready = False
        self._disabled = False

    @staticmethod
    def _root_key(root):
        return os.path.normcase(os.path.realpath(os.fspath(root)))

    def _connect(self):
        self.path.parent.mkdir(parents=True, exist_ok=True)
        connection = sqlite3.connect(self.path, timeout=10)
        connection.execute('PRAGMA busy_timeout=10000')
        if not self._schema_ready:
            connection.execute('PRAGMA journal_mode=WAL')
            connection.executescript('''
                CREATE TABLE IF NOT EXISTS file_hashes (
                    root TEXT NOT NULL, path TEXT NOT NULL, size INTEGER NOT NULL,
                    mtime_ns INTEGER NOT NULL, device TEXT NOT NULL, inode TEXT NOT NULL,
                    digest TEXT NOT NULL, PRIMARY KEY (root, path)
                ) WITHOUT ROWID;
                CREATE TABLE IF NOT EXISTS scan_state (
                    root TEXT PRIMARY KEY, scan_count INTEGER NOT NULL
                ) WITHOUT ROWID;
            ''')
            self._schema_ready = True
        return connection

    def snapshot(self, root):
        root_key = self._root_key(root)
        with self._lock:
            if root_key not in self._loaded:
                entries = {}
                if not self._disabled:
                    try:
                        connection = self._connect()
                        try:
                            entries = {row[0]: (int(row[1]), int(row[2]), int(row[3]), int(row[4]), row[5])
                                       for row in connection.execute(
                                    'SELECT path,size,mtime_ns,device,inode,digest FROM file_hashes WHERE root=?',
                                    (root_key,))}
                        finally:
                            connection.close()
                    except (OSError, sqlite3.Error):
                        self._disabled = True
                self._entries[root_key] = entries
                self._loaded.add(root_key)
            return root_key, dict(self._entries.get(root_key, {}))

    def update(self, root_key, entries, seen_paths):
        """Persist only newly hashed files; prune deleted paths periodically."""
        with self._lock:
            current = self._entries.setdefault(root_key, {})
            current.update((name, tuple(value)) for name, value in entries)
            if self._disabled:
                return
            connection = None
            try:
                connection = self._connect()
                with connection:
                    connection.execute('BEGIN IMMEDIATE')
                    if entries:
                        connection.executemany(
                            'INSERT INTO file_hashes(root,path,size,mtime_ns,device,inode,digest) '
                            'VALUES(?,?,?,?,?,?,?) ON CONFLICT(root,path) DO UPDATE SET '
                            'size=excluded.size,mtime_ns=excluded.mtime_ns,device=excluded.device,'
                            'inode=excluded.inode,digest=excluded.digest',
                            ((root_key, name, value[0], value[1], str(value[2]), str(value[3]), value[4])
                             for name, value in entries))
                    connection.execute(
                        'INSERT INTO scan_state(root,scan_count) VALUES(?,1) '
                        'ON CONFLICT(root) DO UPDATE SET scan_count=scan_count+1', (root_key,))
                    scan_count = connection.execute(
                        'SELECT scan_count FROM scan_state WHERE root=?', (root_key,)).fetchone()[0]
                    if scan_count % SCAN_CACHE_PRUNE_EVERY == 0:
                        connection.execute('CREATE TEMP TABLE IF NOT EXISTS current_scan_paths '
                                           '(path TEXT PRIMARY KEY) WITHOUT ROWID')
                        connection.execute('DELETE FROM current_scan_paths')
                        connection.executemany('INSERT OR IGNORE INTO current_scan_paths(path) VALUES(?)',
                                               ((name,) for name in seen_paths))
                        connection.execute('DELETE FROM file_hashes WHERE root=? AND path NOT IN '
                                           '(SELECT path FROM current_scan_paths)', (root_key,))
                        seen = set(seen_paths)
                        self._entries[root_key] = {name: value for name, value in current.items() if name in seen}
            except (OSError, sqlite3.Error):
                # A cache failure must cost time, never prevent a correct full scan.
                self._disabled = True
            finally:
                if connection is not None:
                    connection.close()

    def clear(self):
        with self._lock:
            self._entries.clear()
            self._loaded.clear()
            self._schema_ready = False
            self._disabled = False

def digest_file(path, cancel=None):
    h = hashlib.sha256()
    with open(path, 'rb') as f:
        while True:
            if cancel and cancel.is_set():
                raise SyncError('操作已取消')
            block = f.read(1024 * 1024)
            if not block:
                break
            h.update(block)
    return h.hexdigest()

def scan_file(path, cancel=None, metadata_only=False):
    """Create a one-file manifest for standalone file sending."""
    path = Path(path).absolute()
    if not path.is_file() or is_link(path):
        raise SyncError('所选文件不存在，或是链接文件')
    name = relative(path.name)
    root = path.parent.resolve()
    path = root / name
    before = path.stat()
    if cancel and cancel.is_set(): raise SyncError('操作已取消')
    sha = None if metadata_only else digest_file(path, cancel)
    after = path.stat()
    if (before.st_size, before.st_mtime_ns) != (after.st_size, after.st_mtime_ns):
        raise SyncError(f'检查期间文件发生变化：{name}')
    return {name: {'kind': 'file', 'size': after.st_size, 'sha256': sha, 'mtime_ns': after.st_mtime_ns}}

def canonical(value):
    return json.dumps(value, ensure_ascii=False, sort_keys=True, separators=(',', ':')).encode('utf-8')

def atomic_json(path, value):
    path = Path(path)
    path.parent.mkdir(parents=True, exist_ok=True)
    temp = path.with_suffix('.tmp')
    body=canonical(value)
    with open(temp,'wb') as stream:
        stream.write(body); stream.flush(); os.fsync(stream.fileno())
    os.replace(temp, path)
    return hashlib.sha256(body).hexdigest()

def relative(name):
    if not isinstance(name, str) or '\\' in name or ':' in name or '\x00' in name:
        raise SyncError('非法相对路径')
    p = PurePosixPath(name)
    if p.is_absolute() or any(x in ('..', '.') for x in name.split('/')) or not name:
        raise SyncError('非法相对路径')
    for part in p.parts:
        if part.endswith((' ', '.')) or any(c in part for c in '<>"|?*') or any(ord(c) < 32 for c in part):
            raise SyncError('Windows 不支持的文件名')
        if part.split('.')[0].rstrip(' ').upper() in _RESERVED_NAMES:
            raise ReservedNameError(f'Windows 保留名称：{name}')
    return p.as_posix()

def is_link(path):
    return _is_link_stat(path.lstat())


def _comparison_path(path):
    text=os.fspath(path)
    if os.name == 'nt':
        # realpath may retain the extended prefix when a missing directory is
        # created between its Windows API calls; both spellings name the same path
        if text.startswith('\\\\?\\UNC\\'): text='\\\\'+text[8:]
        elif text.startswith('\\\\?\\'): text=text[4:]
    return Path(text)

def safe_path(root, name):
    name = relative(name)
    root = Path(root).absolute()
    if root.exists() and is_link(root):
        raise SyncError('项目根目录不能是符号链接或目录联接')
    cur = root
    for part in PurePosixPath(name).parts:
        cur = cur / part
        if (cur.exists() or cur.is_symlink()) and is_link(cur):
            raise SyncError(f'拒绝访问链接/目录联接：{name}')
    if not _comparison_path(cur.resolve()).is_relative_to(_comparison_path(root.resolve())):
        raise SyncError('路径超出项目目录')
    return cur

def excluded(name, patterns):
    return any(fnmatch.fnmatchcase(name, p) or any(fnmatch.fnmatchcase(x, p) for x in name.split('/')) for p in patterns)

def scan(root, patterns=(), cancel=None, workers=DEFAULT_SCAN_WORKERS, cache=None, progress=None, metadata_only=False):
    root = Path(root).absolute()
    if not root.is_dir() or is_link(root):
        raise SyncError('项目目录不存在，或是目录联接/符号链接')
    workers = max(1, min(MAX_SCAN_WORKERS, workers if type(workers) is int else DEFAULT_SCAN_WORKERS))
    result = ScanManifest()
    folded = set()
    files_to_hash = []
    cached_files = []
    cache_updates = []
    cache_seen = []
    cached_root, cached_entries = cache.snapshot(root) if cache and not metadata_only else (None, {})
    walked = 0
    last_walk_report = 0.0
    if progress:
        progress('walk', 0, 0, '')
    directories=[(root,'')]
    while directories:
        base,prefix=directories.pop()
        with os.scandir(base) as listing:
            for directory_entry in listing:
                name=directory_entry.name
                if cancel and cancel.is_set():
                    raise SyncError('操作已取消')
                walked += 1
                path = Path(directory_entry.path)
                rel = prefix+name
                if not prefix and _TRANSFER_DIR.fullmatch(name):
                    continue
                if excluded(rel, patterns):
                    continue
                try:
                    rel = relative(rel)
                except ReservedNameError:
                    result.skipped_names.append(rel)
                    continue
                try: info = directory_entry.stat(follow_symlinks=False)
                except OSError as error: raise SyncError(f'扫描无法读取：{rel}：{error}') from error
                if _is_link_stat(info):
                    raise SyncError(f'项目含链接/目录联接，请排除后重试：{rel}')
                if rel.casefold() in folded:
                    raise SyncError(f'文件名大小写冲突：{rel}')
                folded.add(rel.casefold())
                if stat.S_ISDIR(info.st_mode):
                    directories.append((path,rel+'/')); result[rel] = {'kind': 'dir'}
                else:
                    if not stat.S_ISREG(info.st_mode):
                        raise SyncError(f'不支持的文件类型：{rel}')
                    # Windows directory enumeration omits file identity fields
                    # Use lstat so cache and before/after checks share the same identity
                    if os.name == 'nt':
                        info = path.lstat()
                        if _is_link_stat(info) or not stat.S_ISREG(info.st_mode):
                            raise SyncError(f'扫描期间文件发生变化：{rel}')
                    metadata = _file_metadata(info)
                    cache_seen.append(rel)
                    if metadata_only:
                        result[rel] = {'kind':'file','size':metadata[0],'sha256':None,'mtime_ns':metadata[1]}
                    elif (previous := cached_entries.get(rel)) and previous[:4] == metadata:
                        result[rel] = {'kind': 'file', 'size': metadata[0], 'sha256': previous[4], 'mtime_ns': metadata[1]}
                        cached_files.append((path, rel, metadata))
                    elif not metadata_only:
                        files_to_hash.append((path, rel, metadata))
                now = time.monotonic()
                if progress and (walked == 1 or walked % 128 == 0 or now - last_walk_report >= .15):
                    progress('walk', walked, 0, rel)
                    last_walk_report = now
    total_files = len(cache_seen)
    if progress:
        progress('files', 0, total_files, '')
    completed_files = 0
    progress_lock = threading.Lock()
    last_file_report = 0.0

    def mark_file(name):
        nonlocal completed_files, last_file_report
        if not progress:
            return
        with progress_lock:
            completed_files += 1
            now = time.monotonic()
            if (completed_files == total_files or completed_files == 1
                    or now - last_file_report >= .15):
                progress('files', completed_files, total_files, name)
                last_file_report = now

    def hash_one(item):
        path, rel, metadata = item
        if cancel and cancel.is_set():
            raise SyncError('操作已取消')
        before = path.lstat()
        if _is_link_stat(before) or not stat.S_ISREG(before.st_mode) or _file_metadata(before) != metadata:
            raise SyncError(f'扫描期间文件发生变化：{rel}')
        sha = digest_file(path, cancel)
        after = path.lstat()
        if _is_link_stat(after) or _file_metadata(after) != metadata:
            raise SyncError(f'扫描期间文件发生变化：{rel}')
        return rel, {'kind': 'file', 'size': metadata[0], 'sha256': sha, 'mtime_ns': metadata[1]}, (*metadata, sha)

    def hash_batch(batch):
        results = []
        for item in batch:
            hashed = hash_one(item)
            results.append(hashed)
            mark_file(hashed[0])
        return results

    # Re-stat cached entries at the end of traversal so a file changed mid-scan
    # cannot leave an older digest in the preview manifest.
    for path, rel, metadata in cached_files:
        if cancel and cancel.is_set():
            raise SyncError('操作已取消')
        info = path.lstat()
        if _is_link_stat(info) or not stat.S_ISREG(info.st_mode):
            raise SyncError(f'扫描期间文件类型发生变化：{rel}')
        current_metadata = _file_metadata(info)
        if current_metadata != metadata:
            files_to_hash.append((path, rel, current_metadata))
        else:
            mark_file(rel)

    if files_to_hash:
        batch_size = max(1, min(SCAN_HASH_BATCH_MAX, len(files_to_hash) // (workers * 8)))
        batches = (files_to_hash[i:i + batch_size] for i in range(0, len(files_to_hash), batch_size))
        iterator = iter(batches)
        with ThreadPoolExecutor(max_workers=min(workers, len(files_to_hash)), thread_name_prefix='lps-scan') as pool:
            pending = set()
            for _ in range(min((len(files_to_hash) + batch_size - 1) // batch_size, workers * 4)):
                pending.add(pool.submit(hash_batch, next(iterator)))
            while pending:
                if cancel and cancel.is_set():
                    for future in pending: future.cancel()
                    raise SyncError('操作已取消')
                done, pending = wait(pending, timeout=.1 if cancel else None, return_when=FIRST_COMPLETED)
                try:
                    for future in done:
                        for rel, entry, cache_entry in future.result():
                            result[rel] = entry
                            cache_updates.append((rel, cache_entry))
                        try: item = next(iterator)
                        except StopIteration: continue
                        pending.add(pool.submit(hash_batch, item))
                except Exception:
                    for future in pending: future.cancel()
                    raise
    if cache and not metadata_only:
        cache.update(cached_root, cache_updates, cache_seen)
    if progress:
        progress('complete', total_files, total_files, '')
    return result

def scan_selected_file(root, name, cancel=None):
    """Inspect only one destination path without walking its containing folder."""
    root = Path(root).absolute()
    if not root.is_dir() or is_link(root):
        raise SyncError('保存目录不存在，或是目录联接/符号链接')
    path = safe_path(root, name)
    if not path.exists():
        return {}
    if path.is_dir():
        return {name: {'kind': 'dir'}}
    if not path.is_file():
        raise SyncError('目标路径不是普通文件')
    before = path.stat()
    sha = digest_file(path, cancel)
    after = path.stat()
    if (before.st_size, before.st_mtime_ns) != (after.st_size, after.st_mtime_ns):
        raise SyncError(f'检查期间文件发生变化：{name}')
    return {name: {'kind': 'file', 'size': after.st_size, 'sha256': sha, 'mtime_ns': after.st_mtime_ns}}

def scan_selected_directory(root, name, patterns=(), cancel=None, workers=DEFAULT_SCAN_WORKERS,
                            cache=None, progress=None, metadata_only=False):
    """Inspect one named destination path, walking only it when it is a directory."""
    root = Path(root).absolute()
    if not root.is_dir() or is_link(root):
        raise SyncError('保存目录不存在，或是目录联接/符号链接')
    name = relative(name)
    if '/' in name:
        raise SyncError('目录发送名称无效')
    path = safe_path(root, name)
    try:
        info = path.lstat()
    except FileNotFoundError:
        if progress: progress('complete', 0, 0, '')
        return {}
    if _is_link_stat(info):
        raise SyncError(f'拒绝访问链接/目录联接：{name}')
    if stat.S_ISREG(info.st_mode):
        return scan_selected_file(root, name, cancel)
    if not stat.S_ISDIR(info.st_mode):
        raise SyncError('目标路径不是普通文件夹')
    prefix = name + '/'
    def report(phase, done, total, child):
        if progress: progress(phase, done, total, prefix + child if child else name)
    children = scan(path, patterns, cancel, workers, cache, report if progress else None,metadata_only)
    return ScanManifest({name: {'kind': 'dir'}, **{prefix + child: entry for child, entry in children.items()}},
                        skipped_names=(prefix + child for child in children.skipped_names))

def scan_directory(path, patterns=(), cancel=None, workers=DEFAULT_SCAN_WORKERS, cache=None, progress=None, metadata_only=False):
    """Build a manifest rooted at a standalone directory, including its empty root."""
    path = Path(path).absolute()
    if not path.is_dir() or is_link(path):
        raise SyncError('所选文件夹不存在，或是目录联接/符号链接')
    return scan_selected_directory(path.parent, path.name, patterns, cancel, workers, cache, progress,metadata_only)

def scope(manifest, selections):
    if selections == ['']:
        return dict(manifest)
    selections = [relative(x) for x in selections]
    return {p: v for p, v in manifest.items() if any(p == s or p.startswith(s + '/') for s in selections)}

def same(a, b):
    if a is None or b is None:
        return a == b
    return a['kind'] == b['kind'] and (a['kind'] == 'dir' or (a['size'], a['sha256']) == (b['size'], b['sha256']))

def equivalent(a, b):
    return a.keys() == b.keys() and all(same(v, b[k]) for k, v in a.items())

def build_plan(source, target, selections, mirror=False):
    if not selections or len(selections) > 100000:
        raise SyncError('请选择项目或至少一个文件/文件夹')
    src, dst = scope(source, selections), scope(target, selections)
    names = {}
    for p in set(src) | set(dst):
        key = p.casefold()
        if key in names and names[key] != p:
            raise SyncError(f'两端文件名大小写不一致：{names[key]} / {p}')
        names[key] = p
    actions = []
    for p, entry in sorted(src.items()):
        old = dst.get(p)
        if old and old['kind'] != entry['kind']:
            raise SyncError(f'文件与文件夹类型冲突，请先手动处理：{p}')
        if not same(entry, old):
            actions.append({'path': p, 'op': 'mkdir' if entry['kind'] == 'dir' else 'copy', 'before': old, 'after': entry})
    if mirror:
        for p in sorted(set(dst) - set(src), key=lambda x: (-x.count('/'), x)):
            actions.append({'path': p, 'op': 'delete', 'before': dst[p], 'after': None})
    # A selected child can need parent directories outside its selection.
    if any(entry['kind'] != 'dir' for entry in target.values()):
        for p in src:
            for parent in PurePosixPath(p).parents:
                if str(parent) == '.':
                    continue
                e = target.get(str(parent))
                if e and e['kind'] != 'dir':
                    raise SyncError(f'目标端父路径不是文件夹：{parent}')
    return {'selections': selections, 'mirror': bool(mirror), 'source': src, 'target': dst, 'actions': actions}

def plan_id(plan):
    return hashlib.sha256(canonical(plan)).hexdigest()

def summary(plan):
    actions = plan['actions']
    return {'copy': sum(a['op'] == 'copy' for a in actions), 'mkdir': sum(a['op'] == 'mkdir' for a in actions),
            'delete': sum(a['op'] == 'delete' for a in actions),
            'bytes': sum(a['after']['size'] for a in actions if a['op'] == 'copy')}

def validate_plan(plan, allow_deferred=False):
    if not isinstance(plan,dict) or set(plan) != {'source','target','selections','mirror','actions'} or type(plan['mirror']) is not bool:
        raise SyncError('差异计划格式无效')
    for m in (plan['source'], plan['target']):
        if not isinstance(m,dict): raise SyncError('文件清单格式无效')
        if len(m) > 5000000:
            raise SyncError('文件清单过大')
        for p, entry in m.items():
            if relative(p) != p: raise SyncError('文件路径格式无效')
            if not isinstance(entry,dict) or entry.get('kind') not in ('dir', 'file'):
                raise SyncError('无效文件类型')
            if entry['kind'] == 'file':
                if (type(entry.get('size')) is not int or entry['size'] < 0
                        or not (allow_deferred and m is plan['source'] and 'sha256' in entry and entry['sha256'] is None
                                or isinstance(entry.get('sha256'),str) and re.fullmatch('[0-9a-f]{64}',entry['sha256']))
                        or type(entry.get('mtime_ns')) is not int or not -(2**63) <= entry['mtime_ns'] < 2**63):
                    raise SyncError('无效文件元数据')
            parent=p.rpartition('/')[0]
            while parent:
                if m.get(parent,{}).get('kind') == 'file': raise SyncError('文件清单含父路径类型冲突')
                parent=parent.rpartition('/')[0]
    rebuilt = build_plan(plan['source'], plan['target'], plan['selections'], plan['mirror'])
    if rebuilt != plan: raise SyncError('差异计划不一致')

def verify_target(root, plan, patterns=(), single_file=False, scan_cache=None, scan_progress=None,
                  single_directory=False,cancel=None):
    if single_file:
        if len(plan['selections']) != 1:
            raise SyncError('单文件请求路径无效')
        current = scan_selected_file(root, plan['selections'][0],cancel)
    elif single_directory:
        if len(plan['selections']) != 1:
            raise SyncError('目录请求路径无效')
        current = scan_selected_directory(root, plan['selections'][0], patterns,cancel=cancel,cache=scan_cache,
                                           progress=scan_progress)
    else:
        current = scope(scan(root, patterns,cancel=cancel,cache=scan_cache, progress=scan_progress), plan['selections'])
    if not equivalent(current, plan['target']):
        raise SyncError('目标文件已在预览/审批后变化，请重新扫描并申请')

def prepare_backups(root, plan, folder, patterns=(), single_file=False, scan_cache=None, scan_progress=None,
                    single_directory=False,cancel=None,allow_deferred=False):
    """Save old target files before transfer so commit does not copy them afterwards."""
    root, folder = Path(root), Path(folder)
    validate_plan(plan,allow_deferred=allow_deferred)
    verify_target(root, plan, patterns, single_file, scan_cache, scan_progress, single_directory,cancel)
    required = sum(a['before']['size'] for a in plan['actions']
                   if a['before'] and a['before']['kind'] == 'file')
    folder.mkdir(parents=True, exist_ok=True)
    try:
        atomic_json(folder / 'backup.json', {'root': str(root.absolute())})
        if shutil.disk_usage(folder).free < required + 16 * 1024 * 1024:
            raise SyncError('备份空间不足')
        backup_total=sum(bool(a['before'] and a['before']['kind']=='file') for a in plan['actions'])
        backup_done=0
        if scan_progress: scan_progress('backup',0,backup_total,'')
        for a in plan['actions']:
            if cancel and cancel.is_set(): raise SyncError('操作已取消')
            if a['before'] and a['before']['kind'] == 'file':
                old = folder / 'old' / a['path']
                old.parent.mkdir(parents=True, exist_ok=True)
                shutil.copy2(safe_path(root, a['path']), old)
                if digest_file(old,cancel) != a['before']['sha256']:
                    raise SyncError('备份期间文件发生变化，请重试')
                backup_done+=1
                if scan_progress: scan_progress('backup',backup_done,backup_total,a['path'])
        if required:
            verify_target(root, plan, patterns, single_file, scan_cache, scan_progress, single_directory,cancel)
    except Exception:
        shutil.rmtree(folder, ignore_errors=True)
        raise
    return folder

def _verify_backups(plan, folder,cancel=None):
    for a in plan['actions']:
        if cancel and cancel.is_set(): raise SyncError('操作已取消')
        before = a['before']
        if before and before['kind'] == 'file':
            backup = folder / 'old' / a['path']
            if (not backup.is_file() or backup.stat().st_size != before['size']
                    or digest_file(backup,cancel) != before['sha256']):
                raise SyncError(f'旧版本备份校验失败：{a["path"]}')

def _save_journal(record, journal):
    if journal.get('format') == 2:
        header={key:value for key,value in journal.items() if key not in ('plan','applied','created_parents')}
        header['applied_count']=len(journal['applied'])
        atomic_json(record,header)
    else:
        atomic_json(record,journal)

def read_journal(record):
    record=Path(record)
    journal=json.loads(record.read_text('utf-8'))
    if journal.get('format') != 2: return journal
    payload=(record.parent/'plan.json').read_bytes()
    if hashlib.sha256(payload).hexdigest() != journal.get('plan_digest'):
        raise SyncError('恢复计划损坏，已保留备份')
    saved=json.loads(payload)
    journal['plan']=build_plan(saved['source'],saved['target'],saved['selections'],saved['mirror'])
    journal['applied']=[]; journal['created_parents']=[]; seen=set()
    with open(record.parent/'operations.jsonl','rb') as stream:
        for line in stream:
            if not line.endswith(b'\n'):
                if journal['state'] == 'complete': raise SyncError('恢复日志不完整')
                break
            try:
                event=json.loads(line); index=event['action']; parents=event['parents']
                if type(index) is not int or index != len(journal['applied']) or not isinstance(parents,list):
                    raise ValueError('invalid intent')
                action=journal['plan']['actions'][index]
                for name in parents:
                    relative(name)
                    if not action['path'].startswith(name+'/'): raise ValueError('invalid parent')
                    if name not in seen:
                        seen.add(name); journal['created_parents'].append(name)
                journal['applied'].append(action)
            except (ValueError,KeyError,IndexError,TypeError) as error:
                raise SyncError('恢复日志损坏，已保留备份') from error
    if journal['state'] == 'complete' and len(journal['applied']) != journal.get('applied_count'):
        raise SyncError('恢复日志缺少操作记录')
    return journal

def _restore(root, journal, folder):
    # Restore only touched paths; directories are removed only when empty.
    for a in reversed(journal['applied']):
        p = safe_path(root, a['path'])
        old = a['before']
        if old is None:
            if p.is_file(): p.unlink()
            elif p.is_dir(): p.rmdir()
        elif old['kind'] == 'dir':
            p.mkdir(parents=True, exist_ok=True)
        else:
            backup = folder / 'old' / a['path']
            if not backup.exists(): raise SyncError(f'备份缺失：{a["path"]}')
            p.parent.mkdir(parents=True, exist_ok=True)
            shutil.copy2(backup, p)
    for name in reversed(journal.get('created_parents', [])):
        p = safe_path(root, name)
        if p.is_dir():
            try: p.rmdir()
            except OSError: pass

def apply(root, plan, stage, folder, patterns=(), cancel=None, progress=None,
          stage_job_id=None, backups_prepared=False, single_file=False, scan_cache=None, scan_progress=None,
          single_directory=False, verified_staged=None,fast_directory=False):
    root, stage, folder = Path(root), Path(stage), Path(folder)
    staged_parents={}
    validate_plan(plan)
    verify_target(root, plan, patterns, single_file, scan_cache, scan_progress, single_directory,cancel)
    verify_total=sum(a['op']=='copy' for a in plan['actions']); verify_done=0; verify_reported=time.monotonic()
    if scan_progress: scan_progress('verify',0,verify_total,'')
    for a in plan['actions']:
        if cancel and cancel.is_set(): raise SyncError('操作已取消')
        if a['op'] == 'copy':
            f = (staged_path_cached(root,stage_job_id,a['path'],staged_parents)
                 if stage_job_id and verified_staged is not None else
                 transfer_stage_path(root, a['path'], stage_job_id) if stage_job_id else stage / a['path'])
            info=f.lstat() if f.exists() else None
            verified=verified_staged.get(a['path']) if verified_staged else None
            unchanged=info is not None and not _is_link_stat(info) and stat.S_ISREG(info.st_mode) and verified == staged_identity(info,a['after']['sha256'])
            if (info is None or _is_link_stat(info) or not stat.S_ISREG(info.st_mode)
                    or info.st_size != a['after']['size']
                    or not unchanged and digest_file(f,cancel) != a['after']['sha256']):
                raise SyncError(f'暂存文件校验失败：{a["path"]}')
            verify_done+=1
            if scan_progress and (verify_done==verify_total or time.monotonic()-verify_reported>=.1):
                scan_progress('verify',verify_done,verify_total,a['path']); verify_reported=time.monotonic()
    if backups_prepared:
        _verify_backups(plan, folder,cancel)
    else:
        prepare_backups(root, plan, folder, patterns, single_file, scan_cache, scan_progress, single_directory,cancel)
    verify_target(root, plan, patterns, single_file, scan_cache, scan_progress, single_directory,cancel)
    journal = {'root': str(root.absolute()), 'plan': plan, 'applied': [], 'created_parents': [], 'state': 'applying', 'time': time.time(),'format':2}
    bulk=bool(fast_directory and single_directory and stage_job_id and not plan['target']
              and len(plan['selections']) == 1 and '/' not in plan['selections'][0]
              and plan['source'].get(plan['selections'][0],{}).get('kind') == 'dir'
              and all(a['before'] is None and a['op'] in ('copy','mkdir') for a in plan['actions']))
    if bulk: journal['bulk_directory']=plan['selections'][0]
    record = folder / 'journal.json'
    journal['plan_digest']=atomic_json(folder/'plan.json',
                                     {key:plan[key] for key in ('source','target','selections','mirror')})
    with open(folder/'operations.jsonl','wb') as stream:
        stream.flush(); os.fsync(stream.fileno())
    _save_journal(record,journal)
    intents=open(folder/'operations.jsonl','ab',buffering=0)
    parent_names=set()
    try:
        if bulk:
            name=journal['bulk_directory']; staged_root=transfer_stage_path(root,name,stage_job_id)
            for a in plan['actions']:
                if cancel and cancel.is_set(): raise SyncError('操作已取消')
                staged=(transfer_stage_path(root,a['path'],stage_job_id) if a['op']=='mkdir' else
                        staged_path_cached(root,stage_job_id,a['path'],staged_parents))
                if a['op']=='mkdir': staged.mkdir(parents=True,exist_ok=True)
                else:
                    info=staged.lstat(); approved=verified_staged.get(a['path']) if verified_staged else None
                    if approved != staged_identity(info,a['after']['sha256']) and digest_file(staged,cancel)!=a['after']['sha256']:
                        raise SyncError('暂存文件已变化')
                    if info.st_mtime_ns != a['after']['mtime_ns']:
                        os.utime(staged,ns=(a['after']['mtime_ns'],a['after']['mtime_ns']))
                    if verified_staged is not None:
                        verified_staged[a['path']]=staged_identity(staged.lstat(),a['after']['sha256'])
            # Reject unrequested files and links before promoting a whole folder
            found={name}; pending=[(staged_root,name)]
            while pending:
                base,prefix=pending.pop()
                with os.scandir(base) as listing:
                    for item in listing:
                        if cancel and cancel.is_set(): raise SyncError('操作已取消')
                        key=prefix+'/'+item.name; info=item.stat(follow_symlinks=False)
                        entry=plan['source'].get(key)
                        if entry is None or _is_link_stat(info): raise SyncError('暂存目录含未批准内容')
                        if stat.S_ISDIR(info.st_mode):
                            if entry['kind']!='dir': raise SyncError('暂存目录类型已变化')
                            pending.append((Path(item.path),key))
                        elif not stat.S_ISREG(info.st_mode) or entry['kind']!='file' or info.st_size!=entry['size']:
                            raise SyncError('暂存文件已变化')
                        elif (not verified_staged or verified_staged.get(key) != staged_identity(Path(item.path).lstat(),entry['sha256'])):
                            if digest_file(item.path,cancel)!=entry['sha256']: raise SyncError('暂存文件已变化')
                        found.add(key)
            if found != plan['source'].keys(): raise SyncError('暂存目录内容不完整')
            # One durable intent flush precedes one atomic directory rename
            with open(folder/'operations.jsonl','wb') as log:
                for i,a in enumerate(plan['actions']):
                    if cancel and cancel.is_set(): raise SyncError('操作已取消')
                    log.write(canonical({'action':i,'parents':[]})+b'\n')
                log.flush(); os.fsync(log.fileno())
            verify_target(root,plan,patterns,single_file,scan_cache,scan_progress,single_directory,cancel)
            if cancel and cancel.is_set(): raise SyncError('操作已取消')
            os.rename(staged_root,safe_path(root,name))
            journal['applied']=list(plan['actions'])
            journal['state']='complete'; _save_journal(record,journal)
            if progress: progress(len(plan['actions']),len(plan['actions']),name)
            return str(record)
        for i, a in enumerate(plan['actions']):
            if cancel and cancel.is_set(): raise SyncError('操作已取消，正在恢复旧版本')
            p = safe_path(root, a['path'])
            current = None
            if p.is_dir(): current = {'kind':'dir'}
            elif p.is_file(): current = {'kind':'file','size':p.stat().st_size,'sha256':digest_file(p,cancel)}
            if not same(current,a['before']):
                raise SyncError(f'应用前目标文件又被修改：{a["path"]}')
            missing = []
            if a['op'] in ('copy', 'mkdir'):
                par = p.parent
                while par != root and not par.exists():
                    missing.append(par.relative_to(root).as_posix()); par = par.parent
            new_parents=[name for name in reversed(missing) if name not in parent_names]
            # Append and durably flush only this intent before mutating files.
            intents.write(canonical({'action':i,'parents':new_parents})+b'\n')
            os.fsync(intents.fileno())
            journal['applied'].append(a)
            journal['created_parents'].extend(new_parents); parent_names.update(new_parents)
            if a['op'] in ('copy','mkdir'):
                p.parent.mkdir(parents=True, exist_ok=True)
            if a['op'] == 'copy':
                if stage_job_id:
                    staged = transfer_stage_path(root, a['path'], stage_job_id)
                    os.utime(staged, ns=(a['after']['mtime_ns'], a['after']['mtime_ns']))
                    os.replace(staged, p)
                else:
                    # Legacy/local apply keeps atomic replacement for non-network callers.
                    import tempfile
                    fd, tmp = tempfile.mkstemp(prefix='.lps-', dir=p.parent)
                    os.close(fd)
                    try:
                        shutil.copyfile(stage / a['path'], tmp)
                        os.utime(tmp, ns=(a['after']['mtime_ns'], a['after']['mtime_ns']))
                        os.replace(tmp, p)
                    finally:
                        if os.path.exists(tmp): os.unlink(tmp)
            elif a['op'] == 'mkdir': p.mkdir(exist_ok=True)
            elif a['before']['kind'] == 'dir':
                # An excluded child must never be deleted with its parent.
                if p.exists() and not any(p.iterdir()): p.rmdir()
            else: p.unlink()
            if progress: progress(i + 1, len(plan['actions']), a['path'])
        journal['state'] = 'complete'; _save_journal(record, journal)
    except Exception:
        try:
            _restore(root, journal, folder)
            journal['state'] = 'rolled_back'; _save_journal(record, journal)
        except Exception as recovery:
            journal['state'] = 'recovery_required'; journal['error'] = str(recovery); _save_journal(record, journal)
        raise
    finally:
        intents.close()
    return str(record)

def restore(record, force=False):
    record = Path(record); journal = read_journal(record)
    root = Path(journal['root'])
    if journal['state'] in ('restored', 'rolled_back'):
        raise SyncError('此备份已恢复')
    if journal.get('bulk_directory') and journal['state'] != 'complete':
        # Before/after an atomic rename there is no partially applied directory
        current=scan_selected_directory(root,journal['bulk_directory'])
        if not current: journal['applied']=[]
        elif not equivalent(current,journal['plan']['source']):
            raise SyncError('接收目录已变化，请检查后恢复')
    if journal['state'] == 'complete' and not force:
        current = scan(root)
        known=set(journal['plan']['source']) | set(journal['plan']['target'])
        added_parents=set()
        for path in current.keys()-known:
            added_parents.update(str(parent) for parent in PurePosixPath(path).parents)
        for a in journal['applied']:
            if a['after'] is None and a['before']['kind'] == 'dir': continue
            if not same(current.get(a['path']), a['after']):
                raise SyncError(f'同步后文件已被修改，拒绝覆盖：{a["path"]}')
            if a['before'] is None and a['after'] and a['after']['kind']=='dir':
                if a['path'] in added_parents:
                    raise SyncError(f'新建目录里已有额外文件，拒绝移除：{a["path"]}')
    for a in journal['applied']:
        if a['before'] and a['before']['kind']=='file':
            old = record.parent/'old'/a['path']
            if not old.is_file() or digest_file(old)!=a['before']['sha256']:
                raise SyncError(f'旧版本备份校验失败：{a["path"]}')
    journal['state'] = 'restoring'; _save_journal(record,journal)
    try:
        _restore(root, journal, record.parent)
        journal['state'] = 'restored'; _save_journal(record, journal)
    except Exception as e:
        journal['state'] = 'recovery_required'; journal['error'] = str(e); _save_journal(record,journal)
        raise
