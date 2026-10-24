package engine

import (
	"os"
	"path/filepath"
	"testing"
)

func TestResolveTerminalDir(t *testing.T) {
	root := t.TempDir()
	child := filepath.Join(root, "src", "ui")
	if err := os.MkdirAll(child, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "file.txt"), []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}

	for _, relative := range []string{"", ".", "src", "src/ui", "src\\ui", "./src/../src/ui"} {
		got, err := resolveTerminalDir(root, relative)
		if err != nil {
			t.Fatalf("resolve %q: %v", relative, err)
		}
		if relative == "src" && got != filepath.Join(root, "src") {
			t.Fatalf("resolve src = %q", got)
		}
		if relative == "src/ui" && got != child {
			t.Fatalf("resolve src/ui = %q", got)
		}
	}

	for _, relative := range []string{"..", "../outside", "src/../../outside", "/absolute", `C:\Windows`, "file.txt", "missing", "src/../../file.txt"} {
		if _, err := resolveTerminalDir(root, relative); err == nil {
			t.Fatalf("resolve %q unexpectedly succeeded", relative)
		}
	}
}
