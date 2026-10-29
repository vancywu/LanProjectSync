package app

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"lanprojectsync/internal/engine"
)

func TestCountTreeFilesIgnoresDirectories(t *testing.T) {
	entries := map[string]engine.FileEntry{
		"nested":           {Dir: true},
		"nested/child.txt": {Size: 5},
		"root.txt":         {Size: 4},
	}
	if got := countTreeFiles(entries); got != 2 {
		t.Fatalf("countTreeFiles = %d, want 2", got)
	}
}

func TestQuickSyncPushRootFilesAndMirror(t *testing.T) {
	a := newTestApp(t)
	local := t.TempDir()
	remote := t.TempDir()
	if err := os.MkdirAll(filepath.Join(local, "nested"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(local, "root.txt"), []byte("root"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(local, "nested", "child.txt"), []byte("child"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(remote, "extra.txt"), []byte("extra"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg := &engine.Config{
		ID: engine.ID(), Name: "Receiver", Code: "quick-sync-integration-code", Parallel: 2,
		Projects: map[string]engine.Project{"remote": {Name: "Remote", Path: remote, FileWrite: true}},
	}
	dataDir := filepath.Join(t.TempDir(), "remote-data")
	if err := os.MkdirAll(dataDir, 0700); err != nil {
		t.Fatal(err)
	}
	service, err := engine.NewService(dataDir, cfg, nil, 0, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	client := engine.NewClient("127.0.0.1:"+strconv.Itoa(service.Port()), service.Config.Code)
	if _, err := client.Connect(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	a.mu.Lock()
	a.client = client
	a.mu.Unlock()
	plan, err := a.QuickSyncPreview("remote", local, "", "push", true)
	if err != nil {
		t.Fatal(err)
	}
	if plan.CopyFiles != 2 || len(plan.Deletes) != 1 || plan.Deletes[0] != "extra.txt" {
		t.Fatalf("unexpected preview: %+v", plan)
	}
	if err := a.QuickSync("remote", local, "", "push", true); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(remote, "root.txt"))
	if err != nil || string(raw) != "root" {
		t.Fatalf("root file not uploaded: %q %v", raw, err)
	}
	raw, err = os.ReadFile(filepath.Join(remote, "nested", "child.txt"))
	if err != nil || string(raw) != "child" {
		t.Fatalf("nested file not uploaded: %q %v", raw, err)
	}
	if _, err := os.Stat(filepath.Join(remote, "extra.txt")); !os.IsNotExist(err) {
		t.Fatalf("mirror did not delete extra file: %v", err)
	}
	pullDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(remote, "pull.txt"), []byte("pull"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := a.QuickSync("remote", pullDir, "", "pull", false); err != nil {
		t.Fatal(err)
	}
	raw, err = os.ReadFile(filepath.Join(pullDir, "pull.txt"))
	if err != nil || string(raw) != "pull" {
		t.Fatalf("pull file mismatch: %q %v", raw, err)
	}
}
