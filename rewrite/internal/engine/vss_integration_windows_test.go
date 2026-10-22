package engine

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Run this on an elevated Windows lab machine before a release:
//
//	$env:LPS_VSS_INTEGRATION='1'
//	go test ./internal/engine -run TestVSSSnapshotIntegration -v
func TestVSSSnapshotIntegration(t *testing.T) {
	if os.Getenv("LPS_VSS_INTEGRATION") != "1" {
		t.Skip("set LPS_VSS_INTEGRATION=1 on an elevated machine")
	}
	if !VSSElevated() {
		t.Skip("requires an elevated process")
	}
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "snapshot.txt"), []byte("snapshot"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	snapshot, err := CreateVSSSnapshotContext(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = DeleteVSSSnapshot(snapshot.ID) }()
	raw, err := os.ReadFile(filepath.Join(snapshot.Root, "snapshot.txt"))
	if err != nil || string(raw) != "snapshot" {
		t.Fatalf("snapshot read failed: %v %q", err, raw)
	}
	if err := DeleteVSSSnapshot(snapshot.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(snapshot.Root); !os.IsNotExist(err) {
		t.Fatalf("snapshot root still exists after delete: %v", err)
	}
}

func TestVSSConcurrentCreateSerialized(t *testing.T) {
	if os.Getenv("LPS_VSS_INTEGRATION") != "1" {
		t.Skip("set LPS_VSS_INTEGRATION=1 on an elevated machine")
	}
	if !VSSElevated() {
		t.Skip("requires an elevated process")
	}
	rootA := t.TempDir()
	rootB := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	type creation struct {
		snapshot *VSSSnapshot
		err      error
	}
	results := make(chan creation, 2)
	create := func(root string) {
		snapshot, err := CreateVSSSnapshotContext(ctx, root)
		results <- creation{snapshot, err}
	}
	go create(rootA)
	go create(rootB)
	var snapshots []*VSSSnapshot
	for i := 0; i < 2; i++ {
		created := <-results
		if created.err != nil {
			t.Fatal(created.err)
		}
		snapshots = append(snapshots, created.snapshot)
	}
	for _, snapshot := range snapshots {
		if err := DeleteVSSSnapshot(snapshot.ID); err != nil {
			t.Error(err)
		}
	}
}
