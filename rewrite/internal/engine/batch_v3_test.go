package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestBatchRequestVersionDefaultsToV2(t *testing.T) {
	for _, tc := range []struct {
		query string
		want  int
	}{
		{"", batchVersionV2},
		{"?v=1", batchVersionLegacy},
		{"?v=2", batchVersionV2},
		{"?v=3", batchVersionV3},
	} {
		request := httptest.NewRequest("PUT", "/jobs/id/batch"+tc.query, nil)
		if got := batchVersionFromRequest(request); got != tc.want {
			t.Fatalf("%q: got %d, want %d", tc.query, got, tc.want)
		}
	}
}

func TestBatchV3LargePackets(t *testing.T) {
	src, dst, data, service, client := fixture(t)
	payload := strings.Repeat("0123456789abcdef", 96*1024)
	for i := 0; i < 4; i++ {
		put(t, src, fmt.Sprintf("large/f%d.bin", i), payload)
	}
	p, err := BuildPlan(manifest(t, src), Manifest{}, []string{""}, false)
	if err != nil {
		t.Fatal(err)
	}
	var response struct {
		ID string `json:"id"`
	}
	if err := client.Call(context.Background(), "POST", "/jobs", Request{Kind: "project", Project: "project", Direction: "push", Plan: p}, &response, ""); err != nil {
		t.Fatal(err)
	}
	if err := service.Approve(response.ID, ""); err != nil {
		t.Fatal(err)
	}
	status, _ := service.Status(response.ID)
	if _, err := Transfer(context.Background(), client, response.ID, src, data, p, "push", status["grant"].(string), nil, 16, nil, nil); err != nil {
		t.Fatal(err)
	}
	service.Mu.Lock()
	batches := service.Jobs[response.ID] != nil && service.Jobs[response.ID].Batches > 0
	service.Mu.Unlock()
	if !batches {
		t.Fatal("large v3 files did not use a packet")
	}
	for i := 0; i < 4; i++ {
		want, err := os.ReadFile(filepath.Join(src, "large", fmt.Sprintf("f%d.bin", i)))
		if err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(filepath.Join(dst, "large", fmt.Sprintf("f%d.bin", i)))
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("v3 packet file %d mismatch: %v", i, err)
		}
	}
}

func TestBatchDownloadCompressedEndToEnd(t *testing.T) {
	src, dst, _, service, client := fixture(t)
	line := strings.Repeat("compressible pull text\n", 5000)
	for i := 0; i < 8; i++ {
		put(t, dst, fmt.Sprintf("docs/p%d.txt", i), line)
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
	service.Mu.Lock()
	compressed := service.Jobs[id] != nil && service.Jobs[id].Compressed
	service.Mu.Unlock()
	if !compressed {
		t.Fatal("text pull packet did not use gzip")
	}
	for i := 0; i < 8; i++ {
		want, err := os.ReadFile(filepath.Join(dst, "docs", fmt.Sprintf("p%d.txt", i)))
		if err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(filepath.Join(src, "docs", fmt.Sprintf("p%d.txt", i)))
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("compressed pull file %d mismatch: %v", i, err)
		}
	}
}

func TestBatchDownloadResponseHasContentLength(t *testing.T) {
	src, dst, _, service, _ := fixture(t)
	for i := 0; i < 2; i++ {
		put(t, dst, fmt.Sprintf("docs/length-%d.bin", i), strings.Repeat("x", 32*1024))
	}
	p, err := BuildPlan(manifest(t, dst), manifest(t, src), []string{""}, false)
	if err != nil {
		t.Fatal(err)
	}
	id, err := service.Request(Request{Direction: "pull", Kind: "project", Project: "project", Plan: p})
	if err != nil {
		t.Fatal(err)
	}
	if err := service.Approve(id, ""); err != nil {
		t.Fatal(err)
	}
	status, _ := service.Status(id)
	grant, _ := status["grant"].(string)
	names := []string{"docs/length-0.bin", "docs/length-1.bin"}
	body, _ := json.Marshal(batchDownloadRequest{Names: names})
	req := httptest.NewRequest("POST", "/jobs/"+id+"/batch-download?v=3&length=1", bytes.NewReader(body))
	req.Header.Set("X-Grant", grant)
	req.Header.Set("X-Nonce", "header-length-nonce")
	rec := httptest.NewRecorder()
	if err := service.sendBatch(rec, req, id, Digest(body)); err != nil {
		t.Fatal(err)
	}
	if got, want := rec.Header().Get("Content-Length"), strconv.Itoa(rec.Body.Len()); got != want {
		t.Fatalf("Content-Length = %q, body = %q", got, want)
	}
	if rec.Header().Get("X-Proof") == "" {
		t.Fatal("packet proof header is missing")
	}
	if rec.Header().Get("Trailer") != "" {
		t.Fatalf("unexpected trailer with Content-Length: %q", rec.Header().Get("Trailer"))
	}
}

