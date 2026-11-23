package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestPushMirrorRestore(t *testing.T) {
	a, b, data, s, c := fixture(t)
	put(t, a, "中文/one.txt", "new")
	put(t, b, "old.txt", "old")
	put(t, b, "中文/one.txt", "before")
	os.MkdirAll(filepath.Join(a, "empty"), 0700)
	p := plan(t, a, b, []string{""}, true)
	var response struct {
		ID string `json:"id"`
	}
	e := c.Call(context.Background(), "POST", "/jobs", Request{Project: "project", Direction: "push", Plan: p, Requester: "Sender", RequestID: ID()}, &response, "")
	if e != nil {
		t.Fatal(e)
	}
	if e = c.Upload(context.Background(), response.ID, "中文/one.txt", a, p.Source["中文/one.txt"], "unapproved", false, nil); e == nil {
		t.Fatal("unapproved upload accepted")
	}
	if e = s.Approve(response.ID, ""); e != nil {
		t.Fatal(e)
	}
	status, _ := s.Status(response.ID)
	// report 由多个 worker goroutine 并发调用，测试侧必须自己加锁收集。
	var reportMu sync.Mutex
	events := []Progress{}
	result, e := Transfer(context.Background(), c, response.ID, a, filepath.Join(t.TempDir(), "sender"), p, "push", status["grant"].(string), nil, 16, nil, func(p Progress) {
		reportMu.Lock()
		events = append(events, p)
		reportMu.Unlock()
	})
	if e != nil || result.State != "complete" {
		t.Fatalf("transfer: %v %v", result, e)
	}
	if !Equivalent(manifest(t, a), manifest(t, b)) {
		t.Fatal("mirror mismatch")
	}
	record := filepath.Join(data, "backups", response.ID, "journal.json")
	if _, e = Restore(context.Background(), record, false, nil); e != nil {
		t.Fatal(e)
	}
	body, _ := os.ReadFile(filepath.Join(b, "中文/one.txt"))
	if string(body) != "before" {
		t.Fatal("restore lost original")
	}
	if _, e = os.Stat(filepath.Join(b, "old.txt")); e != nil {
		t.Fatal(e)
	}
}

func TestResumeFinalizationUsesSlashSeparatedNestedPath(t *testing.T) {
	rootPath := t.TempDir()
	root, err := OpenSafeRoot(rootPath)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()

	name := ".git/objects/pack/pack-34822a2479071ac0ce775117f0341e0fe4c4a09b.pack"
	contents := []byte("git pack payload")
	part, marker := resumeNames(name)
	if err := RootWrite(context.Background(), root, part, bytes.NewReader(contents), 0600); err != nil {
		t.Fatal(err)
	}
	expected := Entry{Kind: "file", Size: int64(len(contents)), SHA: HashPtr(Digest(contents))}
	result, err := finalizeResume(context.Background(), root, name, expected, false, part, marker)
	if err != nil {
		t.Fatalf("finalize nested slash path: %v", err)
	}
	if !result.Complete || result.Offset != expected.Size || result.SHA != expected.Hash() {
		t.Fatalf("unexpected finalize result: %+v", result)
	}
	file, err := root.Open(filepath.FromSlash(name))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	actual, err := io.ReadAll(file)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(actual, contents) {
		t.Fatalf("finalized file content = %q, want %q", actual, contents)
	}
}

