package engine

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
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
	packs, singles := packBatchActions(actions, 8, 2*1024*1024, 64*1024, 4)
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
	packs, singles := packBatchActions(actions, 8, 1024, 256, 0)
	if len(singles) != 1 || singles[0].Path != actions[1].Path {
		t.Fatalf("header-overflow action was not isolated as a single: %+v", singles)
	}
	if len(packs) != 1 || len(packs[0]) != 2 {
		t.Fatalf("small actions were not packed together: %+v", packs)
	}
}

func TestPackBatchActionsBalancesSizes(t *testing.T) {
	actions := make([]Action, 0, 40)
	for i := 0; i < 40; i++ {
		// Deliberately mixed sizes in path order. Sequential packing would put
		// all large files together and leave a tiny tail packet.
		size := int64(32*1024 + (i%8)*48*1024)
		actions = append(actions, Action{
			Path:  fmt.Sprintf("mixed/file-%02d.bin", i),
			Op:    "copy",
			After: &Entry{Kind: "file", Size: size},
		})
	}
	packs, singles := packBatchActions(actions, 16, 1024*1024, 256*1024, 8)
	if len(singles) != 0 {
		t.Fatalf("unexpected singles: %d", len(singles))
	}
	if len(packs) != 8 {
		t.Fatalf("packet count = %d, want 8", len(packs))
	}
	var minBytes, maxBytes int64
	seen := 0
	for i, pack := range packs {
		var bytes int64
		for _, action := range pack {
			bytes += action.After.Size
		}
		if i == 0 || bytes < minBytes {
			minBytes = bytes
		}
		if bytes > maxBytes {
			maxBytes = bytes
		}
		seen += len(pack)
	}
	if seen != len(actions) {
		t.Fatalf("files lost: %d/%d", seen, len(actions))
	}
	// LPT keeps bins close; allow one file of slack for integer placement.
	if maxBytes-minBytes > 64*1024 {
		t.Fatalf("packet sizes are imbalanced: min=%d max=%d", minBytes, maxBytes)
	}
}

func TestPackBatchActionsUsesFullPacketBudget(t *testing.T) {
	actions := make([]Action, 64)
	for i := range actions {
		actions[i] = Action{Path: fmt.Sprintf("bulk/%03d.bin", i), Op: "copy", After: &Entry{Kind: "file", Size: 1 << 20, MTime: 1}}
	}
	packs, singles := packBatchActions(actions, 1024, 3<<20, 1<<20, 32)
	if len(singles) != 0 {
		t.Fatalf("unexpected singles: %d", len(singles))
	}
	if len(packs) != 32 {
		t.Fatalf("packet count = %d, want 32", len(packs))
	}
	for _, pack := range packs {
		if len(pack) != 2 {
			t.Fatalf("packet files = %d, want 2", len(pack))
		}
	}
}

func TestBatchProfileForRequestKeepsLegacyV3Limits(t *testing.T) {
	v3 := httptest.NewRequest("POST", "/jobs/id/batch?v=3", nil)
	profile := batchProfileForRequest(v3)
	if profile.PayloadBytes != 8*Chunk || profile.PacketBytes != 9*Chunk {
		t.Fatalf("v3 receive profile = %d/%d, want old 8/9 MiB limits", profile.PayloadBytes, profile.PacketBytes)
	}
	v2 := httptest.NewRequest("POST", "/jobs/id/batch?v=2", nil)
	if got := batchProfileForRequest(v2); got.PayloadBytes != batchProfileV2.PayloadBytes {
		t.Fatalf("v2 receive payload = %d, want %d", got.PayloadBytes, batchProfileV2.PayloadBytes)
	}
}

