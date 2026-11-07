package app

import (
	"path"
	"sort"
	"strings"

	"lanprojectsync/internal/engine"
)

// TransferResult keeps the approved plan and the per-action outcome so the
// completion dialog can render the same tree the user approved, with a status
// badge on every node.
type TransferResult struct {
	ID        string
	Name      string
	Direction string
	State     string
	Message   string
	Summary   engine.Metrics
	Plan      engine.Plan
	Results   []engine.ActionResult
	Created   float64
}

func resultDefaultState(state string) string {
	if state == "complete" {
		return engine.ResultOK
	}
	return engine.ResultNotRun
}

func resultRank(state string) int {
	switch state {
	case engine.ResultFailed:
		return 3
	case engine.ResultNotRun:
		return 2
	case engine.ResultSkipped:
		return 1
	default:
		return 0
	}
}

// resultRows turns the plan into tree rows carrying a per-path result. Only
// directories that are real actions or ancestors of an action are emitted, so
// the dialog stays the same shape as the approval dialog.
func resultRows(result *TransferResult) []FileRow {
	if result == nil {
		return nil
	}
	states := make(map[string]engine.ActionResult, len(result.Results))
	for _, item := range result.Results {
		states[item.Path] = item
	}
	defaultState := resultDefaultState(result.State)
	rows := previewRows(result.Plan.Actions)
	for i := range rows {
		if item, ok := states[rows[i].Path]; ok {
			rows[i].Result = item.State
			rows[i].Error = item.Message
		} else {
			rows[i].Result = defaultState
		}
	}
	sort.Slice(rows, func(i, j int) bool { return pathLess(rows[i].Path, rows[j].Path) })
	// Parent rows precede descendants in path order. Fold each row into its
	// parent in reverse order so collapsed folders show their worst descendant
	// without scanning the full list once for every directory.
	directories := make(map[string]int, len(rows))
	for i := range rows {
		if rows[i].Kind == "dir" {
			directories[rows[i].Path] = i
		}
	}
	for i := len(rows) - 1; i >= 0; i-- {
		parent := path.Dir(rows[i].Path)
		if parent == "." || parent == "/" || parent == "" {
			continue
		}
		if parentIndex, ok := directories[parent]; ok && resultRank(rows[i].Result) > resultRank(rows[parentIndex].Result) {
			rows[parentIndex].Result = rows[i].Result
		}
	}
	return rows
}

func (a *App) resultRowsFor(id string) []FileRow {
	a.mu.Lock()
	result := a.lastResult
	a.mu.Unlock()
	if result == nil || result.ID != id {
		return nil
	}
	a.previewCacheMu.Lock()
	defer a.previewCacheMu.Unlock()
	if a.previewCacheID == "result:"+id && a.previewCacheRows != nil {
		return a.previewCacheRows
	}
	rows := resultRows(result)
	a.mu.Lock()
	a.previewCacheID = "result:" + id
	a.previewCacheRows = rows
	a.previewCacheCounts = FileStatusCounts{}
	a.mu.Unlock()
	return rows
}

func (a *App) resultViewLocked() any {
	result := a.lastResult
	if result == nil {
		return nil
	}
	total := len(result.Plan.Actions)
	return map[string]any{
		"id": result.ID, "name": result.Name, "direction": result.Direction,
		"state": result.State, "message": result.Message, "created": result.Created,
		"summary": result.Summary, "result_counts": engine.CountResults(result.Results, total, result.State == "complete"),
	}
}

// ResultChildren pages direct children of a directory in the result tree.
func (a *App) ResultChildren(id, parent string, page int) map[string]any {
	if page < 0 {
		page = 0
	}
	parent = strings.ReplaceAll(strings.TrimSpace(parent), "\\", "/")
	if parent == "." {
		parent = ""
	}
	allRows := a.resultRowsFor(id)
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
	return map[string]any{"rows": rows, "total": total, "all": len(allRows), "page": page}
}

// ResultFiles filters the result tree by path and by outcome. It mirrors the
// approval dialog's filtered page so users can jump straight to failures.
func (a *App) ResultFiles(id string, page int, search, status, kind string) map[string]any {
	if page < 0 {
		page = 0
	}
	allRows := a.resultRowsFor(id)
	terms := strings.Fields(normalizePreviewFilter(search))
	status = strings.ToLower(strings.TrimSpace(status))
	kind = strings.ToLower(strings.TrimSpace(kind))
	matches := func(row FileRow) bool {
		return (status == "" || row.Result == status) &&
			(kind == "" || row.Kind == kind) && previewRowMatches(row, terms, "", "", "")
	}
	total := 0
	for _, row := range allRows {
		if matches(row) {
			total++
		}
	}
	if total == 0 {
		page = 0
	} else if page > (total-1)/100 {
		page = (total - 1) / 100
	}
	start := page * 100
	rows := make([]FileRow, 0, 100)
	matched := 0
	for _, row := range allRows {
		if !matches(row) {
			continue
		}
		if matched >= start && len(rows) < 100 {
			rows = append(rows, row)
		}
		matched++
	}
	return map[string]any{"rows": rows, "total": total, "all": len(allRows), "page": page}
}
