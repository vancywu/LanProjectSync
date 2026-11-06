package engine

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDeleteSnapshotConfinesRemovalToStagingRoot(t *testing.T) {
	staging := t.TempDir()
	external := t.TempDir()
	marker := filepath.Join(external, "keep.txt")
	if err := os.WriteFile(marker, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	snapshot := &VSSSnapshot{ID: "0123456789abcdef0123456789abcdef", Kind: SnapshotKindStaged, Root: external}
	if err := DeleteSnapshot(context.Background(), snapshot, staging); err == nil {
		t.Fatal("DeleteSnapshot accepted a path outside the managed staging directory")
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("external directory was touched: %v", err)
	}
}

func TestDeleteSnapshotRemovesValidStagedCopy(t *testing.T) {
	staging := t.TempDir()
	project := t.TempDir()
	put(t, project, "nested/file.txt", "data")
	snapshot, err := StageSourceCopy(context.Background(), project, staging)
	if err != nil {
		t.Fatal(err)
	}
	if err := ValidateStagedSnapshot(snapshot, staging); err != nil {
		t.Fatalf("created snapshot did not validate: %v", err)
	}
	if err := DeleteSnapshot(context.Background(), snapshot, staging); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(snapshot.Root); !os.IsNotExist(err) {
		t.Fatalf("staged copy still exists: %v", err)
	}
}

func TestSourceSnapshotStoreRejectsOutsideRoot(t *testing.T) {
	data := t.TempDir()
	if err := os.MkdirAll(filepath.Join(data, "staged-snapshots"), 0o700); err != nil {
		t.Fatal(err)
	}
	external := t.TempDir()
	marker := filepath.Join(external, "keep.txt")
	if err := os.WriteFile(marker, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	id := "0123456789abcdef0123456789abcdef"
	raw, err := json.Marshal(map[string]*VSSSnapshot{id: {ID: id, Kind: SnapshotKindStaged, Root: external}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(data, "source-snapshots.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	service := &Service{Data: data, Snapshots: map[string]*VSSSnapshot{}}
	service.loadSnapshots()
	if len(service.Snapshots) != 0 {
		t.Fatalf("outside snapshot was accepted: %+v", service.Snapshots)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("outside path was touched: %v", err)
	}
}

func TestStageSourceCopySkipsLinks(t *testing.T) {
	project := t.TempDir()
	outside := t.TempDir()
	put(t, project, "inside.txt", "ok")
	wantTime := time.Date(2024, 3, 4, 5, 6, 8, 0, time.Local)
	if err := os.Chtimes(filepath.Join(project, "inside.txt"), wantTime, wantTime); err != nil {
		t.Fatal(err)
	}
	put(t, outside, "secret.txt", "must not enter snapshot")
	makeDirLink(t, outside, filepath.Join(project, "linked"))

	snapshot, err := StageSourceCopy(context.Background(), project, filepath.Join(t.TempDir(), "staged-snapshots"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(snapshot.Root) })
	if _, err := os.Stat(filepath.Join(snapshot.Root, "linked")); !os.IsNotExist(err) {
		t.Fatalf("snapshot unexpectedly followed a linked directory: %v", err)
	}
	if got, err := os.ReadFile(filepath.Join(snapshot.Root, "inside.txt")); err != nil || string(got) != "ok" {
		t.Fatalf("regular file missing from snapshot: %q, %v", got, err)
	}
	gotInfo, err := os.Stat(filepath.Join(snapshot.Root, "inside.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if !gotInfo.ModTime().Equal(wantTime) {
		t.Fatalf("snapshot changed source modification time: got %v want %v", gotInfo.ModTime(), wantTime)
	}
}

func TestStageSourceCopyHonorsCancellation(t *testing.T) {
	project := t.TempDir()
	put(t, project, "file.txt", "data")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := StageSourceCopy(ctx, project, t.TempDir()); err == nil {
		t.Fatal("StageSourceCopy ignored a cancelled context")
	}
}
