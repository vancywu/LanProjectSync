//go:build darwin

package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDarwinDefaultDataDirAndNoLegacyHomeMigration(t *testing.T) {
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)

	dir, err := DefaultDataDir()
	if err != nil {
		t.Fatalf("DefaultDataDir failed: %v", err)
	}
	wantSuffix := filepath.Join("Library", "Application Support", "GeneralStore")
	if !strings.HasSuffix(dir, wantSuffix) {
		t.Fatalf("DefaultDataDir = %q, want suffix %q", dir, wantSuffix)
	}
	if legacyBaseDir() != "" {
		t.Fatalf("legacyBaseDir = %q, want empty", legacyBaseDir())
	}
	if dirs := legacyDataDirs(fakeHome); len(dirs) != 0 {
		t.Fatalf("legacyDataDirs = %v, want nil/empty", dirs)
	}

	userFolder := filepath.Join(fakeHome, "LanProjectSync")
	if err := os.MkdirAll(userFolder, 0700); err != nil {
		t.Fatal(err)
	}
	keepFile := filepath.Join(userFolder, "notes.txt")
	if err := os.WriteFile(keepFile, []byte("keep me"), 0600); err != nil {
		t.Fatal(err)
	}

	a, err := NewApp(Args{Port: freePort(t), NoDiscovery: true}, Build{}, nil)
	if err != nil {
		t.Fatalf("NewApp failed: %v", err)
	}
	t.Cleanup(func() { a.shutdown(context.Background()) })

	if a.DataDir() != dir {
		t.Fatalf("App.DataDir = %q, want %q", a.DataDir(), dir)
	}
	if body, err := os.ReadFile(keepFile); err != nil || string(body) != "keep me" {
		t.Fatalf("NewApp touched ~/LanProjectSync: %q, %v", body, err)
	}
}

func TestDarwinLocalRenameSameFileGuard(t *testing.T) {
	a := newTestApp(t)
	root := t.TempDir()
	first := filepath.Join(root, "alpha.txt")
	second := filepath.Join(root, "beta.txt")
	if err := os.WriteFile(first, []byte("one"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(second, []byte("two"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := a.LocalRename(first, "beta.txt"); err == nil {
		t.Fatal("LocalRename allowed overwriting existing distinct file")
	}
	if got, _ := os.ReadFile(second); string(got) != "two" {
		t.Fatalf("existing file was modified: %q", got)
	}

	// On a case-sensitive volume, creating both Report.tex and report.tex makes
	// them distinct inodes; LocalRename must reject colliding onto the other.
	upper := filepath.Join(root, "Report.tex")
	if err := os.WriteFile(upper, []byte("upper"), 0600); err != nil {
		t.Fatal(err)
	}
	lower := filepath.Join(root, "report.tex")
	if _, statErr := os.Lstat(lower); os.IsNotExist(statErr) {
		if err := os.WriteFile(lower, []byte("lower"), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := a.LocalRename(upper, "report.tex"); err == nil {
			t.Fatal("LocalRename overwrote distinct case-variant file on case-sensitive FS")
		}
		if got, _ := os.ReadFile(lower); string(got) != "lower" {
			t.Fatalf("distinct case-variant target modified: %q", got)
		}
	}
}

func TestDarwinProtectedLocalPathsAndTrash(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/", "/System", "/System/Library", "/Library", "/Applications", "/usr/bin", "/var", "/private/var", "/Users", home} {
		if !protectedLocalPath(path) {
			t.Fatalf("%s should be protected on Darwin", path)
		}
	}
	if protectedLocalPath(filepath.Join(home, "Documents", "experiment")) {
		t.Fatal("user project path under home should not be protected")
	}

	tempDir := t.TempDir()
	if protectedLocalPath(tempDir) {
		t.Fatalf("t.TempDir %q should not be protected", tempDir)
	}
	victim := filepath.Join(tempDir, "lps-trash-test.txt")
	if err := os.WriteFile(victim, []byte("trash"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := recycleLocalPath(victim); err != nil {
		t.Fatalf("recycleLocalPath failed: %v", err)
	}
	if _, err := os.Lstat(victim); !os.IsNotExist(err) {
		t.Fatalf("trashed file still exists at %q: %v", victim, err)
	}
}
