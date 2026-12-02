package engine

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestParallelCheckpointRecoveryDropsUncommittedOffsets(t *testing.T) {
	root := mustOpenRoot(t, t.TempDir())
	entry := Entry{Kind: "file", Size: 10 * parallelChunkBytes, MTime: 1}
	state := &parallelChunkState{}
	id := ID()
	if err := initializeParallelState(root, state, id, "file", entry); err != nil {
		t.Fatal(err)
	}
	buffer := bytes.Repeat([]byte("x"), parallelChunkBytes)
	for i := 0; i < 8; i++ {
		offset := int64(i * parallelChunkBytes)
		if _, err := state.data.WriteAt(buffer, offset); err != nil {
			t.Fatal(err)
		}
		if err := appendParallelOffset(root, state, offset); err != nil {
			t.Fatal(err)
		}
	}
	if err := state.checkpoint(root, true); err != nil {
		t.Fatal(err)
	}
	if _, err := state.data.WriteAt(buffer, 8*parallelChunkBytes); err != nil {
		t.Fatal(err)
	}
	state.checkpointAt = time.Now()
	if err := appendParallelOffset(root, state, 8*parallelChunkBytes); err != nil {
		t.Fatal(err)
	}
	if len(state.pending) != 1 || len(state.completed) != 9 {
		t.Fatal("volatile window missing")
	}
	// Simulate abrupt process loss: close handles without persisting RAM bitmap.
	state.closeFiles()
	reopened := &parallelChunkState{}
	if err := initializeParallelState(root, reopened, id, "file", entry); err != nil {
		t.Fatal(err)
	}
	defer reopened.closeFiles()
	if len(reopened.completed) != 8 || reopened.hasOffset(8*parallelChunkBytes) {
		t.Fatal("uncommitted offset advertised after restart")
	}
}

func TestParallelCheckpointNeverRecordsFailedDataSync(t *testing.T) {
	root := mustOpenRoot(t, t.TempDir())
	state := &parallelChunkState{}
	if err := initializeParallelState(root, state, ID(), "file", Entry{Kind: "file", Size: 2 * parallelChunkBytes}); err != nil {
		t.Fatal(err)
	}
	defer state.closeFiles()
	if err := appendParallelOffset(root, state, 0); err != nil {
		t.Fatal(err)
	}
	state.data.Close()
	if err := state.checkpoint(root, true); err == nil {
		t.Fatal("closed data checkpoint accepted")
	}
	rows, err := readParallelJournal(root, state.journalName, state.marker.Size)
	if err != nil || len(rows) != 0 {
		t.Fatalf("recovery record preceded durable data: %v %v", rows, err)
	}
	if err := appendParallelOffset(root, state, parallelChunkBytes); err == nil {
		t.Fatal("failed checkpoint state reused")
	}
}

func TestLargeBatchTransferAndLegacyFallback(t *testing.T) {
	if testing.Short() {
		t.Skip("含大文件的批量传输与旧版回退：完整档运行")
	}
	for _, large := range []bool{false, true} {
		t.Run(fmt.Sprint(large), func(t *testing.T) {
			source, target, data, service, client := fixture(t)
			for i := 0; i < 300; i++ {
				put(t, source, fmt.Sprintf("folder/f%d", i), fmt.Sprintf("payload%d", i))
			}
			put(t, source, "folder/medium", string(bytes.Repeat([]byte("m"), 900*1024)))
			put(t, source, "empty", "")
			client.Info.Capabilities["batch_v2"] = large
			client.Info.Capabilities["batch_v3"] = large
			plan, err := BuildPlanMode(quickManifest(t, source), Manifest{}, []string{""}, false, true)
			if err != nil {
				t.Fatal(err)
			}
			var response struct {
				ID string `json:"id"`
			}
			if err := client.Call(context.Background(), "POST", "/jobs", Request{Kind: "project", Project: "project", Direction: "push", Plan: plan}, &response, ""); err != nil {
				t.Fatal(err)
			}
			if err := service.Approve(response.ID, ""); err != nil {
				t.Fatal(err)
			}
			status, _ := service.Status(response.ID)
			if _, err := Transfer(context.Background(), client, response.ID, source, data, plan, "push", status["grant"].(string), nil, 16, nil, nil); err != nil {
				t.Fatal(err)
			}
			if !Equivalent(manifest(t, source), manifest(t, target)) {
				t.Fatal("batch transfer mismatch")
			}
		})
	}
}

