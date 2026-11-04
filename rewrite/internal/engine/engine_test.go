package engine

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func fixture(t *testing.T) (string, string, string, *Service, *Client) {
	t.Helper()
	base := t.TempDir()
	src := filepath.Join(base, "source")
	dst := filepath.Join(base, "target")
	data := filepath.Join(base, "app")
	os.MkdirAll(src, 0700)
	os.MkdirAll(dst, 0700)
	os.MkdirAll(data, 0700)
	cfg := &Config{ID: ID(), Name: "Receiver", BackupEnabled: true, ResumeEnabled: true, Code: "paired-integration-code", Parallel: 16, Projects: map[string]Project{"project": {Name: "Project", Path: dst, Excludes: []string{}, FileWrite: true}}}
	s, e := NewService(data, cfg, nil, 0, false, nil)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(s.Close)
	c := NewClient("127.0.0.1:"+fmt.Sprint(s.Port()), cfg.Code)
	if _, e = c.Connect(context.Background(), nil); e != nil {
		t.Fatal(e)
	}
	t.Cleanup(c.Close)
	return src, dst, data, s, c
}
func put(t *testing.T, root, name, text string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(name))
	if e := os.MkdirAll(filepath.Dir(path), 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(path, []byte(text), 0600); e != nil {
		t.Fatal(e)
	}
}
func manifest(t *testing.T, root string) Manifest {
	t.Helper()
	m, _, e := Scan(context.Background(), root, nil, false, 16, nil, nil)
	if e != nil {
		t.Fatal(e)
	}
	return m
}

func plan(t *testing.T, a, b string, selections []string, mirror bool) Plan {
	t.Helper()
	p, e := BuildPlan(manifest(t, a), manifest(t, b), selections, mirror)
	if e != nil {
		t.Fatal(e)
	}
	return p
}

type testUpdateProvider struct {
	manifest []byte
	chunk    []byte
	digest   string
}

func (p testUpdateProvider) UpdateManifest(product string) ([]byte, bool) {
	return p.manifest, len(p.manifest) > 0
}
func (p testUpdateProvider) ReadUpdateChunk(product, digest string, index int) ([]byte, error) {
	if digest != p.digest || index != 0 {
		return nil, errors.New("not found")
	}
	return p.chunk, nil
}

func writeParallelTestFile(t *testing.T, root, name string, size int64) Entry {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(full), 0700); err != nil {
		t.Fatal(err)
	}
	file, err := os.Create(full)
	if err != nil {
		t.Fatal(err)
	}
	hasher := sha256.New()
	buffer := make([]byte, 1024*1024)
	for written := int64(0); written < size; {
		length := min(int64(len(buffer)), size-written)
		for i := int64(0); i < length; i++ {
			buffer[i] = byte((written + i) % 239)
		}
		if _, err := file.Write(buffer[:length]); err != nil {
			file.Close()
			t.Fatal(err)
		}
		_, _ = hasher.Write(buffer[:length])
		written += length
	}
	if err := file.Sync(); err != nil {
		file.Close()
		t.Fatal(err)
	}
	info, err := file.Stat()
	if err != nil {
		file.Close()
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	var sum [32]byte
	copy(sum[:], hasher.Sum(nil))
	return Entry{Kind: "file", Size: info.Size(), SHA: &sum, MTime: info.ModTime().UnixNano()}
}

func approvedChunkJob(t *testing.T, service *Service, root, direction string, source Manifest) (*Job, string) {
	t.Helper()
	plan, err := BuildPlan(source, Manifest{}, []string{"large.bin"}, false)
	if err != nil {
		t.Fatal(err)
	}
	id, err := service.Request(Request{
		Direction: direction, Project: "project", Kind: "project", Requester: "Chunk test",
		RequesterID: ID(), RequestID: ID(), Plan: plan, Excludes: []string{},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := service.Approve(id, root); err != nil {
		t.Fatal(err)
	}
	service.Mu.Lock()
	job := service.Jobs[id]
	grant := job.Grant
	service.Mu.Unlock()
	return job, grant
}

func testTransferPaths(t *testing.T, control *Client, slots int) *TransferPaths {
	t.Helper()
	second := newClient(control.Address, control.Key, nil)
	second.Fingerprint = control.Pin()
	info, err := second.Connect(context.Background(), nil)
	if err != nil || info.ID != control.Info.ID {
		second.Close()
		t.Fatalf("initialize second test data path: %v", err)
	}
	paths := &TransferPaths{
		control: control, remoteID: info.ID, known: map[string]bool{}, slots: make(chan struct{}, slots),
		paths: []*transferPath{
			{client: control, eligible: true, active: true},
			{client: second, eligible: true, active: true},
		},
	}
	return paths
}

func mustOpenRoot(t *testing.T, path string) *os.Root {
	t.Helper()
	root, err := OpenSafeRoot(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Close() })
	return root
}
