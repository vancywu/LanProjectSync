package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"lanprojectsync/internal/engine"

	"golang.org/x/sys/windows"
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
	a.cfg.AutoSync[projectID] = engine.AutoSync{Enabled: true, Watch: true, Direction: "push", RemoteID: "remote"}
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

	manifest, _, err := engine.Scan(t.Context(), projectDir, nil, false, 1, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	profile := engine.AutoSync{PeerID: "peer-a", RemoteID: "remote-project"}
	if err := a.saveAutoBaseline("p1", profile, engine.Plan{Source: manifest}, "push", nil); err != nil {
		t.Fatal(err)
	}

	// The timestamp changes while the contents still match the baseline.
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

	copied, err := a.recordPullConflicts(context.Background(), projectDir, "PeerA", plan, a.loadAutoBaseline("p1", profile))
	if err != nil {
		t.Fatal(err)
	}
	if copied != 1 {
		t.Fatalf("copied = %d, want 1 (only diverged.txt should produce a conflict copy)", copied)
	}
	if len(a.conflicts) != 1 || a.conflicts[0].Path != "diverged.txt" {
		t.Fatalf("unexpected conflicts: %+v", a.conflicts)
	}
	other := engine.AutoSync{PeerID: profile.PeerID, RemoteID: "a-different-project"}
	if baseline := a.loadAutoBaseline("p1", other); baseline != nil {
		t.Fatalf("baseline followed the project to another remote: %+v", baseline)
	}
}

func TestAutomaticPartialPullKeepsStageAndStopsTwoWayPush(t *testing.T) {
	for _, direction := range []string{"pull", "both"} {
		t.Run(direction, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
			defer cancel()
			a := newTestApp(t)
			local, remote := t.TempDir(), t.TempDir()
			localFile := filepath.Join(local, "locked.txt")
			remoteFile := filepath.Join(remote, "locked.txt")
			for filename, content := range map[string]string{
				localFile:                          "old",
				remoteFile:                         "new peer version",
				filepath.Join(remote, "other.txt"): "other file",
			} {
				if err := os.WriteFile(filename, []byte(content), 0600); err != nil {
					t.Fatal(err)
				}
			}

			a.service.Mu.Lock()
			a.cfg.Projects["local"] = engine.Project{Name: "Local", Path: local}
			a.cfg.BackupEnabled = false
			code := a.cfg.Code
			a.service.Mu.Unlock()
			cfg := &engine.Config{
				ID: engine.ID(), Name: "Peer", Code: code, Parallel: 4,
				Projects: map[string]engine.Project{"remote": {Name: "Remote", Path: remote}},
			}
			peer, err := engine.NewService(t.TempDir(), cfg, nil, 0, false, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer peer.Close()
			if err := a.connect(ctx, fmt.Sprintf("127.0.0.1:%d", peer.Port()), false, ""); err != nil {
				t.Fatal(err)
			}
			if err := a.saveAutoSync(Command{Project: "local", Remote: "remote", AutoDirection: direction, AutoConflictKeep: true}); err != nil {
				t.Fatal(err)
			}

			name, err := windows.UTF16PtrFromString(localFile)
			if err != nil {
				t.Fatal(err)
			}
			lock, err := windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil,
				windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
			if err != nil {
				t.Fatal(err)
			}
			approvalCtx, stopApproval := context.WithCancel(ctx)
			approvalFinished := make(chan error, 1)
			go func() {
				ticker := time.NewTicker(20 * time.Millisecond)
				defer ticker.Stop()
				for {
					select {
					case <-approvalCtx.Done():
						approvalFinished <- nil
						return
					case <-ticker.C:
					}
					peer.Mu.Lock()
					waiting := ""
					for id, job := range peer.Jobs {
						if job.State == "waiting" {
							waiting = id
							break
						}
					}
					peer.Mu.Unlock()
					if waiting != "" {
						if err := peer.Approve(waiting, ""); err != nil {
							approvalFinished <- err
							return
						}
					}
				}
			}()
			runErr := a.runAutoProfile(ctx, "local", true)
			closeErr := windows.CloseHandle(lock)
			stopApproval()
			if err := <-approvalFinished; err != nil {
				t.Fatal(err)
			}
			if closeErr != nil {
				t.Fatal(closeErr)
			}
			if runErr == nil || !strings.Contains(runErr.Error(), "未完成") {
				t.Fatalf("partial sync result: %v", runErr)
			}
			body, err := os.ReadFile(remoteFile)
			if err != nil || string(body) != "new peer version" {
				t.Fatalf("remote file was overwritten: %q, %v", body, err)
			}
			other, err := os.ReadFile(filepath.Join(local, "other.txt"))
			if err != nil || string(other) != "other file" {
				t.Fatalf("unlocked file was not received: %q, %v", other, err)
			}
			retries := engine.ListRetryViews(a.data)
			if len(retries) != 1 || retries[0].Count != 1 || retries[0].Failures[0].Path != "locked.txt" {
				t.Fatalf("unapplied file missing from retry history: %+v", retries)
			}
			if err := a.retryFailed(ctx, retries[0].ID); err != nil {
				t.Fatal(err)
			}
			body, err = os.ReadFile(localFile)
			if err != nil || string(body) != "new peer version" {
				t.Fatalf("retry did not apply the received version: %q, %v", body, err)
			}
		})
	}
}

func TestAutoWatcherRestartsWhenProjectReturns(t *testing.T) {
	a := newTestApp(t)
	root := filepath.Join(t.TempDir(), "external-project")
	a.service.Mu.Lock()
	a.cfg.Projects["project"] = engine.Project{Name: "Project", Path: root}
	a.cfg.AutoSync["project"] = engine.AutoSync{Enabled: true, Watch: true}
	a.service.Mu.Unlock()
	a.refreshAutoWatchers()
	deadline := time.Now().Add(3 * time.Second)
	for {
		a.mu.Lock()
		stopped := strings.Contains(strings.Join(a.logs, "\n"), "目录监听停止")
		a.mu.Unlock()
		if stopped {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("did not observe the initial watcher error")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	a.refreshAutoWatchers()
	for i := 0; i < 8; i++ {
		if err := os.WriteFile(filepath.Join(root, "change.txt"), []byte{byte(i)}, 0600); err != nil {
			t.Fatal(err)
		}
		time.Sleep(100 * time.Millisecond)
		a.autoMu.Lock()
		pending := a.autoPending["project"] != nil
		a.autoMu.Unlock()
		if pending {
			a.service.Mu.Lock()
			profile := a.cfg.AutoSync["project"]
			profile.Watch = false
			a.cfg.AutoSync["project"] = profile
			a.service.Mu.Unlock()
			a.refreshAutoWatchers()
			a.autoMu.Lock()
			stopped := a.autoWatchers["project"] == nil && a.autoPending["project"] == nil
			a.autoMu.Unlock()
			if !stopped {
				t.Fatal("disabling the watcher left a directory job queued")
			}
			return
		}
	}
	t.Fatal("watcher did not detect an edit after project returned")
}
