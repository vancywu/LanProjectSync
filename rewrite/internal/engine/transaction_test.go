package engine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestApplyParallelCopiesRollBackOnCancellation(t *testing.T) {
	source, target, data := t.TempDir(), t.TempDir(), t.TempDir()
	for i := 0; i < 40; i++ {
		name := fmt.Sprintf("file-%02d.dat", i)
		put(t, source, name, "new data")
		put(t, target, name, "original data")
	}
	before := manifest(t, target)
	p := plan(t, source, target, []string{""}, false)
	id := ID()
	if err := createStage(data, target, id, p); err != nil {
		t.Fatal(err)
	}
	stage, err := StageDir(target, id)
	if err != nil {
		t.Fatal(err)
	}
	for _, action := range p.Actions {
		put(t, stage, action.Path, "new data")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	_, err = ApplyWithBackup(ctx, target, data, id, p, nil, false, nil, nil, func(progress Progress) {
		if progress.Phase == "apply" && progress.Done > 0 {
			cancel()
		}
	}, false)
	if !errors.Is(err, ErrCancelled) {
		t.Fatalf("apply returned %v", err)
	}
	if !Equivalent(before, manifest(t, target)) {
		t.Fatal("cancellation left a mix of old and new files")
	}
}

func TestRollbackPreservesUnrelatedAndModifiedBackupRefused(t *testing.T) {
	a, b, data, s, c := fixture(t)
	put(t, a, "a", "new-a")
	put(t, a, "b", "new-b")
	put(t, b, "a", "old-a")
	put(t, b, "b", "old-b")
	p := plan(t, a, b, []string{""}, false)
	id, e := s.Request(Request{Project: "project", Direction: "push", Plan: p})
	if e != nil {
		t.Fatal(e)
	}
	if e = s.Approve(id, ""); e != nil {
		t.Fatal(e)
	}
	status, _ := s.Status(id)
	if e = c.Upload(context.Background(), id, "a", a, p.Source["a"], status["grant"].(string), false, nil); e != nil {
		t.Fatal(e)
	}
	if e = c.Upload(context.Background(), id, "b", a, p.Source["b"], status["grant"].(string), false, nil); e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithCancel(context.Background())
	_, e = Apply(ctx, b, data, id, p, nil, false, nil, nil, func(v Progress) {
		if v.Phase == "apply" && v.Done == 1 {
			cancel()
		}
	})
	if e == nil {
		t.Fatal("cancel expected")
	}
	body, _ := os.ReadFile(filepath.Join(b, "a"))
	if string(body) != "old-a" {
		t.Fatal("rollback failed")
	}
	body, _ = os.ReadFile(filepath.Join(b, "b"))
	if string(body) != "old-b" {
		t.Fatal("rollback modified untouched file")
	}
}

func TestPlanDigestPreventsCorruptRestore(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "target")
	os.Mkdir(target, 0700)
	put(t, target, "keep", "keep")
	folder := filepath.Join(root, "backup")
	os.Mkdir(folder, 0700)
	p, _ := BuildPlan(Manifest{}, Manifest{}, []string{""}, false)
	body, _ := json.Marshal(p)
	sum := sha256.Sum256(body)
	j := Journal{Format: 3, Root: target, State: "complete", Time: float64(time.Now().Unix()), Digest: hex.EncodeToString(sum[:])}
	AtomicJSON(filepath.Join(folder, "journal.json"), j)
	os.WriteFile(filepath.Join(folder, "plan.json"), []byte(`{}`), 0600)
	os.WriteFile(filepath.Join(folder, "operations.jsonl"), nil, 0600)
	if _, e := Restore(context.Background(), filepath.Join(folder, "journal.json"), false, nil); e == nil {
		t.Fatal("corrupt plan accepted")
	}
	body, _ = os.ReadFile(filepath.Join(target, "keep"))
	if string(body) != "keep" {
		t.Fatal("restore changed files")
	}
}

func TestExcludedChildrenSurviveMirror(t *testing.T) {
	a, b, data, s, c := fixture(t)
	put(t, a, "new.txt", "new")
	put(t, b, "unused/keep.tmp", "keep")
	source, _, e := Scan(context.Background(), a, []string{"*.tmp"}, false, 16, nil, nil)
	if e != nil {
		t.Fatal(e)
	}
	target, _, e := Scan(context.Background(), b, []string{"*.tmp"}, false, 16, nil, nil)
	if e != nil {
		t.Fatal(e)
	}
	p, e := BuildPlan(source, target, []string{""}, true)
	if e != nil {
		t.Fatal(e)
	}
	id, e := s.Request(Request{Project: "project", Direction: "push", Plan: p, Excludes: []string{"*.tmp"}})
	if e != nil {
		t.Fatal(e)
	}
	if e = s.Approve(id, ""); e != nil {
		t.Fatal(e)
	}
	status, _ := s.Status(id)
	if _, e = Transfer(context.Background(), c, id, a, data, p, "push", status["grant"].(string), []string{"*.tmp"}, 16, nil, nil); e != nil {
		t.Fatal(e)
	}
	body, _ := os.ReadFile(filepath.Join(b, "unused/keep.tmp"))
	if string(body) != "keep" {
		t.Fatal("excluded content deleted")
	}
}