func TestBatchProfileConcurrencyMatchesBufferSlots(t *testing.T) {
	for _, profile := range []batchProfile{batchProfileV1, batchProfileV2, batchProfileV3} {
		if got := cap(batchBufferPool(profile.Version).slots); got != profile.BufferSlots {
			t.Fatalf("v%d buffer pool slots = %d, want %d", profile.Version, got, profile.BufferSlots)
		}
	}
	for _, profile := range []batchProfile{batchProfileV2, batchProfileV3} {
		if profile.BufferSlots != maxConcurrentBatchPacks {
			t.Fatalf("v%d buffer slots = %d, want %d", profile.Version, profile.BufferSlots, maxConcurrentBatchPacks)
		}
		if profile.PayloadBytes+int64(profile.HeaderBytes) > profile.PacketBytes {
			t.Fatalf("v%d packet profile does not fit header: payload=%d header=%d packet=%d", profile.Version, profile.PayloadBytes, profile.HeaderBytes, profile.PacketBytes)
		}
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

func TestBatchNameBytesMatchesEncodedJSON(t *testing.T) {
	for _, path := range []string{"plain.txt", `dir/a"b\c.txt`, "dir/控制\n字符.txt", "emoji-😀.bin"} {
		encoded, err := json.Marshal(path)
		if err != nil {
			t.Fatal(err)
		}
		if got, want := batchNameBytes(path), len(encoded)+1; got != want {
			t.Fatalf("batchNameBytes(%q) = %d, want %d", path, got, want)
		}
	}
}

func TestPackBatchActionsUsesEncodedHeaderBudget(t *testing.T) {
	actions := []Action{
		{Path: "abc", Op: "copy", After: &Entry{Kind: "file", Size: 1}},
		{Path: "abcd", Op: "copy", After: &Entry{Kind: "file", Size: 1}},
	}
	// The exact JSON header is 14 bytes: ["abc","abcd"]. The old len(path)+4
	// estimate claimed 15 and incorrectly split these two files into singles.
	packs, singles := packBatchActions(actions, 8, 1024, 14, 1)
	if len(singles) != 0 {
		t.Fatalf("escaped-header budget produced singles: %+v", singles)
	}
	if len(packs) != 1 || len(packs[0]) != 2 {
		t.Fatalf("characters were not packed: %+v", packs)
	}
}

func TestBatchDownloadFallsBackWhenResponseBuffersExhausted(t *testing.T) {
	releases := make([]func(), 0, maxBufferedBatchResponses)
	for i := 0; i < maxBufferedBatchResponses; i++ {
		_, release, ok := batchResponseBuffers.tryAcquire()
		if !ok {
			for _, release := range releases {
				release()
			}
			t.Fatalf("could not reserve response buffer %d", i)
		}
		releases = append(releases, release)
	}
	defer func() {
		for _, release := range releases {
			release()
		}
	}()

	src, dst, _, service, client := fixture(t)
	for i := 0; i < 40; i++ {
		put(t, dst, fmt.Sprintf("docs/file-%02d.txt", i), fmt.Sprintf("remote text payload %02d\n", i))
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
		t.Fatal("streaming fallback batch pull content mismatch")
	}
}

func TestPackBatchActionsIsolatesOnlyEscapedNameThatDoesNotFit(t *testing.T) {
	escaped := strings.Repeat(`"`, 20)
	actions := []Action{
		{Path: escaped, Op: "copy", After: &Entry{Kind: "file", Size: 1}},
		{Path: "a", Op: "copy", After: &Entry{Kind: "file", Size: 1}},
		{Path: "b", Op: "copy", After: &Entry{Kind: "file", Size: 1}},
	}
	// len(escaped)+4 is only 24, but the JSON-encoded path takes 42 bytes.
	// The old estimate put it in the packet, the final exact-header check then
	// rejected the whole packet, and every file became a single. The escaped
	// path must be isolated without sacrificing the two normal files.
	packs, singles := packBatchActions(actions, 8, 1024, 30, 1)
	if len(singles) != 1 || singles[0].Path != escaped {
		t.Fatalf("escaped path was not isolated: %+v", singles)
	}
	if len(packs) != 1 || len(packs[0]) != 2 {
		t.Fatalf("normal files were not kept together: %+v", packs)
	}
	header, err := json.Marshal([]string{"a", "b"})
	if err != nil || len(header) > 30 {
		t.Fatalf("test packet header is invalid: %d %v", len(header), err)
	}
}
