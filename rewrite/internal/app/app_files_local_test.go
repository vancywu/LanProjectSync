package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"lanprojectsync/internal/engine"
)

func TestFolderTransferRetriesOnlyUnfinishedFiles(t *testing.T) {
	a := newTestApp(t)
	remote := t.TempDir()
	cfg := &engine.Config{
		ID: engine.ID(), Name: "File peer", Code: a.cfg.Code,
		Projects: map[string]engine.Project{"project": {Name: "Files", Path: remote, FileWrite: true}},
	}
	peer, err := engine.NewService(t.TempDir(), cfg, nil, 0, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	if err := a.connect(t.Context(), fmt.Sprintf("127.0.0.1:%d", peer.Port()), false, ""); err != nil {
		t.Fatal(err)
	}
	_, _, maxFile := engine.FileBatchLimits()
	for _, scenario := range []struct {
		name         string
		upload, edit bool
	}{
		{name: "upload", upload: true}, {name: "download"},
		{name: "upload-edited-target", upload: true, edit: true}, {name: "download-edited-target", edit: true},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			local := t.TempDir()
			localFolder, remoteFolder := filepath.Join(local, scenario.name), filepath.Join(remote, scenario.name)
			req := FolderTransfer{Project: "project", Remote: scenario.name, Local: local}
			source, target := remoteFolder, localFolder
			if scenario.upload {
				source, target = localFolder, remoteFolder
				req.Upload, req.Local, req.Remote = true, source, ""
			}
			blocked := filepath.Join(target, "large.bin")
			if err := os.MkdirAll(source, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(blocked, 0700); err != nil {
				t.Fatal(err)
			}
			small := "small file"
			if err := os.WriteFile(filepath.Join(source, "small.txt"), []byte(small), 0600); err != nil {
				t.Fatal(err)
			}
			large, err := os.Create(filepath.Join(source, "large.bin"))
			if err != nil {
				t.Fatal(err)
			}
			if err := large.Truncate(maxFile + 1); err != nil {
				large.Close()
				t.Fatal(err)
			}
			if err := large.Close(); err != nil {
				t.Fatal(err)
			}
			first := a.TransferFolder(req)
			if first.Error == "" || len(first.Completed) != 1 {
				t.Fatalf("expected one committed file before the conflict, got %+v", first)
			}
			if err := os.Remove(blocked); err != nil {
				t.Fatal(err)
			}
			req.Completed = first.Completed
			if scenario.edit {
				name := filepath.Join(target, "small.txt")
				if err := os.WriteFile(name, []byte("other file"), 0600); err != nil {
					t.Fatal(err)
				}
				modified := time.Now().Add(time.Hour)
				if err := os.Chtimes(name, modified, modified); err != nil {
					t.Fatal(err)
				}
				retry := a.TransferFolder(req)
				if !strings.Contains(retry.Error, "文件已存在") {
					t.Fatalf("retry skipped the changed destination: %+v", retry)
				}
				req.Completed, req.Overwrite = retry.Completed, true
			}
			if last := a.TransferFolder(req); last.Error != "" {
				t.Fatal(last.Error)
			}
			if body, err := os.ReadFile(filepath.Join(target, "small.txt")); err != nil || string(body) != small {
				t.Fatalf("small target = %q, %v", body, err)
			}
			if info, err := os.Stat(blocked); err != nil || info.Size() != maxFile+1 {
				t.Fatalf("large target = %v, %v", info, err)
			}
		})
	}
}

func TestActiveFileTaskBlocksMaintenanceAndCanBeCancelled(t *testing.T) {
	a := newTestApp(t)
	ctx, finish, err := a.beginFileTransfer("复制", "project")
	if err != nil {
		t.Fatal(err)
	}
	if a.idle() == nil {
		finish()
		t.Fatal("active file task was treated as idle")
	}
	a.CancelFileTransfer()
	if ctx.Err() != context.Canceled {
		finish()
		t.Fatalf("file task cancellation = %v", ctx.Err())
	}
	finish()
	if err := a.idle(); err != nil {
		t.Fatal(err)
	}
}

