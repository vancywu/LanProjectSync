"""Safe operations on the application's private data directory."""
import os
import json
import shutil
from pathlib import Path


def clear_data_directory(path):
    root=Path(path)
    if root.is_symlink():
        raise ValueError('软件数据目录不能是符号链接')
    root.mkdir(parents=True,exist_ok=True)
    root=root.resolve()
    if root == Path(root.anchor) or len(root.parts)<3:
        raise ValueError('拒绝清理过于宽泛的目录')
    protected=[Path.home().resolve(),Path.cwd().resolve()]
    for env in ('WINDIR','LOCALAPPDATA'):
        value=os.environ.get(env)
        if value: protected.append(Path(value).resolve())
    if any(root==item or item.is_relative_to(root) for item in protected):
        raise ValueError('软件数据目录与系统或用户目录重叠，已拒绝清理')
    for child in root.iterdir():
        if child.is_symlink() or child.is_file(): child.unlink()
        elif child.is_dir(): shutil.rmtree(child)


def _project_key(path):
    return os.path.normcase(os.path.realpath(Path(path).absolute()))


def clear_backups(data_path, project_root=None):
    """Remove backup history for all projects or one project, without touching projects."""
    data = Path(data_path)
    if data.is_symlink():
        raise ValueError('软件数据目录不能是符号链接')
    backups = data / 'backups'
    if backups.is_symlink():
        raise ValueError('备份目录不能是符号链接')
    if not backups.exists():
        return 0
    if not backups.is_dir():
        raise ValueError('备份路径不是文件夹')

    if project_root is None:
        selected = list(backups.iterdir())
    else:
        key = _project_key(project_root)
        selected = []
        for folder in backups.iterdir():
            if folder.is_symlink() or not folder.is_dir():
                continue
            roots = []
            for filename in ('journal.json', 'backup.json'):
                record = folder / filename
                if record.is_symlink() or not record.is_file():
                    continue
                try:
                    value = json.loads(record.read_text('utf-8'))
                except (OSError, ValueError):
                    continue
                if isinstance(value, dict) and isinstance(value.get('root'), str):
                    roots.append(value['root'])
            if any(_project_key(root) == key for root in roots):
                selected.append(folder)

    for entry in selected:
        if entry.is_symlink() or entry.is_file():
            entry.unlink()
        elif entry.is_dir():
            shutil.rmtree(entry)
    return len(selected)
