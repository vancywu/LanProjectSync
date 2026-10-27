package engine

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestOpenOperationIndexAcceptsUnterminatedTail(t *testing.T) {
	path := filepath.Join(t.TempDir(), "operations.jsonl")
	if err := os.WriteFile(path, []byte("{\"action\":0}\n{\"action\":1}"), 0600); err != nil {
		t.Fatal(err)
	}
	plan := Plan{Actions: []Action{{Path: "a"}, {Path: "b"}}}
	index, err := openOperationIndex(path, plan, nil, 3, "")
	if err != nil {
		t.Fatal(err)
	}
	defer index.Close()
	if index.Len() != 2 {
		t.Fatalf("len=%d, want 2", index.Len())
	}
	if intent, err := index.At(1); err != nil || intent.Action != 1 {
		t.Fatalf("tail intent=%+v err=%v", intent, err)
	}
}

func TestOpenOperationIndexRepairsTornTail(t *testing.T) {
	path := filepath.Join(t.TempDir(), "operations.jsonl")
	first := []byte("{\"action\":0}\n")
	if err := os.WriteFile(path, append(first, []byte("{\"act")...), 0600); err != nil {
		t.Fatal(err)
	}
	plan := Plan{Actions: []Action{{Path: "a"}, {Path: "b"}}}
	index, err := openOperationIndex(path, plan, nil, 3, "")
	if err != nil {
		t.Fatal(err)
	}
	defer index.Close()
	if index.Len() != 1 {
		t.Fatalf("len=%d, want 1", index.Len())
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() != int64(len(first)) {
		t.Fatalf("size=%d, want %d", info.Size(), len(first))
	}
	var intent Intent
	if err := json.Unmarshal([]byte("{\"action\":0}"), &intent); err != nil || intent.Action != 0 {
		t.Fatalf("invalid fixture: %v", err)
	}
}
