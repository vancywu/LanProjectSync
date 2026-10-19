package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

func TestCopyWindowsACLPreservesDACL(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "source.txt")
	target := filepath.Join(dir, "target.txt")
	if err := os.WriteFile(source, []byte("source"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("target"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := copyWindowsACL(source, target); err != nil {
		t.Fatalf("copy ACL: %v", err)
	}
	sd, err := windows.GetNamedSecurityInfo(longPath(target), windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil || sd == nil {
		t.Fatalf("read copied DACL: %v", err)
	}
	if dacl, _, err := sd.DACL(); err != nil || dacl == nil {
		t.Fatalf("copied DACL missing: %v", err)
	}
}

func TestLongPathPrefixAndDeepTree(t *testing.T) {
	if got := longPath(`C:\short`); got != `C:\short` {
		t.Fatalf("short path changed: %q", got)
	}
	parts := make([]string, 0, 32)
	for i := 0; i < 30; i++ {
		parts = append(parts, "segment10"+string(rune('a'+i%26)))
	}
	deep := filepath.Join(t.TempDir(), filepath.Join(parts...), "deep.txt")
	if err := os.MkdirAll(filepath.Dir(deep), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(deep, []byte("deep"), 0600); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(deep); err != nil || fi.Size() != 4 {
		t.Fatalf("deep path stat: %v", err)
	}
	if !strings.HasPrefix(longPath(deep), `\\?\`) {
		t.Fatalf("deep path was not prefixed: %q", longPath(deep))
	}
	unc := `\\server\share\` + strings.Repeat("very-long-segment\\", 20) + "file.txt"
	if got := longPath(unc); !strings.HasPrefix(got, `\\?\UNC\`) {
		t.Fatalf("UNC path was not prefixed correctly: %q", got)
	}
}
