package engine

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

// A bulk swap applies mirror deletes by leaving those entries out of the staged
// tree. The progress loop used to skip those actions entirely, so with the
// delete last the final "apply" event stopped at len(actions)-1 (99% on a
// 100-action plan) and the bar did not move again until the swap finished.
func TestBulkApplyProgressIncludesDeletes(t *testing.T) {
	src, dst, data, _, _ := fixture(t)
	for i := 0; i < 60; i++ {
		put(t, src, fmt.Sprintf("dir/f%03d.txt", i), fmt.Sprintf("payload-%03d", i))
	}
	put(t, dst, "dir/old.txt", "remove me")
	p := plan(t, src, dst, []string{"dir"}, true)
	if len(p.Actions) == 0 || p.Actions[len(p.Actions)-1].Op != "delete" {
		t.Fatalf("expected a trailing delete action, got %d actions", len(p.Actions))
	}

	id := ID()
	stage, err := StageDir(dst, id)
	if err != nil {
		t.Fatal(err)
	}
	for _, action := range p.Actions {
		if action.Op != "copy" {
			continue
		}
		body, readErr := os.ReadFile(filepath.Join(src, filepath.FromSlash(action.Path)))
		if readErr != nil {
			t.Fatal(readErr)
		}
		target := filepath.Join(stage, filepath.FromSlash(action.Path))
		if err = os.MkdirAll(filepath.Dir(target), 0700); err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(target, body, 0600); err != nil {
			t.Fatal(err)
		}
	}

	var mu sync.Mutex
	last := Progress{}
	report := func(progress Progress) {
		if progress.Phase != "apply" {
			return
		}
		mu.Lock()
		last = progress
		mu.Unlock()
	}
	if _, _, err = ApplyWithBackupPartial(context.Background(), dst, data, id, p, nil, false, nil, nil, report, false); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	got := last
	mu.Unlock()
	want := int64(len(p.Actions))
	if got.Done != want || got.Total != want {
		t.Fatalf("final apply progress = %d/%d, want %d/%d", got.Done, got.Total, want, want)
	}
	if _, err = os.Stat(filepath.Join(dst, "dir", "old.txt")); !os.IsNotExist(err) {
		t.Fatalf("mirror delete was not applied: %v", err)
	}
	body, err := os.ReadFile(filepath.Join(dst, "dir", "f000.txt"))
	if err != nil || string(body) != "payload-000" {
		t.Fatalf("copied content mismatch: %q %v", body, err)
	}
}
