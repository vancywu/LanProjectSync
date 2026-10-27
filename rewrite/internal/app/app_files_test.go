package app

import (
	"strings"
	"testing"
)

func TestProtectedLocalPaths(t *testing.T) {
	for _, path := range []string{`C:\`, `C:\Windows`, `C:\Windows\System32`, `C:\Program Files\app`, `C:\ProgramData`} {
		if !protectedLocalPath(path) {
			t.Fatalf("%s should be protected", path)
		}
	}
	if protectedLocalPath(`C:\Users\china\Documents\experiment`) {
		t.Fatal("ordinary project path should not be protected")
	}
	for _, name := range []string{"", ".", "..", `a\b`, "a/b", "a:b", "trailing ", "trailing."} {
		if validBaseName(name) == nil {
			t.Fatalf("invalid name accepted: %q", name)
		}
	}
}

func TestContainedJoinRejectsTraversal(t *testing.T) {
	root := t.TempDir()
	for _, rel := range []string{"../escape", "a/../../escape"} {
		if path, err := containedJoin(root, rel); err == nil {
			t.Fatalf("traversal accepted: %q -> %s", rel, path)
		}
	}
	if path, err := containedJoin(root, "a/b.txt"); err != nil || !strings.HasPrefix(path, root) {
		t.Fatalf("safe path rejected: %q %v", path, err)
	}
}
