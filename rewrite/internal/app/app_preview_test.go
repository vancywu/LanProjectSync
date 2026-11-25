package app

import (
	"fmt"
	"testing"

	"lanprojectsync/internal/engine"
)

func TestPreviewRowsMergesDirectoryActions(t *testing.T) {
	dir := engine.Entry{Kind: "dir"}
	fileA := engine.Entry{Kind: "file", Size: 10}
	fileB := engine.Entry{Kind: "file", Size: 20}
	rows := previewRows([]engine.Action{
		{Path: "new", Op: "mkdir", After: &dir},
		{Path: "new/a.txt", Op: "copy", After: &fileA},
		{Path: "existing/b.txt", Op: "copy", After: &fileB},
		{Path: "removed", Op: "delete", Before: &dir},
	})

	seen := map[string]int{}
	var newRow, existingRow, removedRow *FileRow
	for index := range rows {
		seen[rows[index].Path]++
		switch rows[index].Path {
		case "new":
			newRow = &rows[index]
		case "existing":
			existingRow = &rows[index]
		case "removed":
			removedRow = &rows[index]
		}
	}
	for name, count := range seen {
		if count != 1 {
			t.Fatalf("row %q appears %d times, want once", name, count)
		}
	}
	if newRow == nil || newRow.Op != "mkdir" || newRow.Count != 2 {
		t.Fatalf("new dir row = %+v, want mkdir with count 2", newRow)
	}
	if existingRow == nil || existingRow.Op != "scope" || existingRow.Count != 1 {
		t.Fatalf("existing dir row = %+v, want scope with count 1", existingRow)
	}
	if removedRow == nil || removedRow.Op != "delete" || removedRow.Count != 1 {
		t.Fatalf("removed dir row = %+v, want delete with count 1", removedRow)
	}
	if newRow.Status != "new" || existingRow.Status != "" || removedRow.Status != "delete" {
		t.Fatalf("statuses = new:%q existing:%q removed:%q", newRow.Status, existingRow.Status, removedRow.Status)
	}
	if len(rows) != 5 {
		t.Fatalf("rows = %d, want 5: %+v", len(rows), rows)
	}
}

func TestPreviewRowsStatusAndFilters(t *testing.T) {
	dir := engine.Entry{Kind: "dir"}
	before := engine.Entry{Kind: "file", Size: 10}
	after := engine.Entry{Kind: "file", Size: 20}
	rows := previewRows([]engine.Action{
		{Path: "src/new.go", Op: "copy", After: &after},
		{Path: "src/old.go", Op: "copy", Before: &before, After: &after},
		{Path: "src/removed.go", Op: "delete", Before: &before},
		{Path: "docs/readme.md", Op: "copy", After: &after},
		{Path: "newdir", Op: "mkdir", After: &dir},
	})
	counts := countFileRows(rows)
	if counts.New != 3 || counts.Overwrite != 1 || counts.Delete != 1 {
		t.Fatalf("counts = %+v", counts)
	}
	filtered := filterPreviewRows(rows, "", "new", "", "")
	if len(filtered) != 3 {
		t.Fatalf("new filter = %d rows, want 3", len(filtered))
	}
	filtered = filterPreviewRows(rows, "*.go", "", "file", "src")
	if len(filtered) != 3 {
		t.Fatalf("glob/dir/kind filter = %d rows, want 3", len(filtered))
	}
	filtered = filterPreviewRows(rows, "readme", "", "", "")
	if len(filtered) != 1 || filtered[0].Path != "docs/readme.md" {
		t.Fatalf("search filter = %+v", filtered)
	}
	filtered = filterPreviewRows(rows, "", "delete", "", "")
	if len(filtered) != 1 || filtered[0].Path != "src/removed.go" {
		t.Fatalf("delete filter = %+v", filtered)
	}
	dirs := previewDirs(rows)
	if len(dirs) != 3 || dirs[0] != "docs" || dirs[1] != "newdir" || dirs[2] != "src" {
		t.Fatalf("dirs = %v, want [docs newdir src]", dirs)
	}
}

