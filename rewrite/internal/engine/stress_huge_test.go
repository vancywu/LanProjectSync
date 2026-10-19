package engine

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

// TestHugeFileTransferStress is an opt-in end-to-end large-file test. It
// intentionally uses the real service, plan approval, parallel chunk transfer,
// commit and verification paths rather than calling the chunk helpers directly.
//
//	$env:LPS_STRESS = "1"
//	$env:LPS_STRESS_MB = "1024"
//	go test ./internal/engine -run TestHugeFileTransferStress -v -timeout 30m
func TestHugeFileTransferStress(t *testing.T) {
	if os.Getenv("LPS_STRESS") == "" {
		t.Skip("set LPS_STRESS=1 to run the large-file stress test")
	}
	sizeMB := 256
	if raw := os.Getenv("LPS_STRESS_MB"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 8 || parsed > 16*1024 {
			t.Fatalf("invalid LPS_STRESS_MB=%q", raw)
		}
		sizeMB = parsed
	}
	size := int64(sizeMB) << 20
	source, target, data, service, client := fixture(t)
	name := "huge-stress.bin"
	srcPath := filepath.Join(source, name)
	file, err := os.Create(srcPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := file.Truncate(size); err != nil {
		file.Close()
		t.Fatal(err)
	}
	// Put a non-zero marker at both ends so this is not a purely zero-filled
	// file; the middle remains cheap to create on filesystems with sparse files.
	marker := []byte("LPS-STRESS-MARKER")
	if _, err := file.WriteAt(marker, 0); err != nil {
		file.Close()
		t.Fatal(err)
	}
	if _, err := file.WriteAt(marker, size-int64(len(marker))); err != nil {
		file.Close()
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	p, err := BuildPlan(manifest(t, source), manifest(t, target), []string{""}, false)
	if err != nil {
		t.Fatal(err)
	}
	var response struct {
		ID string `json:"id"`
	}
	if err := client.Call(context.Background(), http.MethodPost, "/jobs", Request{Project: "project", Direction: "push", Plan: p, Requester: "Stress", RequestID: ID()}, &response, ""); err != nil {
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
	dstPath := filepath.Join(target, name)
	info, err := os.Stat(dstPath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() != size {
		t.Fatalf("target size mismatch: got %d want %d", info.Size(), size)
	}
	got, err := Hash(context.Background(), dstPath)
	if err != nil {
		t.Fatal(err)
	}
	want, err := Hash(context.Background(), srcPath)
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("target hash mismatch: got %s want %s", got, want)
	}
	t.Logf("transferred %d MiB in %s (%.1f MiB/s), source=%s", sizeMB, time.Since(started).Round(time.Millisecond), float64(sizeMB)/time.Since(started).Seconds(), want)
}
