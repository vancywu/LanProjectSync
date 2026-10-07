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
                            [(root_key, name, value[0], value[1], str(value[2]), str(value[3]), value[4])
                             for name, value in entries])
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

def scan_file(path, cancel=None):
    """Create a one-file manifest for standalone file sending."""
    path = Path(path).absolute()
    if not path.is_file() or is_link(path):
        raise SyncError('所选文件不存在，或是链接文件')
    name = relative(path.name)
    root = path.parent.resolve()
    path = root / name
    before = path.stat()
    sha = digest_file(path, cancel)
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
    temp.write_bytes(canonical(value))
    os.replace(temp, path)

def relative(name):
    if not isinstance(name, str) or '\\' in name or ':' in name or '\x00' in name:
        raise SyncError('非法相对路径')
    p = PurePosixPath(name)
    if p.is_absolute() or any(x in ('..', '.') for x in name.split('/')) or not name:
        raise SyncError('非法相对路径')
    for part in p.parts:
        if part.endswith((' ', '.')) or any(c in part for c in '<>"|?*'):
            raise SyncError('Windows 不支持的文件名')
        if part.split('.')[0].upper() in {'CON','PRN','AUX','NUL',*[f'COM{i}' for i in range(1,10)],*[f'LPT{i}' for i in range(1,10)]}:
            raise SyncError('保留的设备文件名')
    return p.as_posix()

def is_link(path):
    return _is_link_stat(path.lstat())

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
    if not cur.resolve().is_relative_to(root.resolve()):
        raise SyncError('路径超出项目目录')
    return cur

def excluded(name, patterns):
    return any(fnmatch.fnmatchcase(name, p) or any(fnmatch.fnmatchcase(x, p) for x in name.split('/')) for p in patterns)

def scan(root, patterns=(), cancel=None, workers=DEFAULT_SCAN_WORKERS, cache=None, progress=None):
    root = Path(root).absolute()
    if not root.is_dir() or is_link(root):
        raise SyncError('项目目录不存在，或是目录联接/符号链接')
    workers = max(1, min(MAX_SCAN_WORKERS, workers if type(workers) is int else DEFAULT_SCAN_WORKERS))
    result = {}
    folded = set()
    files_to_hash = []
    cached_files = []
    cache_updates = []
    cache_seen = []
    cached_root, cached_entries = cache.snapshot(root) if cache else (None, {})
    walked = 0
    last_walk_report = 0.0
    if progress:
        progress('walk', 0, 0, '')
    for base, dirs, files in os.walk(root, followlinks=False):
        directory_names = set(dirs)
        keep = []
        for name in dirs + files:
            if cancel and cancel.is_set():
                raise SyncError('操作已取消')
            walked += 1
            path = Path(base) / name
            rel = relative(path.relative_to(root).as_posix())
            if base == str(root) and _TRANSFER_DIR.fullmatch(name):
                continue
            if excluded(rel, patterns):
                continue
            info = path.lstat()
            if _is_link_stat(info):
                raise SyncError(f'项目含链接/目录联接，请排除后重试：{rel}')
            if rel.casefold() in folded:
                raise SyncError(f'文件名大小写冲突：{rel}')
            folded.add(rel.casefold())
            if name in directory_names:
                keep.append(name); result[rel] = {'kind': 'dir'}
            else:
                if not stat.S_ISREG(info.st_mode):
                    raise SyncError(f'不支持的文件类型：{rel}')
                metadata = _file_metadata(info)
                cache_seen.append(rel)
                previous = cached_entries.get(rel)
                if previous and previous[:4] == metadata:
                    result[rel] = {'kind': 'file', 'size': metadata[0], 'sha256': previous[4], 'mtime_ns': metadata[1]}
                    cached_files.append((path, rel, metadata))
                else:
                    files_to_hash.append((path, rel, metadata))
            now = time.monotonic()
            if progress and (walked == 1 or walked % 128 == 0 or now - last_walk_report >= .15):
                progress('walk', walked, 0, rel)
                last_walk_report = now
        dirs[:] = keep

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
    if cache:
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

def validate_plan(plan):
    rebuilt = build_plan(plan['source'], plan['target'], plan['selections'], plan['mirror'])
    if canonical(rebuilt) != canonical(plan):
        raise SyncError('差异计划不一致')
    for m in (plan['source'], plan['target']):
        if len(m) > 1000000:
            raise SyncError('文件清单过大')
        for p, entry in m.items():
            relative(p)
            if entry['kind'] not in ('dir', 'file'):
                raise SyncError('无效文件类型')
            if entry['kind'] == 'file' and (not isinstance(entry['size'], int) or entry['size'] < 0 or len(entry['sha256']) != 64):
                raise SyncError('无效文件元数据')

def verify_target(root, plan, patterns=(), single_file=False, scan_cache=None, scan_progress=None):
    if single_file:
        if len(plan['selections']) != 1:
            raise SyncError('单文件请求路径无效')
        current = scan_selected_file(root, plan['selections'][0])
    else:
        current = scope(scan(root, patterns, cache=scan_cache, progress=scan_progress), plan['selections'])
    if not equivalent(current, plan['target']):
        raise SyncError('目标文件已在预览/审批后变化，请重新扫描并申请')

