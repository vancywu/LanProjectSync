package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"lanprojectsync/internal/engine"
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

func TestSnapshotStoreRejectsOutsideRoot(t *testing.T) {
	a := newTestApp(t)
	staging := filepath.Join(a.data, "staged-snapshots")
	if err := os.MkdirAll(staging, 0700); err != nil {
		t.Fatal(err)
	}
	external := t.TempDir()
	marker := filepath.Join(external, "keep.txt")
	if err := os.WriteFile(marker, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	snapshot := engine.VSSSnapshot{
		ID: "0123456789abcdef0123456789abcdef", Kind: engine.SnapshotKindStaged,
		Project: t.TempDir(), Root: external,
	}
	raw, err := json.Marshal([]engine.VSSSnapshot{snapshot})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(a.snapshotFile, raw, 0600); err != nil {
		t.Fatal(err)
	}
	a.loadSnapshots()
	if len(a.snapshots) != 0 {
		t.Fatalf("outside snapshot was accepted: %+v", a.snapshots)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("outside path was changed during reconciliation: %v", err)
	}
}
