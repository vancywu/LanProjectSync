package app

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"lanprojectsync/internal/engine"
)

func TestAutoNextRunPresets(t *testing.T) {
	now := time.Date(2026, 10, 20, 9, 30, 0, 0, time.Local)
	p := engine.AutoSync{Enabled: true, Schedule: "15m", LastRun: float64(now.Add(-20 * time.Minute).Unix())}
	if next := autoNextRun(p, now); next.After(now) {
		t.Fatalf("15m schedule not due: %v", next)
	}
	if !autoDue(p, now) {
		t.Fatal("15m schedule should be due")
	}
	p.LastRun = float64(now.Add(-5 * time.Minute).Unix())
	if autoDue(p, now) {
		t.Fatal("15m schedule ran too early")
	}
	daily := engine.AutoSync{Enabled: true, Schedule: "daily", Time: "10:00"}
	if next := autoNextRun(daily, now); !next.Equal(time.Date(2026, 10, 20, 10, 0, 0, 0, time.Local)) {
		t.Fatalf("daily next = %v", next)
	}
}

func TestAutoRetrySurvivesSuppressionExtendedWhilePending(t *testing.T) {
	root, err := os.MkdirTemp(".", ".test-auto-retry-")
	if err != nil {
		t.Fatal(err)
	}
	dataDir := filepath.Join(root, "data")
	projectPath := filepath.Join(root, "project")
	if err := os.MkdirAll(projectPath, 0700); err != nil {
		t.Fatal(err)
	}
	a, err := NewApp(Args{Data: dataDir, Port: freePort(t), NoDiscovery: true}, Build{}, nil)
	if err != nil {
		_ = os.RemoveAll(root)
		t.Fatal(err)
	}
	t.Cleanup(func() {
		a.shutdown(context.Background())
		if err := os.RemoveAll(root); err != nil {
			t.Errorf("remove test app root: %v", err)
		}
	})
	projectID := "retry-project"
	a.service.Mu.Lock()
	if a.cfg.AutoSync == nil {
		a.cfg.AutoSync = map[string]engine.AutoSync{}
	}
	if a.cfg.Projects == nil {
		a.cfg.Projects = map[string]engine.Project{}
	}
	a.cfg.AutoSync[projectID] = engine.AutoSync{Enabled: true, Direction: "push", RemoteID: "remote"}
	a.cfg.Projects[projectID] = engine.Project{Name: "Retry project", Path: projectPath}
	a.service.Mu.Unlock()

	a.autoMu.Lock()
	a.autoSuppress[projectID] = time.Now().Add(500 * time.Millisecond)
	a.autoMu.Unlock()
	a.scheduleAutoRetry(projectID)
	time.Sleep(50 * time.Millisecond)
	a.autoMu.Lock()
	a.autoSuppress[projectID] = time.Now().Add(500 * time.Millisecond)
	a.autoMu.Unlock()

	deadline := time.NewTimer(3 * time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		a.service.Mu.Lock()
		lastRun := a.cfg.AutoSync[projectID].LastRun
		a.service.Mu.Unlock()
		if lastRun > 0 {
			return
		}
		select {
		case <-deadline.C:
			t.Fatal("自动同步重试在抑制窗口结束后没有启动")
		case <-tick.C:
		}
	}
}

func TestConflictCopyAndRestore(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "note.txt"), []byte("local version"), 0600); err != nil {
		t.Fatal(err)
	}
	copyRoot := filepath.Join(root, ".lps-conflicts", "run-1")
	if err := engine.CopyConflictFile(context.Background(), root, copyRoot, "note.txt"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "note.txt"), []byte("remote version"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := engine.RestoreConflictFile(context.Background(), root, copyRoot, "note.txt"); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(root, "note.txt"))
	if err != nil || string(got) != "local version" {
		t.Fatalf("restored content = %q, %v", got, err)
	}
}

func TestConflictDirectoryIsInternal(t *testing.T) {
	if !engine.InternalPath(".lps-conflicts/run/file.txt") {
		t.Fatal("conflict history must be excluded from scans")
	}
}

func TestConflictHistoryPersistence(t *testing.T) {
	a := &App{data: t.TempDir(), conflicts: []ConflictRecord{{ID: "c1", Project: "p1", Path: "a.txt", Run: "run", Copy: ".lps-conflicts/run/a.txt"}}}
	if err := a.saveConflicts(); err != nil {
		t.Fatal(err)
	}
	a.conflicts = nil
	a.loadConflicts()
	if len(a.conflicts) != 1 || a.conflicts[0].Path != "a.txt" {
		t.Fatalf("conflict history round-trip: %+v", a.conflicts)
	}
}

func TestThreeWayBaselineSkipsUnchangedLocalAndPreservesDiverged(t *testing.T) {
	dataDir := t.TempDir()
	projectDir := t.TempDir()
	unchangedContent := []byte("shared baseline content")
	divergedContent := []byte("local edited content")
	if err := os.WriteFile(filepath.Join(projectDir, "unchanged.txt"), unchangedContent, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(projectDir, "diverged.txt"), divergedContent, 0600); err != nil {
		t.Fatal(err)
	}
	a := &App{
		data: dataDir,
		cfg: engine.Config{
			Projects: map[string]engine.Project{
				"p1": {Name: "Demo", Path: projectDir},
			},
		},
	}
	a.service = &engine.Service{Config: &a.cfg}

	a.saveAutoBaseline(context.Background(), "p1", projectDir, nil)

	// Touch unchanged.txt so its MTime is newer than LastSuccess, while content remains identical to baseline.
	future := time.Now().Add(10 * time.Second)
	if err := os.Chtimes(filepath.Join(projectDir, "unchanged.txt"), future, future); err != nil {
		t.Fatal(err)
	}
	// Modify diverged.txt locally after baseline.
	if err := os.WriteFile(filepath.Join(projectDir, "diverged.txt"), []byte("locally diverged content!!"), 0600); err != nil {
		t.Fatal(err)
	}

	unchangedHash := engine.HashPtr(engine.Digest(unchangedContent))
	divergedLocal := []byte("locally diverged content!!")
	divergedHash := engine.HashPtr(engine.Digest(divergedLocal))
	remoteHash := engine.HashPtr(engine.Digest([]byte("remote update")))

	plan := engine.Plan{
		Actions: []engine.Action{
			{
				Op:     "copy",
				Path:   "unchanged.txt",
				Before: &engine.Entry{Kind: "file", Size: int64(len(unchangedContent)), MTime: future.UnixNano(), SHA: unchangedHash},
				After:  &engine.Entry{Kind: "file", Size: 13, SHA: remoteHash},
			},
			{
				Op:     "copy",
				Path:   "diverged.txt",
				Before: &engine.Entry{Kind: "file", Size: int64(len(divergedLocal)), MTime: future.UnixNano(), SHA: divergedHash},
				After:  &engine.Entry{Kind: "file", Size: 13, SHA: remoteHash},
			},
		},
	}

	copied, err := a.recordPullConflicts(context.Background(), projectDir, "PeerA", plan, float64(time.Now().Add(-time.Minute).Unix()))
	if err != nil {
		t.Fatal(err)
	}
	if copied != 1 {
		t.Fatalf("copied = %d, want 1 (only diverged.txt should produce a conflict copy)", copied)
	}
	if len(a.conflicts) != 1 || a.conflicts[0].Path != "diverged.txt" {
		t.Fatalf("unexpected conflicts: %+v", a.conflicts)
	}
}
