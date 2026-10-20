package engine

import (
	"fmt"
	"testing"
)

func TestPackBatchActionsRespectsBounds(t *testing.T) {
	actions := make([]Action, 0, 20)
	for i := 0; i < 20; i++ {
		size := int64(300 * 1024)
		actions = append(actions, Action{
			Path:  fmt.Sprintf("dir/file-%02d.txt", i),
			Op:    "copy",
			After: &Entry{Kind: "file", Size: size},
		})
	}
	packs, singles := packBatchActions(actions, 8, 2*1024*1024, 64*1024)
	if len(singles) != 0 {
		t.Fatalf("unexpected singles: %+v", singles)
	}
	if len(packs) < 4 {
		t.Fatalf("packet count too small: %d", len(packs))
	}
	seen := 0
	for _, pack := range packs {
		if len(pack) > 8 {
			t.Fatalf("packet has too many files: %d", len(pack))
		}
		var bytes int64
		for _, action := range pack {
			bytes += action.After.Size
		}
		if bytes > 2*1024*1024 {
			t.Fatalf("packet is too large: %d", bytes)
		}
		seen += len(pack)
	}
	if seen != len(actions) {
		t.Fatalf("files lost during packing: got %d want %d", seen, len(actions))
	}
}

func TestPackBatchActionsSingleAndHeaderOverflow(t *testing.T) {
	longPath := make([]byte, 600)
	for i := range longPath {
		longPath[i] = 'a'
	}
	actions := []Action{
		{Path: "one.txt", Op: "copy", After: &Entry{Kind: "file", Size: 10}},
		{Path: string(longPath) + "/two.txt", Op: "copy", After: &Entry{Kind: "file", Size: 10}},
		{Path: "three.txt", Op: "copy", After: &Entry{Kind: "file", Size: 10}},
	}
	packs, singles := packBatchActions(actions, 8, 1024, 256)
	if len(packs) != 0 {
		t.Fatalf("header limit was ignored: %+v", packs)
	}
	if len(singles) != len(actions) {
		t.Fatalf("single actions were lost: %+v", singles)
	}
}

func TestBatchDownloadEndToEnd(t *testing.T) {
	src, dst, _, service, client := fixture(t)
	for i := 0; i < 40; i++ {
		put(t, dst, fmt.Sprintf("docs/file-%02d.txt", i), fmt.Sprintf("remote text payload %02d\n", i))
	}
	for i := 0; i < 2; i++ {
		put(t, dst, fmt.Sprintf("docs/blob-%02d.bin", i), string([]byte{0, 1, 2, 3, byte(i), 0xff}))
	}
	p, err := BuildPlan(manifest(t, dst), manifest(t, src), []string{""}, false)
	if err != nil {
		t.Fatal(err)
	}
	id, err := service.Request(Request{Direction: "pull", Kind: "project", Project: "project", Plan: p})
	if err != nil {
		t.Fatal(err)
	}
	if err = service.Approve(id, ""); err != nil {
		t.Fatal(err)
	}
	state, _ := service.Status(id)
	if _, err = TransferControlled(t.Context(), client, id, src, t.TempDir(), p, "pull", state["grant"].(string), nil, 16, nil, NewTransferControl(), nil, TransferOptions{BackupEnabled: false}); err != nil {
		t.Fatal(err)
	}
	if !Equivalent(manifest(t, dst), manifest(t, src)) {
		t.Fatal("batch pull content mismatch")
	}
	service.Mu.Lock()
	batches := service.Jobs[id] != nil && service.Jobs[id].Batches > 0
	service.Mu.Unlock()
	if !batches {
		t.Fatal("pull did not use packed transfer")
	}
}
