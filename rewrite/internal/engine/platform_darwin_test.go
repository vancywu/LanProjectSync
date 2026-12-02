//go:build darwin

package engine

import (
	"bytes"
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDarwinIdentityAndObjectIdentityAcrossRename(t *testing.T) {
	dir := t.TempDir()
	pathA := filepath.Join(dir, "alpha.txt")
	pathB := filepath.Join(dir, "beta.txt")
	if err := os.WriteFile(pathA, []byte("payload"), 0600); err != nil {
		t.Fatal(err)
	}
	infoA, err := os.Lstat(pathA)
	if err != nil {
		t.Fatal(err)
	}
	idA := identity(pathA, infoA)
	objA := objectIdentity(pathA, infoA)
	if idA == "" || objA == "" {
		t.Fatalf("empty Darwin identity: id=%q obj=%q", idA, objA)
	}

	f, err := os.Open(pathA)
	if err != nil {
		t.Fatal(err)
	}
	fileObj := objectIdentityFromFile(f, infoA)
	_ = f.Close()
	if fileObj != objA {
		t.Fatalf("objectIdentityFromFile = %q, want %q", fileObj, objA)
	}

	if err := os.Rename(pathA, pathB); err != nil {
		t.Fatal(err)
	}
	infoB, err := os.Lstat(pathB)
	if err != nil {
		t.Fatal(err)
	}
	if got := objectIdentity(pathB, infoB); got != objA {
		t.Fatalf("objectIdentity changed across rename: %q != %q", got, objA)
	}
}

func TestDarwinDiskFree(t *testing.T) {
	free, err := diskFree(t.TempDir())
	if err != nil {
		t.Fatalf("diskFree failed: %v", err)
	}
	if free == 0 {
		t.Fatal("diskFree returned 0 bytes")
	}
}

func TestDarwinPreserveExecuteBitAcrossOverwriteBackupRestoreAndCopy(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	script := filepath.Join(root, "run.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho v1\n"), 0755); err != nil {
		t.Fatal(err)
	}
	initialInfo, err := os.Stat(script)
	if err != nil {
		t.Fatal(err)
	}
	initialExec := initialInfo.Mode().Perm() & 0111
	if initialExec == 0 {
		t.Fatalf("expected initial script to be executable, mode=%o", initialInfo.Mode().Perm())
	}

	if _, err := WriteBytesAtomic(ctx, root, "run.sh", []byte("#!/bin/sh\necho v2\n"), AtomicOptions{
		Overwrite:   true,
		PreserveACL: true,
	}); err != nil {
		t.Fatalf("WriteBytesAtomic overwrite failed: %v", err)
	}
	afterOverwrite, err := os.Stat(script)
	if err != nil {
		t.Fatal(err)
	}
	if afterOverwrite.Mode().Perm()&0111 != initialExec {
		t.Fatalf("execute bits lost on overwrite: got=%o want=%o", afterOverwrite.Mode().Perm()&0111, initialExec)
	}

	backupDir := t.TempDir()
	srcRoot, err := OpenSafeRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	defer srcRoot.Close()
	bakRoot, err := OpenSafeRoot(backupDir)
	if err != nil {
		t.Fatal(err)
	}
	defer bakRoot.Close()

	if err := RootCopy(ctx, srcRoot, "run.sh", bakRoot, "run.sh"); err != nil {
		t.Fatalf("RootCopy backup failed: %v", err)
	}
	bakInfo, err := bakRoot.Lstat("run.sh")
	if err != nil {
		t.Fatal(err)
	}
	if bakInfo.Mode().Perm()&0111 != initialExec {
		t.Fatalf("backup did not keep execute bits: mode=%o", bakInfo.Mode().Perm())
	}

	if err := os.WriteFile(script, []byte("#!/bin/sh\necho nonexec\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := RootCopy(ctx, bakRoot, "run.sh", srcRoot, "run.sh"); err != nil {
		t.Fatalf("RootCopy restore failed: %v", err)
	}
	restoredInfo, err := os.Stat(script)
	if err != nil {
		t.Fatal(err)
	}
	if restoredInfo.Mode().Perm()&0111 != initialExec {
		t.Fatalf("restored file lost execute bits: mode=%o", restoredInfo.Mode().Perm())
	}

	copyDir := t.TempDir()
	dstRoot, err := OpenSafeRoot(copyDir)
	if err != nil {
		t.Fatal(err)
	}
	defer dstRoot.Close()
	if _, err := srcRoot.Stat("run.sh"); err != nil {
		t.Fatal(err)
	}
	if err := CopyWorkspaceTree(ctx, srcRoot, dstRoot, "run.sh", "copied.sh", false); err != nil {
		t.Fatalf("CopyWorkspaceTree failed: %v", err)
	}
	copiedInfo, err := dstRoot.Lstat("copied.sh")
	if err != nil {
		t.Fatal(err)
	}
	if copiedInfo.Mode().Perm()&0111 != initialExec {
		t.Fatalf("CopyWorkspaceTree lost execute bits: mode=%o", copiedInfo.Mode().Perm())
	}
	if data, err := os.ReadFile(filepath.Join(copyDir, "copied.sh")); err != nil || !bytes.Contains(data, []byte("echo v2")) {
		t.Fatalf("copied content unexpected: %q, %v", data, err)
	}
}

func TestDarwinNativePathKeyPreservesCase(t *testing.T) {
	if nativePathKey("/tmp/Foo") == nativePathKey("/tmp/foo") {
		t.Fatal("nativePathKey folded case on Darwin")
	}
	if sameNativePath("/tmp/NonExistentAlpha", "/tmp/nonexistentalpha") {
		t.Fatal("sameNativePath folded case for non-existent Darwin paths")
	}
}

func TestDarwinInterfaceProbingAndVirtualFilter(t *testing.T) {
	if got := interfaceLinkSpeed(-1); got != 0 {
		t.Fatalf("interfaceLinkSpeed(-1) = %d, want 0", got)
	}
	if got := interfaceWireless(-1); got {
		t.Fatal("interfaceWireless(-1) = true, want false")
	}
	if got := interfaceLinkSpeed(999999); got != 0 {
		t.Fatalf("interfaceLinkSpeed(999999) = %d, want 0", got)
	}
	if got := interfaceWireless(999999); got {
		t.Fatal("interfaceWireless(999999) = true, want false")
	}
	ifaces, err := net.Interfaces()
	if err != nil {
		t.Fatalf("net.Interfaces failed: %v", err)
	}
	for _, iface := range ifaces {
		if speed := interfaceLinkSpeed(iface.Index); speed < 0 {
			t.Fatalf("negative link speed on %s: %d", iface.Name, speed)
		}
		_ = interfaceWireless(iface.Index)
	}
	for _, name := range []string{"awdl0", "llw0", "anpi0", "utun4"} {
		if networkNameRank(name) != 0 {
			t.Fatalf("expected virtual/non-LAN Darwin interface %q to rank 0", name)
		}
	}
}

func TestDarwinBackupAndRestorePreservesExecutableBit(t *testing.T) {
	local, remote, remoteData, service, client := fixture(t)
	ctx := context.Background()

	oldScript := filepath.Join(remote, "tool.sh")
	newScript := filepath.Join(local, "tool.sh")
	if err := os.WriteFile(oldScript, []byte("#!/bin/sh\necho old\n"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(newScript, []byte("#!/bin/sh\necho new-version\n"), 0644); err != nil {
		t.Fatal(err)
	}

	remoteM, _, err := client.ManifestMode(ctx, "project", nil, true)
	if err != nil {
		t.Fatal(err)
	}
	localM, _, err := Scan(ctx, local, nil, true, 4, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := BuildPlanMode(localM, remoteM, []string{""}, true, true)
	if err != nil {
		t.Fatal(err)
	}

	var response struct {
		ID string `json:"id"`
	}
	if err := client.Call(ctx, "POST", "/jobs", Request{
		Project:   "project",
		Kind:      "project",
		Direction: "push",
		Plan:      plan,
		Requester: "Sender",
		RequestID: ID(),
	}, &response, ""); err != nil {
		t.Fatal(err)
	}
	if err := service.Approve(response.ID, ""); err != nil {
		t.Fatal(err)
	}
	status, _ := service.Status(response.ID)
	result, err := Transfer(ctx, client, response.ID, local, remoteData, plan, "push", status["grant"].(string), nil, 4, nil, nil)
	if err != nil || result.State != "complete" {
		t.Fatalf("transfer failed: %+v err=%v", result, err)
	}

	bakInfo, err := os.Stat(filepath.Join(remoteData, "backups", response.ID, "old", "tool.sh"))
	if err != nil {
		t.Fatal(err)
	}
	if bakInfo.Mode().Perm()&0100 == 0 {
		t.Fatalf("backup lost owner execute bit: mode=%o", bakInfo.Mode().Perm())
	}

	record := filepath.Join(remoteData, "backups", response.ID, "journal.json")
	if _, err := Restore(ctx, record, false, nil); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	restoredInfo, err := os.Stat(oldScript)
	if err != nil {
		t.Fatal(err)
	}
	if restoredInfo.Mode().Perm()&0100 == 0 {
		t.Fatalf("restored script lost owner execute bit: mode=%o", restoredInfo.Mode().Perm())
	}
	got, err := os.ReadFile(oldScript)
	if err != nil || string(got) != "#!/bin/sh\necho old\n" {
		t.Fatalf("restored contents unexpected: %q err=%v", got, err)
	}
}

func TestDarwinRemoteRenameCaseOnlyAndConflict(t *testing.T) {
	_, remote, _, _, client := fixture(t)
	ctx := context.Background()
	put(t, remote, "script.sh", "echo one\n")
	put(t, remote, "other.sh", "echo two\n")

	var reply map[string]any
	if err := client.Call(ctx, "POST", "/fs/op", map[string]string{
		"project": "project",
		"op":      "rename",
		"path":    "script.sh",
		"name":    "Script.sh",
	}, &reply, ""); err != nil {
		t.Fatalf("case-only rename failed: %v", err)
	}
	entries, err := os.ReadDir(remote)
	if err != nil {
		t.Fatal(err)
	}
	foundCase := false
	for _, entry := range entries {
		if entry.Name() == "Script.sh" {
			foundCase = true
			break
		}
	}
	if !foundCase {
		t.Fatalf("expected Script.sh directory entry after case-only rename, got %v", entries)
	}

	conflictErr := client.Call(ctx, "POST", "/fs/op", map[string]string{
		"project": "project",
		"op":      "rename",
		"path":    "Script.sh",
		"name":    "other.sh",
	}, &reply, "")
	if conflictErr == nil || !strings.Contains(conflictErr.Error(), "目标名称已存在") {
		t.Fatalf("expected conflict error when renaming onto distinct file, got: %v", conflictErr)
	}
}
