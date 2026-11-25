package engine

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestFileOpSafetyGuards(t *testing.T) {
	_, remote, _, service, client := fixture(t)
	service.Mu.Lock()
	project := service.Config.Projects["project"]
	project.FileWrite = true
	service.Config.Projects["project"] = project
	service.Mu.Unlock()

	put(t, remote, "Folder/item.txt", "data")
	outside := t.TempDir()
	put(t, outside, "secret.txt", "outside-secret")

	// Reserved device names and illegal characters must be rejected on rename.
	for _, badName := range []string{"CON", "NUL.txt", "bad<name>.txt", "dir/sub", ".lps-stage-test"} {
		err := client.Call(context.Background(), "POST", "/fs/op", map[string]string{
			"project": "project",
			"op":      "rename",
			"path":    "Folder/item.txt",
			"name":    badName,
		}, nil, "")
		if err == nil {
			t.Fatalf("rename to %q was accepted", badName)
		}
	}

	// Self/descendant copy check must be case-insensitive for Windows paths.
	err := client.Call(context.Background(), "POST", "/fs/op", map[string]string{
		"project": "project",
		"op":      "copy",
		"path":    "Folder",
		"target":  "folder/nested",
	}, nil, "")
	if err == nil || !strings.Contains(err.Error(), "自身或子目录") {
		t.Fatalf("case-variant descendant copy was not rejected: %v", err)
	}

	// Cross-project/same-project /fs/transfer must also reject case-variant descendant.
	err = client.Call(context.Background(), "POST", "/fs/transfer", map[string]string{
		"source_project": "project",
		"source_path":    "Folder",
		"target_project": "project",
		"target_path":    "folder/sub",
		"mode":           "copy",
	}, nil, "")
	if err == nil || !strings.Contains(err.Error(), "自身或子目录") {
		t.Fatalf("case-variant descendant transfer was not rejected: %v", err)
	}

	// Symlink or Windows directory junction inside root must not be movable or usable as terminal dir.
	linkPath := filepath.Join(remote, "escape-link")
	if err := os.Symlink(outside, linkPath); err != nil {
		if runtime.GOOS != "windows" {
			t.Skipf("symlink creation unavailable in test environment: %v", err)
		}
		if mkOut, mkErr := exec.Command("cmd", "/c", "mklink", "/J", linkPath, outside).CombinedOutput(); mkErr != nil {
			t.Skipf("symlink and junction creation unavailable: %v (%s)", mkErr, strings.TrimSpace(string(mkOut)))
		}
	}
	t.Cleanup(func() { _ = os.Remove(linkPath) })
	err = client.Call(context.Background(), "POST", "/fs/op", map[string]string{
		"project": "project",
		"op":      "move",
		"path":    "escape-link",
		"target":  "moved-link",
	}, nil, "")
	if err == nil {
		t.Fatalf("move on symlink was accepted")
	}

	if _, err := resolveTerminalDir(remote, "escape-link"); err == nil {
		t.Fatalf("resolveTerminalDir followed symlink outside project root")
	}
}
