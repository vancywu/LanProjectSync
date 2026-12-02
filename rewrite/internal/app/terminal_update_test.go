package app

import (
	"context"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"lanprojectsync/internal/terminal"
)

func TestCanInstallUpdateAllowsNonInProcessTerminals(t *testing.T) {
	a := newTestApp(t)
	if err := a.canInstallUpdate(); err != nil {
		t.Fatalf("expected canInstallUpdate to allow clean state, got %v", err)
	}

	tm := a.terminalManager()
	if tm == nil {
		t.Fatal("expected initialized terminal manager")
	}
	if tm.HasInProcessRunning() {
		t.Fatal("expected no in-process sessions initially")
	}

	if terminal.Supported() {
		secret := terminal.Secret()
		req, err := tm.Request(terminal.Command{Secret: secret, Name: "PeerA", Device: "peer-a"})
		if err != nil {
			t.Fatal(err)
		}
		if err := tm.Decide(req.ID, true); err != nil {
			t.Fatal(err)
		}

		if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
			termHostName := "GeneralStore-TermHost"
			buildArgs := []string{"build", "-o"}
			if runtime.GOOS == "windows" {
				termHostName = "GeneralStore-TermHost.exe"
				buildArgs = []string{"build", "-ldflags", "-H=windowsgui", "-o"}
			}
			termHostExe := filepath.Join(t.TempDir(), termHostName)
			buildArgs = append(buildArgs, termHostExe, "../../cmd/termhost")
			buildCmd := exec.Command("go", buildArgs...)
			if out, err := buildCmd.CombinedOutput(); err != nil {
				t.Fatalf("build cmd/termhost failed: %v\n%s", err, string(out))
			}
			tm.SetTermHostBinary(termHostExe)
			hosted, err := tm.Remote(context.Background(), terminal.Command{Op: "create", Secret: secret, Shell: "cmd", Cols: 80, Rows: 24}, t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			if err := a.canInstallUpdate(); err != nil {
				t.Fatalf("expected out-of-process running terminal to allow update, got %v", err)
			}
			if err := tm.EndLocal(hosted.ID); err != nil {
				t.Fatal(err)
			}
		}

		tm.SetTermHostBinary("")
		created, err := tm.Remote(context.Background(), terminal.Command{Op: "create", Secret: secret, Shell: "cmd", Cols: 80, Rows: 24}, t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		if err := a.canInstallUpdate(); err == nil || !strings.Contains(err.Error(), "请先结束本机托管的终端") {
			t.Fatalf("expected in-process running terminal to block update, got %v", err)
		}
		if err := tm.EndLocal(created.ID); err != nil {
			t.Fatal(err)
		}
		if err := a.canInstallUpdate(); err != nil {
			t.Fatalf("expected ended session to unblock update, got %v", err)
		}
	}
}
