package updater

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func downloadFixture(t *testing.T, data []byte) (*Manager, *candidate) {
	t.Helper()
	root := t.TempDir()
	asset := filepath.Join(root, AssetName)
	if e := os.WriteFile(asset, data, 0600); e != nil {
		t.Fatal(e)
	}
	now := time.Now()
	manifest, e := BuildManifest(asset, "0.1.4", 2, "", now, now.Add(time.Hour))
	if e != nil {
		t.Fatal(e)
	}
	pub, priv, e := ed25519.GenerateKey(rand.Reader)
	if e != nil {
		t.Fatal(e)
	}
	raw, e := Sign(manifest, priv)
	if e != nil {
		t.Fatal(e)
	}
	verified, e := Verify(raw, pub, now)
	if e != nil {
		t.Fatal(e)
	}
	dir := filepath.Join(root, "updates")
	os.MkdirAll(dir, 0700)
	m := &Manager{data: dir, product: ProductID, asset: AssetName}
	c := &candidate{verified: verified}
	if e = m.preparePartial(c); e != nil {
		t.Fatal(e)
	}
	return m, c
}
func testDownloadServer(t *testing.T, handler http.HandlerFunc) *httptest.Server {
	t.Helper()
	s := httptest.NewTLSServer(handler)
	old := updateHTTPClient
	updateHTTPClient = s.Client()
	t.Cleanup(func() { updateHTTPClient = old; s.Close() })
	return s
}

func TestDownloadRecreatesRemovedCache(t *testing.T) {
	data := []byte("verified update")
	m, c := downloadFixture(t, data)
	m.candidate, m.view.Available = c, true
	server := testDownloadServer(t, func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "asset", time.Time{}, bytes.NewReader(data))
	})
	c.assetURL = server.URL + "/asset"
	if err := os.Remove(m.partialPath); err != nil {
		t.Fatal(err)
	}
	if err := m.download(t.Context(), c); err != nil {
		t.Fatal(err)
	}
	ready := m.readyPath
	if err := os.Remove(ready); err != nil {
		t.Fatal(err)
	}
	if _, _, err := m.ReadyArtifact(); err == nil || m.View().CanInstall {
		t.Fatal("a removed artifact remained installable")
	}
	if err := m.download(t.Context(), c); err != nil {
		t.Fatal(err)
	}
	if actual, err := os.ReadFile(ready); err != nil || !bytes.Equal(actual, data) || !m.View().CanInstall {
		t.Fatalf("restored artifact = %q (%v), state %+v", actual, err, m.View())
	}
}

func TestDownloadRechecksPartialAfterWholeFileHashFails(t *testing.T) {
	data := []byte("verified update")
	m, c := downloadFixture(t, data)
	if err := os.WriteFile(m.partialPath, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := m.recordChunk(c, 0, int64(len(data))); err != nil {
		t.Fatal(err)
	}
	corrupt := bytes.Clone(data)
	corrupt[0] ^= 0xff
	if err := os.WriteFile(m.partialPath, corrupt, 0600); err != nil {
		t.Fatal(err)
	}
	if err := m.download(t.Context(), c); err == nil || m.chunkReady[0] {
		t.Fatalf("corrupt chunk remained marked complete: chunks %v, err %v", m.chunkReady, err)
	}
	server := testDownloadServer(t, func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "asset", time.Time{}, bytes.NewReader(data))
	})
	c.assetURL = server.URL + "/asset"
	if err := m.download(t.Context(), c); err != nil {
		t.Fatal(err)
	}
	if actual, err := os.ReadFile(m.readyPath); err != nil || !bytes.Equal(actual, data) {
		t.Fatalf("retry produced %q, %v", actual, err)
	}
}