func TestLargeUploadResumesFromDurableChunkOffset(t *testing.T) {
	source, target, _, service, client := fixture(t)
	const name = "large.bin"
	contents := bytes.Repeat([]byte("lps-resume-check-"), (resumeLargeThreshold+17)/(17))
	if err := os.WriteFile(filepath.Join(source, name), contents, 0600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(source, name))
	if err != nil {
		t.Fatal(err)
	}
	entry := Entry{Kind: "file", Size: info.Size(), MTime: info.ModTime().UnixNano(), SHA: HashPtr(Digest(contents))}
	p, err := BuildPlan(Manifest{name: entry}, Manifest{}, []string{""}, false)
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
	grant := status["grant"].(string)
	ctx, cancel := context.WithCancel(context.Background())
	firstChunk := false
	err = client.Upload(ctx, response.ID, name, source, entry, grant, false, func(n int64) {
		if n >= resumeChunkBytes {
			firstChunk = true
			cancel()
		}
	})
	if err == nil || !firstChunk {
		t.Fatalf("upload was not interrupted after a confirmed chunk: err=%v firstChunk=%t", err, firstChunk)
	}
	cancel()
	stagePath, err := StageDir(target, response.ID)
	if err != nil {
		t.Fatal(err)
	}
	part, _ := resumeNames(name)
	partial, err := os.OpenFile(filepath.Join(stagePath, part), os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := partial.Write([]byte("torn chunk tail")); err != nil {
		partial.Close()
		t.Fatal(err)
	}
	if err := partial.Close(); err != nil {
		t.Fatal(err)
	}
	if err := client.Upload(context.Background(), response.ID, name, source, entry, grant, false, nil); err != nil {
		t.Fatalf("resumed upload: %v", err)
	}
	var state resumeOffsetReply
	if err := client.Call(context.Background(), http.MethodGet, "/jobs/"+response.ID+"/offset?path="+name, nil, &state, grant); err != nil {
		t.Fatal(err)
	}
	if !state.Complete || state.Offset != entry.Size || state.SHA != entry.Hash() {
		t.Fatalf("unexpected completed offset: %+v", state)
	}
	if err := client.Upload(context.Background(), response.ID, name, source, entry, grant, false, nil); err != nil {
		t.Fatalf("idempotent completed upload: %v", err)
	}
	service.Mu.Lock()
	job := service.Jobs[response.ID]
	service.Mu.Unlock()
	if err := service.Commit(job); err != nil {
		t.Fatalf("commit resumed upload: %v", err)
	}
	actual, err := os.ReadFile(filepath.Join(target, name))
	if err != nil || !bytes.Equal(actual, contents) {
		t.Fatalf("committed file does not match source: %v", err)
	}
}

func TestLargeDownloadResumesFromDurableChunkOffset(t *testing.T) {
	local, remote, _, service, client := fixture(t)
	const name = "large-pull.bin"
	contents := bytes.Repeat([]byte("lps-download-resume-"), (resumeLargeThreshold+20)/(20))
	if err := os.WriteFile(filepath.Join(remote, name), contents, 0600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(remote, name))
	if err != nil {
		t.Fatal(err)
	}
	entry := Entry{Kind: "file", Size: info.Size(), MTime: info.ModTime().UnixNano(), SHA: HashPtr(Digest(contents))}
	p, err := BuildPlan(Manifest{name: entry}, Manifest{}, []string{""}, false)
	if err != nil {
		t.Fatal(err)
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
	stage := filepath.Join(local, ".lps-transfer-"+response.ID)
	if err := os.Mkdir(stage, 0700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	firstChunk := false
	err = client.Download(ctx, response.ID, name, stage, entry, grant, func(n int64) {
		if n >= resumeChunkBytes {
			firstChunk = true
			cancel()
		}
	})
	if err == nil || !firstChunk {
		t.Fatalf("download was not interrupted after a confirmed chunk: err=%v firstChunk=%t", err, firstChunk)
	}
	cancel()
	part, _ := resumeNames(name)
	partial, err := os.OpenFile(filepath.Join(stage, part), os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := partial.Write([]byte("torn chunk tail")); err != nil {
		partial.Close()
		t.Fatal(err)
	}
	if err := partial.Close(); err != nil {
		t.Fatal(err)
	}
	if err := client.Download(context.Background(), response.ID, name, stage, entry, grant, nil); err != nil {
		t.Fatalf("resumed download: %v", err)
	}
	root, err := OpenSafeRoot(stage)
	if err != nil {
		t.Fatal(err)
	}
	actual, err := RootHash(context.Background(), root, name)
	root.Close()
	if err != nil || actual != entry.Hash() {
		t.Fatalf("downloaded content hash differs: %v", err)
	}
}

func TestPullSelected(t *testing.T) {
	local, remote, data, s, c := fixture(t)
	put(t, local, "keep.txt", "keep")
	put(t, remote, "results/a.txt", "result")
	p := plan(t, remote, local, []string{"results/a.txt"}, false)
	var response struct {
		ID string `json:"id"`
	}
	e := c.Call(context.Background(), "POST", "/jobs", Request{Project: "project", Direction: "pull", Plan: p, Requester: "Requester"}, &response, "")
	if e != nil {
		t.Fatal(e)
	}
	if e = s.Approve(response.ID, ""); e != nil {
		t.Fatal(e)
	}
	status, _ := s.Status(response.ID)
	senderData := filepath.Join(data, "requester")
	os.MkdirAll(senderData, 0700)
	_, e = Transfer(context.Background(), c, response.ID, local, senderData, p, "pull", status["grant"].(string), nil, 16, nil, nil)
	if e != nil {
		t.Fatal(e)
	}
	body, _ := os.ReadFile(filepath.Join(local, "results/a.txt"))
	if string(body) != "result" {
		t.Fatal("pull missing")
	}
	body, _ = os.ReadFile(filepath.Join(local, "keep.txt"))
	if string(body) != "keep" {
		t.Fatal("unselected content changed")
	}
}

func TestFastFolderBatchAndBulkRestore(t *testing.T) {
	if testing.Short() {
		t.Skip("端到端文件夹批量与整树替换：完整档运行")
	}
	a, b, data, s, c := fixture(t)
	folder := filepath.Join(a, "Bundle")
	os.MkdirAll(folder, 0700)
	for i := 0; i < 300; i++ {
		put(t, folder, fmt.Sprintf("nested/f-%03d.txt", i), strings.Repeat("content", i%20))
	}
	os.MkdirAll(filepath.Join(folder, "empty"), 0700)
	m, _, e := Scan(context.Background(), folder, nil, true, 16, nil, nil)
	if e != nil {
		t.Fatal(e)
	}
	source := Manifest{"Bundle": Entry{Kind: "dir"}}
	for name, v := range m {
		source["Bundle/"+name] = v
	}
	p, e := BuildPlan(source, Manifest{}, []string{"Bundle"}, false)
	if e != nil {
		t.Fatal(e)
	}
	var response struct {
		ID string `json:"id"`
	}
	e = c.Call(context.Background(), "POST", "/jobs", Request{Direction: "push", Kind: "single-directory", Directory: "Bundle", Plan: p, Fast: true}, &response, "")
	if e != nil {
		t.Fatal(e)
	}
	if e = s.Approve(response.ID, b); e != nil {
		t.Fatal(e)
	}
	state, _ := s.Status(response.ID)
	_, e = Transfer(context.Background(), c, response.ID, a, t.TempDir(), p, "push", state["grant"].(string), nil, 16, nil, nil)
	if e != nil {
		t.Fatal(e)
	}
	if !Equivalent(manifest(t, folder), manifest(t, filepath.Join(b, "Bundle"))) {
		t.Fatal("folder mismatch")
	}
	if _, e = Restore(context.Background(), filepath.Join(data, "backups", response.ID, "journal.json"), false, nil); e != nil {
		t.Fatal(e)
	}
	if _, e = os.Stat(filepath.Join(b, "Bundle")); !os.IsNotExist(e) {
		t.Fatal("bulk restore did not remove folder")
	}
}

func TestParallelChunkUploadResumesAndCommits(t *testing.T) {
	source, target, _, service, client := fixture(t)
	entry := writeParallelTestFile(t, source, "large.bin", resumeLargeThreshold+Chunk)
	job, grant := approvedChunkJob(t, service, target, "push", Manifest{"large.bin": entry})
	paths := testTransferPaths(t, client, 4)
	defer paths.Close()

	// Persist one chunk, then verify that the parallel sender resumes from the
	// receiver's acknowledged bitmap rather than retransmitting it.
	file, err := os.Open(filepath.Join(source, "large.bin"))
	if err != nil {
		t.Fatal(err)
	}
	chunk := make([]byte, parallelChunkBytes)
	if _, err := file.ReadAt(chunk, 0); err != nil {
		file.Close()
		t.Fatal(err)
	}
	file.Close()
	route := "/jobs/" + job.ID + "/file?path=" + url.QueryEscape("large.bin") + "&offset=0&total=" + strconv.FormatInt(entry.Size, 10) + "&range=1"
	response, nonce, err := client.request(context.Background(), http.MethodPut, route, bytes.NewReader(chunk), int64(len(chunk)), Digest(chunk), grant, "")
	if err != nil {
		t.Fatal(err)
	}
	var ack parallelChunkAck
	if err := client.response(response, nonce, &ack); err != nil || !ack.ChunkComplete {
		t.Fatalf("persist initial chunk: ack=%+v err=%v", ack, err)
	}
	service.Mu.Lock()
	oldState := job.RangeStates["large.bin"]
	delete(job.RangeStates, "large.bin")
	service.Mu.Unlock()
	// Losing process state closes OS handles too. Only checkpointed offsets
	// should survive; an uncheckpointed chunk is safely retransmitted.
	oldState.mu.Lock()
	oldState.closeFiles()
	oldState.mu.Unlock()

	var progressMu sync.Mutex
	var progress int64
	if err := client.uploadParallelChunks(context.Background(), paths, job.ID, "large.bin", source, entry, grant, false, func(n int64) {
		progressMu.Lock()
		progress += n
		progressMu.Unlock()
	}); err != nil {
		t.Fatal(err)
	}
	progressMu.Lock()
	gotProgress := progress
	progressMu.Unlock()
	if gotProgress != entry.Size {
		t.Fatalf("progress = %d, want %d", gotProgress, entry.Size)
	}
	if err := service.Commit(job); err != nil {
		t.Fatal(err)
	}
	actual, err := RootHash(context.Background(), mustOpenRoot(t, target), "large.bin")
	if err != nil || actual != entry.Hash() {
		t.Fatalf("committed file hash mismatch: %q %v", actual, err)
	}
}

func TestOverlayLargeUploadUsesParallelChunksOnItsTunnel(t *testing.T) {
	source, target, _, service, client := fixture(t)
	client.overlay = true
	entry := writeParallelTestFile(t, source, "large.bin", resumeLargeThreshold+Chunk)
	job, grant := approvedChunkJob(t, service, target, "push", Manifest{"large.bin": entry})
	paths, err := DiscoverTransferPaths(context.Background(), client)
	if err != nil {
		t.Fatal(err)
	}
	if paths == nil || len(paths.paths) != 1 || paths.paths[0].client != client {
		t.Fatalf("overlay transfer routes = %+v, want one route on the control tunnel", paths)
	}
	defer paths.Close()
	paths.SetConcurrency(4)
	if workers := parallelWorkerCount(paths); workers != 4 {
		t.Fatalf("parallel workers = %d, want 4", workers)
	}

	var progressMu sync.Mutex
	var progress int64
	if err := client.Upload(context.Background(), job.ID, "large.bin", source, entry, grant, false, func(n int64) {
		progressMu.Lock()
		progress += n
		progressMu.Unlock()
	}, paths); err != nil {
		t.Fatal(err)
	}
	progressMu.Lock()
	gotProgress := progress
	progressMu.Unlock()
	if gotProgress != entry.Size {
		t.Fatalf("progress = %d, want %d", gotProgress, entry.Size)
	}
	if err := service.Commit(job); err != nil {
		t.Fatal(err)
	}
	root := mustOpenRoot(t, target)
	defer root.Close()
	actual, err := RootHash(context.Background(), root, "large.bin")
	if err != nil || actual != entry.Hash() {
		t.Fatalf("committed file hash mismatch: %q %v", actual, err)
	}
}

func TestParallelChunkDownloadWritesAndVerifiesOutOfOrderChunks(t *testing.T) {
	_, source, _, service, client := fixture(t)
	entry := writeParallelTestFile(t, source, "large.bin", resumeLargeThreshold+Chunk)
	job, grant := approvedChunkJob(t, service, source, "pull", Manifest{"large.bin": entry})
	paths := testTransferPaths(t, client, 4)
	defer paths.Close()
	stage := t.TempDir()
	var progressMu sync.Mutex
	var progress int64
	if err := client.downloadParallelChunks(context.Background(), paths, job.ID, "large.bin", stage, entry, grant, func(n int64) {
		progressMu.Lock()
		progress += n
		progressMu.Unlock()
	}); err != nil {
		t.Fatal(err)
	}
	got, err := RootHash(context.Background(), mustOpenRoot(t, stage), "large.bin")
	if err != nil || got != entry.Hash() {
		t.Fatalf("downloaded file hash mismatch: %q %v", got, err)
	}
	progressMu.Lock()
	gotProgress := progress
	progressMu.Unlock()
	if gotProgress != entry.Size {
		t.Fatalf("progress = %d, want %d", gotProgress, entry.Size)
	}
}

func TestControlRequestsAutomaticallyFailOverToAnAvailablePath(t *testing.T) {
	_, _, _, _, client := fixture(t)
	failed := newClient("127.0.0.1:1", client.Key, nil)
	failed.Fingerprint = client.Pin()
	pool := &TransferPaths{
		control: client, remoteID: client.Info.ID, known: map[string]bool{}, slots: make(chan struct{}, 2), next: 1,
		paths: []*transferPath{
			{client: client, eligible: true, active: true},
			{client: failed, eligible: true, active: true},
		},
	}
	defer pool.Close()
	client.BindTransferPaths(pool)
	defer client.BindTransferPaths(nil)
	var info Info
	if err := client.Call(context.Background(), http.MethodGet, "/info", nil, &info, ""); err != nil {
		t.Fatalf("control request did not fail over: %v", err)
	}
	if info.ID != client.Info.ID || pool.Count() != 1 {
		t.Fatalf("fallback result has wrong identity or path state: id=%q active=%d", info.ID, pool.Count())
	}
}

func TestTransferPathInventoryTracksInterfaceChanges(t *testing.T) {
	control := newClient("10.0.0.2:31415", Key("test"), net.ParseIP("10.0.0.1"))
	defer control.Close()
	secondary := newClient("192.168.2.2:31415", Key("test"), net.ParseIP("192.168.2.1"))
	defer secondary.Close()
	primaryLocal := NetworkPath{InterfaceIndex: 1, Address: "10.0.0.1", Prefix: "10.0.0.0/24"}
	primaryRemote := NetworkPath{InterfaceIndex: 2, Address: "10.0.0.2", Prefix: "10.0.0.0/24"}
	secondaryLocal := NetworkPath{InterfaceIndex: 3, Address: "192.168.2.1", Prefix: "192.168.2.0/24"}
	secondaryRemote := NetworkPath{InterfaceIndex: 4, Address: "192.168.2.2", Prefix: "192.168.2.0/24"}
	pool := &TransferPaths{
		control: control,
		paths: []*transferPath{
			{client: control, local: primaryLocal, remote: primaryRemote, eligible: true, active: true},
			{client: secondary, local: secondaryLocal, remote: secondaryRemote, eligible: true, active: true},
		},
		known: map[string]bool{
			pathKey(primaryLocal, primaryRemote):     true,
			pathKey(secondaryLocal, secondaryRemote): true,
		},
	}

	// Windows can assign new interface indices after an adapter reconnects while
	// its address remains the same. Keep that route and refresh its identity.
	primaryLocal.InterfaceIndex = 11
	primaryRemote.InterfaceIndex = 12
	secondaryLocal.InterfaceIndex = 13
	secondaryRemote.InterfaceIndex = 14
	pool.refreshPathInventory(
		[]NetworkPath{primaryLocal, secondaryLocal},
		[]NetworkPath{primaryRemote, secondaryRemote},
	)
	if len(pool.paths) != 2 || pool.paths[0].local.InterfaceIndex != 11 || pool.paths[1].remote.InterfaceIndex != 14 {
		t.Fatalf("interface indices were not refreshed: %+v", pool.paths)
	}
	if !pool.known[pathKey(secondaryLocal, secondaryRemote)] {
		t.Fatal("refreshed route was not re-indexed")
	}

	pool.refreshPathInventory([]NetworkPath{primaryLocal}, []NetworkPath{primaryRemote})
	if len(pool.paths) != 1 || pool.paths[0].client != control {
		t.Fatalf("disappeared route was not retired: %+v", pool.paths)
	}
	if len(pool.known) != 1 || !pool.known[pathKey(primaryLocal, primaryRemote)] {
		t.Fatalf("retired route remained in the known-path index: %+v", pool.known)
	}
}

func TestTransferPathSchedulerPrefersHigherMeasuredThroughput(t *testing.T) {
	control := newClient("127.0.0.1:31415", Key("test"), nil)
	fast := newClient("10.0.0.2:31415", Key("test"), net.ParseIP("10.0.0.1"))
	slow := newClient("192.168.2.2:31415", Key("test"), net.ParseIP("192.168.2.1"))
	defer control.Close()
	defer fast.Close()
	defer slow.Close()
	pool := &TransferPaths{
		control: control,
		slots:   make(chan struct{}, 2),
		next:    1,
		paths: []*transferPath{
			{client: fast, active: true, eligible: true, bytesPerSecond: 100 * 1024 * 1024},
			{client: slow, active: true, eligible: true, bytesPerSecond: 10 * 1024 * 1024},
		},
	}
	client, release, err := pool.AcquireBytes(context.Background(), 8*1024*1024)
	if err != nil {
		t.Fatal(err)
	}
	if client != fast {
		release(nil)
		t.Fatal("scheduler ignored the faster network path")
	}
	release(nil)
	if pool.paths[0].inFlightBytes != 0 {
		t.Fatalf("route load was not released: %+v", pool.paths[0])
	}
}

func TestUnmeasuredWirelessPathGetsExploration(t *testing.T) {
	control := newClient("127.0.0.1:31415", Key("test"), nil)
	wired := newClient("10.0.0.2:31415", Key("test"), net.ParseIP("10.0.0.1"))
	wifi := newClient("192.168.2.2:31415", Key("test"), net.ParseIP("192.168.2.1"))
	defer control.Close()
	defer wired.Close()
	defer wifi.Close()
	pool := &TransferPaths{
		control: control,
		slots:   make(chan struct{}, 2),
		paths: []*transferPath{
			{client: wired, active: true, eligible: true, bytesPerSecond: 100 * 1024 * 1024, local: NetworkPath{InterfaceName: "Ethernet"}},
			{client: wifi, active: true, eligible: true, bytesPerSecond: 0, local: NetworkPath{InterfaceName: "Wi-Fi", Wireless: true}},
		},
	}
	client, release, err := pool.AcquireBytes(context.Background(), 8*1024*1024)
	if err != nil {
		t.Fatal(err)
	}
	if client != wifi {
		release(nil)
		t.Fatal("wireless path did not receive its scheduling preference")
	}
	release(nil)

	pool.paths[1].bytesPerSecond = 40 * 1024 * 1024
	client, release, err = pool.AcquireBytes(context.Background(), 8*1024*1024)
	if err != nil {
		t.Fatal(err)
	}
	if client != wired {
		release(nil)
		t.Fatal("badly degraded wireless path should fall back to wired")
	}
	release(nil)
}

// With two unmeasured routes of equal capacity the scheduler must explore the
// wired one first; a static wireless bonus would have picked Wi-Fi instead.
func TestUnmeasuredWiredPathPreferredOverWireless(t *testing.T) {
	control := newClient("127.0.0.1:31415", Key("test"), nil)
	wired := newClient("10.0.0.2:31415", Key("test"), net.ParseIP("10.0.0.1"))
	wifi := newClient("192.168.2.2:31415", Key("test"), net.ParseIP("192.168.2.1"))
	defer control.Close()
	defer wired.Close()
	defer wifi.Close()
	pool := &TransferPaths{
		control: control,
		slots:   make(chan struct{}, 2),
		paths: []*transferPath{
			{client: wifi, active: true, eligible: true, bytesPerSecond: 0, local: NetworkPath{InterfaceName: "Wi-Fi", Wireless: true}},
			{client: wired, active: true, eligible: true, bytesPerSecond: 0, local: NetworkPath{InterfaceName: "Ethernet"}},
		},
	}
	client, release, err := pool.AcquireBytes(context.Background(), 8*1024*1024)
	if err != nil {
		t.Fatal(err)
	}
	if client != wired {
		release(nil)
		t.Fatal("scheduler preferred an unmeasured wireless path over a wired one")
	}
	release(nil)
}

func TestWirelessInterfaceDetection(t *testing.T) {
	for _, name := range []string{"Wi-Fi", "WLAN", "Wireless LAN adapter", "无线网络连接"} {
		if networkNameRank(name) <= networkNameRank("Ethernet") {
			t.Fatalf("wireless interface %q was not ranked above wired", name)
		}
		if !wirelessInterfaceName(name) {
			t.Fatalf("wireless interface %q was not detected", name)
		}
	}
	if wirelessInterfaceName("Ethernet 2") {
		t.Fatal("wired interface classified as wireless")
	}
}

func TestRemoteWirelessDoesNotCancelLocalWirelessPreference(t *testing.T) {
	control := newClient("127.0.0.1:31415", Key("test"), nil)
	wired := newClient("10.0.0.2:31415", Key("test"), net.ParseIP("10.0.0.1"))
	wifi := newClient("192.168.2.2:31415", Key("test"), net.ParseIP("192.168.2.1"))
	defer control.Close()
	defer wired.Close()
	defer wifi.Close()
	remoteWiFi := NetworkPath{InterfaceName: "Wi-Fi", Wireless: true}
	pool := &TransferPaths{
		control: control,
		slots:   make(chan struct{}, 2),
		paths: []*transferPath{
			{client: wired, active: true, eligible: true, bytesPerSecond: 100 * 1024 * 1024, local: NetworkPath{InterfaceName: "Ethernet"}, remote: remoteWiFi},
			{client: wifi, active: true, eligible: true, bytesPerSecond: 0, local: NetworkPath{InterfaceName: "Wi-Fi", Wireless: true}, remote: remoteWiFi},
		},
	}
	client, release, err := pool.AcquireBytes(context.Background(), 8*1024*1024)
	if err != nil {
		t.Fatal(err)
	}
	if client != wifi {
		release(nil)
		t.Fatal("local Wi-Fi lost its preference because the remote endpoint is wireless")
	}
	release(nil)
}

func TestRemoteMultiHomedWirelessGetsPreference(t *testing.T) {
	control := newClient("127.0.0.1:31415", Key("test"), nil)
	wifi := newClient("10.0.0.2:31415", Key("test"), net.ParseIP("10.0.0.1"))
	wired := newClient("192.168.2.2:31415", Key("test"), net.ParseIP("192.168.2.1"))
	defer control.Close()
	defer wifi.Close()
	defer wired.Close()
	localWiFi := NetworkPath{InterfaceName: "Wi-Fi", Wireless: true}
	pool := &TransferPaths{
		control:              control,
		slots:                make(chan struct{}, 2),
		preferRemoteWireless: true,
		paths: []*transferPath{
			{client: wired, active: true, eligible: true, bytesPerSecond: 100 * 1024 * 1024, local: localWiFi, remote: NetworkPath{InterfaceName: "Ethernet"}},
			{client: wifi, active: true, eligible: true, bytesPerSecond: 0, local: localWiFi, remote: NetworkPath{InterfaceName: "Wi-Fi", Wireless: true}},
		},
	}
	client, release, err := pool.AcquireBytes(context.Background(), 8*1024*1024)
	if err != nil {
		t.Fatal(err)
	}
	if client != wifi {
		release(nil)
		t.Fatal("multi-homed receiver's Wi-Fi route did not receive preference")
	}
	release(nil)
}

func TestTransferPathSchedulerUsesLatencyForShortJobs(t *testing.T) {
	control := newClient("127.0.0.1:31415", Key("test"), nil)
	fast := newClient("10.0.0.2:31415", Key("test"), net.ParseIP("10.0.0.1"))
	lowRTT := newClient("192.168.2.2:31415", Key("test"), net.ParseIP("192.168.2.1"))
	defer control.Close()
	defer fast.Close()
	defer lowRTT.Close()
	pool := &TransferPaths{
		control: control,
		slots:   make(chan struct{}, 2),
		paths: []*transferPath{
			{client: fast, active: true, eligible: true, bytesPerSecond: 100 * 1024 * 1024, latency: 200 * time.Millisecond},
			{client: lowRTT, active: true, eligible: true, bytesPerSecond: 50 * 1024 * 1024, latency: time.Millisecond},
		},
	}
	client, release, err := pool.AcquireBytes(context.Background(), 8*1024*1024)
	if err != nil {
		t.Fatal(err)
	}
	if client != lowRTT {
		release(nil)
		t.Fatal("scheduler ignored lower completion time for a short transfer")
	}
	release(nil)
}

func TestTransferPathSchedulerUsesLinkCapacityPrior(t *testing.T) {
	control := newClient("127.0.0.1:31415", Key("test"), nil)
	wired := newClient("10.0.0.2:31415", Key("test"), net.ParseIP("10.0.0.1"))
	wifi := newClient("192.168.2.2:31415", Key("test"), net.ParseIP("192.168.2.1"))
	defer control.Close()
	defer wired.Close()
	defer wifi.Close()
	pool := &TransferPaths{
		control: control,
		slots:   make(chan struct{}, 2),
		paths: []*transferPath{
			{client: wired, active: true, eligible: true, capacity: 100_000_000 / 8, latency: time.Millisecond},
			{client: wifi, active: true, eligible: true, capacity: 1_000_000_000 / 8, latency: 5 * time.Millisecond},
		},
	}
	client, release, err := pool.AcquireBytes(context.Background(), 8*1024*1024)
	if err != nil {
		t.Fatal(err)
	}
	if client != wifi {
		release(nil)
		t.Fatal("scheduler chose a 100 Mbit wired path over a 1 Gbit Wi-Fi path")
	}
	release(nil)
}

func TestPathCapacityUsesBottleneckLink(t *testing.T) {
	wired := NetworkPath{SpeedBits: 100_000_000}
	wifi := NetworkPath{SpeedBits: 1_000_000_000}
	if got, want := pathCapacity(wired, wifi), float64(100_000_000/8); got != want {
		t.Fatalf("capacity = %v, want %v", got, want)
	}
	if got, want := pathCapacity(wifi, wifi), float64(1_000_000_000/8); got != want {
		t.Fatalf("capacity = %v, want %v", got, want)
	}
	if got := pathCapacity(NetworkPath{}, NetworkPath{}); got != 0 {
		t.Fatalf("unknown capacity = %v", got)
	}
}

func TestMultipathCandidatesAllowSameRemoteInterface(t *testing.T) {
	wired := NetworkPath{InterfaceIndex: 1, Address: "192.168.1.10", SpeedBits: 100_000_000}
	wifi := NetworkPath{InterfaceIndex: 2, Address: "192.168.1.11", SpeedBits: 1_000_000_000}
	remote := NetworkPath{InterfaceIndex: 10, Address: "192.168.1.20", SpeedBits: 1_000_000_000}
	primary := pathKey(wired, remote)
	candidates := buildPathCandidates([]NetworkPath{wired, wifi}, []NetworkPath{remote}, map[string]bool{primary: true})
	if len(candidates) != 1 || candidates[0].local.InterfaceIndex != wifi.InterfaceIndex {
		t.Fatalf("expected the second local adapter to the shared remote Wi-Fi, got %+v", candidates)
	}
}

func TestBulkSwapsFullyReplacedExistingSubtree(t *testing.T) {
	if testing.Short() {
		t.Skip("端到端整树替换已有子树：完整档运行")
	}
	source, target, data, service, client := fixture(t)
	put(t, target, "keep.txt", "outside tree")
	put(t, target, "dir/unchanged.txt", "same content")
	put(t, source, "dir/unchanged.txt", "same content")
	put(t, target, "dir/target-only.txt", "target extra")
	for i := 0; i < 12; i++ {
		name := fmt.Sprintf("dir/file%02d.txt", i)
		put(t, target, name, strings.Repeat("old content\n", 64))
		put(t, source, name, strings.Repeat(fmt.Sprintf("new content %d\n", i), 64))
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
	if _, err := Transfer(context.Background(), client, response.ID, source, data, p, "push", grant, nil, 16, nil, nil); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 12; i++ {
		name := fmt.Sprintf("dir/file%02d.txt", i)
		want, _ := os.ReadFile(filepath.Join(source, filepath.FromSlash(name)))
		got, err := os.ReadFile(filepath.Join(target, filepath.FromSlash(name)))
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("swapped file %s mismatch: %v", name, err)
		}
	}
	if got, err := os.ReadFile(filepath.Join(target, "keep.txt")); err != nil || string(got) != "outside tree" {
		t.Fatalf("unrelated target content changed: %q %v", got, err)
	}
	if got, err := os.ReadFile(filepath.Join(target, "dir", "unchanged.txt")); err != nil || string(got) != "same content" {
		t.Fatalf("unchanged target content changed: %q %v", got, err)
	}
	if got, err := os.ReadFile(filepath.Join(target, "dir", "target-only.txt")); err != nil || string(got) != "target extra" {
		t.Fatalf("target-only content was lost: %q %v", got, err)
	}
	raw, err := os.ReadFile(filepath.Join(data, "backups", response.ID, "journal.json"))
	if err != nil {
		t.Fatal(err)
	}
	var journal Journal
	if err := json.Unmarshal(raw, &journal); err != nil {
		t.Fatal(err)
	}
	if !journal.BulkSwap || journal.Bulk != "dir" || journal.State != "complete" {
		t.Fatalf("expected completed bulk swap journal, got %+v", journal)
	}
}

func TestBulkSwapHonorsMirrorDeletes(t *testing.T) {
	if testing.Short() {
		t.Skip("端到端整树替换与镜像删除：完整档运行")
	}
	source, target, data, service, client := fixture(t)
	put(t, target, "dir/one.txt", "old")
	put(t, target, "dir/remove.txt", "remove me")
	put(t, source, "dir/one.txt", "new")
	p, err := BuildPlan(manifest(t, source), manifest(t, target), []string{""}, true)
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
	if _, err := Transfer(context.Background(), client, response.ID, source, data, p, "push", grant, nil, 16, nil, nil); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(target, "dir", "one.txt")); err != nil || string(got) != "new" {
		t.Fatalf("copied file mismatch: %q %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(target, "dir", "remove.txt")); !os.IsNotExist(err) {
		t.Fatalf("mirror delete was not applied: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(data, "backups", response.ID, "journal.json"))
	if err != nil {
		t.Fatal(err)
	}
	var journal Journal
	if err := json.Unmarshal(raw, &journal); err != nil {
		t.Fatal(err)
	}
	if !journal.BulkSwap || journal.Bulk != "dir" {
		t.Fatalf("expected mirror bulk swap, got %+v", journal)
	}
}

func TestBulkSwapFallsBackWhenTargetContainsLink(t *testing.T) {
	if testing.Short() {
		t.Skip("端到端整树替换的回退路径：完整档运行")
	}
	source, target, data, service, client := fixture(t)
	put(t, target, "dir/keep.txt", "old")
	put(t, source, "dir/keep.txt", "new")
	outside := t.TempDir()
	put(t, outside, "secret.txt", "secret")
	makeDirLink(t, outside, filepath.Join(target, "dir", "linked"))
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
	if _, err := Transfer(context.Background(), client, response.ID, source, data, p, "push", grant, nil, 16, nil, nil); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(target, "dir", "keep.txt")); err != nil || string(got) != "new" {
		t.Fatalf("target file mismatch: %q %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(target, "dir", "linked")); err != nil {
		t.Fatalf("link was lost: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(data, "backups", response.ID, "journal.json"))
	if err != nil {
		t.Fatal(err)
	}
	var journal Journal
	if err := json.Unmarshal(raw, &journal); err != nil {
		t.Fatal(err)
	}
	if journal.BulkSwap {
		t.Fatal("bulk swap must not replace a tree containing a skipped link")
	}
}

func TestBulkPromotesNewSubtreeWithExistingTarget(t *testing.T) {
	source, target, data, service, client := fixture(t)
	put(t, target, "existing.txt", "keep me")
	for i := 0; i < 32; i++ {
		put(t, source, fmt.Sprintf("newdir/file%02d.txt", i), fmt.Sprintf("new content %d\n", i))
	}
	p, err := BuildPlan(manifest(t, source), manifest(t, target), []string{""}, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Target) == 0 {
		t.Fatal("test requires a non-empty target")
	}
	for _, action := range p.Actions {
		if action.Path != "newdir" && !strings.HasPrefix(action.Path, "newdir/") {
			t.Fatalf("unexpected action outside newdir: %+v", action)
		}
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
	if got, err := os.ReadFile(filepath.Join(target, "existing.txt")); err != nil || string(got) != "keep me" {
		t.Fatalf("existing target file changed: %q %v", got, err)
	}
	for i := 0; i < 32; i++ {
		name := fmt.Sprintf("newdir/file%02d.txt", i)
		want, _ := os.ReadFile(filepath.Join(source, filepath.FromSlash(name)))
		got, err := os.ReadFile(filepath.Join(target, filepath.FromSlash(name)))
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("bulk promoted file %s mismatch: %v", name, err)
		}
	}
}
