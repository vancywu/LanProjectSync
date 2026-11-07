package app

import (
	"os"
	"path/filepath"
	"testing"
)

func TestMergeLegacyDirectoryDoesNotCopyObsoleteSnapshots(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "legacy")
	destination := filepath.Join(root, "current")
	obsolete := filepath.Join(source, "staged-snapshots", "large-project")
	nested := filepath.Join(source, "custom", "staged-snapshots")
	if err := os.MkdirAll(obsolete, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(nested, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(destination, 0700); err != nil {
		t.Fatal(err)
	}
	for path, content := range map[string]string{
		filepath.Join(obsolete, "copy.bin"): "obsolete",
		filepath.Join(nested, "keep.txt"):   "keep",
		filepath.Join(source, "config.txt"): "config",
	} {
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := mergeLegacyDirectory(source, destination); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(destination, "staged-snapshots")); !os.IsNotExist(err) {
		t.Fatalf("obsolete snapshot tree was migrated: %v", err)
	}
	for relative, want := range map[string]string{
		filepath.Join("custom", "staged-snapshots", "keep.txt"): "keep",
		"config.txt": "config",
	} {
		got, err := os.ReadFile(filepath.Join(destination, relative))
		if err != nil || string(got) != want {
			t.Fatalf("migrated %q = %q, %v; want %q", relative, got, err, want)
		}
	}
}
