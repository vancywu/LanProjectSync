package engine

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestClientIdleConnTimeoutBelowServerIdleTimeout(t *testing.T) {
	c := newClient("127.0.0.1:47831", []byte("0123456789abcdef"), nil)
	defer c.Close()
	tr, ok := c.HTTP.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("unexpected transport type: %T", c.HTTP.Transport)
	}
	if tr.IdleConnTimeout >= 120*time.Second {
		t.Fatalf("client IdleConnTimeout=%v must stay below server IdleTimeout 120s", tr.IdleConnTimeout)
	}
}

func TestOverlayTransferPathsAndWorkersCapped(t *testing.T) {
	key := []byte("0123456789abcdef")
	overlay := &Client{
		Address: "100.64.0.10:47831",
		Key:     key,
		overlay: true,
		Info: Info{
			ID:           "peer-overlay",
			Parallel:     32,
			Capabilities: map[string]bool{"multipath": true, "parallel_chunks": true},
		},
	}
	paths, err := DiscoverTransferPaths(context.Background(), overlay)
	if err != nil {
		t.Fatal(err)
	}
	if paths == nil {
		t.Fatal("expected overlay TransferPaths, got nil")
	}
	defer paths.Close()
	if got := cap(paths.slots); got != overlayMaxConcurrency {
		t.Fatalf("overlay slot capacity=%d, want %d", got, overlayMaxConcurrency)
	}
	if got := effectiveTransferWorkers(overlay, 32); got != overlayMaxConcurrency {
		t.Fatalf("effectiveTransferWorkers(overlay, 32)=%d, want %d", got, overlayMaxConcurrency)
	}
	paths.SetConcurrency(32)
	if got := parallelWorkerCount(paths); got != overlayMaxConcurrency {
		t.Fatalf("parallelWorkerCount after SetConcurrency(32)=%d, want %d", got, overlayMaxConcurrency)
	}
	paths.SetConcurrency(2)
	if got := parallelWorkerCount(paths); got != 2 {
		t.Fatalf("parallelWorkerCount after SetConcurrency(2)=%d, want 2", got)
	}

	lan := &Client{
		Address: "192.168.1.20:47831",
		Key:     key,
		Info:    Info{ID: "peer-lan", Parallel: 32},
	}
	if got := effectiveTransferWorkers(lan, 32); got != 32 {
		t.Fatalf("effectiveTransferWorkers(lan, 32)=%d, want 32", got)
	}
}

func TestUseControlPathDeadlineDoesNotPoisonDataRoute(t *testing.T) {
	key := []byte("0123456789abcdef")
	c1 := newClient("127.0.0.1:47831", key, nil)
	c2 := newClient("127.0.0.1:47832", key, nil)
	defer c1.Close()
	defer c2.Close()

	paths := &TransferPaths{
		control: c1,
		slots:   make(chan struct{}, 4),
		paths: []*transferPath{
			{client: c1, active: true},
			{client: c2, active: true},
		},
	}

	pollCtx, cancel := context.WithTimeout(context.Background(), 25*time.Millisecond)
	defer cancel()
	calls := 0
	err := useControlPath(pollCtx, c1, paths, func(*Client) error {
		calls++
		<-pollCtx.Done()
		return pollCtx.Err()
	})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected context.DeadlineExceeded, got %v", err)
	}
	if calls != 1 {
		t.Fatalf("expected 1 attempt on expired caller context, got %d", calls)
	}
	for i, path := range paths.paths {
		if !path.active || path.failures != 0 || !path.cooldownUntil.IsZero() {
			t.Fatalf("path %d falsely penalized on control deadline: active=%v failures=%d cooldown=%v", i, path.active, path.failures, path.cooldownUntil)
		}
	}

	if got := classifyPathError(context.Canceled); got != pathErrorNone {
		t.Fatalf("classifyPathError(context.Canceled)=%v, want pathErrorNone", got)
	}

	sole := &TransferPaths{
		control: c1,
		slots:   make(chan struct{}, 2),
		paths:   []*transferPath{{client: c1, active: true}},
	}
	_, release, acquireErr := sole.AcquireBytes(context.Background(), 1024)
	if acquireErr != nil {
		t.Fatal(acquireErr)
	}
	release(io.EOF)
	if !sole.paths[0].active || !sole.paths[0].cooldownUntil.IsZero() {
		t.Fatalf("sole path cooled down unnecessarily: active=%v cooldown=%v", sole.paths[0].active, sole.paths[0].cooldownUntil)
	}
}

