package engine

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestFileWorkspaceBatchRoundTrip(t *testing.T) {
	source, target, _, _, client := fixture(t)
	put(t, source, "docs/a.txt", strings.Repeat("alpha text\n", 2000))
	put(t, source, "docs/b.txt", strings.Repeat("beta text\n", 2000))
	put(t, source, "nested/c.bin", strings.Repeat("binary", 5000))
	if err := os.MkdirAll(filepath.Join(source, "empty"), 0700); err != nil {
		t.Fatal(err)
	}
	sources := []FileBatchSource{
		{Path: "docs", Dir: true},
		{Path: "docs/a.txt", LocalPath: filepath.Join(source, "docs", "a.txt")},
		{Path: "docs/b.txt", LocalPath: filepath.Join(source, "docs", "b.txt")},
		{Path: "nested", Dir: true},
		{Path: "nested/c.bin", LocalPath: filepath.Join(source, "nested", "c.bin")},
		{Path: "empty", Dir: true},
	}
	for i := range sources {
		if sources[i].Dir {
			continue
		}
		info, err := os.Stat(sources[i].LocalPath)
		if err != nil {
			t.Fatal(err)
		}
		sources[i].Size = info.Size()
		sources[i].ModTime = info.ModTime().UnixNano()
	}
	result, err := client.BatchUploadFS(context.Background(), "project", sources, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if result.Files != 3 || result.Dirs != 3 {
		t.Fatalf("unexpected upload result: %+v", result)
	}
	for _, name := range []string{"docs/a.txt", "docs/b.txt", "nested/c.bin"} {
		want, err := os.ReadFile(filepath.Join(source, filepath.FromSlash(name)))
		if err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(filepath.Join(target, filepath.FromSlash(name)))
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("uploaded %s mismatch: %v", name, err)
		}
	}
	if info, err := os.Stat(filepath.Join(target, "empty")); err != nil || !info.IsDir() {
		t.Fatalf("empty directory missing: %v", err)
	}

	downloadRoot := filepath.Join(t.TempDir(), "download")
	if err := os.MkdirAll(downloadRoot, 0700); err != nil {
		t.Fatal(err)
	}
	targets := []FileBatchTarget{
		{RemotePath: "docs/a.txt", LocalName: "docs/a.txt"},
		{RemotePath: "docs/b.txt", LocalName: "docs/b.txt"},
		{RemotePath: "nested/c.bin", LocalName: "nested/c.bin"},
	}
	downloaded, err := client.BatchDownloadFS(context.Background(), "project", downloadRoot, targets, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if downloaded.Files != 3 {
		t.Fatalf("unexpected download result: %+v", downloaded)
	}
	for _, target := range targets {
		want, err := os.ReadFile(filepath.Join(source, filepath.FromSlash(target.RemotePath)))
		if err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(filepath.Join(downloadRoot, filepath.FromSlash(target.LocalName)))
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("downloaded %s mismatch: %v", target.RemotePath, err)
		}
	}

	if _, err := client.BatchUploadFS(context.Background(), "project", sources[:2], false, nil); err == nil {
		t.Fatal("existing target should fail without overwrite")
	}
}

type fileBatchEncodingRecorder struct {
	base http.RoundTripper
	mu   sync.Mutex
	up   bool
	down bool
}

func (r *fileBatchEncodingRecorder) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Path == "/fs/batch-upload" && req.Header.Get("Content-Encoding") == "gzip" {
		r.mu.Lock()
		r.up = true
		r.mu.Unlock()
	}
	res, err := r.base.RoundTrip(req)
	if err == nil && req.URL.Path == "/fs/batch-download" && res.Header.Get("Content-Encoding") == "gzip" {
		r.mu.Lock()
		r.down = true
		r.mu.Unlock()
	}
	return res, err
}

func TestFileWorkspaceBatchCompression(t *testing.T) {
	source, _, _, _, client := fixture(t)
	line := strings.Repeat("file workspace compressed text\n", 5000)
	sources := make([]FileBatchSource, 0, 4)
	for i := 0; i < 4; i++ {
		name := filepath.ToSlash(filepath.Join("text", fmt.Sprintf("f%d.txt", i)))
		put(t, source, name, line)
		info, err := os.Stat(filepath.Join(source, filepath.FromSlash(name)))
		if err != nil {
			t.Fatal(err)
		}
		sources = append(sources, FileBatchSource{
			Path: name, LocalPath: filepath.Join(source, filepath.FromSlash(name)),
			Size: info.Size(), ModTime: info.ModTime().UnixNano(),
		})
	}
	recorder := &fileBatchEncodingRecorder{base: client.HTTP.Transport}
	if recorder.base == nil {
		recorder.base = http.DefaultTransport
	}
	client.HTTP.Transport = recorder
	if _, err := client.BatchUploadFS(context.Background(), "project", sources, false, nil); err != nil {
		t.Fatal(err)
	}
	downloadRoot := filepath.Join(t.TempDir(), "download")
	if err := os.MkdirAll(downloadRoot, 0700); err != nil {
		t.Fatal(err)
	}
	targets := make([]FileBatchTarget, len(sources))
	for i, source := range sources {
		targets[i] = FileBatchTarget{RemotePath: source.Path, LocalName: source.Path}
	}
	if _, err := client.BatchDownloadFS(context.Background(), "project", downloadRoot, targets, false, nil); err != nil {
		t.Fatal(err)
	}
	recorder.mu.Lock()
	up, down := recorder.up, recorder.down
	recorder.mu.Unlock()
	if !up || !down {
		t.Fatalf("expected gzip on both directions: up=%v down=%v", up, down)
	}
}
