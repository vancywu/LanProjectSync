package app

import (
	"lanprojectsync/internal/agentapi"
	"lanprojectsync/internal/engine"
	"path"
	"sort"
	"strings"
)

func previewRows(actions []engine.Action) []FileRow {
	rows := make([]FileRow, 0, len(actions))
	type folderRef struct {
		count     int
		rowIndex  int
		hasAction bool
	}
	folders := make(map[string]folderRef)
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
			ref := folders[action.Path]
			ref.count++
			ref.rowIndex = len(rows) - 1
			ref.hasAction = true
			folders[action.Path] = ref
		}
		for parent := path.Dir(action.Path); parent != "." && parent != "/" && parent != ""; parent = path.Dir(parent) {
			ref := folders[parent]
			ref.count++
			folders[parent] = ref
		}
	}
	for folder, ref := range folders {
		if ref.hasAction {
			rows[ref.rowIndex].Count = ref.count
			continue
		}
		rows = append(rows, FileRow{Path: folder, Op: "scope", Kind: "dir", Depth: strings.Count(folder, "/") + 1, Count: ref.count})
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
	limitReached := false
	for _, row := range rows {
		dir := row.Path
		if row.Kind != "dir" {
			dir = path.Dir(row.Path)
		}
		for dir != "." && dir != "/" && dir != "" {
			seen[dir] = struct{}{}
			if len(seen) >= 1000 {
				limitReached = true
				break
			}
			dir = path.Dir(dir)
		}
		if limitReached {
			break
		}
	}
	dirs := make([]string, 0, len(seen))
	for dir := range seen {
		dirs = append(dirs, dir)
	}
	sort.Strings(dirs)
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

func filterPreviewPage(rows []FileRow, page int, search, status, kind, dir string) ([]FileRow, int) {
	status = strings.ToLower(strings.TrimSpace(status))
	kind = strings.ToLower(strings.TrimSpace(kind))
	dir = strings.TrimSuffix(normalizePreviewFilter(dir), "/")
	terms := strings.Fields(normalizePreviewFilter(search))
	maxInt := int(^uint(0) >> 1)
	start := maxInt
	if page <= maxInt/100 {
		start = page * 100
	}
	out := make([]FileRow, 0, 100)
	total := 0
	for _, row := range rows {
		if !previewRowMatches(row, terms, status, kind, dir) {
			continue
		}
		if total >= start && len(out) < 100 {
			out = append(out, row)
		}
		total++
	}
	return out, total
}

func (a *App) previewRowsFor(id string) ([]FileRow, FileStatusCounts, []string) {
	a.mu.Lock()
	var actions []engine.Action
	found := false
	if p := a.preview; p != nil && p.ID == id {
		actions = p.Plan.Actions
		found = true
	}
	a.mu.Unlock()
	if !found {
		a.agentPreviewMu.Lock()
		if job := a.activeAgentTransfer; job != nil && job.plan != nil && job.plan.ID == id && job.status.State == agentapi.JobLocalConfirm && !job.decided {
			actions = job.plan.Plan.Actions
			found = true
		}
		a.agentPreviewMu.Unlock()
	}
	if !found {
		a.service.Mu.Lock()
		j := a.service.Jobs[id]
		if j != nil {
			actions = j.Req.Plan.Actions
			found = true
		}
		a.service.Mu.Unlock()
	}
	if !found {
		return nil, FileStatusCounts{}, nil
	}
	a.previewCacheMu.Lock()
	defer a.previewCacheMu.Unlock()
	a.mu.Lock()
	if a.previewCacheID == id && a.previewCacheRows != nil {
		rows := a.previewCacheRows
		counts := a.previewCacheCounts
		a.mu.Unlock()
		return rows, counts, nil
	}
	a.mu.Unlock()
	rows := previewRows(actions)
	counts := countFileRows(rows)
	a.mu.Lock()
	a.previewCacheID = id
	a.previewCacheRows = rows
	a.previewCacheCounts = counts
	a.mu.Unlock()
	return rows, counts, nil
}

// ReleasePreview drops the review-row cache after the dialog closes; the plan
// remains available for approval or transfer without retaining duplicate rows.
func (a *App) ReleasePreview(id string) {
	a.previewCacheMu.Lock()
	a.mu.Lock()
	if a.previewCacheID == id {
		a.previewCacheID = ""
		a.previewCacheRows = nil
		a.previewCacheCounts = FileStatusCounts{}
	}
	a.mu.Unlock()
	a.previewCacheMu.Unlock()
}

// PreviewFiles returns a filtered page of the confirmation list. The old Files
// method is kept for bindings/peers that only need page zero; the desktop UI
// uses this method so search/filter/jump never has to load the whole plan.
func (a *App) PreviewFiles(id string, page int, search, status, kind, dir string) map[string]any {
	if page < 0 {
		page = 0
	}
	allRows, counts, dirs := a.previewRowsFor(id)
	rows, total := filterPreviewPage(allRows, page, search, status, kind, dir)
	if total == 0 {
		page = 0
	} else if page > (total-1)/100 {
		page = (total - 1) / 100
		rows, _ = filterPreviewPage(allRows, page, search, status, kind, dir)
	}
	if page != 0 || strings.TrimSpace(search) != "" || strings.TrimSpace(status) != "" || strings.TrimSpace(kind) != "" || strings.TrimSpace(dir) != "" {
		dirs = nil
	} else if dirs == nil {
		dirs = previewDirs(allRows)
	}
	return map[string]any{
		"rows":   rows,
		"total":  total,
		"all":    len(allRows),
		"page":   page,
		"counts": counts,
		"dirs":   dirs,
	}
}

// PreviewChildren returns one page of direct children for a directory. It lets
// the confirmation tree expand on demand instead of copying a multi-million
// row manifest into browser memory before the dialog becomes usable.
func (a *App) PreviewChildren(id, parent string, page int) map[string]any {
	if page < 0 {
		page = 0
	}
	parent = strings.ReplaceAll(strings.TrimSpace(parent), "\\", "/")
	if parent == "." {
		parent = ""
	}
	if parent != "" {
		if _, err := engine.Relative(parent); err != nil {
			return map[string]any{"rows": []FileRow{}, "total": 0, "all": 0, "page": page, "counts": FileStatusCounts{}}
		}
	}
	allRows, counts, _ := a.previewRowsFor(id)
	start := 0
	if parent != "" {
		start = sort.Search(len(allRows), func(i int) bool { return !pathLess(allRows[i].Path, parent) })
	}
	collect := func(page int) ([]FileRow, int) {
		maxInt := int(^uint(0) >> 1)
		pageStart := maxInt
		if page <= maxInt/100 {
			pageStart = page * 100
		}
		rows := make([]FileRow, 0, 100)
		children := 0
		for i := start; i < len(allRows); i++ {
			row := allRows[i]
			if parent != "" && row.Path != parent && !strings.HasPrefix(row.Path, parent+"/") {
				break
			}
			rowParent := path.Dir(row.Path)
			isChild := parent == "" && rowParent == "." || parent != "" && rowParent == parent
			if !isChild {
				continue
			}
			if children >= pageStart && len(rows) < 100 {
				rows = append(rows, row)
			}
			children++
		}
		return rows, children
	}
	rows, total := collect(page)
	if total == 0 {
		page = 0
	} else if page > (total-1)/100 {
		page = (total - 1) / 100
		rows, _ = collect(page)
	}
	return map[string]any{"rows": rows, "total": total, "all": len(allRows), "page": page, "counts": counts}
}

func (a *App) Files(id string, page int) map[string]any {
	return a.PreviewFiles(id, page, "", "", "", "")
}
