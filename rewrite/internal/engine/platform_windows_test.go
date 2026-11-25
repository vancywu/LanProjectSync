//go:build windows

package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWindowsHelpersSupportLongPaths(t *testing.T) {
	base := t.TempDir()
	// Build a nested directory exceeding 260 characters so standard Win32 calls
	// without the \\?\ prefix fail with ERROR_PATH_NOT_FOUND / ENAMETOOLONG.
	nested := base
	for len(nested) < 255 {
		nested = filepath.Join(nested, "segment_0123456789abcdef")
	}
	if err := os.MkdirAll(longPath(nested), 0700); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(nested, "source-file.txt")
	dst := filepath.Join(nested, "target-file.txt")
	if err := os.WriteFile(longPath(src), []byte("long-src"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(longPath(dst), []byte("long-dst"), 0600); err != nil {
		t.Fatal(err)
	}

	dirInfo, err := os.Stat(longPath(nested))
	if err != nil {
		t.Fatal(err)
	}
	if linked(nested, dirInfo) {
		t.Fatalf("ordinary long directory flagged as linked: %s", nested)
	}

	fileInfo, err := os.Stat(longPath(dst))
	if err != nil {
		t.Fatal(err)
	}
	if linked(dst, fileInfo) {
		t.Fatalf("ordinary long file flagged as linked: %s", dst)
	}
	if id := identity(dst, fileInfo); id == "" {
		t.Fatalf("identity returned empty string for long path: %s", dst)
	}
	if free, err := diskFree(nested); err != nil || free == 0 {
		t.Fatalf("diskFree failed on long path: free=%d err=%v", free, err)
	}

	if err := replaceFile(src, dst); err != nil {
		t.Fatalf("replaceFile failed on long paths: %v", err)
	}
	got, err := os.ReadFile(longPath(dst))
	if err != nil || string(got) != "long-src" {
		t.Fatalf("unexpected replaced content: %q err=%v", string(got), err)
	}
	if _, err := os.Stat(longPath(src)); !os.IsNotExist(err) {
		t.Fatalf("source path still exists after replaceFile: %v", err)
	}
	if !strings.HasPrefix(longPath(nested), `\\?\`) {
		t.Fatalf("expected longPath prefix on %q", nested)
	}
}