func TestDownloadRangeIgnoredFallsBackOnceAndResumes(t *testing.T) {
	data := bytes.Repeat([]byte("signed update"), int(ChunkSize)/3)
	m, c := downloadFixture(t, data)
	// Seed a previously verified first chunk, as after cancellation/restart.
	f, e := os.OpenFile(m.partialPath, os.O_RDWR, 0600)
	if e != nil {
		t.Fatal(e)
	}
	f.WriteAt(data[:ChunkSize], 0)
	f.Sync()
	f.Close()
	m.recordChunk(c, 0, ChunkSize)
	var full atomic.Int32
	s := testDownloadServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Range") == "" {
			full.Add(1)
		}
		w.Header().Set("Content-Length", fmt.Sprint(len(data)))
		w.Write(data)
	})
	c.assetURL = s.URL + "/asset"
	if e = m.download(context.Background(), c); e != nil {
		t.Fatal(e)
	}
	if full.Load() != 1 {
		t.Fatalf("full downloads: %d", full.Load())
	}
	if !m.view.CanInstall || m.view.Progress != int64(len(data)) {
		t.Fatal("update not ready")
	}
	actual, e := os.ReadFile(m.readyPath)
	if e != nil || !bytes.Equal(actual, data) {
		t.Fatal("incorrect final update")
	}
}
func TestDownloadPartialContentStillUsesRanges(t *testing.T) {
	data := bytes.Repeat([]byte("range"), int(ChunkSize)/2)
	m, c := downloadFixture(t, data)
	s := testDownloadServer(t, func(w http.ResponseWriter, r *http.Request) {
		var start, end int64
		if _, e := fmt.Sscanf(r.Header.Get("Range"), "bytes=%d-%d", &start, &end); e != nil {
			t.Error("missing Range")
			http.Error(w, "bad", 400)
			return
		}
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(data)))
		w.WriteHeader(206)
		w.Write(data[start : end+1])
	})
	c.assetURL = s.URL
	if e := m.download(context.Background(), c); e != nil {
		t.Fatal(e)
	}
	if !m.view.CanInstall {
		t.Fatal("range download not installed")
	}
}
func TestFullFallbackRejectsWrongOrOversizedBody(t *testing.T) {
	for _, mode := range []string{"html", "corrupt", "extra", "short"} {
		t.Run(mode, func(t *testing.T) {
			data := bytes.Repeat([]byte("x"), int(ChunkSize)+100)
			m, c := downloadFixture(t, data)
			body := append([]byte(nil), data...)
			switch mode {
			case "html":
				body = []byte("<html>sign in</html>")
			case "corrupt":
				body[0] ^= 1
			case "extra":
				body = append(body, 1)
			case "short":
				body = body[:len(body)-10]
			}
			s := testDownloadServer(t, func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(200)
				w.(http.Flusher).Flush()
				w.Write(body)
			})
			c.assetURL = s.URL
			if e := m.download(context.Background(), c); e == nil {
				t.Fatal("invalid body accepted")
			}
			if m.view.CanInstall {
				t.Fatal("invalid update marked ready")
			}
		})
	}
}
func TestFallbackCancellationPreservesVerifiedChunks(t *testing.T) {
	data := bytes.Repeat([]byte("x"), int(ChunkSize)*2+100)
	m, c := downloadFixture(t, data)
	s := testDownloadServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Write(data[:ChunkSize])
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	})
	c.assetURL = s.URL
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		for {
			m.mu.Lock()
			ready := m.chunkReady[0]
			m.mu.Unlock()
			if ready {
				cancel()
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Millisecond):
			}
		}
	}()
	f, e := os.OpenFile(m.partialPath, os.O_RDWR, 0600)
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	e = m.downloadFull(ctx, c, f)
	if e == nil {
		t.Fatal("cancellation ignored")
	}
	if !errors.Is(ctx.Err(), context.Canceled) {
		t.Fatal("not cancelled")
	}
	resumed := &Manager{data: m.data, product: ProductID, asset: AssetName}
	if e = resumed.preparePartial(c); e != nil {
		t.Fatal(e)
	}
	if !resumed.chunkReady[0] || resumed.chunkReady[1] {
		t.Fatal("verified resume lost")
	}
}
func TestRangeRejectsWrongContentRange(t *testing.T) {
	s := testDownloadServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Range", "bytes 0-9/100")
		w.WriteHeader(206)
		w.Write(make([]byte, 10))
	})
	if _, e := fetchRange(context.Background(), s.URL, 10, 10); e == nil {
		t.Fatal("wrong offset accepted")
	}
}

func TestDownloadReadyArtifactSucceedsWithoutPartial(t *testing.T) {
	data := bytes.Repeat([]byte("ready-update-"), 256)
	m, c := downloadFixture(t, data)
	readyPath := filepath.Join(m.data, c.verified.Digest+"-"+AssetName)
	if err := os.WriteFile(readyPath, data, 0600); err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	m.candidate = c
	m.partialPath = ""
	m.statePath = ""
	m.view.Available = true
	m.mu.Unlock()

	if err := m.download(context.Background(), c); err != nil {
		t.Fatalf("download failed when ready artifact already exists: %v", err)
	}
	if err := m.download(context.Background(), c); err != nil {
		t.Fatalf("repeat download failed on already ready artifact: %v", err)
	}
	view := m.View()
	if !view.CanInstall || !view.Downloaded || view.Error != "" {
		t.Fatalf("unexpected view after ready download: %+v", view)
	}
}

func TestCleanupOtherCachesPreservesInstalledDigest(t *testing.T) {
	root := t.TempDir()
	keepA := strings.Repeat("a", 64)
	keepB := strings.Repeat("b", 64)
	stale := strings.Repeat("c", 64)
	for _, digest := range []string{keepA, keepB, stale} {
		for _, suffix := range []string{".partial", ".json", "-" + AssetName} {
			if err := os.WriteFile(filepath.Join(root, digest+suffix), []byte("x"), 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := cleanupOtherCaches(root, keepA, AssetName, keepB); err != nil {
		t.Fatal(err)
	}
	for _, digest := range []string{keepA, keepB} {
		if _, err := os.Stat(filepath.Join(root, digest+"-"+AssetName)); err != nil {
			t.Fatalf("kept cache %s removed: %v", digest, err)
		}
	}
	if _, err := os.Stat(filepath.Join(root, stale+"-"+AssetName)); !os.IsNotExist(err) {
		t.Fatalf("stale cache %s still exists", stale)
	}
}
