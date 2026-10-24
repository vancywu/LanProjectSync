package main

import (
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
	if len(rows) != 5 {
		t.Fatalf("rows = %d, want 5: %+v", len(rows), rows)
	}
}