func TestProbeKnownProtectsBusyAndSoleRoutes(t *testing.T) {
	key := []byte("0123456789abcdef")
	cBusy := newClient("127.0.0.1:1", key, nil)
	cRecent := newClient("127.0.0.1:2", key, nil)
	cDead := newClient("127.0.0.1:3", key, nil)
	defer cBusy.Close()
	defer cRecent.Close()
	defer cDead.Close()

	stale := time.Now().Add(-20 * time.Second)
	multi := &TransferPaths{
		control:  cBusy,
		remoteID: "peer",
		slots:    make(chan struct{}, 4),
		paths: []*transferPath{
			{client: cBusy, active: true, inFlight: 1, lastProbe: stale},
			{client: cRecent, active: true, inFlight: 0, lastProbe: stale, lastSampleAt: time.Now().Add(-2 * time.Second)},
			{client: cDead, active: true, inFlight: 0, lastProbe: stale},
		},
	}
	multi.probeKnown(context.Background())

	if !multi.paths[0].active || multi.paths[0].failures != 0 {
		t.Fatalf("busy active route was probed/degraded: active=%v failures=%d", multi.paths[0].active, multi.paths[0].failures)
	}
	if !multi.paths[1].active || multi.paths[1].failures != 0 {
		t.Fatalf("recently sampled active route was degraded: active=%v failures=%d", multi.paths[1].active, multi.paths[1].failures)
	}
	if multi.paths[2].active || multi.paths[2].failures != 1 {
		t.Fatalf("idle unreachable secondary route was not marked inactive: active=%v failures=%d", multi.paths[2].active, multi.paths[2].failures)
	}

	sole := &TransferPaths{
		control:  cDead,
		remoteID: "peer",
		slots:    make(chan struct{}, 2),
		paths:    []*transferPath{{client: cDead, active: true, lastProbe: stale}},
	}
	sole.probeKnown(context.Background())
	if !sole.paths[0].active {
		t.Fatal("sole path marked inactive after probe failure")
	}
}

