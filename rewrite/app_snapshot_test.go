package main

import (
	"testing"
	"time"

	"lanprojectsync/internal/engine"
)

func TestStaleSnapshotsSkipsResumeReferences(t *testing.T) {
	now := time.Now()
	old := engine.VSSSnapshot{ID: "old", Project: "p", Created: float64(now.Add(-8 * 24 * time.Hour).Unix())}
	referenced := engine.VSSSnapshot{ID: "referenced", Project: "p", Created: float64(now.Add(-9 * 24 * time.Hour).Unix())}
	fresh := engine.VSSSnapshot{ID: "fresh", Project: "p", Created: float64(now.Add(-time.Hour).Unix())}
	app := &App{
		snapshots: []engine.VSSSnapshot{old, referenced, fresh},
		resumes:   []TransferResume{{Snapshot: &referenced}},
	}
	stale := app.staleSnapshots(now, 7*24*time.Hour)
	if len(stale) != 1 || stale[0].ID != "old" {
		t.Fatalf("unexpected stale snapshots: %+v", stale)
	}
}