func TestBatchKeepsHealthyFilesWhenSourceChangesAfterApproval(t *testing.T) {
	ctx := context.Background()
	source, target, data, service, client := fixture(t)
	put(t, source, "packages/lib/a.dat", "first")
	put(t, source, "packages/lib/b.dat", "approved")
	put(t, source, "packages/lib/c.dat", "last")
	plan := plan(t, source, target, []string{""}, false)
	var job struct{ ID string }
	if err := client.Call(ctx, http.MethodPost, "/jobs", Request{Kind: "project", Project: "project", Direction: "push", Plan: plan}, &job, ""); err != nil {
		t.Fatal(err)
	}
	if err := service.Approve(job.ID, ""); err != nil {
		t.Fatal(err)
	}
	put(t, source, "packages/lib/b.dat", "different size after approval")
	status, _ := service.Status(job.ID)
	result, err := Transfer(ctx, client, job.ID, source, data, plan, "push", status["grant"].(string), nil, 8, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Results) != 1 || result.Results[0].Path != "packages/lib/b.dat" || result.Results[0].State != ResultFailed {
		t.Fatalf("unexpected result: %+v", result.Results)
	}
	service.Mu.Lock()
	batches := service.Jobs[job.ID].Batches
	service.Mu.Unlock()
	if batches != 1 {
		t.Fatalf("healthy files used %d batches, want one packet", batches)
	}
	for name, want := range map[string]string{"a.dat": "first", "c.dat": "last"} {
		got, err := os.ReadFile(filepath.Join(target, "packages", "lib", name))
		if err != nil || string(got) != want {
			t.Fatalf("%s = %q, %v, want %q", name, got, err, want)
		}
	}
	if _, err := os.Stat(filepath.Join(target, "packages", "lib", "b.dat")); !os.IsNotExist(err) {
		t.Fatalf("changed file should be skipped: %v", err)
	}
}

func TestParallelWorkersRespectConfiguredLimit(t *testing.T) {
	for _, limit := range []int{1, 2, 4, 16} {
		paths := &TransferPaths{slots: make(chan struct{}, limit), paths: []*transferPath{{active: true}, {active: true}}}
		if count := parallelWorkerCount(paths); count < 1 || count > limit {
			t.Fatalf("workers %d exceed %d", count, limit)
		}
	}
}

type delayedBodyTransport struct{ body io.ReadCloser }

func (transport *delayedBodyTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	transport.body = request.Body
	return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(bytes.NewReader(nil)), TLS: &tls.ConnectionState{PeerCertificates: []*x509.Certificate{{Raw: []byte("fixture certificate")}}}}, nil
}

func TestRequestFencesTransportReadsBeforeBufferReuse(t *testing.T) {
	client := NewClient("127.0.0.1:1", "fixture code")
	defer client.Close()
	transport := &delayedBodyTransport{}
	client.HTTP.Transport = transport
	payload := []byte("before")
	response, _, err := client.request(context.Background(), "PUT", "/file", bytes.NewReader(payload), int64(len(payload)), Digest(payload), "", "")
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	copy(payload, []byte("after!"))
	var buffer [16]byte
	if n, err := transport.body.Read(buffer[:]); n != 0 || err != io.EOF {
		t.Fatal("transport read reused request buffer", n, err)
	}
}