func TestLocalListingAndTextEditing(t *testing.T) {
	a := newTestApp(t)
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "dir"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, ".lps-transfer-0123456789abcdef0123456789abcdef"), 0700); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"b.txt": "bravo", "a.txt": "alpha"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := a.LocalFiles(""); err == nil {
		t.Fatal("empty path accepted")
	}
	listing, err := a.LocalFiles(root)
	if err != nil {
		t.Fatal(err)
	}
	if listing.Path != root || len(listing.Entries) != 3 {
		t.Fatalf("listing = %+v", listing)
	}
	if !listing.Entries[0].Dir || listing.Entries[1].Name != "a.txt" || listing.Entries[2].Name != "b.txt" {
		t.Fatalf("entries not sorted with directories first: %+v", listing.Entries)
	}

	file := filepath.Join(root, "a.txt")
	text, err := a.ReadLocalText(file)
	if err != nil {
		t.Fatal(err)
	}
	if text.Content != "alpha" || text.Hash != engine.Digest([]byte("alpha")) || text.Size != 5 {
		t.Fatalf("text = %+v", text)
	}
	if err := a.WriteLocalText(file, "missing revision", ""); err == nil {
		t.Fatal("save without a read revision was accepted")
	}
	if err := a.WriteLocalText(file, "changed", text.Hash); err != nil {
		t.Fatal(err)
	}
	if err := a.WriteLocalText(file, "again", text.Hash); err == nil || !strings.Contains(err.Error(), "已被修改") {
		t.Fatalf("stale hash accepted: %v", err)
	}
	if _, err := a.ReadLocalText(root); err == nil {
		t.Fatal("directory accepted as text file")
	}
	internalFile := filepath.Join(root, ".lps-transfer-0123456789abcdef0123456789abcdef", "x.txt")
	if _, err := a.ReadLocalText(internalFile); err == nil {
		t.Fatal("internal stage file accepted")
	}
	if err := os.WriteFile(filepath.Join(root, "big.txt"), make([]byte, (2<<20)+1), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := a.ReadLocalText(filepath.Join(root, "big.txt")); err == nil {
		t.Fatal("oversized text file accepted")
	}
	encoded := filepath.Join(root, "encoded.txt")
	if err := os.WriteFile(encoded, []byte{0xd6, 0xd0, 0xce, 0xc4}, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := a.ReadLocalText(encoded); err == nil || !strings.Contains(err.Error(), "UTF-8") {
		t.Fatalf("non-UTF-8 text entered the editor: %v", err)
	}
}

func TestLocalMkdirRenameCopyMoveAndDeleteGuards(t *testing.T) {
	a := newTestApp(t)
	root := t.TempDir()
	created, err := a.LocalMkdir(root, "created")
	if err != nil || created != filepath.Join(root, "created") {
		t.Fatalf("mkdir = %q, %v", created, err)
	}
	if _, err := a.LocalMkdir(root, "bad/name"); err == nil {
		t.Fatal("name with separator accepted")
	}
	if _, err := a.LocalMkdir("", "x"); err == nil {
		t.Fatal("empty parent accepted")
	}
	if err := os.WriteFile(filepath.Join(created, "inner.txt"), []byte("inner"), 0600); err != nil {
		t.Fatal(err)
	}

	renamed, err := a.LocalRename(created, "renamed")
	if err != nil || renamed != filepath.Join(root, "renamed") {
		t.Fatalf("rename = %q, %v", renamed, err)
	}
	if _, err := a.LocalRename(renamed, ""); err == nil {
		t.Fatal("empty rename target accepted")
	}

	copied := filepath.Join(root, "copy")
	if err := a.LocalCopy(renamed, copied); err != nil {
		t.Fatal(err)
	}
	if body, err := os.ReadFile(filepath.Join(copied, "inner.txt")); err != nil || string(body) != "inner" {
		t.Fatalf("copied tree body = %q, %v", body, err)
	}
	if err := a.LocalCopy(renamed, copied); err == nil {
		t.Fatal("existing copy target accepted")
	}
	if err := a.LocalCopy(renamed, filepath.Join(renamed, "nested")); err == nil {
		t.Fatal("copy into own subdirectory accepted")
	}
	if err := a.LocalCopy(root, root); err == nil {
		t.Fatal("copy onto itself accepted")
	}

	moved := filepath.Join(root, "moved")
	if err := a.LocalMove(copied, moved); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(moved, "inner.txt")); err != nil {
		t.Fatal("moved tree lost its file")
	}
	if err := a.LocalMove(moved, moved); err == nil {
		t.Fatal("move onto itself accepted")
	}
	existing := filepath.Join(root, "existing.txt")
	if err := os.WriteFile(existing, []byte("exists"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := a.LocalMove(moved, existing); err == nil {
		t.Fatal("move onto an existing target accepted")
	}

	for _, path := range []string{"", "relative/path", filepath.VolumeName(root) + string(os.PathSeparator)} {
		if err := a.LocalDelete(path); err == nil {
			t.Fatalf("delete guard accepted %q", path)
		}
	}
}
