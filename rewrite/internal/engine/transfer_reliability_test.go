package engine

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestApplySkipsPreApplyFileConflictWithoutFailingPartial(t *testing.T) {
	base := t.TempDir()
	src := filepath.Join(base, "src")
	dst := filepath.Join(base, "dst")
	data := filepath.Join(base, "data")
	for _, dir := range []string{src, dst, data} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	put(t, src, "entry/sub/child.txt", "new-child")
	put(t, src, "other.txt", "sibling")

	p := plan(t, src, dst, []string{""}, false)
	p.NoBulk = true

	id := ID()
	if err := createStage(data, dst, id, p); err != nil {
		t.Fatal(err)
	}
	stage, err := StageDir(dst, id)
	if err != nil {
		t.Fatal(err)
	}
	put(t, stage, "entry/sub/child.txt", "new-child")
	put(t, stage, "other.txt", "sibling")

	// Simulate the receiver creating a regular file where a new directory was
	// planned after approval and before apply runs.
	put(t, dst, "entry", "local-user-file")

	_, failures, err := ApplyWithBackupPartial(context.Background(), dst, data, id, p, nil, false, nil, nil, nil, false)
	if err != nil {
		t.Fatalf("ApplyWithBackupPartial failed: %v (failures=%+v)", err, failures)
	}
	gotOther, err := os.ReadFile(filepath.Join(dst, "other.txt"))
	if err != nil || string(gotOther) != "sibling" {
		t.Fatalf("dst other.txt = %q, err=%v", gotOther, err)
	}
	gotEntry, err := os.ReadFile(filepath.Join(dst, "entry"))
	if err != nil || string(gotEntry) != "local-user-file" {
		t.Fatalf("dst entry = %q, err=%v", gotEntry, err)
	}
	seenChanged := make(map[string]bool)
	for _, failure := range failures {
		if failure.Changed {
			seenChanged[failure.Path] = true
		}
	}
	for _, want := range []string{"entry", "entry/sub", "entry/sub/child.txt"} {
		if !seenChanged[want] {
			t.Fatalf("expected changed skip for %q, got failures=%+v", want, failures)
		}
	}
}

func TestTransferStateRetryWaitsForInFlightBatchRelease(t *testing.T) {
	origDelays := stateRetryDelays
	stateRetryDelays = []time.Duration{
		50 * time.Millisecond,
		50 * time.Millisecond,
		50 * time.Millisecond,
		50 * time.Millisecond,
		50 * time.Millisecond,
		50 * time.Millisecond,
	}
	defer func() { stateRetryDelays = origDelays }()

	src, dst, data, service, client := fixture(t)
	put(t, src, "a.txt", "alpha")
	put(t, src, "b.txt", "beta")
	p := plan(t, src, dst, []string{""}, false)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	var jobResp struct {
		ID string `json:"id"`
	}
	req := Request{Kind: "project", Project: "project", Direction: "push", Plan: p}
	if err := client.Call(ctx, "POST", "/jobs", req, &jobResp, ""); err != nil {
		t.Fatal(err)
	}
	if err := service.Approve(jobResp.ID, ""); err != nil {
		t.Fatal(err)
	}
	var state Status
	if err := client.Call(ctx, "GET", "/jobs/"+jobResp.ID, nil, &state, ""); err != nil {
		t.Fatal(err)
	}

	service.Mu.Lock()
	job := service.Jobs[jobResp.ID]
	if job == nil {
		service.Mu.Unlock()
		t.Fatal("missing approved job")
	}
	job.Active["a.txt"] = true
	job.Busy++
	service.Mu.Unlock()

	released := make(chan struct{})
	time.AfterFunc(170*time.Millisecond, func() {
		service.release(job, []string{"a.txt"})
		close(released)
	})

	status, err := TransferControlled(ctx, client, jobResp.ID, src, data, p, "push", state.Grant, nil, 2, nil, nil, nil)
	<-released
	if err != nil {
		t.Fatalf("TransferControlled failed: %v", err)
	}
	if status.State != "complete" || len(status.Results) != 0 {
		t.Fatalf("unexpected status: state=%q message=%q results=%+v", status.State, status.Message, status.Results)
	}
	for name, want := range map[string]string{"a.txt": "alpha", "b.txt": "beta"} {
		got, readErr := os.ReadFile(filepath.Join(dst, name))
		if readErr != nil || string(got) != want {
			t.Fatalf("dst %s = %q, err=%v (want %q)", name, got, readErr, want)
		}
	}
}

func TestBatchFinalizeTimeoutAndApplyRetryBudgetScaling(t *testing.T) {
	if got := batchFinalizeTimeout(0); got != 90*time.Second {
		t.Fatalf("batchFinalizeTimeout(0) = %v, want 90s", got)
	}
	if got := batchFinalizeTimeout(10); got != 90*time.Second {
		t.Fatalf("batchFinalizeTimeout(10) = %v, want 90s", got)
	}
	if got := batchFinalizeTimeout(300); got != 150*time.Second {
		t.Fatalf("batchFinalizeTimeout(300) = %v, want 150s", got)
	}
	if got := batchFinalizeTimeout(600); got != 5*time.Minute {
		t.Fatalf("batchFinalizeTimeout(600) = %v, want 5m", got)
	}
	if got := batchFinalizeTimeout(5000); got != 5*time.Minute {
		t.Fatalf("batchFinalizeTimeout(5000) = %v, want 5m", got)
	}

	if small := newApplyRetryBudget(100); small.remaining != applyRetryBudget {
		t.Fatalf("small apply budget = %v, want %v", small.remaining, applyRetryBudget)
	}
	if medium := newApplyRetryBudget(2000); medium.remaining != 6*time.Second {
		t.Fatalf("medium apply budget = %v, want 6s", medium.remaining)
	}
	if large := newApplyRetryBudget(50000); large.remaining != applyRetryMaxBudget {
		t.Fatalf("large apply budget = %v, want %v", large.remaining, applyRetryMaxBudget)
	}
}

func TestStageBatchWriterConcurrentGlobalSyncAndVerifyRetry(t *testing.T) {
	base := t.TempDir()
	src := filepath.Join(base, "src")
	stage := filepath.Join(base, "stage")
	for _, dir := range []string{src, stage} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}

	const groups = 6
	const perGroup = 10
	for g := 0; g < groups; g++ {
		for i := 0; i < perGroup; i++ {
			put(t, src, fmt.Sprintf("g%d/f%d.txt", g, i), fmt.Sprintf("body-%d-%d", g, i))
		}
	}
	p := plan(t, src, t.TempDir(), []string{""}, false)

	stageRoot := mustOpenRoot(t, stage)
	var wg sync.WaitGroup
	errs := make(chan error, groups)
	for g := 0; g < groups; g++ {
		group := g
		wg.Go(func() {
			w := newStageBatchWriter(context.Background(), stageRoot)
			for i := 0; i < perGroup; i++ {
				name := fmt.Sprintf("g%d/f%d.txt", group, i)
				if err := w.write(name, bytes.NewBufferString(fmt.Sprintf("body-%d-%d", group, i)), 0600); err != nil {
					errs <- w.finish(err)
					return
				}
			}
			errs <- w.finish(nil)
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent stageBatchWriter failed: %v", err)
		}
	}

	if err := verifyStage(context.Background(), p, stageRoot, nil, nil); err != nil {
		t.Fatalf("verifyStage failed: %v", err)
	}
	if _, _, err := openStageEntryRetry(context.Background(), newRetryBudget(), stageRoot, "g0/missing.txt"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected ErrNotExist for missing stage entry, got %v", err)
	}
}
