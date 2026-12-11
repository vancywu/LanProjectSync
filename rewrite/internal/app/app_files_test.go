package app

import (
	"strings"
	"testing"
)

func TestValidBaseNames(t *testing.T) {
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

func TestFolderTargetsRejectCaseAliasesAcrossBatches(t *testing.T) {
	paths := map[string]string{}
	for _, name := range []string{"project", "project/Trace.bin", "project/Logs"} {
		if err := addFolderPath(paths, name); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"project/trace.bin", "project/logs"} {
		if err := addFolderPath(paths, name); err == nil {
			t.Fatalf("accepted target alias %q", name)
		}
	}
}
