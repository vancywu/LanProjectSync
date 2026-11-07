package app

import (
	"testing"

	"lanprojectsync/internal/engine"
)

func TestResultRowsPropagatesWorstDescendantInReversePass(t *testing.T) {
	dir := &engine.Entry{Kind: "dir"}
	file := &engine.Entry{Kind: "file", Size: 1}
	result := &TransferResult{
		State: "complete",
		Plan: engine.Plan{Actions: []engine.Action{
			{Path: "a", Op: "mkdir", After: dir},
			{Path: "a/b", Op: "mkdir", After: dir},
			{Path: "a/b/failed.txt", Op: "copy", After: file},
			{Path: "a/skipped.txt", Op: "copy", After: file},
		}},
		Results: []engine.ActionResult{
			{Path: "a/b/failed.txt", State: engine.ResultFailed},
			{Path: "a/skipped.txt", State: engine.ResultSkipped},
		},
	}
	rows := resultRows(result)
	got := make(map[string]string, len(rows))
	for _, row := range rows {
		got[row.Path] = row.Result
	}
	for path, want := range map[string]string{
		"a/b/failed.txt": engine.ResultFailed,
		"a/b":            engine.ResultFailed,
		"a/skipped.txt":  engine.ResultSkipped,
		"a":              engine.ResultFailed,
	} {
		if got[path] != want {
			t.Errorf("result for %q = %q, want %q", path, got[path], want)
		}
	}
}