func TestNewProjectSubtreePromotionAndRestore(t *testing.T) {
	if testing.Short() {
		t.Skip("端到端子树提升与还原：完整档运行")
	}
	for _, parentExists := range []bool{false, true} {
		t.Run(fmt.Sprint(parentExists), func(t *testing.T) {
			source, target, data, service, client := fixture(t)
			put(t, source, "a/b/one", "one")
			put(t, source, "a/b/deep/two", "two")
			if parentExists {
				if err := os.Mkdir(filepath.Join(target, "a"), 0700); err != nil {
					t.Fatal(err)
				}
			}
			put(t, target, "untouched", "keep")
			plan, err := BuildPlanMode(quickManifest(t, source), Manifest{}, []string{"a/b"}, false, true)
			if err != nil {
				t.Fatal(err)
			}
			var response struct {
				ID string `json:"id"`
			}
			if err := client.Call(context.Background(), "POST", "/jobs", Request{Kind: "project", Project: "project", Direction: "push", Plan: plan}, &response, ""); err != nil {
				t.Fatal(err)
			}
			if err := service.Approve(response.ID, ""); err != nil {
				t.Fatal(err)
			}
			status, _ := service.Status(response.ID)
			if _, err := Transfer(context.Background(), client, response.ID, source, data, plan, "push", status["grant"].(string), nil, 16, nil, nil); err != nil {
				t.Fatal(err)
			}
			folder := filepath.Join(data, "backups", response.ID)
			body, err := os.ReadFile(filepath.Join(folder, "journal.json"))
			if err != nil {
				t.Fatal(err)
			}
			var journal Journal
			if err := json.Unmarshal(body, &journal); err != nil {
				t.Fatal(err)
			}
			if (journal.Bulk != "") != parentExists {
				t.Fatal("unsafe promotion decision")
			}
			if _, err := Restore(context.Background(), filepath.Join(folder, "journal.json"), false, nil); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(filepath.Join(target, "a", "b")); !os.IsNotExist(err) {
				t.Fatal("subtree not restored")
			}
			_, err = os.Stat(filepath.Join(target, "a"))
			if parentExists && err != nil || !parentExists && !os.IsNotExist(err) {
				t.Fatal("parent restoration changed existing directories")
			}
			body, err = os.ReadFile(filepath.Join(target, "untouched"))
			if err != nil || string(body) != "keep" {
				t.Fatal("unselected content changed")
			}
		})
	}
}