func TestBatchDownloadV2KeepsStreamingTrailer(t *testing.T) {
	src, dst, _, service, _ := fixture(t)
	for i := 0; i < 2; i++ {
		put(t, dst, fmt.Sprintf("docs/legacy-%d.bin", i), strings.Repeat("y", 16*1024))
	}
	p, err := BuildPlan(manifest(t, dst), manifest(t, src), []string{""}, false)
	if err != nil {
		t.Fatal(err)
	}
	id, err := service.Request(Request{Direction: "pull", Kind: "project", Project: "project", Plan: p})
	if err != nil {
		t.Fatal(err)
	}
	if err := service.Approve(id, ""); err != nil {
		t.Fatal(err)
	}
	status, _ := service.Status(id)
	grant, _ := status["grant"].(string)
	names := []string{"docs/legacy-0.bin", "docs/legacy-1.bin"}
	body, _ := json.Marshal(batchDownloadRequest{Names: names})
	req := httptest.NewRequest("POST", "/jobs/"+id+"/batch-download?v=2", bytes.NewReader(body))
	req.Header.Set("X-Grant", grant)
	req.Header.Set("X-Nonce", "legacy-trailer-nonce")
	rec := httptest.NewRecorder()
	if err := service.sendBatch(rec, req, id, Digest(body)); err != nil {
		t.Fatal(err)
	}
	if rec.Header().Get("Content-Length") != "" {
		t.Fatalf("v2 response unexpectedly has Content-Length: %q", rec.Header().Get("Content-Length"))
	}
	if !strings.Contains(rec.Header().Get("Trailer"), "X-Proof") {
		t.Fatalf("v2 response did not declare X-Proof trailer: %q", rec.Header().Get("Trailer"))
	}
	if rec.Result().Trailer.Get("X-Proof") == "" {
		t.Fatal("v2 response trailer proof is missing")
	}
}

func TestBatchDownloadOldV3KeepsStreamingTrailer(t *testing.T) {
	src, dst, _, service, _ := fixture(t)
	for i := 0; i < 2; i++ {
		put(t, dst, fmt.Sprintf("docs/old-v3-%d.bin", i), strings.Repeat("z", 16*1024))
	}
	p, err := BuildPlan(manifest(t, dst), manifest(t, src), []string{""}, false)
	if err != nil {
		t.Fatal(err)
	}
	id, err := service.Request(Request{Direction: "pull", Kind: "project", Project: "project", Plan: p})
	if err != nil {
		t.Fatal(err)
	}
	if err := service.Approve(id, ""); err != nil {
		t.Fatal(err)
	}
	status, _ := service.Status(id)
	grant, _ := status["grant"].(string)
	names := []string{"docs/old-v3-0.bin", "docs/old-v3-1.bin"}
	body, _ := json.Marshal(batchDownloadRequest{Names: names})
	// An older v3 peer does not negotiate batch_length and must keep the
	// streaming trailer response.
	req := httptest.NewRequest("POST", "/jobs/"+id+"/batch-download?v=3", bytes.NewReader(body))
	req.Header.Set("X-Grant", grant)
	req.Header.Set("X-Nonce", "old-v3-trailer-nonce")
	rec := httptest.NewRecorder()
	if err := service.sendBatch(rec, req, id, Digest(body)); err != nil {
		t.Fatal(err)
	}
	if rec.Header().Get("Content-Length") != "" {
		t.Fatalf("old v3 response unexpectedly has Content-Length: %q", rec.Header().Get("Content-Length"))
	}
	if !strings.Contains(rec.Header().Get("Trailer"), "X-Proof") {
		t.Fatalf("old v3 response did not declare X-Proof trailer: %q", rec.Header().Get("Trailer"))
	}
	if rec.Result().Trailer.Get("X-Proof") == "" {
		t.Fatal("old v3 response trailer proof is missing")
	}
}

