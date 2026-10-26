package engine

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAtomicFileCommitsContentWithoutLeavingStages(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "target.txt")
	if err := os.WriteFile(target, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	result, err := WriteBytesAtomic(context.Background(), root, "target.txt", []byte("new content"), AtomicOptions{
		Overwrite:   true,
		PreserveACL: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Size != int64(len("new content")) || result.SHA != Digest([]byte("new content")) {
		t.Fatalf("unexpected result: %+v", result)
	}
	raw, err := os.ReadFile(target)
	if err != nil || string(raw) != "new content" {
		t.Fatalf("content = %q, err = %v", raw, err)
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".lps-") {
			t.Fatalf("left stage file behind: %s", entry.Name())
		}
	}
}

func TestAtomicFileDigestMismatchKeepsOriginal(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "target.txt")
	if err := os.WriteFile(target, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	_, err := WriteBytesAtomic(context.Background(), root, "target.txt", []byte("new"), AtomicOptions{
		Overwrite:    true,
		PreserveACL:  true,
		ExpectedHash: Digest([]byte("different")),
	})
	if !errors.Is(err, ErrDigestMismatch) {
		t.Fatalf("err = %v, want digest mismatch", err)
	}
	raw, readErr := os.ReadFile(target)
	if readErr != nil || string(raw) != "old" {
		t.Fatalf("original content changed: %q, %v", raw, readErr)
	}
}

func TestAtomicFileReplaceHashProtectsEditor(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "edit.txt")
	if err := os.WriteFile(target, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	_, err := WriteBytesAtomic(context.Background(), root, "edit.txt", []byte("new"), AtomicOptions{
		Overwrite:   true,
		PreserveACL: true,
		ReplaceHash: Digest([]byte("stale")),
	})
	if !errors.Is(err, ErrFileChanged) {
		t.Fatalf("err = %v, want file changed", err)
	}
	raw, _ := os.ReadFile(target)
	if string(raw) != "old" {
		t.Fatalf("stale write changed content: %q", raw)
	}
	if _, err := WriteBytesAtomic(context.Background(), root, "edit.txt", []byte("new"), AtomicOptions{
		Overwrite:   true,
		PreserveACL: true,
		ReplaceHash: Digest([]byte("old")),
	}); err != nil {
		t.Fatal(err)
	}
	raw, _ = os.ReadFile(target)
	if string(raw) != "new" {
		t.Fatalf("fresh write content = %q", raw)
	}
}

func TestAtomicFileRefusesOverwriteWhenDisabled(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "target.txt")
	if err := os.WriteFile(target, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	_, err := WriteBytesAtomic(context.Background(), root, "target.txt", []byte("new"), AtomicOptions{
		PreserveACL: true,
	})
	if !errors.Is(err, ErrFileExists) {
		t.Fatalf("err = %v, want file exists", err)
	}
	raw, _ := os.ReadFile(target)
	if string(raw) != "old" {
		t.Fatalf("content changed: %q", raw)
	}
}

func TestAtomicFileVerifyFailureKeepsOriginal(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "target.txt")
	if err := os.WriteFile(target, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	_, err := WriteBytesAtomic(context.Background(), root, "target.txt", []byte("new"), AtomicOptions{
		Overwrite:   true,
		PreserveACL: true,
		Verify: func(string) error {
			return errors.New("proof mismatch")
		},
	})
	if err == nil || !strings.Contains(err.Error(), "proof mismatch") {
		t.Fatalf("err = %v, want verify failure", err)
	}
	raw, _ := os.ReadFile(target)
	if string(raw) != "old" {
		t.Fatalf("verify failure changed target: %q", raw)
	}
}

func TestAtomicFileDeepPath(t *testing.T) {
	root := t.TempDir()
	parts := make([]string, 0, 24)
	for i := 0; i < 24; i++ {
		parts = append(parts, "segment10"+string(rune('a'+i%26)))
	}
	dir := filepath.Join(root, filepath.Join(parts...))
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	rel, err := filepath.Rel(root, filepath.Join(dir, "deep.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := WriteBytesAtomic(context.Background(), root, filepath.ToSlash(rel), []byte("deep"), AtomicOptions{
		PreserveACL: true,
	}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "deep.txt"))
	if err != nil || string(raw) != "deep" {
		t.Fatalf("content = %q, err = %v", raw, err)
	}
}

func TestAtomicFileMaxBytes(t *testing.T) {
	root := t.TempDir()
	_, err := WriteFileAtomic(context.Background(), root, "big.bin", bytes.NewReader(bytes.Repeat([]byte("x"), 32)), AtomicOptions{
		PreserveACL: true,
		MaxBytes:    16,
	})
	if !errors.Is(err, ErrFileTooLarge) {
		t.Fatalf("err = %v, want too large", err)
	}
	if _, statErr := os.Stat(filepath.Join(root, "big.bin")); !os.IsNotExist(statErr) {
		t.Fatalf("oversized target was created: %v", statErr)
	}
}

func TestInternalPathCoversAtomicStages(t *testing.T) {
	for _, name := range []string{
		".lps-stage-" + ID(),
		"sub/.lps-old-" + ID(),
		"sub/.lps-edit-" + ID(),
		".lps-upload-" + ID(),
		".lps-download-" + ID(),
		".lps-partial-" + ID(),
		".lps-transfer-" + ID(),
		".lps-rollback-" + ID(),
		".lps-conflicts",
		"sub/legacy.txt.lps-old",
		"sub/.lps-transfer-" + ID(),
	} {
		if !InternalPath(name) {
			t.Errorf("InternalPath(%q) = false", name)
		}
	}
	for _, name := range []string{"normal.txt", "sub/normal.txt", ".lps-old-"} {
		if InternalPath(name) {
			t.Errorf("InternalPath(%q) = true", name)
		}
	}
}