def prepare_backups(root, plan, folder, patterns=(), single_file=False, scan_cache=None, scan_progress=None):
    """Save old target files before transfer so commit does not copy them afterwards."""
    root, folder = Path(root), Path(folder)
    validate_plan(plan)
    verify_target(root, plan, patterns, single_file, scan_cache, scan_progress)
    required = sum(a['before']['size'] for a in plan['actions']
                   if a['before'] and a['before']['kind'] == 'file')
    folder.mkdir(parents=True, exist_ok=True)
    try:
        atomic_json(folder / 'backup.json', {'root': str(root.absolute())})
        if shutil.disk_usage(folder).free < required + 16 * 1024 * 1024:
            raise SyncError('备份空间不足')
        for a in plan['actions']:
            if a['before'] and a['before']['kind'] == 'file':
                old = folder / 'old' / a['path']
                old.parent.mkdir(parents=True, exist_ok=True)
                shutil.copy2(safe_path(root, a['path']), old)
                if digest_file(old) != a['before']['sha256']:
                    raise SyncError('备份期间文件发生变化，请重试')
        verify_target(root, plan, patterns, single_file, scan_cache, scan_progress)
    except Exception:
        shutil.rmtree(folder, ignore_errors=True)
        raise
    return folder

def _verify_backups(plan, folder):
    for a in plan['actions']:
        before = a['before']
        if before and before['kind'] == 'file':
            backup = folder / 'old' / a['path']
            if (not backup.is_file() or backup.stat().st_size != before['size']
                    or digest_file(backup) != before['sha256']):
                raise SyncError(f'旧版本备份校验失败：{a["path"]}')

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
          stage_job_id=None, backups_prepared=False, single_file=False, scan_cache=None, scan_progress=None):
    root, stage, folder = Path(root), Path(stage), Path(folder)
    validate_plan(plan)
    verify_target(root, plan, patterns, single_file, scan_cache, scan_progress)
    for a in plan['actions']:
        if a['op'] == 'copy':
            f = transfer_stage_path(root, a['path'], stage_job_id) if stage_job_id else stage / a['path']
            if not f.is_file() or f.stat().st_size != a['after']['size'] or digest_file(f) != a['after']['sha256']:
                raise SyncError(f'暂存文件校验失败：{a["path"]}')
    if backups_prepared:
        _verify_backups(plan, folder)
    else:
        prepare_backups(root, plan, folder, patterns, single_file, scan_cache, scan_progress)
    verify_target(root, plan, patterns, single_file, scan_cache, scan_progress)
    journal = {'root': str(root.absolute()), 'plan': plan, 'applied': [], 'created_parents': [], 'state': 'applying', 'time': time.time()}
    record = folder / 'journal.json'
    atomic_json(record, journal)
    try:
        for i, a in enumerate(plan['actions']):
            if cancel and cancel.is_set(): raise SyncError('操作已取消，正在恢复旧版本')
            p = safe_path(root, a['path'])
            current = None
            if p.is_dir(): current = {'kind':'dir'}
            elif p.is_file(): current = {'kind':'file','size':p.stat().st_size,'sha256':digest_file(p)}
            if not same(current,a['before']):
                raise SyncError(f'应用前目标文件又被修改：{a["path"]}')
            # Persist intent before each mutation for crash recovery.
            journal['applied'].append(a); atomic_json(record, journal)
            if a['op'] in ('copy', 'mkdir'):
                missing = []
                par = p.parent
                while par != root and not par.exists():
                    missing.append(par.relative_to(root).as_posix()); par = par.parent
                for name in reversed(missing):
                    if name not in journal['created_parents']: journal['created_parents'].append(name)
                atomic_json(record, journal)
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
        journal['state'] = 'complete'; atomic_json(record, journal)
    except Exception:
        try:
            _restore(root, journal, folder)
            journal['state'] = 'rolled_back'; atomic_json(record, journal)
        except Exception as recovery:
            journal['state'] = 'recovery_required'; journal['error'] = str(recovery); atomic_json(record, journal)
        raise
    return str(record)

def restore(record, force=False):
    record = Path(record); journal = json.loads(record.read_text('utf-8'))
    root = Path(journal['root'])
    if journal['state'] in ('restored', 'rolled_back'):
        raise SyncError('此备份已恢复')
    if journal['state'] == 'complete' and not force:
        current = scan(root)
        for a in journal['applied']:
            if a['after'] is None and a['before']['kind'] == 'dir': continue
            if not same(current.get(a['path']), a['after']):
                raise SyncError(f'同步后文件已被修改，拒绝覆盖：{a["path"]}')
            if a['before'] is None and a['after'] and a['after']['kind']=='dir':
                known = set(journal['plan']['source']) | set(journal['plan']['target'])
                if any(p.startswith(a['path']+'/') and p not in known for p in current):
                    raise SyncError(f'新建目录里已有额外文件，拒绝移除：{a["path"]}')
    for a in journal['applied']:
        if a['before'] and a['before']['kind']=='file':
            old = record.parent/'old'/a['path']
            if not old.is_file() or digest_file(old)!=a['before']['sha256']:
                raise SyncError(f'旧版本备份校验失败：{a["path"]}')
    journal['state'] = 'restoring'; atomic_json(record,journal)
    try:
        _restore(root, journal, record.parent)
        journal['state'] = 'restored'; atomic_json(record, journal)
    except Exception as e:
        journal['state'] = 'recovery_required'; journal['error'] = str(e); atomic_json(record,journal)
        raise
