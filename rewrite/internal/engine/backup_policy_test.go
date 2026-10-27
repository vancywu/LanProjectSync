package engine

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestBackupDisabledDefaultsAndPersistence(t *testing.T) {
	data := t.TempDir()
	cfg, err := LoadConfig(data, "")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.BackupEnabled {
		t.Fatal("backups must be disabled by default")
	}
	cfg.BackupEnabled = true
	if err = AtomicJSON(filepath.Join(data, "settings.json"), cfg); err != nil {
		t.Fatal(err)
	}
	cfg, err = LoadConfig(data, "")
	if err != nil || !cfg.BackupEnabled {
		t.Fatalf("backup setting was not preserved: %v", err)
	}
}
func TestNoBackupPushRetainsNoHistory(t *testing.T) {
	if testing.Short() {
		t.Skip("端到端备份策略（两种模式各跑一次）：完整档运行")
	}
	for _, quick := range []bool{false, true} {
		t.Run(fmt.Sprint(quick), func(t *testing.T) {
			src, dst, data, s, c := fixture(t)
			s.Config.BackupEnabled = false
			put(t, src, "replace.txt", "new payload")
			put(t, dst, "replace.txt", "old payload")
			put(t, dst, "delete.txt", "delete me")
			now := time.Now()
			_ = os.Chtimes(filepath.Join(src, "replace.txt"), now, now.Add(2*time.Second))
			_ = os.Chtimes(filepath.Join(dst, "replace.txt"), now, now.Add(-2*time.Second))
			p, err := BuildPlanMode(manifest(t, src), manifest(t, dst), []string{""}, true, quick)
			if err != nil {
				t.Fatal(err)
			}
			if quick {
				for name, entry := range p.Source {
					entry.SHA = nil
					p.Source[name] = entry
				}
				for i := range p.Actions {
					if p.Actions[i].After != nil && p.Actions[i].After.Kind == "file" {
						p.Actions[i].After.SHA = nil
					}
					if p.Actions[i].Before != nil && p.Actions[i].Before.Kind == "file" {
						p.Actions[i].Before.SHA = nil
						entry := p.Target[p.Actions[i].Path]
						entry.SHA = nil
						p.Target[p.Actions[i].Path] = entry
					}
				}
			}
			id, err := s.Request(Request{Kind: "project", Project: "project", Direction: "push", Plan: p})
			if err != nil {
				t.Fatal(err)
			}
			if err = s.Approve(id, ""); err != nil {
				t.Fatal(err)
			}
			if _, err = os.Stat(filepath.Join(data, "backups", id, "old")); !os.IsNotExist(err) {
				t.Fatal("approval copied old files with backups disabled")
			}
			status, _ := s.Status(id)
			if _, err = Transfer(context.Background(), c, id, src, t.TempDir(), p, "push", status["grant"].(string), nil, 16, nil, nil); err != nil {
				t.Fatal(err)
			}
			if !Equivalent(manifest(t, src), manifest(t, dst)) {
				t.Fatalf("final contents mismatch: src=%+v dst=%+v", manifest(t, src), manifest(t, dst))
			}
			if len(Backups(data, "")) != 0 {
				t.Fatal("disabled backup retained history")
			}
			paths, _ := filepath.Glob(filepath.Join(dst, ".lps-*"))
			if len(paths) != 0 {
				t.Fatalf("temporary data retained: %v", paths)
			}
		})
	}
}
func TestNoBackupCancellationRollsBackOldFiles(t *testing.T) {
	for _, quick := range []bool{false, true} {
		t.Run(fmt.Sprint(quick), func(t *testing.T) {
			src, dst, data, _, _ := fixture(t)
			for _, name := range []string{"a.txt", "b.txt", "c.txt"} {
				put(t, src, name, "new")
				put(t, dst, name, "old")
			}
			p, err := BuildPlanMode(manifest(t, src), manifest(t, dst), []string{""}, false, quick)
			if err != nil {
				t.Fatal(err)
			}
			if len(p.Actions) == 0 {
				// Quick mode may converge when size/mtime happen to match;
				// there is no apply work to cancel in that case.
				t.Skip("quick plan has no actions")
			}
			before := manifest(t, dst)
			id := ID()
			if err = createStage(data, dst, id, p); err != nil {
				t.Fatal(err)
			}
			stage, _ := StageDir(dst, id)
			for _, a := range p.Actions {
				put(t, stage, a.Path, "new")
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			_, err = ApplyWithBackup(ctx, dst, data, id, p, nil, false, nil, nil, func(p Progress) {
				// Cancel on the initial verify report. Cancelling only after a
				// progress item is racy for quick plans whose final report may
				// be the last observable event before the apply loop starts.
				if p.Phase == "verify" && p.Done == 0 {
					cancel()
				}
			}, false)
			if err == nil {
				t.Fatal("cancelled application unexpectedly succeeded")
			}
			if !Equivalent(before, manifest(t, dst)) {
				t.Fatal("old content was not restored after cancellation")
			}
			rollback, _ := filepath.Glob(filepath.Join(dst, ".lps-rollback-*"))
			if len(rollback) != 0 {
				t.Fatalf("temporary rollback data retained: %v", rollback)
			}
		})
	}
}
func TestChunkBufferBudgetSharedAndCancellable(t *testing.T) {
	paths := &TransferPaths{slots: make(chan struct{}, 1)}
	_, release, err := paths.acquireBuffer(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if _, _, err = paths.acquireBuffer(ctx); err == nil {
		t.Fatal("shared buffer budget exceeded")
	}
	release()
	_, release, err = paths.acquireBuffer(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	release()
	if parallelWorkerCount(&TransferPaths{slots: make(chan struct{}, 16), paths: []*transferPath{{active: true}}}) != 16 {
		t.Fatal("single large file did not receive full stream budget")
	}
}

func TestNoBackupPullRetainsNoHistory(t *testing.T) {
	src, dst, _, s, c := fixture(t)
	put(t, src, "result.txt", "old local")
	put(t, dst, "result.txt", "new remote result")
	p, err := BuildPlan(manifest(t, dst), manifest(t, src), []string{""}, false)
	if err != nil {
		t.Fatal(err)
	}
	id, err := s.Request(Request{Direction: "pull", Kind: "project", Project: "project", Plan: p})
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Approve(id, ""); err != nil {
		t.Fatal(err)
	}
	state, _ := s.Status(id)
	data := t.TempDir()
	if _, err = TransferControlled(context.Background(), c, id, src, data, p, "pull", state["grant"].(string), nil, 16, nil, NewTransferControl(), nil, TransferOptions{BackupEnabled: false}); err != nil {
		t.Fatal(err)
	}
	if !Equivalent(manifest(t, dst), manifest(t, src)) {
		t.Fatal("pull content mismatch")
	}
	if len(Backups(data, "")) != 0 {
		t.Fatal("pull retained disabled backup")
	}
}
func TestTransientRangeConflictDoesNotDisableHealthyPath(t *testing.T) {
	client := newClient("127.0.0.1:1", Key("test"), nil)
	defer client.Close()
	paths := &TransferPaths{control: client, slots: make(chan struct{}, 1), paths: []*transferPath{{client: client, active: true}}}
	_, release, err := paths.AcquireBytes(context.Background(), 1024)
	if err != nil {
		t.Fatal(err)
	}
	busy := fmt.Errorf("文件分块正在传输")
	if !retryableTransferError(busy) {
		t.Fatal("transient conflict should retry")
	}
	release(busy)
	if !paths.paths[0].active {
		t.Fatal("healthy path was disabled by transient range conflict")
	}
}

func TestFastFolderNoBackupOverwritesWithoutReadingOldContent(t *testing.T) {
	src, dst, data, s, c := fixture(t)
	s.Config.BackupEnabled = false
	put(t, src, "Bundle/data.txt", "new incoming content")
	put(t, dst, "Bundle/data.txt", "old")
	source, _, err := Scan(context.Background(), src, nil, true, 16, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	p, err := BuildPlan(source, Manifest{}, []string{"Bundle"}, false)
	if err != nil {
		t.Fatal(err)
	}
	id, err := s.Request(Request{Kind: "single-directory", Directory: "Bundle", Direction: "push", Fast: true, Plan: p})
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Approve(id, dst); err != nil {
		t.Fatal(err)
	}
	state, _ := s.Status(id)
	s.Mu.Lock()
	quick := s.Jobs[id].Req.Plan.Quick
	s.Mu.Unlock()
	if !quick {
		t.Fatal("fast standalone receive did not use metadata-only target checks")
	}
	if _, err = Transfer(context.Background(), c, id, src, t.TempDir(), p, "push", state["grant"].(string), nil, 16, nil, nil); err != nil {
		t.Fatal(err)
	}
	bytes, err := os.ReadFile(filepath.Join(dst, "Bundle/data.txt"))
	if err != nil || string(bytes) != "new incoming content" {
		t.Fatalf("wrong content: %s, %v", bytes, err)
	}
	if len(Backups(data, "")) != 0 {
		t.Fatal("fast folder retained disabled backups")
	}
}

func TestNoBackupFailureBetweenOldAndNewRenameRestoresOriginal(t *testing.T) {
	src, dst, data, _, _ := fixture(t)
	put(t, src, "file.txt", "new payload")
	put(t, dst, "file.txt", "original payload")
	before := manifest(t, dst)
	p, err := BuildPlan(manifest(t, src), before, []string{""}, false)
	if err != nil {
		t.Fatal(err)
	}
	id := ID()
	if err = createStage(data, dst, id, p); err != nil {
		t.Fatal(err)
	}
	stage, _ := StageDir(dst, id)
	put(t, stage, "file.txt", "new payload")
	injected := false
	_, err = ApplyWithBackup(context.Background(), dst, data, id, p, nil, false, nil, nil, func(progress Progress) {
		if !injected && progress.Phase == "apply" && progress.Done == 0 {
			injected = true
			if e := os.Remove(filepath.Join(stage, "file.txt")); e != nil {
				t.Error(e)
			}
		}
	}, false)
	if err == nil || !injected {
		t.Fatal("failure injection did not run")
	}
	if !Equivalent(before, manifest(t, dst)) {
		t.Fatal("old file was lost between rename operations")
	}
}
