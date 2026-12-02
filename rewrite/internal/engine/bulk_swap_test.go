package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestApplyPromotesIndependentNewTreesAndKeepsUnplannedFilesOut(t *testing.T) {
	ctx := context.Background()
	source, target, data := t.TempDir(), t.TempDir(), t.TempDir()
	put(t, target, "existing/keep.dat", "keep")
	for _, folder := range []string{"new", "existing/nested", "with-extra"} {
		for i := 0; i < 12; i++ {
			put(t, source, fmt.Sprintf("%s/sub/item-%02d.dat", folder, i), "payload")
		}
	}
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
		if action.Op == "copy" {
			put(t, stage, action.Path, "payload")
		}
	}
	put(t, stage, "with-extra/stray.dat", "outside the approved plan")
	progress := map[string]bool{}
	if err = prepareBackup(ctx, target, p, filepath.Join(data, "backups", id), nil, true); err != nil {
		t.Fatal(err)
	}
	record, err := Apply(ctx, target, data, id, p, nil, false, nil, nil, func(p Progress) {
		if p.Phase == "apply" && p.Path != "" {
			progress[p.Path] = true
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if !progress["new"] || !progress["existing/nested"] {
		t.Fatalf("missing subtree promotions: %v", progress)
	}
	if _, err := os.Stat(filepath.Join(target, "with-extra", "stray.dat")); !os.IsNotExist(err) {
		t.Fatalf("unplanned file reached target: %v", err)
	}
	if _, err := Restore(ctx, record, false, nil); err != nil {
		t.Fatal(err)
	}
	if got := manifest(t, target); len(got) != 2 || got["existing/keep.dat"].Hash() != Digest([]byte("keep")) {
		t.Fatalf("unexpected restored tree: %+v", got)
	}
}

func TestRestoreBulkSwapRestoresOldTree(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "dir")
	old := filepath.Join(root, ".lps-rollback-test", "dir")
	if err := os.MkdirAll(target, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(old, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "value.txt"), []byte("new"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(old, "value.txt"), []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	rootFS, err := OpenSafeRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	defer rootFS.Close()
	info, err := rootFS.Lstat("dir")
	if err != nil {
		t.Fatal(err)
	}
	f, err := rootFS.Open("dir")
	if err != nil {
		t.Fatal(err)
	}
	identity := objectIdentityFromFile(f, info)
	f.Close()
	j := Journal{ID: "test", Bulk: "dir", BulkSwap: true, BulkIdentity: identity}
	p := Plan{
		Source: Manifest{
			"dir":           {Kind: "dir"},
			"dir/value.txt": {Kind: "file", Size: 3},
		},
		Target: Manifest{
			"dir":           {Kind: "dir"},
			"dir/value.txt": {Kind: "file", Size: 3},
		},
	}
	storeCalled := false
	record, err := restoreBulkSwap(context.Background(), "journal.json", rootFS, &j, p, func() error {
		storeCalled = true
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if record != "journal.json" || !storeCalled || j.State != "restored" {
		t.Fatalf("unexpected restore state: record=%q stored=%t state=%q", record, storeCalled, j.State)
	}
	got, err := os.ReadFile(filepath.Join(target, "value.txt"))
	if err != nil || string(got) != "old" {
		t.Fatalf("old tree not restored: %q %v", got, err)
	}
}

func TestRestoreBulkSwapRefusesModifiedNewTree(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "dir")
	old := filepath.Join(root, ".lps-rollback-test", "dir")
	if err := os.MkdirAll(target, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(old, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "value.txt"), []byte("new"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "user-added.txt"), []byte("keep me"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(old, "value.txt"), []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	rootFS, err := OpenSafeRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	defer rootFS.Close()
	info, err := rootFS.Lstat("dir")
	if err != nil {
		t.Fatal(err)
	}
	f, err := rootFS.Open("dir")
	if err != nil {
		t.Fatal(err)
	}
	identity := objectIdentityFromFile(f, info)
	f.Close()
	j := Journal{ID: "test", Bulk: "dir", BulkSwap: true, BulkIdentity: identity}
	p := Plan{Source: Manifest{
		"dir":           {Kind: "dir"},
		"dir/value.txt": {Kind: "file", Size: 3},
	}}
	if _, err := restoreBulkSwap(context.Background(), "journal.json", rootFS, &j, p, func() error { return nil }); err == nil {
		t.Fatal("restore should refuse a tree that no longer matches the plan")
	}
	if got, err := os.ReadFile(filepath.Join(target, "user-added.txt")); err != nil || string(got) != "keep me" {
		t.Fatalf("user content was deleted: %q %v", got, err)
	}
	if got, err := os.ReadFile(filepath.Join(old, "value.txt")); err != nil || string(got) != "old" {
		t.Fatalf("rollback tree was altered: %q %v", got, err)
	}
}

func TestRestoreBulkSwapLeavesUntouchedOldTree(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "dir")
	if err := os.MkdirAll(target, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "value.txt"), []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	rootFS, err := OpenSafeRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	defer rootFS.Close()
	j := Journal{ID: "test", Bulk: "dir", BulkSwap: true, BulkIdentity: "different"}
	if _, err := restoreBulkSwap(context.Background(), "journal.json", rootFS, &j, Plan{}, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(target, "value.txt"))
	if err != nil || string(got) != "old" {
		t.Fatalf("untouched target was modified: %q %v", got, err)
	}
}

func TestApplyWithBackupOnExistingSubtreeSupportsRestore(t *testing.T) {
	a, b, data, s, c := fixture(t)
	put(t, a, "dir/changed.txt", "new")
	put(t, a, "dir/keep.txt", "same")
	put(t, b, "dir/changed.txt", "old")
	put(t, b, "dir/keep.txt", "same")
	p := plan(t, a, b, []string{""}, false)
	id, err := s.Request(Request{Project: "project", Direction: "push", Plan: p})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Approve(id, ""); err != nil {
		t.Fatal(err)
	}
	status, _ := s.Status(id)
	grant := status["grant"].(string)
	if err := c.Upload(context.Background(), id, "dir/changed.txt", a, p.Source["dir/changed.txt"], grant, false, nil); err != nil {
		t.Fatal(err)
	}
	record, err := ApplyWithBackup(context.Background(), b, data, id, p, nil, false, nil, nil, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	rawJournal, err := os.ReadFile(record)
	if err != nil {
		t.Fatal(err)
	}
	var appliedJournal Journal
	if err := json.Unmarshal(rawJournal, &appliedJournal); err != nil {
		t.Fatal(err)
	}
	if !appliedJournal.BulkSwap {
		t.Fatalf("expected BulkSwap=true with backup enabled, got %+v", appliedJournal)
	}
	if got, _ := os.ReadFile(filepath.Join(b, "dir/changed.txt")); string(got) != "new" {
		t.Fatalf("changed.txt = %q, want new", got)
	}
	if _, err := Restore(context.Background(), record, false, nil); err != nil {
		t.Fatalf("restore failed with backup enabled on existing subtree: %v", err)
	}
	if got, _ := os.ReadFile(filepath.Join(b, "dir/changed.txt")); string(got) != "old" {
		t.Fatalf("changed.txt = %q, want old after restore", got)
	}
	if got, _ := os.ReadFile(filepath.Join(b, "dir/keep.txt")); string(got) != "same" {
		t.Fatalf("keep.txt = %q, want same", got)
	}
}
