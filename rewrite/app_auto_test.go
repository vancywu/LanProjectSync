package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"lanprojectsync/internal/engine"
)

func TestAutoNextRunPresets(t *testing.T) {
	now := time.Date(2026, 10, 20, 9, 30, 0, 0, time.Local)
	p := engine.AutoSync{Enabled: true, Schedule: "15m", LastRun: float64(now.Add(-20 * time.Minute).Unix())}
	if next := autoNextRun(p, now); next.After(now) {
		t.Fatalf("15m schedule not due: %v", next)
	}
	if !autoDue(p, now) {
		t.Fatal("15m schedule should be due")
	}
	p.LastRun = float64(now.Add(-5 * time.Minute).Unix())
	if autoDue(p, now) {
		t.Fatal("15m schedule ran too early")
	}
	daily := engine.AutoSync{Enabled: true, Schedule: "daily", Time: "10:00"}
	if next := autoNextRun(daily, now); !next.Equal(time.Date(2026, 10, 20, 10, 0, 0, 0, time.Local)) {
		t.Fatalf("daily next = %v", next)
	}
}

func TestConflictCopyAndRestore(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "note.txt"), []byte("local version"), 0600); err != nil {
		t.Fatal(err)
	}
	copyRoot := filepath.Join(root, ".lps-conflicts", "run-1")
	if err := engine.CopyConflictFile(context.Background(), root, copyRoot, "note.txt"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "note.txt"), []byte("remote version"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := engine.RestoreConflictFile(context.Background(), root, copyRoot, "note.txt"); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(root, "note.txt"))
	if err != nil || string(got) != "local version" {
		t.Fatalf("restored content = %q, %v", got, err)
	}
}

func TestConflictDirectoryIsInternal(t *testing.T) {
	if !engine.InternalPath(".lps-conflicts/run/file.txt") {
		t.Fatal("conflict history must be excluded from scans")
	}
}

func TestConflictHistoryPersistence(t *testing.T) {
	a := &App{data: t.TempDir(), conflicts: []ConflictRecord{{ID: "c1", Project: "p1", Path: "a.txt", Run: "run", Copy: ".lps-conflicts/run/a.txt"}}}
	if err := a.saveConflicts(); err != nil {
		t.Fatal(err)
	}
	a.conflicts = nil
	a.loadConflicts()
	if len(a.conflicts) != 1 || a.conflicts[0].Path != "a.txt" {
		t.Fatalf("conflict history round-trip: %+v", a.conflicts)
	}
}
