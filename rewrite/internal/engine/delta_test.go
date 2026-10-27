package engine

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

func deltaTestFile(t *testing.T, dir, name string, content []byte) (string, *os.File) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, content, 0600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	return path, f
}

func TestCDCChunkerDeterministicAndBounded(t *testing.T) {
	content := bytes.Repeat([]byte("alpha beta gamma delta\n"), 100_000)
	var chunks [][]byte
	chunker := newDeltaChunker(bytes.NewReader(content))
	for {
		chunk, err := chunker.next(context.Background())
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if len(chunk) < deltaMinChunk && len(chunk) != len(content) {
			t.Fatalf("short non-final chunk: %d", len(chunk))
		}
		if len(chunk) > deltaMaxChunk {
			t.Fatalf("oversized chunk: %d", len(chunk))
		}
		chunks = append(chunks, append([]byte(nil), chunk...))
	}
	var rebuilt []byte
	for _, chunk := range chunks {
		rebuilt = append(rebuilt, chunk...)
	}
	if !bytes.Equal(rebuilt, content) {
		t.Fatal("chunker did not preserve content")
	}
}

func TestDeltaPatchRoundTripWithInsertion(t *testing.T) {
	dir := t.TempDir()
	base := bytes.Repeat([]byte("0123456789abcdef\n"), 80_000)
	_, baseFile := deltaTestFile(t, dir, "base.txt", base)
	if _, err := baseFile.Seek(0, 0); err != nil {
		t.Fatal(err)
	}
	info, err := baseFile.Stat()
	if err != nil {
		t.Fatal(err)
	}
	signature, err := computeDeltaSignature(context.Background(), baseFile, info.Size(), info.ModTime().UnixNano())
	if err != nil {
		t.Fatal(err)
	}
	if len(signature.Chunks) < 2 {
		t.Fatalf("expected several chunks, got %d", len(signature.Chunks))
	}

	updated := append([]byte(nil), base[:200_000]...)
	updated = append(updated, []byte("INSERTED TEXT THAT SHIFTS THE REST OF THE FILE\n")...)
	updated = append(updated, base[200_000:]...)
	var patch bytes.Buffer
	wantSHA := sha256.Sum256(updated)
	sourceSHA, err := writeDeltaPatch(context.Background(), bytes.NewReader(updated), int64(len(updated)), signature, &patch)
	if err != nil {
		t.Fatal(err)
	}
	if sourceSHA != hex.EncodeToString(wantSHA[:]) {
		t.Fatalf("source digest = %s, want %s", sourceSHA, hex.EncodeToString(wantSHA[:]))
	}
	if patch.Len() >= len(updated) {
		t.Fatalf("patch is not smaller than source: %d >= %d", patch.Len(), len(updated))
	}

	if _, err := baseFile.Seek(0, 0); err != nil {
		t.Fatal(err)
	}
	var rebuilt bytes.Buffer
	actual, err := applyDeltaPatch(context.Background(), bytes.NewReader(patch.Bytes()), baseFile, &rebuilt, signature.Size, signature.MTime, signature.Identity, int64(len(updated)))
	if err != nil {
		t.Fatal(err)
	}
	if actual != sourceSHA || !bytes.Equal(rebuilt.Bytes(), updated) {
		t.Fatalf("delta output mismatch: actual=%s want=%s bytes=%d", actual, sourceSHA, rebuilt.Len())
	}
}

func TestDeltaPatchRejectsCorruptBase(t *testing.T) {
	dir := t.TempDir()
	base := bytes.Repeat([]byte("base data\n"), 50_000)
	_, baseFile := deltaTestFile(t, dir, "base.txt", base)
	info, _ := baseFile.Stat()
	sig, err := computeDeltaSignature(context.Background(), baseFile, info.Size(), info.ModTime().UnixNano())
	if err != nil {
		t.Fatal(err)
	}
	source := append([]byte(nil), base...)
	source = append(source, []byte("tail")...)
	var patch bytes.Buffer
	if _, err := writeDeltaPatch(context.Background(), bytes.NewReader(source), int64(len(source)), sig, &patch); err != nil {
		t.Fatal(err)
	}
	if _, err := baseFile.Seek(0, 0); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if _, err := applyDeltaPatch(context.Background(), bytes.NewReader(patch.Bytes()), baseFile, &out, sig.Size, sig.MTime+1, sig.Identity, int64(len(source))); err == nil {
		t.Fatal("changed base timestamp accepted")
	}
}

