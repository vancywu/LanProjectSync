package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCorruptSnapshotStoreIsQuarantined(t *testing.T) {
	app := newTestApp(t)
	if err := os.WriteFile(app.snapshotFile, []byte("{not json"), 0600); err != nil {
		t.Fatal(err)
	}
	app.loadSnapshots()
	if len(app.snapshots) != 0 {
		t.Fatalf("corrupt store produced snapshots: %+v", app.snapshots)
	}
	matches, err := filepath.Glob(app.snapshotFile + ".corrupt-*")
	if err != nil || len(matches) != 1 {
		t.Fatalf("corrupt store was not preserved: %v %v", matches, err)
	}
	if _, err := os.Stat(app.snapshotFile); !os.IsNotExist(err) {
		t.Fatalf("original corrupt store still exists: %v", err)
	}
}