func TestOwnedStageCleanupAndTerminalHistory(t *testing.T) {
	_, root, data, s, c := fixture(t)
	id := ID()
	p := Plan{Actions: []Action{}, Source: Manifest{}, Target: Manifest{}, Selections: []string{""}}
	if e := createStage(data, root, id, p); e != nil {
		t.Fatal(e)
	}
	stage, _ := StageDir(root, id)
	put(t, stage, "partial.bin", "incomplete")
	userDir := filepath.Join(root, ".lps-transfer-my-files")
	os.MkdirAll(userDir, 0700)
	put(t, userDir, "keep.txt", "keep")
	CleanupStaleStages(data)
	if _, e := os.Stat(stage); !os.IsNotExist(e) {
		t.Fatal("owned stage retained")
	}
	if _, e := os.Stat(filepath.Join(userDir, "keep.txt")); e != nil {
		t.Fatal("unowned folder was removed")
	}
	scan, _, e := Scan(context.Background(), root, nil, false, 16, nil, nil)
	if e != nil {
		t.Fatal(e)
	}
	if _, ok := scan[".lps-transfer-my-files/keep.txt"]; !ok {
		t.Fatal("unowned folder was hidden")
	}
	source := Manifest{"one.txt": {Kind: "file", Size: 1, SHA: HashPtr(Digest([]byte("x")))}}
	plan, e := BuildPlan(source, Manifest{}, []string{""}, false)
	if e != nil {
		t.Fatal(e)
	}
	var response struct {
		ID string `json:"id"`
	}
	if e = c.Call(context.Background(), "POST", "/jobs", Request{Project: "project", Direction: "push", Plan: plan}, &response, ""); e != nil {
		t.Fatal(e)
	}
	s.Cancel(response.ID, true)
	s.Mu.Lock()
	job := s.Jobs[response.ID]
	if len(job.Req.Plan.Source) != 0 || len(s.Completed) != 1 {
		s.Mu.Unlock()
		t.Fatal("terminal data not released")
	}
	s.Mu.Unlock()
	bytes, e := os.ReadFile(filepath.Join(data, "incoming.json"))
	if e != nil {
		t.Fatal(e)
	}
	var records []JobView
	if json.Unmarshal(bytes, &records) != nil || len(records) != 1 || records[0].State != "rejected" {
		t.Fatal("terminal history not persisted")
	}
	if records[0].Progress.Phase != "done" {
		t.Fatalf("terminal record kept in-flight progress: %+v", records[0].Progress)
	}
}

func TestApplyPartialSkipsChangedTargetAndStillRestores(t *testing.T) {
	a, b, data, s, c := fixture(t)
	put(t, a, "a.txt", "new-a")
	put(t, a, "b.txt", "new-b")
	put(t, b, "a.txt", "old-a")
	put(t, b, "b.txt", "old-b")
	p := plan(t, a, b, []string{""}, false)
	id, e := s.Request(Request{Project: "project", Direction: "push", Plan: p})
	if e != nil {
		t.Fatal(e)
	}
	if e = s.Approve(id, ""); e != nil {
		t.Fatal(e)
	}
	status, _ := s.Status(id)
	grant := status["grant"].(string)
	if e = c.Upload(context.Background(), id, "a.txt", a, p.Source["a.txt"], grant, false, nil); e != nil {
		t.Fatal(e)
	}
	if e = c.Upload(context.Background(), id, "b.txt", a, p.Source["b.txt"], grant, false, nil); e != nil {
		t.Fatal(e)
	}
	// Modify a.txt on target before apply so action 0 is skipped with Changed=true
	// while action 1 is written to operations.jsonl with Action: 1.
	put(t, b, "a.txt", "user-edited-a")
	record, failures, e := ApplyWithBackupPartial(context.Background(), b, data, id, p, nil, false, nil, nil, nil, true)
	if e != nil {
		t.Fatal(e)
	}
	if len(failures) != 1 || failures[0].Path != "a.txt" || !failures[0].Changed {
		t.Fatalf("unexpected failures: %+v", failures)
	}
	if got, _ := os.ReadFile(filepath.Join(b, "b.txt")); string(got) != "new-b" {
		t.Fatalf("b.txt = %q, want new-b", got)
	}
	if _, e = Restore(context.Background(), record, false, nil); e != nil {
		t.Fatalf("restore failed after skipped journal index: %v", e)
	}
	if got, _ := os.ReadFile(filepath.Join(b, "b.txt")); string(got) != "old-b" {
		t.Fatalf("b.txt = %q, want old-b after restore", got)
	}
	if got, _ := os.ReadFile(filepath.Join(b, "a.txt")); string(got) != "user-edited-a" {
		t.Fatalf("a.txt = %q, want user-edited-a preserved", got)
	}
}