func TestSingleTextCompressionEndToEnd(t *testing.T) {
	if testing.Short() {
		t.Skip("端到端单文件压缩：完整档运行")
	}
	source, target, data, service, client := fixture(t)
	content := bytes.Repeat([]byte("single text compression line\n"), 400_000)
	if err := os.WriteFile(filepath.Join(source, "large.txt"), content, 0600); err != nil {
		t.Fatal(err)
	}
	p, err := BuildPlan(manifest(t, source), manifest(t, target), []string{""}, false)
	if err != nil {
		t.Fatal(err)
	}
	var response struct {
		ID string `json:"id"`
	}
	if err := client.Call(context.Background(), http.MethodPost, "/jobs", Request{Project: "project", Direction: "push", Plan: p, Requester: "Sender", RequestID: ID()}, &response, ""); err != nil {
		t.Fatal(err)
	}
	if err := service.Approve(response.ID, ""); err != nil {
		t.Fatal(err)
	}
	status, err := service.Status(response.ID)
	if err != nil {
		t.Fatal(err)
	}
	grant, _ := status["grant"].(string)
	if grant == "" {
		t.Fatalf("missing grant: %+v", status)
	}
	if _, err := Transfer(context.Background(), client, response.ID, source, data, p, "push", grant, nil, 16, nil, nil); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(target, "large.txt"))
	if err != nil || !bytes.Equal(got, content) {
		t.Fatalf("compressed text mismatch: %v", err)
	}
	service.Mu.Lock()
	compressed := service.Jobs[response.ID] != nil && service.Jobs[response.ID].Compressed
	service.Mu.Unlock()
	if !compressed {
		t.Fatal("single text file did not use gzip compression")
	}
}

func TestBatchTextPackedEndToEnd(t *testing.T) {
	if testing.Short() {
		t.Skip("端到端批量打包增量：完整档运行")
	}
	source, target, data, service, client := fixture(t)
	if !client.Info.Capabilities["text_gzip"] {
		t.Fatal("text_gzip capability missing")
	}
	for i := 0; i < 12; i++ {
		name := fmt.Sprintf("docs/file%02d.txt", i)
		put(t, source, name, string(bytes.Repeat([]byte("text compression line\n"), 300)))
	}
	p, err := BuildPlan(manifest(t, source), manifest(t, target), []string{""}, false)
	if err != nil {
		t.Fatal(err)
	}
	var response struct {
		ID string `json:"id"`
	}
	if err := client.Call(context.Background(), http.MethodPost, "/jobs", Request{Project: "project", Direction: "push", Plan: p, Requester: "Sender", RequestID: ID()}, &response, ""); err != nil {
		t.Fatal(err)
	}
	if err := service.Approve(response.ID, ""); err != nil {
		t.Fatal(err)
	}
	status, err := service.Status(response.ID)
	if err != nil {
		t.Fatal(err)
	}
	grant, _ := status["grant"].(string)
	if grant == "" {
		t.Fatalf("missing grant: %+v", status)
	}
	if _, err := Transfer(context.Background(), client, response.ID, source, data, p, "push", grant, nil, 16, nil, nil); err != nil {
		t.Fatal(err)
	}
	service.Mu.Lock()
	batches := service.Jobs[response.ID] != nil && service.Jobs[response.ID].Batches > 0
	service.Mu.Unlock()
	if !batches {
		t.Fatal("small text files did not use packed transfer")
	}
	for i := 0; i < 12; i++ {
		name := fmt.Sprintf("docs/file%02d.txt", i)
		want, err := os.ReadFile(filepath.Join(source, filepath.FromSlash(name)))
		if err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(filepath.Join(target, filepath.FromSlash(name)))
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("batch text file %s mismatch: %v", name, err)
		}
	}
}