func TestPreviewFilesFiltersAndCounts(t *testing.T) {
	actions := []engine.Action{
		{Path: "src/new.go", Op: "copy", After: &engine.Entry{Kind: "file", Size: 10}},
		{Path: "src/old.go", Op: "copy", Before: &engine.Entry{Kind: "file", Size: 1}, After: &engine.Entry{Kind: "file", Size: 10}},
		{Path: "src/gone.go", Op: "delete", Before: &engine.Entry{Kind: "file", Size: 1}},
		{Path: "docs/readme.md", Op: "copy", After: &engine.Entry{Kind: "file", Size: 10}},
	}
	a := &App{preview: &Preview{ID: "preview", Plan: engine.Plan{Actions: actions}}}
	result := a.PreviewFiles("preview", 0, "*.go", "new", "file", "src")
	pageRows, _ := result["rows"].([]FileRow)
	if len(pageRows) != 1 || pageRows[0].Path != "src/new.go" {
		t.Fatalf("filtered rows = %+v", pageRows)
	}
	counts, _ := result["counts"].(FileStatusCounts)
	if counts.New != 2 || counts.Overwrite != 1 || counts.Delete != 1 {
		t.Fatalf("counts = %+v", counts)
	}
	if got := result["total"]; got != 1 {
		t.Fatalf("total = %v", got)
	}
	if got := result["all"]; got != 6 {
		t.Fatalf("all = %v", got)
	}
}

func TestPreviewChildrenReturnsDirectPagedRows(t *testing.T) {
	dir := engine.Entry{Kind: "dir"}
	file := engine.Entry{Kind: "file", Size: 1}
	actions := []engine.Action{
		{Path: "a", Op: "mkdir", After: &dir},
		{Path: "a/child.txt", Op: "copy", After: &file},
		{Path: "a/sub", Op: "mkdir", After: &dir},
		{Path: "a/sub/nested.txt", Op: "copy", After: &file},
		{Path: "b.txt", Op: "copy", After: &file},
	}
	a := &App{preview: &Preview{ID: "children", Plan: engine.Plan{Actions: actions}}}
	root, _ := a.PreviewChildren("children", "", 0)["rows"].([]FileRow)
	if len(root) != 2 || root[0].Path != "a" || root[1].Path != "b.txt" {
		t.Fatalf("root children = %+v, want [a b.txt]", root)
	}
	children, _ := a.PreviewChildren("children", "a", 0)["rows"].([]FileRow)
	if len(children) != 2 || children[0].Path != "a/child.txt" || children[1].Path != "a/sub" {
		t.Fatalf("direct children of a = %+v, want [a/child.txt a/sub]", children)
	}
	nested, _ := a.PreviewChildren("children", "a/sub", 0)["rows"].([]FileRow)
	if len(nested) != 1 || nested[0].Path != "a/sub/nested.txt" {
		t.Fatalf("direct children of a/sub = %+v", nested)
	}
	last, _ := a.PreviewChildren("children", "", int(^uint(0)>>1))["rows"].([]FileRow)
	if len(last) != 2 {
		t.Fatalf("out-of-range page did not clamp safely: %+v", last)
	}
}

func TestPreviewPageClampsAndReleaseDropsCachedRows(t *testing.T) {
	actions := make([]engine.Action, 250)
	for i := range actions {
		actions[i] = engine.Action{Path: fmt.Sprintf("file-%03d.txt", i), Op: "copy", After: &engine.Entry{Kind: "file", Size: 1}}
	}
	a := &App{preview: &Preview{ID: "large-preview", Plan: engine.Plan{Actions: actions}}}
	result := a.PreviewFiles("large-preview", int(^uint(0)>>1), "", "", "", "")
	rows, _ := result["rows"].([]FileRow)
	if len(rows) != 50 || result["page"] != 2 || result["total"] != 250 {
		t.Fatalf("clamped preview page = rows:%d page:%v total:%v", len(rows), result["page"], result["total"])
	}
	if a.previewCacheRows == nil {
		t.Fatal("preview page did not populate the row cache")
	}
	a.ReleasePreview("large-preview")
	if a.previewCacheRows != nil || a.previewCacheID != "" {
		t.Fatal("closing the preview retained its cached rows")
	}
}

func TestEndTaskRetainsManifestCacheWhilePreviewIsOpen(t *testing.T) {
	a := newTestApp(t)
	a.mu.Lock()
	a.local = engine.Manifest{"a.txt": {Kind: "file", Size: 1}}
	a.remote = engine.Manifest{}
	a.scanKey = "p|r|addr|false"
	a.preview = &Preview{ID: "preview-open"}
	a.busy = true
	a.mu.Unlock()

	a.endTask("准备同步", nil)
	a.mu.Lock()
	kept := a.local != nil && a.remote != nil && a.scanKey == "p|r|addr|false"
	a.preview = nil
	a.busy = true
	a.mu.Unlock()
	if !kept {
		t.Fatal("endTask discarded cached manifests before preview reuse")
	}

	a.endTask("发送", nil)
	a.mu.Lock()
	cleared := a.local == nil && a.remote == nil && a.scanKey == ""
	a.mu.Unlock()
	if !cleared {
		t.Fatal("endTask did not release cached manifests after preview cleared")
	}
}
