package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRecycleLocalPath(t *testing.T) {
	if os.Getenv("LPS_RECYCLE_TEST") != "1" {
		t.Skip("set LPS_RECYCLE_TEST=1 to exercise the Windows Recycle Bin")
	}
	path := filepath.Join(t.TempDir(), "recycle-me.txt")
	if err := os.WriteFile(path, []byte("temporary"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := recycleLocalPath(path); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("recycled file still exists: %v", err)
	}
}