func TestPrepareCompactJobInlineDigestMatchesDiskFile(t *testing.T) {
	tinyReq := Request{Kind: "project", Direction: "push"}
	path, length, digest, encoding, cleanup, err := prepareCompactJob(context.Background(), tinyReq)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	if encoding != "" && encoding != "gzip" {
		t.Fatalf("unexpected compact job encoding=%q", encoding)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	diskDigest, err := hashTempFileContext(context.Background(), f)
	_ = f.Close()
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() != length || diskDigest != digest {
		t.Fatalf("tiny mismatch: size=%d/%d digest=%s/%s", length, info.Size(), digest, diskDigest)
	}

	actions := make([]Action, 200)
	source := make(map[string]Entry, 200)
	sampleHash := HashPtr("0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef")
	for i := range actions {
		name := fmt.Sprintf("dir/sub/file-%04d.txt", i)
		entry := Entry{Kind: "file", Size: 128, MTime: 1000 + int64(i), SHA: sampleHash}
		source[name] = entry
		actions[i] = Action{Op: "copy", Path: name, After: &entry}
	}
	bigReq := Request{Kind: "project", Direction: "push", Plan: Plan{Source: source, Actions: actions}}
	gPath, gLen, gDigest, gEnc, gCleanup, err := prepareCompactJob(context.Background(), bigReq)
	if err != nil {
		t.Fatal(err)
	}
	defer gCleanup()
	if gEnc != "gzip" {
		t.Fatalf("expected gzip encoding for repetitive plan, got %q", gEnc)
	}
	gf, err := os.Open(gPath)
	if err != nil {
		t.Fatal(err)
	}
	defer gf.Close()
	gDiskDigest, err := hashTempFileContext(context.Background(), gf)
	if err != nil {
		t.Fatal(err)
	}
	if gDiskDigest != gDigest {
		t.Fatalf("gzip digest mismatch: inline=%s disk=%s", gDigest, gDiskDigest)
	}
	if _, err := gf.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	zr, err := gzip.NewReader(gf)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(io.Discard, zr); err != nil {
		_ = zr.Close()
		t.Fatal(err)
	}
	_ = zr.Close()
	if gLen <= 0 {
		t.Fatalf("invalid compact job length=%d", gLen)
	}
}

func TestRecordParallelOffsetConcurrentFlushAndFinalize(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()

	chunk0 := bytes.Repeat([]byte("A"), parallelChunkBytes)
	chunk1 := bytes.Repeat([]byte("B"), parallelChunkBytes)
	fullSum := sha256.New()
	fullSum.Write(chunk0)
	fullSum.Write(chunk1)
	wantSHA := hex.EncodeToString(fullSum.Sum(nil))

	entry := Entry{Kind: "file", Size: 2 * parallelChunkBytes, MTime: 42, SHA: HashPtr(wantSHA)}
	state := &parallelChunkState{}
	state.mu.Lock()
	if err := initializeParallelState(root, state, "job-parallel", "nested/big.bin", entry); err != nil {
		state.mu.Unlock()
		t.Fatal(err)
	}
	dataFile := state.data
	state.mu.Unlock()
	defer func() {
		state.flushMu.Lock()
		state.mu.Lock()
		state.closeFiles()
		state.mu.Unlock()
		state.flushMu.Unlock()
	}()

	if _, err := dataFile.WriteAt(chunk0, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := dataFile.WriteAt(chunk1, parallelChunkBytes); err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	errs := make(chan error, 3)
	stopPoll := make(chan struct{})
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stopPoll:
				return
			default:
				state.mu.Lock()
				_ = parallelStateReply(state)
				state.mu.Unlock()
			}
		}
	}()
	for _, off := range []int64{0, parallelChunkBytes} {
		offset := off
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _, recErr := recordParallelOffset(context.Background(), root, state, "nested/big.bin", entry, offset, false)
			errs <- recErr
		}()
	}
	for i := 0; i < 2; i++ {
		if recErr := <-errs; recErr != nil {
			close(stopPoll)
			wg.Wait()
			t.Fatal(recErr)
		}
	}
	close(stopPoll)
	wg.Wait()

	state.mu.Lock()
	finalized, finalHash := state.finalized, state.finalHash
	state.mu.Unlock()
	if !finalized || finalHash != wantSHA {
		t.Fatalf("expected finalized SHA=%s, got finalized=%v sha=%s", wantSHA, finalized, finalHash)
	}
	if _, err := root.Stat("nested/big.bin"); err != nil {
		t.Fatalf("finalized file missing: %v", err)
	}
}

func TestRootWriteStageBatchDirCacheAndStaleReplace(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()

	verifiedDirs := make(map[string]struct{})
	// Pre-populate one stale entry to ensure fallback remove + reopen succeeds.
	if err := root.MkdirAll("sub/a", 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fmt.Sprintf("%s/sub/a/item0.txt", root.Name()), []byte("stale"), 0600); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 10; i++ {
		name := fmt.Sprintf("sub/a/item%d.txt", i)
		payload := fmt.Sprintf("fresh-%d", i)
		if err := rootWriteStage(context.Background(), root, name, bytes.NewBufferString(payload), 0600, verifiedDirs); err != nil {
			t.Fatal(err)
		}
		got, readErr := os.ReadFile(fmt.Sprintf("%s/%s", root.Name(), name))
		if readErr != nil || string(got) != payload {
			t.Fatalf("file %s content=%q err=%v, want %q", name, string(got), readErr, payload)
		}
	}
	if _, cached := verifiedDirs[filepath.FromSlash("sub/a")]; !cached {
		t.Fatalf("expected %q to be cached in verifiedDirs", filepath.FromSlash("sub/a"))
	}
}

