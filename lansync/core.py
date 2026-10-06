"""Filesystem plans, verified staging and recoverable transactions."""
import fnmatch
import hashlib
import json
import os
import re
import shutil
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
    return path.is_symlink() or bool(getattr(path.lstat(), 'st_file_attributes', 0) & 0x400)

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

def scan(root, patterns=(), cancel=None, workers=DEFAULT_SCAN_WORKERS):
    root = Path(root).absolute()
    if not root.is_dir() or is_link(root):
        raise SyncError('项目目录不存在，或是目录联接/符号链接')
    workers = max(1, min(MAX_SCAN_WORKERS, workers if type(workers) is int else DEFAULT_SCAN_WORKERS))
    result = {}
    folded = set()
    files_to_hash = []
    for base, dirs, files in os.walk(root, followlinks=False):
        dirs.sort(); files.sort()
        directory_names = set(dirs)
        keep = []
        for name in dirs + files:
            if cancel and cancel.is_set():
                raise SyncError('操作已取消')
            path = Path(base) / name
            rel = relative(path.relative_to(root).as_posix())
            if base == str(root) and _TRANSFER_DIR.fullmatch(name):
                continue
            if excluded(rel, patterns):
                continue
            if is_link(path):
                raise SyncError(f'项目含链接/目录联接，请排除后重试：{rel}')
            if rel.casefold() in folded:
                raise SyncError(f'文件名大小写冲突：{rel}')
            folded.add(rel.casefold())
            if name in directory_names:
                keep.append(name); result[rel] = {'kind': 'dir'}
            else:
                files_to_hash.append((path, rel))
        dirs[:] = keep

    def hash_one(item):
        path, rel = item
        if cancel and cancel.is_set():
            raise SyncError('操作已取消')
        before = path.stat()
        sha = digest_file(path, cancel)
        after = path.stat()
        if (before.st_size, before.st_mtime_ns) != (after.st_size, after.st_mtime_ns):
            raise SyncError(f'扫描期间文件发生变化：{rel}')
        return rel, {'kind': 'file', 'size': after.st_size, 'sha256': sha, 'mtime_ns': after.st_mtime_ns}

    if files_to_hash:
        iterator = iter(files_to_hash)
        with ThreadPoolExecutor(max_workers=min(workers, len(files_to_hash)), thread_name_prefix='lps-scan') as pool:
            pending = set()
            for _ in range(min(len(files_to_hash), workers * 4)):
                pending.add(pool.submit(hash_one, next(iterator)))
            while pending:
                if cancel and cancel.is_set():
                    for future in pending: future.cancel()
                    raise SyncError('操作已取消')
                done, pending = wait(pending, timeout=.1 if cancel else None, return_when=FIRST_COMPLETED)
                try:
                    for future in done:
                        rel, entry = future.result()
                        result[rel] = entry
                        try: item = next(iterator)
                        except StopIteration: continue
                        pending.add(pool.submit(hash_one, item))
                except Exception:
                    for future in pending: future.cancel()
                    raise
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

def verify_target(root, plan, patterns=(), single_file=False):
    if single_file:
        if len(plan['selections']) != 1:
            raise SyncError('单文件请求路径无效')
        current = scan_selected_file(root, plan['selections'][0])
    else:
        current = scope(scan(root, patterns), plan['selections'])
    if not equivalent(current, plan['target']):
        raise SyncError('目标文件已在预览/审批后变化，请重新扫描并申请')

def prepare_backups(root, plan, folder, patterns=(), single_file=False):
    """Save old target files before transfer so commit does not copy them afterwards."""
    root, folder = Path(root), Path(folder)
    validate_plan(plan)
    verify_target(root, plan, patterns, single_file)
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
        verify_target(root, plan, patterns, single_file)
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
          stage_job_id=None, backups_prepared=False, single_file=False):
    root, stage, folder = Path(root), Path(stage), Path(folder)
    validate_plan(plan)
    verify_target(root, plan, patterns, single_file)
    for a in plan['actions']:
        if a['op'] == 'copy':
            f = transfer_stage_path(root, a['path'], stage_job_id) if stage_job_id else stage / a['path']
            if not f.is_file() or f.stat().st_size != a['after']['size'] or digest_file(f) != a['after']['sha256']:
                raise SyncError(f'暂存文件校验失败：{a["path"]}')
    if backups_prepared:
        _verify_backups(plan, folder)
    else:
        prepare_backups(root, plan, folder, patterns, single_file)
    verify_target(root, plan, patterns, single_file)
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
