package engine

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestFileListIsRootConfined(t *testing.T) {
	_, remote, _, _, client := fixture(t)
	put(t, remote, "visible.txt", "hello")
	put(t, remote, "sub/nested.txt", "nested")
	var listing FileListing
	if err := client.Call(context.Background(), "GET", "/fs/list?project=project&path=", nil, &listing, ""); err != nil {
		t.Fatal(err)
	}
	if listing.ReadOnly != false || len(listing.Entries) != 2 {
		t.Fatalf("unexpected root listing: %+v", listing)
	}
	if err := client.Call(context.Background(), "GET", "/fs/list?project=project&path=../", nil, &listing, ""); err == nil || !strings.Contains(err.Error(), "非法") {
		t.Fatalf("path traversal was not rejected: %v", err)
	}
}

func TestFileWriteRequiresExplicitOptIn(t *testing.T) {
	_, remote, _, service, client := fixture(t)
	service.Mu.Lock()
	project := service.Config.Projects["project"]
	project.FileWrite = false
	service.Config.Projects["project"] = project
	service.Mu.Unlock()
	err := client.Call(context.Background(), "POST", "/fs/op", map[string]string{
		"project": "project", "op": "mkdir", "path": "forbidden",
	}, nil, "")
	if err == nil || !strings.Contains(err.Error(), "未允许") {
		t.Fatalf("write without opt-in was accepted: %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(remote, "forbidden")); !os.IsNotExist(statErr) {
		t.Fatalf("write denial still created the directory: %v", statErr)
	}
}

func TestFileWritesAllowedForTrustedProjects(t *testing.T) {
	_, remote, _, _, client := fixture(t)
	var reply map[string]any
	if err := client.Call(context.Background(), "POST", "/fs/op", map[string]string{
		"project": "project", "op": "mkdir", "path": "created",
	}, &reply, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(remote, "created")); err != nil {
		t.Fatal(err)
	}
	if err := client.Call(context.Background(), "POST", "/fs/op", map[string]string{
		"project": "project", "op": "rename", "path": "created", "name": "renamed",
	}, &reply, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(remote, "renamed")); err != nil {
		t.Fatal(err)
	}
	if err := client.Call(context.Background(), "POST", "/fs/op", map[string]string{
		"project": "project", "op": "delete", "path": "renamed",
	}, &reply, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(remote, "renamed")); !os.IsNotExist(err) {
		t.Fatalf("remote delete did not remove directory: %v", err)
	}
}

func TestFileUploadDownloadRoundTrip(t *testing.T) {
	_, remote, _, service, client := fixture(t)
	service.Mu.Lock()
	project := service.Config.Projects["project"]
	project.FileWrite = true
	service.Config.Projects["project"] = project
	service.Mu.Unlock()
	local := filepath.Join(t.TempDir(), "source.txt")
	if err := os.WriteFile(local, []byte("file panel transfer"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := client.UploadFS(context.Background(), "project", "uploaded.txt", local, false); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(remote, "uploaded.txt"))
	if err != nil || string(raw) != "file panel transfer" {
		t.Fatalf("upload content mismatch: %q %v", raw, err)
	}
	if _, err := client.UploadFS(context.Background(), "project", "uploaded.txt", local, false); err == nil {
		t.Fatal("upload overwrite without flag was accepted")
	}
	if err := os.WriteFile(local, []byte("file panel overwrite"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := client.UploadFS(context.Background(), "project", "uploaded.txt", local, true); err != nil {
		t.Fatal(err)
	}
	raw, err = os.ReadFile(filepath.Join(remote, "uploaded.txt"))
	if err != nil || string(raw) != "file panel overwrite" {
		t.Fatalf("overwrite upload mismatch: %q %v", raw, err)
	}
	downloaded := filepath.Join(t.TempDir(), "downloaded.txt")
	if _, err := client.DownloadFS(context.Background(), "project", "uploaded.txt", downloaded, false, false); err != nil {
		t.Fatal(err)
	}
	raw, err = os.ReadFile(downloaded)
	if err != nil || string(raw) != "file panel overwrite" {
		t.Fatalf("download content mismatch: %q %v", raw, err)
	}
}

func TestDownloadMoveKeepsEditedSource(t *testing.T) {
	_, remote, _, _, client := fixture(t)
	put(t, remote, "draft.txt", "first")
	source := filepath.Join(remote, "draft.txt")
	local := filepath.Join(t.TempDir(), "draft.txt")
	edited := false
	_, err := client.DownloadFS(t.Context(), "project", "draft.txt", local, false, true, func(done, total int64) {
		if done != total || edited {
			return
		}
		put(t, remote, "draft.txt", "later")
		modified := time.Now().Add(time.Hour)
		if err := os.Chtimes(source, modified, modified); err != nil {
			t.Fatal(err)
		}
		edited = true
	})
	if !edited || err == nil || !strings.Contains(err.Error(), "源文件已变化") {
		t.Fatalf("move accepted an edited source: edited=%v err=%v", edited, err)
	}
	if raw, err := os.ReadFile(local); err != nil || string(raw) != "first" {
		t.Fatalf("local file = %q, %v", raw, err)
	}
	if raw, err := os.ReadFile(source); err != nil || string(raw) != "later" {
		t.Fatalf("remote file = %q, %v", raw, err)
	}
	if _, err := client.DownloadFS(t.Context(), "project", "draft.txt", local, true, true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(source); !os.IsNotExist(err) {
		t.Fatalf("unchanged source was not moved: %v", err)
	}
	if raw, err := os.ReadFile(local); err != nil || string(raw) != "later" {
		t.Fatalf("moved file = %q, %v", raw, err)
	}
}

func TestFileListHidesAtomicStages(t *testing.T) {
	_, remote, _, _, client := fixture(t)
	put(t, remote, "visible.txt", "hello")
	put(t, remote, ".lps-stage-"+ID(), "partial")
	var listing FileListing
	if err := client.Call(context.Background(), "GET", "/fs/list?project=project&path=", nil, &listing, ""); err != nil {
		t.Fatal(err)
	}
	if len(listing.Entries) != 1 || listing.Entries[0].Name != "visible.txt" {
		t.Fatalf("internal stage leaked into listing: %+v", listing.Entries)
	}
}

func TestFileUploadRejectsInternalTarget(t *testing.T) {
	_, _, _, service, client := fixture(t)
	service.Mu.Lock()
	project := service.Config.Projects["project"]
	project.FileWrite = true
	service.Config.Projects["project"] = project
	service.Mu.Unlock()
	local := filepath.Join(t.TempDir(), "source.txt")
	if err := os.WriteFile(local, []byte("payload"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := client.UploadFS(context.Background(), "project", ".lps-stage-"+ID(), local, false); err == nil || !strings.Contains(err.Error(), "内部文件") {
		t.Fatalf("internal upload target was accepted: %v", err)
	}
}

func TestCopyTreeSkipsInternalFiles(t *testing.T) {
	srcDir := t.TempDir()
	dstDir := t.TempDir()
	put(t, srcDir, "source/a.txt", "a")
	put(t, srcDir, "source/sub/b.txt", "b")
	put(t, srcDir, "source/.lps-stage-"+ID(), "partial")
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
	if err := CopyWorkspaceTree(t.Context(), srcRoot, dstRoot, "source", "copy", false); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"copy/a.txt": "a", "copy/sub/b.txt": "b"} {
		raw, err := os.ReadFile(filepath.Join(dstDir, filepath.FromSlash(name)))
		if err != nil || string(raw) != want {
			t.Fatalf("%s = %q, %v", name, raw, err)
		}
	}
	entries, err := os.ReadDir(filepath.Join(dstDir, "copy"))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".lps-") {
			t.Fatalf("internal file copied: %s", entry.Name())
		}
	}
}

func TestFileTextLimit(t *testing.T) {
	_, remote, _, _, client := fixture(t)
	large := make([]byte, maxTextFile+1)
	put(t, remote, "large.txt", string(large))
	var text TextFile
	if err := client.Call(context.Background(), "GET", "/fs/read-text?project=project&path=large.txt", nil, &text, ""); err == nil || !strings.Contains(err.Error(), "2 MiB") {
		t.Fatalf("oversized text was accepted: %v", err)
	}
}

func TestFileEditorRejectsStaleHash(t *testing.T) {
	_, remote, _, service, client := fixture(t)
	put(t, remote, "edit.txt", "old")
	service.Mu.Lock()
	project := service.Config.Projects["project"]
	project.FileWrite = true
	service.Config.Projects["project"] = project
	service.Mu.Unlock()
	file, err := client.ReadFS(context.Background(), "project", "edit.txt")
	if err != nil {
		t.Fatal(err)
	}
	if err := client.WriteFS(context.Background(), "project", "edit.txt", "new", "bad-hash"); err == nil || !strings.Contains(err.Error(), "修改") {
		t.Fatalf("stale hash was accepted: %v", err)
	}
	if err := client.WriteFS(context.Background(), "project", "edit.txt", "new", ""); err == nil {
		t.Fatal("save without a read revision was accepted")
	}
	if err := client.WriteFS(context.Background(), "project", "edit.txt", "new", file.Hash); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(remote, "edit.txt"))
	if err != nil || string(raw) != "new" {
		t.Fatalf("editor save mismatch: %q %v", raw, err)
	}
	put(t, remote, "encoded.txt", string([]byte{0xd6, 0xd0}))
	if _, err := client.ReadFS(context.Background(), "project", "encoded.txt"); err == nil || !strings.Contains(err.Error(), "UTF-8") {
		t.Fatalf("non-UTF-8 text entered the editor: %v", err)
	}
}

func TestFileTransferRejectsNestedProjectRoot(t *testing.T) {
	_, remote, _, service, client := fixture(t)
	inside := filepath.Join(remote, "inside")
	if err := os.MkdirAll(inside, 0700); err != nil {
		t.Fatal(err)
	}
	service.Mu.Lock()
	service.Config.Projects["other"] = Project{Name: "Other", Path: inside, FileWrite: true}
	project := service.Config.Projects["project"]
	project.FileWrite = true
	service.Config.Projects["project"] = project
	service.Mu.Unlock()
	var reply map[string]any
	err := client.Call(context.Background(), "POST", "/fs/transfer", map[string]any{
		"source_project": "project", "source_path": "inside", "target_project": "other", "target_path": "copy", "move": false,
	}, &reply, "")
	if err == nil || !strings.Contains(err.Error(), "源项目") {
		t.Fatalf("nested target project was accepted: %v", err)
	}
}

func TestMovingProjectFolderKeepsSkippedSource(t *testing.T) {
	_, from, _, service, client := fixture(t)
	to := t.TempDir()
	sourceRelative := "nested-project/.lps-conflicts/run/paper.tex"
	put(t, from, sourceRelative, "a retained version")
	put(t, from, "nested-project/paper.tex", "the current version")
	service.Mu.Lock()
	service.Config.Projects["target"] = Project{Name: "Target", Path: to, FileWrite: true}
	service.Mu.Unlock()
	if err := client.TransferFS(t.Context(), "project", "nested-project", "target", "moved-project", true); err == nil {
		t.Fatal("move accepted a directory containing skipped conflict copies")
	}
	raw, err := os.ReadFile(filepath.Join(from, filepath.FromSlash(sourceRelative)))
	if err != nil || string(raw) != "a retained version" {
		t.Fatalf("source conflict copy = %q, %v", raw, err)
	}
	if _, err := os.Stat(filepath.Join(to, "moved-project")); !os.IsNotExist(err) {
		t.Fatalf("incomplete destination was published: %v", err)
	}
}

func TestFileListingCanReadBeyondFirstPage(t *testing.T) {
	_, root, _, _, client := fixture(t)
	put(t, root, ".lps-conflicts/Paper/old.tex", "")
	for i := 0; i < 2003; i++ {
		put(t, root, fmt.Sprintf("file-%04d", i), "")
	}
	first, err := client.ListFS(t.Context(), "project", "", 0)
	if err != nil || !first.Truncated || first.NextOffset < 2000 || len(first.Entries) != 2000 {
		t.Fatalf("unexpected first page: %v", err)
	}
	second, err := client.ListFS(t.Context(), "project", "", first.NextOffset)
	if err != nil || second.Truncated || second.NextOffset != 0 || len(second.Entries) != 3 {
		t.Fatalf("unexpected second page: %v", err)
	}
	seen := map[string]bool{}
	for _, page := range []*FileListing{first, second} {
		for _, entry := range page.Entries {
			if seen[entry.Path] || InternalPath(entry.Name) {
				t.Fatalf("duplicate or internal listing entry: %s", entry.Path)
			}
			seen[entry.Path] = true
		}
	}
	if first.Skipped+second.Skipped != 1 {
		t.Fatal("did not count the internal directory")
	}
}