func TestAtomicTransferProgressMonotonicAndClamped(t *testing.T) {
	var reportMu sync.Mutex
	var events []Progress
	tracker := &atomicTransferProgress{
		total:   1000,
		started: time.Now().Add(-time.Second),
		report: func(p Progress) {
			reportMu.Lock()
			events = append(events, p)
			reportMu.Unlock()
		},
	}
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 50; i++ {
				tracker.tick(10, "a")
				tracker.tick(-2, "a")
			}
		}()
	}
	wg.Wait()
	tracker.tick(tracker.total-tracker.done.Load(), "")

	reportMu.Lock()
	defer reportMu.Unlock()
	if len(events) == 0 {
		t.Fatal("expected at least one progress event")
	}
	var prev int64
	for _, ev := range events {
		if ev.Done < prev || ev.Done > tracker.total {
			t.Fatalf("non-monotonic or out-of-range progress event: prev=%d curr=%d", prev, ev.Done)
		}
		prev = ev.Done
	}
	if last := events[len(events)-1]; last.Done != tracker.total {
		t.Fatalf("final Done=%d, want %d", last.Done, tracker.total)
	}
}

func TestReceivedBatchAndPersistInterruptedConcurrency(t *testing.T) {
	stageDir := t.TempDir()
	stageRoot, err := os.OpenRoot(stageDir)
	if err != nil {
		t.Fatal(err)
	}
	defer stageRoot.Close()

	dataDir := t.TempDir()
	names := make([]string, 32)
	hashes := make([]string, 32)
	source := make(map[string]Entry, 32)
	copyMap := make(map[string]*Entry, 32)
	for i := range names {
		name := fmt.Sprintf("batch/file-%02d.txt", i)
		names[i] = name
		hashes[i] = fmt.Sprintf("%064x", i+1)
		if err := os.MkdirAll(filepath.Join(stageDir, "batch"), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(stageDir, "batch", fmt.Sprintf("file-%02d.txt", i)), []byte("payload"), 0600); err != nil {
			t.Fatal(err)
		}
		e := Entry{Kind: "file", Size: 7, MTime: 100}
		source[name] = e
		copyEntry := e
		copyMap[name] = &copyEntry
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	job := &Job{
		ID:        "job-concurrent",
		State:     "interrupted",
		Resumable: true,
		Root:      t.TempDir(),
		Created:   1000,
		Touched:   time.Now(),
		Ctx:       ctx,
		Cancel:    cancel,
		Req:       Request{Kind: "single-file", Filename: "batch.bin", Direction: "push", Plan: Plan{Source: source}},
		Copy:      copyMap,
		Verified:  make(map[string]string),
	}
	svc := &Service{
		Data: dataDir,
		Jobs: map[string]*Job{job.ID: job},
	}

	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 10; i++ {
				svc.receivedBatch(job, names, hashes, stageRoot)
			}
		}()
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 5; i++ {
				if err := svc.persistInterrupted(job.ID); err != nil {
					errs <- err
					return
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	if _, err := os.Stat(svc.interruptedFile(job.ID)); err != nil {
		t.Fatalf("interrupted record file missing: %v", err)
	}

	svc.Finish(job, "complete", "ok")
	if _, err := os.Stat(filepath.Join(dataDir, "incoming.json")); err != nil {
		t.Fatalf("incoming.json missing after Finish: %v", err)
	}
	if err := svc.ClearHistory(); err != nil {
		t.Fatalf("ClearHistory failed: %v", err)
	}
}

func BenchmarkAtomicTransferProgressTick(b *testing.B) {
	tracker := &atomicTransferProgress{
		total:   int64(b.N) * 65536,
		started: time.Now(),
	}
	b.ReportAllocs()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			tracker.tick(65536, "folder/asset.bin")
		}
	})
}

func BenchmarkPrepareCompactJob(b *testing.B) {
	actions := make([]Action, 2000)
	source := make(map[string]Entry, 2000)
	sampleHash := HashPtr("0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef")
	for i := range actions {
		name := fmt.Sprintf("assets/level-%02d/mesh-%04d.uasset", i%20, i)
		entry := Entry{Kind: "file", Size: 4096, MTime: 1700000000 + int64(i), SHA: sampleHash}
		source[name] = entry
		actions[i] = Action{Op: "copy", Path: name, After: &entry}
	}
	req := Request{Kind: "project", Direction: "push", Plan: Plan{Source: source, Actions: actions}}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _, _, _, cleanup, err := prepareCompactJob(context.Background(), req)
		if err != nil {
			b.Fatal(err)
		}
		cleanup()
	}
}

