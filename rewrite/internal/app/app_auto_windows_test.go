//go:build windows

package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"lanprojectsync/internal/engine"
)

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
