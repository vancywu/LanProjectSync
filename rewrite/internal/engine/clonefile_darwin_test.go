//go:build darwin

package engine

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestDarwinCloneFileNoFollowAndIsolation(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "source.sh")
	dst := filepath.Join(dir, "cloned.sh")
	if err := os.WriteFile(src, []byte("original-payload"), 0755); err != nil {
		t.Fatal(err)
	}

	if !cloneFileNoFollow(src, dst, 0700) {
		t.Fatal("expected cloneFileNoFollow to succeed on APFS")
	}
	info, err := os.Lstat(dst)
	if err != nil || info.Mode().Perm() != 0700 {
		t.Fatalf("unexpected cloned file mode: info=%v err=%v", info, err)
	}

	// Verify copy-on-write isolation: modifying cloned file must not alter source.
	if err := os.WriteFile(dst, []byte("modified-payload"), 0700); err != nil {
		t.Fatal(err)
	}
	srcData, err := os.ReadFile(src)
	if err != nil || string(srcData) != "original-payload" {
		t.Fatalf("source modified through clone: %q err=%v", srcData, err)
	}

	// Existing destination must not be overwritten directly by cloneFileNoFollow.
	if cloneFileNoFollow(src, dst, 0700) {
		t.Fatal("expected cloneFileNoFollow to fail when destination already exists")
	}

	// Symlink sources must be rejected.
	link := filepath.Join(dir, "link.sh")
	if err := os.Symlink(src, link); err != nil {
		t.Fatal(err)
	}
	if cloneFileNoFollow(link, filepath.Join(dir, "from-link.sh"), 0700) {
		t.Fatal("expected cloneFileNoFollow to reject symlink source")
	}
}

func TestDarwinRootCopyAndCopyWorkspaceTreeWithClonefile(t *testing.T) {
	ctx := context.Background()
	srcDir := t.TempDir()
	dstDir := t.TempDir()

	if err := os.MkdirAll(filepath.Join(srcDir, "sub"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "sub", "tool.sh"), []byte("#!/bin/sh\necho cloned\n"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "sub", "doc.txt"), []byte("hello"), 0644); err != nil {
		t.Fatal(err)
	}

	srcRoot, err := OpenSafeRoot(srcDir)
	if err != nil {
		t.Fatal(err)
	}
	defer srcRoot.Close()
	dstRoot, err := OpenSafeRoot(dstDir)
	if err != nil {
		t.Fatal(err)
	}
	defer dstRoot.Close()

	if err := RootCopy(ctx, srcRoot, "sub/tool.sh", dstRoot, "copied-tool.sh"); err != nil {
		t.Fatalf("RootCopy failed: %v", err)
	}
	info, err := dstRoot.Lstat("copied-tool.sh")
	if err != nil || info.Mode().Perm()&0111 == 0 {
		t.Fatalf("RootCopy lost execute bit: info=%v err=%v", info, err)
	}

	// Overwrite existing via RootCopy as well.
	if err := os.WriteFile(filepath.Join(srcDir, "sub", "tool.sh"), []byte("#!/bin/sh\necho v2\n"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := RootCopy(ctx, srcRoot, "sub/tool.sh", dstRoot, "copied-tool.sh"); err != nil {
		t.Fatalf("RootCopy overwrite failed: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(dstDir, "copied-tool.sh"))
	if err != nil || string(got) != "#!/bin/sh\necho v2\n" {
		t.Fatalf("RootCopy overwrite contents mismatch: %q err=%v", got, err)
	}

	if err := CopyWorkspaceTree(ctx, srcRoot, dstRoot, "sub", "tree-copy", false); err != nil {
		t.Fatalf("CopyWorkspaceTree failed: %v", err)
	}
	treeExec, err := dstRoot.Lstat("tree-copy/tool.sh")
	if err != nil || treeExec.Mode().Perm()&0111 == 0 {
		t.Fatalf("CopyWorkspaceTree lost execute bit: info=%v err=%v", treeExec, err)
	}
	treeDoc, err := dstRoot.Lstat("tree-copy/doc.txt")
	if err != nil || treeDoc.Mode().Perm()&0111 != 0 {
		t.Fatalf("CopyWorkspaceTree unexpectedly marked doc executable: info=%v err=%v", treeDoc, err)
	}

	// Symlink must still be rejected by RootCopy.
	if err := os.Symlink(filepath.Join(srcDir, "sub", "tool.sh"), filepath.Join(srcDir, "bad-link")); err != nil {
		t.Fatal(err)
	}
	if err := RootCopy(ctx, srcRoot, "bad-link", dstRoot, "should-fail"); err == nil {
		t.Fatal("expected RootCopy to reject symlink")
	}
}
