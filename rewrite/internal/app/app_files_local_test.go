package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"lanprojectsync/internal/engine"
)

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
