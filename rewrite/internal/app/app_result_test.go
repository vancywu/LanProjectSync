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

func TestSummarizeResultReasons(t *testing.T) {
	results := []engine.ActionResult{
		{Path: "ok.txt", State: engine.ResultOK, Message: "ignored"},
		{Path: "z/b.txt", State: engine.ResultFailed, Message: "文件正在传输"},
		{Path: "a/a.txt", State: engine.ResultFailed, Message: "文件正在传输"},
		{Path: "c/lock.txt", State: engine.ResultSkipped, Message: "应用前文件已变化，已跳过"},
		{Path: "d/no-msg.txt", State: engine.ResultFailed},
	}
	got := summarizeResultReasons(results, 2)
	if len(got) != 2 {
		t.Fatalf("len(summarizeResultReasons) = %d, want 2 (%v)", len(got), got)
	}
	if got[0] != "传输失败原因（2 个文件，示例 a/a.txt）：文件正在传输" {
		t.Fatalf("got[0] = %q", got[0])
	}
	if got[1] != "传输失败原因（1 个文件，示例 c/lock.txt）：应用前文件已变化，已跳过" {
		t.Fatalf("got[1] = %q", got[1])
	}
}
