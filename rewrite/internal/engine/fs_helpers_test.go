package engine

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestHashAndCopyFileRoundTrip(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "source.txt")
	body := "hello 邻同步\n"
	if err := os.WriteFile(source, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	hash, err := Hash(context.Background(), source)
	if err != nil {
		t.Fatal(err)
	}
	if hash != Digest([]byte(body)) {
		t.Fatalf("hash = %s, want %s", hash, Digest([]byte(body)))
	}
	target := filepath.Join(dir, "nested", "copy.txt")
	if err := CopyFile(context.Background(), source, target); err != nil {
		t.Fatal(err)
	}
	copied, err := os.ReadFile(target)
	if err != nil || string(copied) != body {
		t.Fatalf("copied body = %q, %v", copied, err)
	}

	// A cancelled context stops before/at the next chunk.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := CopyFile(ctx, source, filepath.Join(dir, "cancelled.txt")); err == nil {
		t.Fatal("cancelled copy succeeded")
	}
	if _, err := Hash(context.Background(), filepath.Join(dir, "missing.txt")); err == nil {
		t.Fatal("hash of missing file succeeded")
	}
}

func TestSameRootAndValidateRoot(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "sub")
	if err := os.Mkdir(sub, 0700); err != nil {
		t.Fatal(err)
	}
	if !SameRoot(dir, filepath.Join(dir, ".", "")) {
		t.Fatal("same directory reported as different roots")
	}
	if SameRoot(dir, sub) {
		t.Fatal("subdirectory reported as the same root")
	}
	if SameRoot(filepath.Join(dir, "missing"), filepath.Join(dir, "missing")) != true {
		t.Fatal("identical non-existent paths should compare equal")
	}
	if err := ValidateRoot(sub); err != nil {
		t.Fatal(err)
	}
	if err := ValidateRoot(filepath.Join(dir, "nope")); err == nil {
		t.Fatal("missing root accepted")
	}
	file := filepath.Join(dir, "file.txt")
	if err := os.WriteFile(file, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := ValidateRoot(file); err == nil {
		t.Fatal("regular file accepted as root")
	}
}

func TestCleanBackupsRespectsRootAndPendingRetry(t *testing.T) {
	dir := t.TempDir()
	data := filepath.Join(dir, "data")
	root := filepath.Join(dir, "project")
	other := filepath.Join(dir, "other")
	for _, folder := range []string{root, other} {
		if err := os.MkdirAll(folder, 0700); err != nil {
			t.Fatal(err)
		}
	}
	write := func(id, backupRoot, state string) {
		folder := filepath.Join(data, "backups", id)
		if err := os.MkdirAll(folder, 0700); err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(map[string]string{"root": backupRoot, "state": state})
		if err := os.WriteFile(filepath.Join(folder, "journal.json"), raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("for-project", root, "complete")
	write("for-other", other, "complete")
	if err := CleanBackups(data, root); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(data, "backups", "for-project")); !os.IsNotExist(err) {
		t.Fatal("completed backup for the selected root was kept")
	}
	if _, err := os.Stat(filepath.Join(data, "backups", "for-other")); err != nil {
		t.Fatal("backup for another root was removed")
	}

	write("applying", root, "applying")
	if err := CleanBackups(data, root); err == nil {
		t.Fatal("in-progress backup was cleaned")
	}
}

func TestScanSelectedModeCoversFileDirectoryAndMissing(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "folder"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "folder", "a.txt"), []byte("alpha"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "single.txt"), []byte("one"), 0600); err != nil {
		t.Fatal(err)
	}
	manifest, err := ScanSelectedMode(context.Background(), root, "folder", nil, nil, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(manifest) == 0 {
		t.Fatal("directory selection produced an empty manifest")
	}
	found := false
	for name := range manifest {
		if strings.HasSuffix(name, "a.txt") {
			found = true
		}
	}
	if !found {
		t.Fatalf("manifest lost folder file: %+v", manifest)
	}
	single, err := ScanSelectedMode(context.Background(), root, "single.txt", nil, nil, nil, false)
	if err != nil || len(single) != 1 {
		t.Fatalf("single selection = %+v, %v", single, err)
	}
	missing, err := ScanSelectedMode(context.Background(), root, "absent", nil, nil, nil, false)
	if err != nil || len(missing) != 0 {
		t.Fatalf("missing selection = %+v, %v", missing, err)
	}
}
