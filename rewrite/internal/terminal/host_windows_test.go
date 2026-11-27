//go:build windows

package terminal

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func buildTestTermHostBinary(t *testing.T) string {
	t.Helper()
	out := filepath.Join(t.TempDir(), termHostBinaryName)
	cmd := exec.Command("go", "build", "-ldflags", "-H=windowsgui", "-o", out, "../../cmd/termhost")
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("build cmd/termhost failed: %v\n%s", err, string(output))
	}
	return out
}

func TestHostedSessionSurvivesDetachAndReattach(t *testing.T) {
	if !Supported() {
		t.Skip("Windows ConPTY required")
	}
	termHostExe := buildTestTermHostBinary(t)
	data := filepath.Join(t.TempDir(), "data")
	workDir := t.TempDir()
	if err := os.MkdirAll(data, 0700); err != nil {
		t.Fatal(err)
	}

	m1, err := New(data, nil)
	if err != nil {
		t.Fatal(err)
	}
	m1.SetTermHostBinary(termHostExe)
	if !m1.PersistentHosting() {
		t.Fatal("expected PersistentHosting to be true")
	}

	secret := Secret()
	reqReply, err := m1.Request(Command{Secret: secret, Name: "PeerA", Device: "peer-a"})
	if err != nil {
		t.Fatal(err)
	}
	if err := m1.Decide(reqReply.ID, true); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	created, err := m1.Remote(ctx, Command{Op: "create", Secret: secret, Shell: "cmd", Cols: 80, Rows: 24, Name: "持久终端"}, workDir)
	if err != nil {
		t.Fatal(err)
	}
	id := created.ID
	m1.mu.Lock()
	hsCleanup := m1.sessions[id].(*hostedSession)
	cleanupPID := hsCleanup.meta.PID
	cleanupProcTime := hsCleanup.meta.ProcessTime
	m1.mu.Unlock()
	t.Cleanup(func() {
		_ = terminateTermHostPID(cleanupPID, cleanupProcTime)
	})
	if m1.HasInProcessRunning() {
		t.Fatal("expected external TermHost session not to report HasInProcessRunning")
	}
	if local := m1.Local(); !local.Persistent || len(local.Sessions) != 1 || !local.Sessions[0].Persistent {
		t.Fatalf("unexpected local view after create: %+v", local)
	}

	if _, err := m1.Remote(ctx, Command{Op: "input", Secret: secret, ID: id, Data: []byte("set LPS_KEEP=SURVIVED_42&& echo START_MARKER\r")}, ""); err != nil {
		t.Fatal(err)
	}

	var offset int64
	var before strings.Builder
	deadline := time.Now().Add(10 * time.Second)
	for !strings.Contains(before.String(), "START_MARKER") {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for initial output; got %q", before.String())
		}
		pollCtx, cancelPoll := context.WithTimeout(ctx, 2*time.Second)
		r, pollErr := m1.Remote(pollCtx, Command{Op: "poll", Secret: secret, ID: id, Offset: offset}, "")
		cancelPoll()
		if pollErr != nil {
			t.Fatal(pollErr)
		}
		before.Write(r.Data)
		offset = r.Offset
	}

	m1.mu.Lock()
	hs := m1.sessions[id].(*hostedSession)
	hostPID := hs.meta.PID
	hostProcTime := hs.meta.ProcessTime
	m1.mu.Unlock()

	m1.Detach()
	if _, err := m1.Remote(ctx, Command{Op: "poll", Secret: secret, ID: id, Offset: offset}, ""); err == nil || !strings.Contains(err.Error(), "正在重启") {
		t.Fatalf("expected restarting error after Detach, got %v", err)
	}

	// Simulate app restart while TermHost keeps running cleanly in background.
	proc, err := openVerifiedTermHostProcess(hostPID, hostProcTime, windows.SYNCHRONIZE)
	if err != nil {
		t.Fatalf("TermHost process died after Detach: %v", err)
	}
	_ = windows.CloseHandle(proc)

	m2, err := New(data, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer m2.Close()
	m2.SetTermHostBinary(termHostExe)

	local2 := m2.Local()
	if len(local2.Sessions) != 1 || local2.Sessions[0].ID != id || local2.Sessions[0].State != "running" || !local2.Sessions[0].Persistent {
		t.Fatalf("re-attached sessions mismatch: %+v", local2.Sessions)
	}
	if m2.HasInProcessRunning() {
		t.Fatal("re-attached session reported HasInProcessRunning=true")
	}

	if _, err := m2.Remote(ctx, Command{Op: "input", Secret: secret, ID: id, Data: []byte("echo %LPS_KEEP%_AFTER\r")}, ""); err != nil {
		t.Fatal(err)
	}

	var after strings.Builder
	deadline = time.Now().Add(10 * time.Second)
	for !strings.Contains(after.String(), "SURVIVED_42_AFTER") {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for post-reattach output; got %q", after.String())
		}
		pollCtx, cancelPoll := context.WithTimeout(ctx, 2*time.Second)
		r, pollErr := m2.Remote(pollCtx, Command{Op: "poll", Secret: secret, ID: id, Offset: offset}, "")
		cancelPoll()
		if pollErr != nil {
			t.Fatal(pollErr)
		}
		if r.Reset {
			t.Fatalf("expected ring-buffer delta replay after reattach without Reset, got Reset=true")
		}
		after.Write(r.Data)
		offset = r.Offset
	}

	if err := m2.EndLocal(id); err != nil {
		t.Fatal(err)
	}
	if got := m2.Local().Sessions[0].State; got != "ended" {
		t.Fatalf("ended session state = %q, want ended", got)
	}
	waitTermHostExit(hostPID, hostProcTime, 2*time.Second)
	if p, openErr := openVerifiedTermHostProcess(hostPID, hostProcTime, windows.SYNCHRONIZE); openErr == nil {
		_ = windows.CloseHandle(p)
		t.Fatal("TermHost process still running after EndLocal")
	}
}

func TestHostedPipeRejectsInvalidToken(t *testing.T) {
	if !Supported() {
		t.Skip("Windows ConPTY required")
	}
	termHostExe := buildTestTermHostBinary(t)
	data := filepath.Join(t.TempDir(), "data")
	_ = os.MkdirAll(data, 0700)

	m, err := New(data, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	m.SetTermHostBinary(termHostExe)

	secret := Secret()
	reqReply, _ := m.Request(Command{Secret: secret, Name: "PeerA", Device: "peer-a"})
	_ = m.Decide(reqReply.ID, true)
	created, err := m.Remote(context.Background(), Command{Op: "create", Secret: secret, Shell: "cmd", Cols: 80, Rows: 24}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	m.mu.Lock()
	pipeName := m.sessions[created.ID].(*hostedSession).meta.PipeName
	m.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	resp, err := pipeRPC(ctx, pipeName, hostRequest{Token: Secret(), Op: "info"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if resp.OK || resp.Error == "" {
		t.Fatalf("expected invalid token rejection, got %+v", resp)
	}
}

func TestCleanupStaleTermHostDirsPreservesActive(t *testing.T) {
	data := t.TempDir()
	stale := filepath.Join(data, "termhost", "dead00000001")
	active := filepath.Join(data, "termhost", "keep00000002")
	if err := os.MkdirAll(stale, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(active, 0700); err != nil {
		t.Fatal(err)
	}
	cleanupStaleTermHostDirs(data, map[string]bool{active: true})
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatalf("expected stale dir removed, stat err = %v", err)
	}
	if _, err := os.Stat(active); err != nil {
		t.Fatalf("expected active dir preserved, stat err = %v", err)
	}
}
