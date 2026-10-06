"""Stable, unique labels for project pickers."""
from collections import Counter
from pathlib import Path
import os


def project_path_key(path):
    """Canonical identity for a project folder, independent of its display name."""
    return os.path.normcase(os.path.realpath(Path(path).expanduser().absolute()))


def project_path_duplicate(path, projects):
    key=project_path_key(path)
    return any(isinstance(project,dict) and project.get('path')
               and project_path_key(project['path'])==key for project in projects)


def project_choice_options(projects):
    """Return unique display labels and the project IDs in matching order.

    Project names are user-editable and may differ only by whitespace/case, so
    a label must never be used as an implicit project identity.
    """
    projects = list(projects)
    names = [str(project.get('name', '')).strip() or '未命名项目' for project in projects]
    counts = Counter(name.casefold() for name in names)
    labels = []
    ids = []
    used = set()
    for index, (project, name) in enumerate(zip(projects, names), 1):
        project_id = str(project.get('id', ''))
        label = name
        if counts[name.casefold()] > 1:
            path = project.get('path')
            suffix = Path(path).parent.name if path else ''
            suffix = suffix.strip() or project_id[:8] or str(index)
            label = f'{name} ({suffix})'
        candidate = label
        if candidate.casefold() in used:
            suffix = project_id[:8] or str(index)
            candidate = f'{label} · {suffix}'
            collision = 2
            while candidate.casefold() in used:
                candidate = f'{label} · {suffix}-{collision}'
                collision += 1
        labels.append(candidate)
        ids.append(project_id)
        used.add(candidate.casefold())
    return labels, ids


def project_id_for_choice(value, labels, project_ids):
    """Resolve a displayed value only when it identifies exactly one project."""
    if len(labels) != len(project_ids):
        return None
    matches = [index for index, label in enumerate(labels) if label == value]
    if len(matches) != 1:
        return None
    return project_ids[matches[0]]
