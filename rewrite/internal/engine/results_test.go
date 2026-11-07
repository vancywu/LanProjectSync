package engine

import (
	"context"
	"errors"
	"fmt"
	"net"
	"testing"
)

func TestFilterTransferPlanDropsFailedCopiesAndDisablesBulk(t *testing.T) {
	file := Entry{Kind: "file", Size: 1}
	plan := Plan{NoBulk: false, Actions: []Action{
		{Path: "a.txt", Op: "copy", After: &file},
		{Path: "b", Op: "mkdir", After: &Entry{Kind: "dir"}},
		{Path: "c.txt", Op: "delete", Before: &file},
	}}
	filtered := filterTransferPlan(plan, map[string]bool{"a.txt": true})
	if len(filtered.Actions) != 2 || !filtered.NoBulk {
		t.Fatalf("filtered = %+v", filtered)
	}
	if filtered.Actions[0].Path != "b" || filtered.Actions[1].Path != "c.txt" {
		t.Fatalf("unexpected actions: %+v", filtered.Actions)
	}
}

func TestMergeApplyResultsKeepsSkippedAndFailed(t *testing.T) {
	base := map[string]ActionResult{"a.txt": {Path: "a.txt", Op: "copy", State: ResultFailed, Message: "transfer"}}
	merged := mergeApplyResults(base, []ApplyFailure{
		{Path: "b.txt", Op: "copy", Error: "locked"},
		{Path: "c.txt", Op: "copy", Error: "changed", Changed: true},
	})
	if merged["a.txt"].State != ResultFailed || merged["b.txt"].State != ResultFailed || merged["c.txt"].State != ResultSkipped {
		t.Fatalf("merged = %+v", merged)
	}
	if got := nonOKResults(merged); len(got) != 3 {
		t.Fatalf("non-ok results = %+v", got)
	}
}

func TestCountResultsAccountsForNotRun(t *testing.T) {
	results := []ActionResult{
		{Path: "a", State: ResultFailed},
		{Path: "b", State: ResultSkipped},
	}
	counts := CountResults(results, 5, false)
	if counts.OK != 0 || counts.Failed != 1 || counts.Skipped != 1 || counts.NotRun != 3 {
		t.Fatalf("counts = %+v", counts)
	}
}

func TestSkippedCopyBitmapRoundTripAndValidation(t *testing.T) {
	plan := Plan{Actions: []Action{
		{Path: "a.txt", Op: "copy"},
		{Path: "folder", Op: "mkdir"},
		{Path: "b.txt", Op: "copy"},
		{Path: "c.txt", Op: "copy"},
	}}
	count, encoded := encodeSkippedCopies(plan, map[string]bool{"b.txt": true, "c.txt": true})
	if count != 3 || encoded == "" {
		t.Fatalf("count/bitmap = %d/%q", count, encoded)
	}
	paths, err := decodeSkippedCopies(plan, count, encoded)
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) != 2 || paths[0] != "b.txt" || paths[1] != "c.txt" {
		t.Fatalf("decoded paths = %v", paths)
	}
	if _, err := decodeSkippedCopies(plan, count-1, encoded); err == nil {
		t.Fatal("accepted a bitmap for a different plan size")
	}
	if _, err := decodeSkippedCopies(plan, count, "_w"); err == nil {
		t.Fatal("accepted a bitmap with set bits beyond the plan")
	}
}

func TestSkippedCopyBitmapScalesWithActionCount(t *testing.T) {
	const copies = 1_000_000
	plan := Plan{Actions: make([]Action, copies)}
	failed := map[string]bool{"f00000000": true, "f00999999": true}
	for i := range plan.Actions {
		path := fmt.Sprintf("f%08d", i)
		plan.Actions[i] = Action{Path: path, Op: "copy"}
	}
	count, encoded := encodeSkippedCopies(plan, failed)
	if count != copies || len(encoded) > copies/4 {
		t.Fatalf("bitmap is not compact: count=%d encoded bytes=%d", count, len(encoded))
	}
	paths, err := decodeSkippedCopies(plan, count, encoded)
	if err != nil || len(paths) != 2 || paths[0] != "f00000000" || paths[1] != "f00999999" {
		t.Fatalf("million-entry bitmap decoded incorrectly: paths=%v err=%v", paths, err)
	}
}

func TestFatalTransferErrorSeparatesConnectionLossFromFileFailure(t *testing.T) {
	if !fatalTransferError(errors.New("连接或传输中断：服务器已关闭"), context.Background()) {
		t.Fatal("connection loss was treated as an individual file failure")
	}
	if !fatalTransferError(&net.OpError{Op: "read", Net: "tcp", Err: errors.New("connection reset")}, context.Background()) {
		t.Fatal("network error was treated as an individual file failure")
	}
	if fatalTransferError(errors.New("目标文件被占用"), context.Background()) {
		t.Fatal("file-specific failure should allow other files to continue")
	}
}