func TestDeltaTransferEndToEnd(t *testing.T) {
	source, target, data, service, client := fixture(t)
	base := bytes.Repeat([]byte("0123456789abcdef0123456789abcdef\n"), 300_000)
	if err := os.WriteFile(filepath.Join(source, "huge.txt"), base, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "huge.txt"), base, 0600); err != nil {
		t.Fatal(err)
	}
	updated := append([]byte(nil), base[:4_000_000]...)
	updated = append(updated, []byte("inserted line that shifts the tail\n")...)
	updated = append(updated, base[4_000_000:]...)
	if err := os.WriteFile(filepath.Join(source, "huge.txt"), updated, 0600); err != nil {
		t.Fatal(err)
	}
	p, err := BuildPlan(manifest(t, source), manifest(t, target), []string{""}, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Actions) != 1 || p.Actions[0].Before == nil || p.Actions[0].After == nil {
		t.Fatalf("expected one changed file, got %+v", p.Actions)
	}
	var response struct {
		ID string `json:"id"`
	}
	if err := client.Call(context.Background(), http.MethodPost, "/jobs", Request{Project: "project", Direction: "push", Plan: p, Requester: "Sender", RequestID: ID()}, &response, ""); err != nil {
		t.Fatal(err)
	}
	if err := service.Approve(response.ID, ""); err != nil {
		t.Fatal(err)
	}
	status, err := service.Status(response.ID)
	if err != nil {
		t.Fatal(err)
	}
	grant, _ := status["grant"].(string)
	if grant == "" {
		t.Fatalf("missing grant: %+v", status)
	}
	if _, err := Transfer(context.Background(), client, response.ID, source, data, p, "push", grant, nil, 16, nil, nil); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(target, "huge.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, updated) {
		t.Fatalf("delta transfer produced %d bytes, want %d", len(got), len(updated))
	}
	service.Mu.Lock()
	usedDelta := service.Jobs[response.ID] != nil && service.Jobs[response.ID].Delta
	service.Mu.Unlock()
	if !usedDelta {
		t.Fatal("large changed file did not use the CDC delta path")
	}
}

func TestPullDeltaTransferEndToEnd(t *testing.T) {
	if testing.Short() {
		t.Skip("端到端拉取增量补丁：完整档运行")
	}
	local, remote, _, service, client := fixture(t)
	base := bytes.Repeat([]byte("0123456789abcdef0123456789abcdef\n"), 300_000)
	if err := os.WriteFile(filepath.Join(local, "huge.txt"), base, 0600); err != nil {
		t.Fatal(err)
	}
	updated := append([]byte(nil), base[:4_000_000]...)
	updated = append(updated, []byte("pull-side inserted line that shifts the tail\n")...)
	updated = append(updated, base[4_000_000:]...)
	if err := os.WriteFile(filepath.Join(remote, "huge.txt"), updated, 0600); err != nil {
		t.Fatal(err)
	}
	p := plan(t, remote, local, []string{"huge.txt"}, false)
	if len(p.Actions) != 1 || p.Actions[0].Before == nil || p.Actions[0].After == nil {
		t.Fatalf("expected one changed pull file, got %+v", p.Actions)
	}
	var response struct {
		ID string `json:"id"`
	}
	if err := client.Call(context.Background(), http.MethodPost, "/jobs", Request{Project: "project", Direction: "pull", Plan: p, Requester: "Receiver", RequestID: ID()}, &response, ""); err != nil {
		t.Fatal(err)
	}
	if err := service.Approve(response.ID, ""); err != nil {
		t.Fatal(err)
	}
	status, err := service.Status(response.ID)
	if err != nil {
		t.Fatal(err)
	}
	grant := status["grant"].(string)
	if _, err := Transfer(context.Background(), client, response.ID, local, t.TempDir(), p, "pull", grant, nil, 16, nil, nil); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(local, "huge.txt"))
	if err != nil || !bytes.Equal(got, updated) {
		t.Fatalf("pull delta produced %d bytes, want %d: %v", len(got), len(updated), err)
	}
	service.Mu.Lock()
	usedDelta := service.Jobs[response.ID] != nil && service.Jobs[response.ID].Delta
	service.Mu.Unlock()
	if !usedDelta {
		t.Fatal("large changed pull file did not use the CDC delta path")
	}
}

func BenchmarkDeltaPatchBuild(b *testing.B) {
	dir := b.TempDir()
	base := bytes.Repeat([]byte("0123456789abcdef0123456789abcdef\n"), 1_000_000)
	path := filepath.Join(dir, "base.txt")
	if err := os.WriteFile(path, base, 0600); err != nil {
		b.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		b.Fatal(err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		b.Fatal(err)
	}
	signature, err := computeDeltaSignature(context.Background(), f, info.Size(), info.ModTime().UnixNano())
	if err != nil {
		b.Fatal(err)
	}
	updated := append([]byte(nil), base[:8_000_000]...)
	updated = append(updated, []byte("small edit\n")...)
	updated = append(updated, base[8_000_000:]...)
	b.ReportAllocs()
	b.SetBytes(int64(len(updated)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := writeDeltaPatch(context.Background(), bytes.NewReader(updated), int64(len(updated)), signature, io.Discard); err != nil {
			b.Fatal(err)
		}
	}
}