func BenchmarkChunkPersistence(b *testing.B) {
	for _, grouped := range []bool{false, true} {
		b.Run(fmt.Sprint(grouped), func(b *testing.B) {
			folder := b.TempDir()
			root, err := OpenSafeRoot(folder)
			if err != nil {
				b.Fatal(err)
			}
			defer root.Close()
			payload := bytes.Repeat([]byte("x"), parallelChunkBytes)
			b.ReportAllocs()
			b.SetBytes(8 * parallelChunkBytes)
			for i := 0; i < b.N; i++ {
				b.StopTimer()
				state := &parallelChunkState{}
				if err := initializeParallelState(root, state, ID(), fmt.Sprintf("f%d", i), Entry{Kind: "file", Size: 9 * parallelChunkBytes}); err != nil {
					b.Fatal(err)
				}
				b.StartTimer()
				for j := 0; j < 8; j++ {
					offset := int64(j * parallelChunkBytes)
					if grouped {
						if _, err := state.data.WriteAt(payload, offset); err != nil {
							b.Fatal(err)
						}
						if err := appendParallelOffset(root, state, offset); err != nil {
							b.Fatal(err)
						}
					} else {
						file, err := root.OpenFile(state.part, os.O_RDWR, 0600)
						if err != nil {
							b.Fatal(err)
						}
						_, err = file.WriteAt(payload, offset)
						if err == nil {
							err = file.Sync()
						}
						file.Close()
						if err != nil {
							b.Fatal(err)
						}
						journal, err := root.OpenFile(state.journalName, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
						if err != nil {
							b.Fatal(err)
						}
						var record [8]byte
						binary.BigEndian.PutUint64(record[:], uint64(offset))
						_, err = journal.Write(record[:])
						if err == nil {
							err = journal.Sync()
						}
						journal.Close()
						if err != nil {
							b.Fatal(err)
						}
					}
				}
				if grouped {
					if err := state.checkpoint(root, true); err != nil {
						b.Fatal(err)
					}
				}
				b.StopTimer()
				state.closeFiles()
				b.StartTimer()
			}
		})
	}
}

func BenchmarkSmallFileTransfer(b *testing.B) {
	base := b.TempDir()
	source := filepath.Join(base, "source")
	if err := os.MkdirAll(source, 0700); err != nil {
		b.Fatal(err)
	}
	for i := 0; i < 512; i++ {
		if err := os.WriteFile(filepath.Join(source, fmt.Sprintf("f%d", i)), bytes.Repeat([]byte("x"), 2048), 0600); err != nil {
			b.Fatal(err)
		}
	}
	manifest, _, err := Scan(context.Background(), source, nil, true, 16, nil, nil)
	if err != nil {
		b.Fatal(err)
	}
	for _, parallel := range []int{16, 32} {
		for _, large := range []bool{false, true} {
			b.Run(fmt.Sprintf("%d/%t", parallel, large), func(b *testing.B) {
				data := b.TempDir()
				target := b.TempDir()
				cfg := &Config{ID: ID(), Name: "benchmark", Code: "benchmark-paired-code", Parallel: parallel, Projects: map[string]Project{"project": {Path: target}}}
				service, err := NewService(data, cfg, nil, 0, false, nil)
				if err != nil {
					b.Fatal(err)
				}
				defer service.Close()
				client := NewClient(fmt.Sprintf("127.0.0.1:%d", service.Port()), cfg.Code)
				defer client.Close()
				if _, err := client.Connect(context.Background(), nil); err != nil {
					b.Fatal(err)
				}
				client.Info.Capabilities["batch_v2"] = large
				client.Info.Capabilities["batch_v3"] = large
				client.Info.Capabilities["multipath"] = false
				b.ReportAllocs()
				b.SetBytes(512 * 2048)
				b.ResetTimer()
				for i := 0; i < b.N; i++ {
					b.StopTimer()
					folder := filepath.Join(target, fmt.Sprint(i))
					if err := os.Mkdir(folder, 0700); err != nil {
						b.Fatal(err)
					}
					service.Mu.Lock()
					cfg.Projects["project"] = Project{Path: folder}
					service.Mu.Unlock()
					plan, err := BuildPlanMode(manifest, Manifest{}, []string{""}, false, true)
					if err != nil {
						b.Fatal(err)
					}
					var response struct {
						ID string `json:"id"`
					}
					if err := client.Call(context.Background(), "POST", "/jobs", Request{Kind: "project", Project: "project", Direction: "push", Plan: plan}, &response, ""); err != nil {
						b.Fatal(err)
					}
					if err := service.Approve(response.ID, ""); err != nil {
						b.Fatal(err)
					}
					status, _ := service.Status(response.ID)
					b.StartTimer()
					if _, err := Transfer(context.Background(), client, response.ID, source, data, plan, "push", status["grant"].(string), nil, parallel, nil, nil); err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	}
}

func BenchmarkNestedSmallFileTransfer(b *testing.B) {
	benchmarkNestedSmallFiles(b, 4096, 2048, 32, false)
}

func BenchmarkNestedSmallFileOverwrite(b *testing.B) {
	benchmarkNestedSmallFiles(b, 4096, 2048, 32, true)
}

func BenchmarkProjectScaleSmallFileTransfer(b *testing.B) {
	benchmarkNestedSmallFiles(b, 82_966, 9_166, 60, false)
}

func benchmarkNestedSmallFiles(b *testing.B, files, size, filesPerDir int, overwrite bool) {
	const workers = 32
	ctx := context.Background()
	source, data, targets := b.TempDir(), b.TempDir(), b.TempDir()
	payload := bytes.Repeat([]byte("x"), size)
	writeTree := func(root string, body []byte, mtime time.Time) {
		for i := 0; i < files; i++ {
			group := i / filesPerDir
			folder := filepath.Join(root, fmt.Sprintf("tree-%d", group/64), "packages", fmt.Sprintf("package-%03d", group), "lib", "src")
			if i%filesPerDir == 0 {
				if err := os.MkdirAll(folder, 0700); err != nil {
					b.Fatal(err)
				}
			}
			name := filepath.Join(folder, fmt.Sprintf("item-%03d.dat", i%filesPerDir))
			if err := os.WriteFile(name, body, 0600); err != nil {
				b.Fatal(err)
			}
			if !mtime.IsZero() {
				if err := os.Chtimes(name, mtime, mtime); err != nil {
					b.Fatal(err)
				}
			}
		}
	}
	writeTree(source, payload, time.Time{})
	manifest, _, err := Scan(ctx, source, nil, true, workers, nil, nil)
	if err != nil {
		b.Fatal(err)
	}
	var mu sync.Mutex
	var verify, apply time.Time
	cfg := &Config{ID: ID(), Name: "benchmark", Code: "benchmark-paired-code", Parallel: workers, Projects: map[string]Project{}}
	service, err := NewService(data, cfg, nil, 0, false, func(name string, value any) {
		progress, ok := value.(Progress)
		if name != "progress" || !ok || progress.Done != 0 {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		switch progress.Phase {
		case "verify":
			verify = time.Now()
		case "apply":
			apply = time.Now()
		}
	})
	if err != nil {
		b.Fatal(err)
	}
	defer service.Close()
	client := NewClient(fmt.Sprintf("127.0.0.1:%d", service.Port()), cfg.Code)
	defer client.Close()
	if _, err = client.Connect(ctx, nil); err != nil {
		b.Fatal(err)
	}
	client.Info.Capabilities["multipath"] = false
	var transferTime, verifyTime, applyTime time.Duration
	b.SetBytes(int64(files * size))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		target := filepath.Join(targets, fmt.Sprint(i))
		if err := os.Mkdir(target, 0700); err != nil {
			b.Fatal(err)
		}
		targetManifest := Manifest{}
		if overwrite {
			writeTree(target, bytes.Repeat([]byte("o"), size), time.Now().Add(-time.Hour))
			var err error
			targetManifest, _, err = Scan(ctx, target, nil, true, workers, nil, nil)
			if err != nil {
				b.Fatal(err)
			}
		}
		service.Mu.Lock()
		cfg.Projects["project"] = Project{Path: target}
		service.Mu.Unlock()
		plan, err := BuildPlanMode(manifest, targetManifest, []string{""}, false, true)
		if err != nil {
			b.Fatal(err)
		}
		var job struct{ ID string }
		if err = client.Call(ctx, http.MethodPost, "/jobs", Request{Kind: "project", Project: "project", Direction: "push", Plan: plan}, &job, ""); err != nil {
			b.Fatal(err)
		}
		if err = service.Approve(job.ID, ""); err != nil {
			b.Fatal(err)
		}
		status, _ := service.Status(job.ID)
		mu.Lock()
		verify, apply = time.Time{}, time.Time{}
		mu.Unlock()
		started := time.Now()
		b.StartTimer()
		result, err := Transfer(ctx, client, job.ID, source, data, plan, "push", status["grant"].(string), nil, workers, nil, nil)
		b.StopTimer()
		if err != nil || len(result.Results) != 0 {
			b.Fatalf("transfer error %v, %d failed actions", err, len(result.Results))
		}
		mu.Lock()
		if !verify.IsZero() && !apply.IsZero() {
			transferTime += verify.Sub(started)
			verifyTime += apply.Sub(verify)
			applyTime += time.Since(apply)
		}
		mu.Unlock()
	}
	b.ReportMetric(float64(transferTime.Milliseconds())/float64(b.N), "transfer-ms/op")
	b.ReportMetric(float64(verifyTime.Milliseconds())/float64(b.N), "verify-ms/op")
	b.ReportMetric(float64(applyTime.Milliseconds())/float64(b.N), "apply-ms/op")
}

func TestSizedBufferPoolTryAcquireIsBounded(t *testing.T) {
	pool := newSizedBufferPool(32, 2)
	first, releaseFirst, ok := pool.tryAcquire()
	if !ok || len(*first) != 32 {
		t.Fatalf("first tryAcquire = %v %d", ok, len(*first))
	}
	second, releaseSecond, ok := pool.tryAcquire()
	if !ok || second == first {
		t.Fatalf("second tryAcquire did not return a distinct buffer: ok=%v same=%v", ok, second == first)
	}
	if _, _, ok := pool.tryAcquire(); ok {
		t.Fatal("tryAcquire exceeded the pool slot budget")
	}
	releaseFirst()
	reused, releaseReused, ok := pool.tryAcquire()
	if !ok || reused != first {
		t.Fatalf("released buffer was not reused: ok=%v same=%v", ok, reused == first)
	}
	releaseReused()
	releaseSecond()
}