func BenchmarkRootWriteStageBatch(b *testing.B) {
	root, err := os.OpenRoot(b.TempDir())
	if err != nil {
		b.Fatal(err)
	}
	defer root.Close()
	payload := []byte("small-project-file")
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		verifiedDirs := make(map[string]struct{})
		for j := 0; j < 20; j++ {
			name := fmt.Sprintf("b%d/dir-%d/file-%d.txt", i, j/5, j)
			if err := rootWriteStage(context.Background(), root, name, bytes.NewReader(payload), 0600, verifiedDirs); err != nil {
				b.Fatal(err)
			}
		}
	}
}

func TestPollRemoteStatusIgnoresStaleTransferProgress(t *testing.T) {
	_, _, _, s, c := fixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	job := &Job{
		ID:       ID(),
		State:    "transferring",
		Progress: Progress{TaskID: "req-1", Phase: "transfer", Done: 50, Total: 100, Updated: Now()},
		Ctx:      ctx,
		Cancel:   cancel,
	}
	s.Mu.Lock()
	s.Jobs[job.ID] = job
	s.Mu.Unlock()

	var reportedMu sync.Mutex
	var reported []Progress
	report := func(p Progress) {
		reportedMu.Lock()
		reported = append(reported, p)
		reportedMu.Unlock()
	}

	pollCtx, pollCancel := context.WithCancel(context.Background())
	var remoteMu sync.Mutex
	var remoteErr error
	done := pollRemoteStatus(pollCtx, c, job.ID, NewTransferControl(), report, pollCancel, &remoteMu, &remoteErr)

	time.Sleep(150 * time.Millisecond)
	reportedMu.Lock()
	for _, p := range reported {
		if p.Phase == "transfer" {
			reportedMu.Unlock()
			pollCancel()
			<-done
			t.Fatalf("pollRemoteStatus leaked stale transfer progress: %+v", p)
		}
	}
	reportedMu.Unlock()

	s.Mu.Lock()
	job.State = "applying"
	job.Progress = Progress{Phase: "apply", Done: 1, Total: 2}
	s.Mu.Unlock()

	deadline := time.Now().Add(3 * time.Second)
	seenApply := false
	for time.Now().Before(deadline) {
		reportedMu.Lock()
		for _, p := range reported {
			if p.Phase == "apply" && p.Done == 1 && p.Total == 2 {
				seenApply = true
				break
			}
		}
		reportedMu.Unlock()
		if seenApply {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	pollCancel()
	<-done
	if !seenApply {
		t.Fatal("pollRemoteStatus did not forward receiver apply progress")
	}
}

func TestAtomicTransferProgressWindowedSpeedReflectsLiveRate(t *testing.T) {
	t0 := time.Unix(1_700_000_000, 0)
	tracker := &atomicTransferProgress{
		total:   500 << 20,
		started: t0.Add(-10 * time.Second),
	}
	const mib = int64(1 << 20)
	if speed := tracker.windowSpeed(t0, 0); speed != 0 {
		t.Fatalf("initial windowSpeed = %v, want 0", speed)
	}
	// Run at 100 MiB/s from t0..t0+2s, then slow down to 10 MiB/s from t0+2s..t0+5s.
	_ = tracker.windowSpeed(t0.Add(1*time.Second), 100*mib)
	_ = tracker.windowSpeed(t0.Add(2*time.Second), 200*mib)
	_ = tracker.windowSpeed(t0.Add(3*time.Second), 210*mib)
	_ = tracker.windowSpeed(t0.Add(4*time.Second), 220*mib)
	got := tracker.windowSpeed(t0.Add(5*time.Second), 230*mib)
	want := float64(10 * mib)
	if got < want*0.95 || got > want*1.05 {
		t.Fatalf("windowSpeed after slowdown = %.0f B/s, want ~%.0f B/s", got, want)
	}
}

func TestReceiveParallelChunkDoesNotBlockOnPeriodicFlush(t *testing.T) {
	stageRoot, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer stageRoot.Close()

	chunk0 := bytes.Repeat([]byte("X"), parallelChunkBytes)
	chunkRest := bytes.Repeat([]byte("Y"), parallelChunkBytes)
	sum := sha256.New()
	sum.Write(chunk0)
	for i := 1; i < 4; i++ {
		sum.Write(chunkRest)
	}
	fullHex := hex.EncodeToString(sum.Sum(nil))
	entry := Entry{Kind: "file", Size: 4 * parallelChunkBytes, MTime: 100, SHA: HashPtr(fullHex)}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	job := &Job{
		ID:          "job-nonblock",
		State:       "approved",
		Grant:       "secret",
		Ctx:         ctx,
		Cancel:      cancel,
		Req:         Request{Direction: "push", Plan: Plan{Source: map[string]Entry{"big.bin": entry}}},
		Copy:        map[string]*Entry{"big.bin": &entry},
		Verified:    map[string]string{},
		Active:      map[string]bool{},
		RangeStates: map[string]*parallelChunkState{},
		RangeActive: map[string]map[int64]bool{},
	}
	svc := &Service{
		Data: t.TempDir(),
		Jobs: map[string]*Job{job.ID: job},
	}

	// Pre-initialize state so this test exercises the steady-state chunk path,
	// then hold flushMu to simulate another worker running FlushFileBuffers.
	state := svc.rangeState(job, "big.bin")
	state.mu.Lock()
	if err := initializeParallelState(stageRoot, state, job.ID, "big.bin", entry); err != nil {
		state.mu.Unlock()
		t.Fatal(err)
	}
	state.checkpointAt = time.Now().Add(-time.Minute) // would trigger shouldFlush -> TryLock
	state.mu.Unlock()
	defer func() {
		state.flushMu.Lock()
		state.mu.Lock()
		state.closeFiles()
		state.mu.Unlock()
		state.flushMu.Unlock()
	}()

	state.flushMu.Lock()
	route := fmt.Sprintf("/jobs/%s/file?path=big.bin&offset=0&total=%d&range=1", job.ID, entry.Size)
	req := httptest.NewRequest(http.MethodPut, route, bytes.NewReader(chunk0))
	req.ContentLength = int64(len(chunk0))
	rec := httptest.NewRecorder()
	errCh := make(chan error, 1)
	go func() {
		errCh <- svc.receiveParallelChunk(rec, req, job, stageRoot, Digest(chunk0))
	}()

	select {
	case recErr := <-errCh:
		state.flushMu.Unlock()
		if recErr != nil {
			t.Fatalf("receiveParallelChunk failed while flushMu held: %v", recErr)
		}
		if rec.Code != http.StatusOK {
			t.Fatalf("status=%d, want 200", rec.Code)
		}
	case <-time.After(2 * time.Second):
		state.flushMu.Unlock()
		t.Fatal("receiveParallelChunk blocked behind held flushMu")
	}

	// Write chunks 1..3 directly before marking the last offset complete so finalization verifies the full 32 MiB SHA-256.
	state.mu.Lock()
	dataFile := state.data
	state.mu.Unlock()
	for i := int64(1); i < 4; i++ {
		off := i * parallelChunkBytes
		if _, writeErr := dataFile.WriteAt(chunkRest, off); writeErr != nil {
			t.Fatalf("write chunk %d failed: %v", i, writeErr)
		}
		if i < 3 {
			if _, _, recErr := recordParallelOffset(context.Background(), stageRoot, state, "big.bin", entry, off, false); recErr != nil {
				t.Fatalf("recordParallelOffset chunk %d failed: %v", i, recErr)
			}
		}
	}
	complete, actual, finErr := recordParallelOffset(context.Background(), stageRoot, state, "big.bin", entry, 3*parallelChunkBytes, false)
	if finErr != nil {
		t.Fatalf("recordParallelOffset final failed: %v", finErr)
	}
	if !complete || actual != fullHex {
		t.Fatalf("got complete=%v sha=%s, want true %s", complete, actual, fullHex)
	}
}

func TestRecordParallelOffsetSkipsContendedPeriodicFlushAndFinalizes(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()

	chunk0 := bytes.Repeat([]byte("A"), parallelChunkBytes)
	chunk1 := bytes.Repeat([]byte("B"), parallelChunkBytes)
	sum := sha256.New()
	sum.Write(chunk0)
	sum.Write(chunk1)
	wantSHA := hex.EncodeToString(sum.Sum(nil))

	entry := Entry{Kind: "file", Size: 2 * parallelChunkBytes, MTime: 42, SHA: HashPtr(wantSHA)}
	state := &parallelChunkState{}
	state.mu.Lock()
	if err := initializeParallelState(root, state, "job-skip-flush", "big.bin", entry); err != nil {
		state.mu.Unlock()
		t.Fatal(err)
	}
	state.checkpointAt = time.Now().Add(-time.Minute)
	dataFile := state.data
	state.mu.Unlock()
	defer func() {
		state.flushMu.Lock()
		state.mu.Lock()
		state.closeFiles()
		state.mu.Unlock()
		state.flushMu.Unlock()
	}()

	if _, err := dataFile.WriteAt(chunk0, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := dataFile.WriteAt(chunk1, parallelChunkBytes); err != nil {
		t.Fatal(err)
	}

	// Simulate contended periodic flush during chunk 0.
	state.flushMu.Lock()
	doneCh := make(chan error, 1)
	go func() {
		complete, _, recErr := recordParallelOffset(context.Background(), root, state, "big.bin", entry, 0, false)
		if recErr == nil && complete {
			recErr = fmt.Errorf("unexpected complete after chunk 0")
		}
		doneCh <- recErr
	}()
	select {
	case recErr := <-doneCh:
		state.flushMu.Unlock()
		if recErr != nil {
			t.Fatal(recErr)
		}
	case <-time.After(2 * time.Second):
		state.flushMu.Unlock()
		t.Fatal("recordParallelOffset blocked on contended periodic flush")
	}

	// Final chunk must wait for flushMu and complete finalization cleanly.
	complete, actual, recErr := recordParallelOffset(context.Background(), root, state, "big.bin", entry, parallelChunkBytes, false)
	if recErr != nil {
		t.Fatalf("final recordParallelOffset error: %v", recErr)
	}
	if !complete || actual != wantSHA {
		t.Fatalf("got complete=%v sha=%s, want true %s", complete, actual, wantSHA)
	}
	if _, err := root.Stat("big.bin"); err != nil {
		t.Fatalf("finalized file missing: %v", err)
	}
}

func TestActivityWatchdogExtendsOnProgressAndFiresRetryableTimeout(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	w := newActivityWatchdog(ctx, 120*time.Millisecond)
	for i := 0; i < 6; i++ {
		time.Sleep(40 * time.Millisecond)
		w.touch()
		if w.ctx.Err() != nil {
			w.stop()
			t.Fatalf("watchdog expired unexpectedly while progress continued at step %d", i)
		}
	}
	w.extend(60 * time.Millisecond)
	select {
	case <-w.ctx.Done():
	case <-time.After(time.Second):
		w.stop()
		t.Fatal("watchdog did not fire after extended idle window elapsed")
	}
	mapped := w.err(ContextError(w.ctx))
	w.stop()
	var netErr net.Error
	if !errors.As(mapped, &netErr) || !netErr.Timeout() {
		t.Fatalf("expected timeout net.Error, got %T (%v)", mapped, mapped)
	}
	if !retryableTransferError(mapped) {
		t.Fatalf("stall timeout error should be retryable: %v", mapped)
	}
	if got := classifyPathError(mapped); got != pathErrorLink {
		t.Fatalf("classifyPathError(stallTimeout) = %v, want pathErrorLink", got)
	}
}

func TestNetworkNameRankExcludesVirtualTunnelAdapters(t *testing.T) {
	for _, excluded := range []string{
		"NetBird",
		"wtun0",
		"WinTun Userspace Tunnel",
		"WireGuard Tunnel",
		"Clash Meta Virtual NIC",
		"mihomo-utun",
		"Tailscale",
		"OpenVPN TAP-Windows6",
		"VMware Network Adapter VMnet8",
	} {
		if rank := networkNameRank(excluded); rank != 0 {
			t.Fatalf("networkNameRank(%q) = %d, want 0 (excluded)", excluded, rank)
		}
	}
	if rank := networkNameRank("Ethernet"); rank <= 0 {
		t.Fatalf("networkNameRank(Ethernet) = %d, want > 0", rank)
	}
	if rank := networkNameRank("Wi-Fi"); rank <= 0 {
		t.Fatalf("networkNameRank(Wi-Fi) = %d, want > 0", rank)
	}
}