func TestBatchDownloadCompressedResponseHasContentLength(t *testing.T) {
	src, dst, _, service, _ := fixture(t)
	line := strings.Repeat("compressible length test\n", 8000)
	for i := 0; i < 4; i++ {
		put(t, dst, fmt.Sprintf("docs/length-%d.txt", i), line)
	}
	p, err := BuildPlan(manifest(t, dst), manifest(t, src), []string{""}, false)
	if err != nil {
		t.Fatal(err)
	}
	id, err := service.Request(Request{Direction: "pull", Kind: "project", Project: "project", Plan: p})
	if err != nil {
		t.Fatal(err)
	}
	if err := service.Approve(id, ""); err != nil {
		t.Fatal(err)
	}
	status, _ := service.Status(id)
	grant, _ := status["grant"].(string)
	names := []string{"docs/length-0.txt", "docs/length-1.txt"}
	body, _ := json.Marshal(batchDownloadRequest{Names: names})
	req := httptest.NewRequest("POST", "/jobs/"+id+"/batch-download?v=3&length=1&compress=gzip", bytes.NewReader(body))
	req.Header.Set("X-Grant", grant)
	req.Header.Set("X-Nonce", "header-length-gzip-nonce")
	rec := httptest.NewRecorder()
	if err := service.sendBatch(rec, req, id, Digest(body)); err != nil {
		t.Fatal(err)
	}
	if rec.Header().Get("Content-Encoding") != "gzip" {
		t.Fatalf("compression was not used: %q", rec.Header().Get("Content-Encoding"))
	}
	if got, want := rec.Header().Get("Content-Length"), strconv.Itoa(rec.Body.Len()); got != want {
		t.Fatalf("compressed Content-Length = %q, body = %q", got, want)
	}
	if rec.Header().Get("X-Proof") == "" {
		t.Fatal("compressed packet proof header is missing")
	}
}

func TestBatchCompressionEndToEnd(t *testing.T) {
	src, dst, data, service, client := fixture(t)
	line := strings.Repeat("compressible text line\n", 4000)
	for i := 0; i < 8; i++ {
		put(t, src, fmt.Sprintf("docs/f%d.txt", i), line)
	}
	p, err := BuildPlan(manifest(t, src), Manifest{}, []string{""}, false)
	if err != nil {
		t.Fatal(err)
	}
	var response struct {
		ID string `json:"id"`
	}
	if err := client.Call(context.Background(), "POST", "/jobs", Request{Kind: "project", Project: "project", Direction: "push", Plan: p}, &response, ""); err != nil {
		t.Fatal(err)
	}
	if err := service.Approve(response.ID, ""); err != nil {
		t.Fatal(err)
	}
	status, _ := service.Status(response.ID)
	if _, err := Transfer(context.Background(), client, response.ID, src, data, p, "push", status["grant"].(string), nil, 16, nil, nil); err != nil {
		t.Fatal(err)
	}
	service.Mu.Lock()
	compressed := service.Jobs[response.ID] != nil && service.Jobs[response.ID].Compressed
	service.Mu.Unlock()
	if !compressed {
		t.Fatal("text packet did not use gzip")
	}
	for i := 0; i < 8; i++ {
		want, err := os.ReadFile(filepath.Join(src, "docs", fmt.Sprintf("f%d.txt", i)))
		if err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(filepath.Join(dst, "docs", fmt.Sprintf("f%d.txt", i)))
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("compressed packet file %d mismatch: %v", i, err)
		}
	}
}
