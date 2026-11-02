package app

import (
	"lanprojectsync/internal/engine"
	"path"
	"sort"
	"strings"
)

func previewRows(actions []engine.Action) []FileRow {
	rows := make([]FileRow, 0, len(actions))
	folderCounts := map[string]int{}
	dirRows := map[string]int{}
	for _, action := range actions {
		size := int64(0)
		kind := "file"
		if action.After != nil {
			size = action.After.Size
			kind = action.After.Kind
		} else if action.Before != nil {
			kind = action.Before.Kind
		}
		depth := strings.Count(action.Path, "/") + 1
		rows = append(rows, FileRow{
			Path:   action.Path,
			Op:     action.Op,
			Status: actionStatus(action),
			Size:   size,
			Kind:   kind,
			Depth:  depth,
		})
		if kind == "dir" {
			folderCounts[action.Path]++
			dirRows[action.Path] = len(rows) - 1
		}
		for parent := path.Dir(action.Path); parent != "." && parent != "/" && parent != ""; parent = path.Dir(parent) {
			folderCounts[parent]++
		}
	}
	for folder, count := range folderCounts {
		if index, ok := dirRows[folder]; ok {
			rows[index].Count = count
			continue
		}
		rows = append(rows, FileRow{Path: folder, Op: "scope", Kind: "dir", Depth: strings.Count(folder, "/") + 1, Count: count})
	}
	sort.Slice(rows, func(i, j int) bool { return pathLess(rows[i].Path, rows[j].Path) })
	return rows
}

func actionStatus(action engine.Action) string {
	switch action.Op {
	case "copy":
		if action.Before == nil {
			return "new"
		}
		return "overwrite"
	case "mkdir":
		return "new"
	case "delete":
		return "delete"
	default:
		return ""
	}
}

func countFileRows(rows []FileRow) FileStatusCounts {
	var counts FileStatusCounts
	for _, row := range rows {
		switch row.Status {
		case "new":
			counts.New++
		case "overwrite":
			counts.Overwrite++
		case "delete":
			counts.Delete++
		}
	}
	return counts
}

func normalizePreviewFilter(value string) string {
	return strings.ToLower(strings.TrimSpace(strings.ReplaceAll(value, "\\", "/")))
}

func previewDirs(rows []FileRow) []string {
	seen := map[string]struct{}{}
	for _, row := range rows {
		dir := row.Path
		if row.Kind != "dir" {
			dir = path.Dir(row.Path)
		}
		for dir != "." && dir != "/" && dir != "" {
			seen[dir] = struct{}{}
			dir = path.Dir(dir)
		}
	}
	dirs := make([]string, 0, len(seen))
	for dir := range seen {
		dirs = append(dirs, dir)
	}
	sort.Strings(dirs)
	if len(dirs) > 1000 {
		dirs = dirs[:1000]
	}
	return dirs
}

func previewRowMatches(row FileRow, terms []string, status, kind, dir string) bool {
	if status != "" && row.Status != status {
		return false
	}
	if kind != "" && row.Kind != kind {
		return false
	}
	if dir != "" {
		pathValue := strings.ToLower(row.Path)
		if pathValue != dir && !strings.HasPrefix(pathValue, dir+"/") {
			return false
		}
	}
	pathValue := strings.ToLower(row.Path)
	for _, term := range terms {
		if strings.ContainsAny(term, "*?[") {
			matched, err := path.Match(term, pathValue)
			if err == nil && matched {
				continue
			}
			matched, err = path.Match(term, path.Base(pathValue))
			if err == nil && matched {
				continue
			}
			return false
		}
		if !strings.Contains(pathValue, term) {
			return false
		}
	}
	return true
}

func filterPreviewRows(rows []FileRow, search, status, kind, dir string) []FileRow {
	status = strings.ToLower(strings.TrimSpace(status))
	kind = strings.ToLower(strings.TrimSpace(kind))
	dir = strings.TrimSuffix(normalizePreviewFilter(dir), "/")
	terms := strings.Fields(normalizePreviewFilter(search))
	if status == "" && kind == "" && dir == "" && len(terms) == 0 {
		return rows
	}
	out := make([]FileRow, 0, len(rows))
	for _, row := range rows {
		if previewRowMatches(row, terms, status, kind, dir) {
			out = append(out, row)
		}
	}
	return out
}

func (a *App) previewRowsFor(id string) ([]FileRow, FileStatusCounts, []string) {
	a.mu.Lock()
	if p := a.preview; p != nil && p.ID == id {
		rows := p.Rows
		counts := p.RowCounts
		dirs := p.Dirs
		if counts == (FileStatusCounts{}) {
			counts = countFileRows(rows)
		}
		a.mu.Unlock()
		return rows, counts, dirs
	}
	a.mu.Unlock()
	a.service.Mu.Lock()
	defer a.service.Mu.Unlock()
	j := a.service.Jobs[id]
	if j == nil {
		return nil, FileStatusCounts{}, nil
	}
	rows := previewRows(j.Req.Plan.Actions)
	return rows, countFileRows(rows), nil
}

// PreviewFiles returns a filtered page of the confirmation list. The old Files
// method is kept for bindings/peers that only need page zero; the desktop UI
// uses this method so search/filter/jump never has to load the whole plan.
func (a *App) PreviewFiles(id string, page int, search, status, kind, dir string) map[string]any {
	if page < 0 {
		page = 0
	}
	allRows, counts, dirs := a.previewRowsFor(id)
	filtered := filterPreviewRows(allRows, search, status, kind, dir)
	start := min(page*100, len(filtered))
	end := min(start+100, len(filtered))
	rows := append([]FileRow{}, filtered[start:end]...)
	if page != 0 || strings.TrimSpace(search) != "" || strings.TrimSpace(status) != "" || strings.TrimSpace(kind) != "" || strings.TrimSpace(dir) != "" {
		dirs = nil
	} else if dirs == nil {
		dirs = previewDirs(allRows)
	}
	return map[string]any{
		"rows":   rows,
		"total":  len(filtered),
		"all":    len(allRows),
		"page":   page,
		"counts": counts,
		"dirs":   dirs,
	}
}

func (a *App) Files(id string, page int) map[string]any {
	return a.PreviewFiles(id, page, "", "", "", "")
}
