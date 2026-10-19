package engine

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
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

func fixture(t *testing.T) (string, string, string, *Service, *Client) {
	t.Helper()
	base := t.TempDir()
	src := filepath.Join(base, "source")
	dst := filepath.Join(base, "target")
	data := filepath.Join(base, "app")
	os.MkdirAll(src, 0700)
	os.MkdirAll(dst, 0700)
	os.MkdirAll(data, 0700)
	cfg := &Config{ID: ID(), Name: "Receiver", BackupEnabled: true, Code: "paired-integration-code", Parallel: 16, Projects: map[string]Project{"project": {Name: "Project", Path: dst, Excludes: []string{}}}}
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

func TestIncomingJobCanonicalizesWindowsSeparators(t *testing.T) {
	_, _, _, service, _ := fixture(t)
	file := Entry{Kind: "file", Size: 1, SHA: HashPtr(Digest([]byte("x")))}
	dir := Entry{Kind: "dir"}
	req := Request{
		Direction: "push", Project: "project", Kind: "project", Requester: "Sender",
		RequesterID: "sender-id", RequestID: ID(),
		Plan: Plan{
			Source: Manifest{`.git\objects\pack`: dir, `.git\objects\pack\pack-a.idx`: file},
			Target: Manifest{}, Selections: []string{""},
			Actions: []Action{
				{Path: `.git\objects\pack`, Op: "mkdir", After: &dir},
				{Path: `.git\objects\pack\pack-a.idx`, Op: "copy", After: &file},
			},
		},
	}
	id, err := service.Request(req)
	if err != nil {
		t.Fatalf("Windows path separators should be canonicalized: %v", err)
	}
	service.Mu.Lock()
	got := service.Jobs[id].Req.Plan
	service.Mu.Unlock()
	if _, ok := got.Source[".git/objects/pack/pack-a.idx"]; !ok {
		t.Fatal("normalized manifest path is missing")
	}
	if got.Actions[1].Path != ".git/objects/pack/pack-a.idx" {
		t.Fatalf("action path = %q, want canonical slash path", got.Actions[1].Path)
	}
}

func TestIncomingPathNormalizationStillRejectsTraversalAndAliases(t *testing.T) {
	for _, name := range []string{`..\escape`, `folder\..\escape`, `C:\outside`, `\\server\share`} {
		plan := Plan{Source: Manifest{name: {Kind: "dir"}}}
		if err := normalizeWirePlan(&plan); err == nil {
			t.Errorf("unsafe path %q was accepted", name)
		}
	}
	plan := Plan{Source: Manifest{"a/b": {Kind: "dir"}, `a\b`: {Kind: "dir"}}}
	if err := normalizeWirePlan(&plan); err == nil {
		t.Fatal("two wire paths that normalize to the same path were accepted")
	}
}

func TestIncomingWindowsPathsRestoreCanonicalActionOrder(t *testing.T) {
	fileA := Entry{Kind: "file", Size: 1, SHA: HashPtr(Digest([]byte("a")))}
	fileB := Entry{Kind: "file", Size: 1, SHA: HashPtr(Digest([]byte("b")))}
	plan := Plan{
		Source: Manifest{`a\z.txt`: fileA, "a1.txt": fileB},
		Target: Manifest{}, Selections: []string{""},
		// This is the order a Windows sender gets when it sorts raw paths:
		// the backslash sorts after the `1`, but the canonical slash sorts first.
		Actions: []Action{
			{Path: "a1.txt", Op: "copy", After: &fileB},
			{Path: `a\z.txt`, Op: "copy", After: &fileA},
		},
	}
	if err := normalizeWirePlan(&plan); err != nil {
		t.Fatalf("normalize wire plan: %v", err)
	}
	if err := ValidatePlan(plan, false); err != nil {
		t.Fatalf("normalized Windows plan should validate: %v", err)
	}
	if got := plan.Actions[0].Path; got != "a/z.txt" {
		t.Fatalf("first canonical action = %q, want %q", got, "a/z.txt")
	}
}

func TestServicePauseCanOnlyBeResumedByPausingPeer(t *testing.T) {
	activeCtx, activeCancel := context.WithCancel(context.Background())
	service := &Service{Config: &Config{ID: "receiver-id"}, Jobs: map[string]*Job{}}
	jobCtx, jobCancel := context.WithCancel(context.Background())
	job := &Job{
		ID: "job-id", Req: Request{RequesterID: "sender-id"}, State: "transferring",
		Grant: "transfer-grant", Ctx: jobCtx, Cancel: jobCancel,
		Cancels: map[string]context.CancelFunc{"active": activeCancel},
	}
	service.Jobs[job.ID] = job
	if err := service.SetPaused(job.ID, "receiver-id", "", true); err != nil {
		t.Fatal(err)
	}
	select {
	case <-activeCtx.Done():
	default:
		t.Fatal("pausing should interrupt active transfer requests")
	}
	if job.PausedBy != "receiver-id" || job.State != "paused" {
		t.Fatalf("unexpected paused state: by=%q state=%q", job.PausedBy, job.State)
	}
	if err := service.SetPaused(job.ID, "", "transfer-grant", false); err == nil {
		t.Fatal("requester resumed a job paused by the receiver")
	}
	if err := service.SetPaused(job.ID, "receiver-id", "", false); err != nil {
		t.Fatalf("receiver could not resume its own pause: %v", err)
	}
	if err := service.SetPaused(job.ID, "", "transfer-grant", true); err != nil {
		t.Fatalf("requester could not pause the transfer: %v", err)
	}
	if err := service.SetPaused(job.ID, "receiver-id", "", false); err == nil {
		t.Fatal("receiver resumed a job paused by the requester")
	}
	if err := service.SetPaused(job.ID, "", "transfer-grant", false); err != nil {
		t.Fatalf("requester could not resume its own pause: %v", err)
	}
	jobCancel()
}

func TestPauseAndFailHTTPRoutes(t *testing.T) {
	_, _, _, service, client := fixture(t)
	service.Mu.Lock()
	for _, id := range []string{"pause-route", "fail-route"} {
		ctx, cancel := context.WithCancel(context.Background())
		service.Jobs[id] = &Job{
			ID: id, Req: Request{Direction: "push", Kind: "single-file", Filename: "sample.txt", RequesterID: "sender-id"},
			State: "transferring", Grant: "route-grant", Ctx: ctx, Cancel: cancel,
			Active: map[string]bool{}, Cancels: map[string]context.CancelFunc{}, Verified: map[string]string{},
			Copy: map[string]*Entry{},
		}
	}
	service.Mu.Unlock()
	if err := client.Call(context.Background(), "POST", "/jobs/pause-route/pause", nil, nil, "route-grant"); err != nil {
		t.Fatalf("pause route failed: %v", err)
	}
	var paused Status
	if err := client.Call(context.Background(), "GET", "/jobs/pause-route", nil, &paused, ""); err != nil {
		t.Fatal(err)
	}
	if paused.State != "paused" || paused.PausedBy != "sender-id" {
		t.Fatalf("pause route status = %q by %q", paused.State, paused.PausedBy)
	}
	if err := client.Call(context.Background(), "POST", "/jobs/pause-route/resume", nil, nil, "route-grant"); err != nil {
		t.Fatalf("resume route failed: %v", err)
	}
	var resumed Status
	if err := client.Call(context.Background(), "GET", "/jobs/pause-route", nil, &resumed, ""); err != nil {
		t.Fatal(err)
	}
	if resumed.State != "approved" || resumed.PausedBy != "" {
		t.Fatalf("resume route status = %q by %q", resumed.State, resumed.PausedBy)
	}
	if err := client.Call(context.Background(), "POST", "/jobs/fail-route/fail", map[string]string{"message": "mock transfer failure"}, nil, "route-grant"); err != nil {
		t.Fatalf("failure route failed: %v", err)
	}
	var failed Status
	if err := client.Call(context.Background(), "GET", "/jobs/fail-route", nil, &failed, ""); err != nil {
		t.Fatal(err)
	}
	if failed.State != "failed" || failed.Message != "mock transfer failure" {
		t.Fatalf("failure route status = %q (%q)", failed.State, failed.Message)
	}
}

func TestTransferControlCancelsAttemptsAndGatesResume(t *testing.T) {
	control := NewTransferControl()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	attempt, release := control.attemptContext(ctx)
	defer release()
	if err := control.Pause("device-a"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-attempt.Done():
	default:
		t.Fatal("pause did not interrupt the active request")
	}
	if err := control.Resume("device-b"); err == nil {
		t.Fatal("a different device resumed the transfer")
	}
	finished := make(chan error, 1)
	go func() { finished <- control.Wait(ctx) }()
	select {
	case err := <-finished:
		t.Fatalf("paused gate returned before resume: %v", err)
	case <-time.After(25 * time.Millisecond):
	}
	if err := control.Resume("device-a"); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-finished:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("transfer did not resume")
	}
}

func TestCacheReplacesStaleMetadataWithoutGrowingPerVersion(t *testing.T) {
	cache, err := OpenCache(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cache.Close)
	path := "root/project/file"
	unrelatedPath := "root/project/files"
	cache.putBatch([]cacheRecord{
		{pathKey: cachePathKey(path), stamp: "10|1|old-id", hash: strings.Repeat("a", 64)},
		{pathKey: cachePathKey(unrelatedPath), stamp: "10|1|same-id", hash: strings.Repeat("b", 64)},
	})
	cache.putBatch([]cacheRecord{{pathKey: cachePathKey(path), stamp: "12|2|new-id", hash: strings.Repeat("c", 64)}})
	reader := cache.reader()
	defer reader.close()
	if _, ok := reader.get(path, "10|1|old-id"); ok {
		t.Fatal("stale content hash remains after metadata changed")
	}
	if _, ok := reader.get(path, "12|2|new-id"); !ok {
		t.Fatal("new content hash was not saved")
	}
	if _, ok := reader.get(unrelatedPath, "10|1|same-id"); !ok {
		t.Fatal("updating a similarly prefixed path removed an unrelated entry")
	}
}

func TestScopeAndPlanAvoidFullManifestCopies(t *testing.T) {
	manifest := Manifest{"file.txt": {Kind: "file", Size: 1, SHA: HashPtr(strings.Repeat("a", 64))}}
	scoped := Scope(manifest, []string{""})
	scoped["folder/child.txt"] = Entry{Kind: "file", Size: 1, SHA: HashPtr(strings.Repeat("b", 64))}
	if _, ok := manifest["folder/child.txt"]; !ok {
		t.Fatal("whole-project scope unexpectedly copied the manifest")
	}
	selections := []string{""}
	plan, err := BuildPlan(manifest, Manifest{}, selections, false)
	if err != nil {
		t.Fatal(err)
	}
	selections[0] = "changed-after-plan"
	if plan.Selections[0] != "" {
		t.Fatal("plan retained a mutable selection slice")
	}
}

func TestPlanSupportsMillionEntries(t *testing.T) {
	const count = 1_000_001
	source := make(Manifest, count)
	for i := 0; i < count; i++ {
		source[fmt.Sprintf("f%06d", i)] = Entry{Kind: "dir"}
	}
	plan, err := BuildPlan(source, Manifest{}, []string{""}, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Actions) != count {
		t.Fatalf("got %d actions, want %d", len(plan.Actions), count)
	}
	if err := ValidatePlan(plan, false); err != nil {
		t.Fatalf("large plan validation failed: %v", err)
	}
}

func TestCompactJobBodyStreamingRoundTrip(t *testing.T) {
	request := Request{
		Direction: "push", Project: "demo", Kind: "project", Requester: "device",
		RequesterID: "device-id", RequestID: ID(), Excludes: []string{},
		Plan: Plan{
			Source: Manifest{
				"folder":     {Kind: "dir"},
				"folder/a":   {Kind: "file", Size: 3, SHA: HashPtr(Digest([]byte("abc"))), MTime: 42},
				"folder/big": {Kind: "file", Size: 99, MTime: 43},
			},
			Target: Manifest{}, Selections: []string{""},
		},
	}
	path, length, digest, encoding, cleanup, err := prepareCompactJob(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := decodeJobRequest(context.Background(), file, encoding, digest)
	file.Close()
	if err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(path); err != nil || info.Size() != length {
		t.Fatalf("prepared body size mismatch: %v", err)
	}
	if decoded.PlanFormat != "compact-v1" || len(decoded.Plan.Source) != len(request.Plan.Source) || decoded.Plan.Source["folder/a"].Hash() != Digest([]byte("abc")) || decoded.Plan.Source["folder/big"].SHA != nil {
		t.Fatal("streamed job body did not preserve its compact manifest")
	}
}

func TestOperationJournalCanBeIndexedWithoutLoadingAllRecords(t *testing.T) {
	plan := Plan{Actions: []Action{
		{Path: "a", Op: "copy"},
		{Path: "b", Op: "copy"},
		{Path: "c", Op: "delete"},
	}}
	path := filepath.Join(t.TempDir(), "operations.jsonl")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < len(plan.Actions); i++ {
		line, _ := json.Marshal(Intent{Action: i})
		if _, err := file.Write(append(line, '\n')); err != nil {
			t.Fatal(err)
		}
	}
	file.Close()
	index, err := openOperationIndex(path, plan, nil, 3, "")
	if err != nil {
		t.Fatal(err)
	}
	defer index.Close()
	if index.Len() != len(plan.Actions) {
		t.Fatalf("got %d journal records, want %d", index.Len(), len(plan.Actions))
	}
	last, err := index.At(index.Len() - 1)
	if err != nil || last.Action != 2 {
		t.Fatalf("last journal record incorrect: %#v, %v", last, err)
	}
}

func TestScanReadsLargeFlatDirectoryInBoundedPages(t *testing.T) {
	root := t.TempDir()
	const count = 600
	for i := 0; i < count; i++ {
		name := filepath.Join(root, fmt.Sprintf("f%04d", i))
		if err := os.WriteFile(name, nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	manifest, _, err := Scan(context.Background(), root, nil, true, 1, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(manifest) != count {
		t.Fatalf("got %d entries, want %d", len(manifest), count)
	}
}

func TestManifestEndpointStreamsCompressedResponse(t *testing.T) {
	_, target, _, _, client := fixture(t)
	const count = 1200
	for i := 0; i < count; i++ {
		if err := os.WriteFile(filepath.Join(target, fmt.Sprintf("f%04d", i)), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	manifest, _, err := client.Manifest(context.Background(), "project", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(manifest) != count {
		t.Fatalf("got %d manifest entries, want %d", len(manifest), count)
	}
}

func TestLargeJobRequestUsesStreamingWirePath(t *testing.T) {
	_, _, _, service, client := fixture(t)
	const count = 50_000
	source := make(Manifest, count)
	hash := HashPtr(Digest(nil))
	for i := 0; i < count; i++ {
		source[fmt.Sprintf("f%05d", i)] = Entry{Kind: "file", SHA: hash}
	}
	request := Request{Direction: "push", Project: "project", RequestID: ID(), Requester: "sender", RequesterID: "sender-id", Plan: Plan{Source: source, Target: Manifest{}, Selections: []string{""}}}
	var result struct {
		ID string `json:"id"`
	}
	if err := client.Call(context.Background(), http.MethodPost, "/jobs", request, &result, ""); err != nil {
		t.Fatal(err)
	}
	if result.ID == "" {
		t.Fatal("server did not return a job id")
	}
	if _, err := service.Status(result.ID); err != nil {
		t.Fatal(err)
	}
}

func TestValidatePlanRejectsTotalSizeOverflow(t *testing.T) {
	manifest := make(Manifest, 8192)
	hash := strings.Repeat("a", 64)
	for i := 0; i < 8192; i++ {
		manifest[fmt.Sprintf("file-%04d", i)] = Entry{Kind: "file", Size: 1 << 50, SHA: HashPtr(hash)}
	}
	err := ValidatePlan(Plan{Source: manifest, Target: Manifest{}, Selections: []string{""}, Actions: []Action{}}, false)
	if err == nil || !strings.Contains(err.Error(), "总大小") {
		t.Fatalf("expected an overflow error, got %v", err)
	}
}

func TestSummarySaturatesOversizedPlans(t *testing.T) {
	metrics := Summary(Plan{Actions: []Action{
		{Op: "copy", After: &Entry{Kind: "file", Size: int64(1<<63 - 1)}},
		{Op: "copy", After: &Entry{Kind: "file", Size: 1}},
	}})
	if metrics.Bytes != int64(1<<63-1) {
		t.Fatalf("summary byte count overflowed: %d", metrics.Bytes)
	}
}

func plan(t *testing.T, a, b string, selections []string, mirror bool) Plan {
	t.Helper()
	p, e := BuildPlan(manifest(t, a), manifest(t, b), selections, mirror)
	if e != nil {
		t.Fatal(e)
	}
	return p
}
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
	events := []Progress{}
	result, e := Transfer(context.Background(), c, response.ID, a, filepath.Join(t.TempDir(), "sender"), p, "push", status["grant"].(string), nil, 16, nil, func(p Progress) { events = append(events, p) })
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
func TestApprovalDetectsChangedTarget(t *testing.T) {
	a, b, _, s, _ := fixture(t)
	put(t, a, "x", "new")
	put(t, b, "x", "old")
	p := plan(t, a, b, []string{""}, false)
	id, e := s.Request(Request{Project: "project", Direction: "push", Plan: p})
	if e != nil {
		t.Fatal(e)
	}
	put(t, b, "x", "changed")
	if s.Approve(id, "") == nil {
		t.Fatal("changed target approved")
	}
	body, _ := os.ReadFile(filepath.Join(b, "x"))
	if string(body) != "changed" {
		t.Fatal("approval changed files")
	}
}
func TestCancelAndReservedPaths(t *testing.T) {
	for _, path := range []string{"../escape", "a/../b", "a\\b", "C:/x", "NUL", "CON.txt", "COM¹", "dir/LPT9.log", "a/./b"} {
		if _, e := Relative(path); e == nil {
			t.Fatalf("unsafe name accepted %q", path)
		}
	}
	a, b, _, s, c := fixture(t)
	put(t, a, "x", "new")
	p := plan(t, a, b, []string{""}, false)
	id, e := s.Request(Request{Project: "project", Direction: "push", Plan: p})
	if e != nil {
		t.Fatal(e)
	}
	if e = s.Approve(id, ""); e != nil {
		t.Fatal(e)
	}
	status, _ := s.Status(id)
	s.Cancel(id, false)
	if e = c.Upload(context.Background(), id, "x", a, p.Source["x"], status["grant"].(string), false, nil); e == nil {
		t.Fatal("cancelled upload accepted")
	}
	if _, e = os.Stat(filepath.Join(b, "x")); !os.IsNotExist(e) {
		t.Fatal("cancel wrote target")
	}
}

func TestRootedPathsStayInsidePinnedDirectory(t *testing.T) {
	base := t.TempDir()
	project := filepath.Join(base, "project")
	outside := filepath.Join(base, "outside")
	if err := os.Mkdir(project, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(outside, 0700); err != nil {
		t.Fatal(err)
	}
	root, err := OpenSafeRoot(project)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := RootWrite(context.Background(), root, "nested/file.txt", strings.NewReader("inside"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := RootWrite(context.Background(), root, "../outside/escaped.txt", strings.NewReader("escaped"), 0600); err == nil {
		t.Fatal("rooted write accepted a traversal path")
	}
	if _, err := os.Stat(filepath.Join(outside, "escaped.txt")); !os.IsNotExist(err) {
		t.Fatal("rooted write touched outside directory")
	}
	link := filepath.Join(project, "link")
	if err := os.Symlink(outside, link); err == nil {
		if err := RootWrite(context.Background(), root, "link/escaped.txt", strings.NewReader("escaped"), 0600); err == nil {
			t.Fatal("rooted write followed a symlink")
		}
		if _, err := os.Stat(filepath.Join(outside, "escaped.txt")); !os.IsNotExist(err) {
			t.Fatal("symlink write touched outside directory")
		}
	}
}

func TestNonceCacheRejectsReplayAndExpiresEntries(t *testing.T) {
	s := &Service{Nonces: map[string]time.Time{}}
	now := time.Now()
	if err := s.rememberNonce("first", now); err != nil {
		t.Fatal(err)
	}
	if err := s.rememberNonce("first", now.Add(time.Second)); err == nil {
		t.Fatal("replayed nonce accepted")
	}
	s.Mu.Lock()
	s.pruneNoncesLocked(now.Add(nonceLifetime + time.Second))
	s.Mu.Unlock()
	if err := s.rememberNonce("first", now.Add(nonceLifetime+time.Second)); err != nil {
		t.Fatal(err)
	}
	if got := s.Nonces["first"]; !got.Equal(now.Add(nonceLifetime + time.Second)) {
		t.Fatal("expired nonce was not replaced")
	}
}

func TestRequestAuthenticationBindsGrantAndEncoding(t *testing.T) {
	_, _, _, _, client := fixture(t)
	body := []byte(`{}`)
	makeRequest := func(grant, encoding, signedGrant, signedEncoding string) *http.Request {
		t.Helper()
		nonce := ID()
		timestamp := strconv.FormatFloat(Now(), 'f', 6, 64)
		req, err := http.NewRequest(http.MethodGet, "https://"+client.Address+"/info", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.ContentLength = int64(len(body))
		req.Header.Set("X-Time", timestamp)
		req.Header.Set("X-Nonce", nonce)
		req.Header.Set("X-Digest", Digest(body))
		req.Header.Set("X-Auth", requestMAC(client.Key, http.MethodGet, "/info", timestamp, nonce, Digest(body), signedGrant, signedEncoding))
		if grant != "" {
			req.Header.Set("X-Grant", grant)
		}
		if encoding != "" {
			req.Header.Set("Content-Encoding", encoding)
		}
		return req
	}
	for _, tc := range []struct {
		name, grant, encoding string
	}{
		{name: "grant", grant: "substituted-token"},
		{name: "encoding", encoding: "gzip"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res, err := client.HTTP.Do(makeRequest(tc.grant, tc.encoding, "", ""))
			if err != nil {
				t.Fatal(err)
			}
			res.Body.Close()
			if res.StatusCode != http.StatusForbidden {
				t.Fatalf("modified signed header accepted with status %d", res.StatusCode)
			}
		})
	}
}

func TestInvalidPairingAttemptsAreTemporarilyLimited(t *testing.T) {
	s := &Service{AuthFailures: map[string]authFailure{}}
	now := time.Now()
	for i := 0; i < maxAuthFailures; i++ {
		s.recordAuthFailure("192.0.2.10", now)
	}
	if !s.authBlocked("192.0.2.10", now) {
		t.Fatal("repeated invalid pairing attempts were not blocked")
	}
	if s.authBlocked("192.0.2.10", now.Add(authBlockDuration+time.Second)) {
		t.Fatal("authentication block did not expire")
	}
}

func TestDiscoveryStateIsRateLimitedAndBounded(t *testing.T) {
	now := time.Now()
	seen := map[string]time.Time{}
	if !acceptDiscoveryHost(seen, "192.0.2.1", now) {
		t.Fatal("first discovery packet from host rejected")
	}
	if acceptDiscoveryHost(seen, "192.0.2.1", now.Add(discoveryRateLimit/2)) {
		t.Fatal("rapid repeated discovery packet accepted")
	}
	if !acceptDiscoveryHost(seen, "192.0.2.1", now.Add(discoveryRateLimit)) {
		t.Fatal("discovery packet was not accepted after rate limit")
	}
	for i := 1; i < maxDiscoveryHosts; i++ {
		if !acceptDiscoveryHost(seen, fmt.Sprintf("192.0.2.%d", i+1), now) {
			t.Fatalf("discovery source %d was rejected below the host limit", i)
		}
	}
	if acceptDiscoveryHost(seen, "198.51.100.1", now) || len(seen) != maxDiscoveryHosts {
		t.Fatal("discovery source tracking exceeded its fixed limit")
	}
	if !acceptDiscoveryHost(seen, "198.51.100.1", now.Add(time.Minute+time.Second)) {
		t.Fatal("stale source tracking was not pruned")
	}

	peers := make(map[string]Peer, maxDiscoveredPeers)
	for i := 0; i < maxDiscoveredPeers; i++ {
		id := fmt.Sprintf("peer-%04d", i)
		peers[id] = Peer{ID: id, Seen: float64(i)}
	}
	if !makeDiscoveredPeerRoom(peers, "new-peer") || len(peers) != maxDiscoveredPeers-1 {
		t.Fatal("unverified stale peer was not evicted to keep the peer table bounded")
	}
	peers["new-peer"] = Peer{ID: "new-peer", Verified: true}
	for id, peer := range peers {
		peer.Verified = true
		peers[id] = peer
	}
	if makeDiscoveredPeerRoom(peers, "another-peer") {
		t.Fatal("verified peers were evicted to admit an unbounded peer")
	}
}

func TestControlRoutesEnforceBodyLimitAndMethod(t *testing.T) {
	_, _, _, _, client := fixture(t)
	makeRequest := func(method, route string, body []byte) *http.Request {
		t.Helper()
		nonce := ID()
		timestamp := strconv.FormatFloat(Now(), 'f', 6, 64)
		req, err := http.NewRequest(method, "https://"+client.Address+route, bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.ContentLength = int64(len(body))
		req.Header.Set("X-Time", timestamp)
		req.Header.Set("X-Nonce", nonce)
		req.Header.Set("X-Digest", Digest(body))
		req.Header.Set("X-Auth", requestMAC(client.Key, method, route, timestamp, nonce, Digest(body), "", ""))
		return req
	}
	large := bytes.Repeat([]byte("x"), 16*1024+1)
	res, err := client.HTTP.Do(makeRequest(http.MethodGet, "/info", large))
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusBadRequest {
		t.Fatalf("oversized /info body returned %d", res.StatusCode)
	}
	res, err = client.HTTP.Do(makeRequest(http.MethodDelete, "/jobs/unknown/cancel", []byte(`{}`)))
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("DELETE cancel returned %d", res.StatusCode)
	}
}

func TestRequestRejectsUnboundedMetadataBeforeCreatingJob(t *testing.T) {
	_, target, _, service, _ := fixture(t)
	plan := Plan{Source: Manifest{"file.txt": {Kind: "file", Size: 1, SHA: HashPtr(Digest([]byte("x")))}}, Target: Manifest{}, Selections: []string{""}}
	plan, err := BuildPlan(plan.Source, plan.Target, plan.Selections, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, req := range []Request{
		{Project: "project", Direction: "push", Requester: strings.Repeat("x", 241), Plan: plan},
		{Project: "project", Direction: "push", Excludes: make([]string, 257), Plan: plan},
	} {
		if _, err := service.Request(req); err == nil {
			t.Fatal("oversized request metadata accepted")
		}
	}
	if len(service.Jobs) != 0 {
		t.Fatalf("invalid requests created jobs (target %s)", target)
	}
}

func TestLoadConfigRegeneratesMissingPairingCode(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "settings.json"), []byte(`{"id":"device","name":"test","code":""}`), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfig(root, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Code) < 16 || cfg.Code == "" {
		t.Fatal("missing pairing code was not replaced")
	}
	if _, err := NewService(root, &Config{Code: "short"}, nil, 0, false, nil); err == nil {
		t.Fatal("service accepted a weak pairing code")
	}
}
func TestCacheChangedFileAndPlanTamper(t *testing.T) {
	root := t.TempDir()
	cache, e := OpenCache(root)
	if e != nil {
		t.Fatal(e)
	}
	defer cache.Close()
	project := filepath.Join(root, "project")
	os.Mkdir(project, 0700)
	put(t, project, "x", "one")
	a, _, e := Scan(context.Background(), project, nil, false, 16, cache, nil)
	if e != nil {
		t.Fatal(e)
	}
	before, _ := os.Stat(filepath.Join(project, "x"))
	put(t, project, "x", "two")
	os.Chtimes(filepath.Join(project, "x"), before.ModTime(), before.ModTime())
	b, _, e := Scan(context.Background(), project, nil, false, 16, cache, nil)
	if e != nil {
		t.Fatal(e)
	}
	if a["x"].Hash() == b["x"].Hash() {
		t.Fatal("cache trusted rewritten file with restored timestamps")
	}
	p, _ := BuildPlan(a, Manifest{}, []string{""}, false)
	p.Actions[0].Path = "evil"
	if ValidatePlan(p, false) == nil {
		t.Fatal("tampered plan accepted")
	}
}

func TestScanWithCacheFlushesLargeDirectory(t *testing.T) {
	base := t.TempDir()
	project := filepath.Join(base, "project")
	if err := os.MkdirAll(project, 0700); err != nil {
		t.Fatal(err)
	}
	cacheDir := filepath.Join(base, "cache")
	if err := os.MkdirAll(cacheDir, 0700); err != nil {
		t.Fatal(err)
	}
	cache, err := OpenCache(cacheDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cache.Close)

	const count = 2300 // Crosses the cache writer's 2048-record flush boundary.
	for i := 0; i < count; i++ {
		name := filepath.Join(project, fmt.Sprintf("file-%05d.bin", i))
		if err := os.WriteFile(name, []byte("cache flush regression"), 0600); err != nil {
			t.Fatal(err)
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	first, _, err := Scan(ctx, project, nil, false, 16, cache, nil)
	if err != nil {
		t.Fatalf("initial scan did not finish across cache flush: %v", err)
	}
	if len(first) != count {
		t.Fatalf("initial scan found %d entries, want %d", len(first), count)
	}
	second, _, err := Scan(ctx, project, nil, false, 16, cache, nil)
	if err != nil {
		t.Fatalf("cached scan did not finish: %v", err)
	}
	if len(second) != count || !Equivalent(first, second) {
		t.Fatal("cached scan differs from the initial manifest")
	}
}

func TestRollbackPreservesUnrelatedAndModifiedBackupRefused(t *testing.T) {
	a, b, data, s, c := fixture(t)
	put(t, a, "a", "new-a")
	put(t, a, "b", "new-b")
	put(t, b, "a", "old-a")
	put(t, b, "b", "old-b")
	p := plan(t, a, b, []string{""}, false)
	id, e := s.Request(Request{Project: "project", Direction: "push", Plan: p})
	if e != nil {
		t.Fatal(e)
	}
	if e = s.Approve(id, ""); e != nil {
		t.Fatal(e)
	}
	status, _ := s.Status(id)
	if e = c.Upload(context.Background(), id, "a", a, p.Source["a"], status["grant"].(string), false, nil); e != nil {
		t.Fatal(e)
	}
	if e = c.Upload(context.Background(), id, "b", a, p.Source["b"], status["grant"].(string), false, nil); e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithCancel(context.Background())
	_, e = Apply(ctx, b, data, id, p, nil, false, nil, nil, func(v Progress) {
		if v.Phase == "apply" && v.Done == 1 {
			cancel()
		}
	})
	if e == nil {
		t.Fatal("cancel expected")
	}
	body, _ := os.ReadFile(filepath.Join(b, "a"))
	if string(body) != "old-a" {
		t.Fatal("rollback failed")
	}
	body, _ = os.ReadFile(filepath.Join(b, "b"))
	if string(body) != "old-b" {
		t.Fatal("rollback modified untouched file")
	}
}
func TestRequestIdempotencyWrongCodeAndProgress(t *testing.T) {
	a, b, _, s, c := fixture(t)
	put(t, a, "x", "x")
	p := plan(t, a, b, []string{""}, false)
	req := Request{Project: "project", Direction: "push", Plan: p, RequestID: ID(), RequesterID: "sender"}
	id, e := s.Request(req)
	if e != nil {
		t.Fatal(e)
	}
	second, e := s.Request(req)
	if e != nil || second != id {
		t.Fatal("duplicate request created job")
	}
	wrong := NewClient(c.Address, "wrong-code-long")
	defer wrong.Close()
	if _, e = wrong.Connect(context.Background(), nil); e == nil {
		t.Fatal("wrong code accepted")
	}
	var value Progress
	s.Mu.Lock()
	s.Jobs[id].State = "transferring"
	s.Mu.Unlock()
	s.Report(Progress{TaskID: id, Phase: "verify", Done: 2, Total: 4})
	if e = c.Call(context.Background(), "GET", "/progress", nil, &value, ""); e != nil || value.Done != 2 {
		t.Fatal("progress unavailable")
	}
}

type testUpdateProvider struct {
	manifest []byte
	chunk    []byte
	digest   string
}

func (p testUpdateProvider) UpdateManifest() ([]byte, bool) { return p.manifest, len(p.manifest) > 0 }
func (p testUpdateProvider) ReadUpdateChunk(digest string, index int) ([]byte, error) {
	if digest != p.digest || index != 0 {
		return nil, errors.New("not found")
	}
	return p.chunk, nil
}

func TestAuthenticatedUpdatePeerRoutes(t *testing.T) {
	_, _, _, service, client := fixture(t)
	defer client.Close()
	chunk := []byte("verified update fragment")
	digest := strings.Repeat("a", 64)
	service.Updates = testUpdateProvider{manifest: []byte(`{"payload":{"version":"1.0.1"},"signature":"signature"}`), chunk: chunk, digest: digest}
	if _, err := client.Connect(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	manifest, err := client.UpdateManifest(context.Background())
	if err != nil || len(manifest) == 0 {
		t.Fatalf("manifest transfer failed: %v", err)
	}
	got, err := client.UpdateChunk(context.Background(), digest, 0, int64(len(chunk)))
	if err != nil || !bytes.Equal(got, chunk) {
		t.Fatalf("chunk transfer failed: %v", err)
	}
	if _, err := client.UpdateChunk(context.Background(), digest, 1, int64(len(chunk))); err == nil {
		t.Fatal("unavailable chunk was accepted")
	}
}
func TestPlanDigestPreventsCorruptRestore(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "target")
	os.Mkdir(target, 0700)
	put(t, target, "keep", "keep")
	folder := filepath.Join(root, "backup")
	os.Mkdir(folder, 0700)
	p, _ := BuildPlan(Manifest{}, Manifest{}, []string{""}, false)
	body, _ := json.Marshal(p)
	sum := sha256.Sum256(body)
	j := Journal{Format: 3, Root: target, State: "complete", Time: float64(time.Now().Unix()), Digest: hex.EncodeToString(sum[:])}
	AtomicJSON(filepath.Join(folder, "journal.json"), j)
	os.WriteFile(filepath.Join(folder, "plan.json"), []byte(`{}`), 0600)
	os.WriteFile(filepath.Join(folder, "operations.jsonl"), nil, 0600)
	if _, e := Restore(context.Background(), filepath.Join(folder, "journal.json"), false, nil); e == nil {
		t.Fatal("corrupt plan accepted")
	}
	body, _ = os.ReadFile(filepath.Join(target, "keep"))
	if string(body) != "keep" {
		t.Fatal("restore changed files")
	}
}

func TestExcludedChildrenSurviveMirror(t *testing.T) {
	a, b, data, s, c := fixture(t)
	put(t, a, "new.txt", "new")
	put(t, b, "unused/keep.tmp", "keep")
	source, _, e := Scan(context.Background(), a, []string{"*.tmp"}, false, 16, nil, nil)
	if e != nil {
		t.Fatal(e)
	}
	target, _, e := Scan(context.Background(), b, []string{"*.tmp"}, false, 16, nil, nil)
	if e != nil {
		t.Fatal(e)
	}
	p, e := BuildPlan(source, target, []string{""}, true)
	if e != nil {
		t.Fatal(e)
	}
	id, e := s.Request(Request{Project: "project", Direction: "push", Plan: p, Excludes: []string{"*.tmp"}})
	if e != nil {
		t.Fatal(e)
	}
	if e = s.Approve(id, ""); e != nil {
		t.Fatal(e)
	}
	status, _ := s.Status(id)
	if _, e = Transfer(context.Background(), c, id, a, data, p, "push", status["grant"].(string), []string{"*.tmp"}, 16, nil, nil); e != nil {
		t.Fatal(e)
	}
	body, _ := os.ReadFile(filepath.Join(b, "unused/keep.tmp"))
	if string(body) != "keep" {
		t.Fatal("excluded content deleted")
	}
}

func TestFreshSessionRejectsDelayedDisconnectAndHeartbeat(t *testing.T) {
	_, _, _, s, _ := fixture(t)
	identity := func(session string, announce, active bool) map[string]any {
		return map[string]any{"id": "peer", "name": "Peer", "port": float64(49000), "session": session, "announce": announce, "connected": active}
	}
	s.remember(identity(strings.Repeat("a", 32), true, true), "127.0.0.1")
	s.remember(identity(strings.Repeat("b", 32), true, true), "127.0.0.1")
	s.remember(identity(strings.Repeat("a", 32), false, false), "127.0.0.1")
	s.remember(identity(strings.Repeat("a", 32), false, true), "127.0.0.1")
	s.Mu.Lock()
	peer := s.Peers["peer"]
	s.Mu.Unlock()
	if !peer.Connected || peer.Session != strings.Repeat("b", 32) {
		t.Fatal("old session replaced fresh connection")
	}
}
func TestCachedScopeAndLegacyPatterns(t *testing.T) {
	m := Manifest{"deep/a/b.txt": {Kind: "file"}, "deep/a/c.txt": {Kind: "file"}, "other.txt": {Kind: "file"}}
	if len(Scope(m, []string{"deep/a"})) != 2 || len(Scope(m, []string{""})) != 3 {
		t.Fatal("scope selection changed")
	}
	if !Excluded("deep/a/b.txt", []string{"deep/*.txt"}) || !Excluded("deep/a/b.txt", []string{"[!x]*.txt"}) {
		t.Fatal("legacy wildcard mismatch")
	}
	if Excluded("deep/a/b.txt", []string{"*.log"}) {
		t.Fatal("wrong exclusion")
	}
}
func TestOwnedStageCleanupAndTerminalHistory(t *testing.T) {
	_, root, data, s, c := fixture(t)
	id := ID()
	p := Plan{Actions: []Action{}, Source: Manifest{}, Target: Manifest{}, Selections: []string{""}}
	if e := createStage(data, root, id, p); e != nil {
		t.Fatal(e)
	}
	stage, _ := StageDir(root, id)
	put(t, stage, "partial.bin", "incomplete")
	userDir := filepath.Join(root, ".lps-transfer-my-files")
	os.MkdirAll(userDir, 0700)
	put(t, userDir, "keep.txt", "keep")
	CleanupStaleStages(data)
	if _, e := os.Stat(stage); !os.IsNotExist(e) {
		t.Fatal("owned stage retained")
	}
	if _, e := os.Stat(filepath.Join(userDir, "keep.txt")); e != nil {
		t.Fatal("unowned folder was removed")
	}
	scan, _, e := Scan(context.Background(), root, nil, false, 16, nil, nil)
	if e != nil {
		t.Fatal(e)
	}
	if _, ok := scan[".lps-transfer-my-files/keep.txt"]; !ok {
		t.Fatal("unowned folder was hidden")
	}
	source := Manifest{"one.txt": {Kind: "file", Size: 1, SHA: HashPtr(Digest([]byte("x")))}}
	plan, e := BuildPlan(source, Manifest{}, []string{""}, false)
	if e != nil {
		t.Fatal(e)
	}
	var response struct {
		ID string `json:"id"`
	}
	if e = c.Call(context.Background(), "POST", "/jobs", Request{Project: "project", Direction: "push", Plan: plan}, &response, ""); e != nil {
		t.Fatal(e)
	}
	s.Cancel(response.ID, true)
	s.Mu.Lock()
	job := s.Jobs[response.ID]
	if len(job.Req.Plan.Source) != 0 || len(s.Completed) != 1 {
		s.Mu.Unlock()
		t.Fatal("terminal data not released")
	}
	s.Mu.Unlock()
	bytes, e := os.ReadFile(filepath.Join(data, "incoming.json"))
	if e != nil {
		t.Fatal(e)
	}
	var records []JobView
	if json.Unmarshal(bytes, &records) != nil || len(records) != 1 || records[0].State != "rejected" {
		t.Fatal("terminal history not persisted")
	}
}

func TestPairingRejectionNeverAuthenticatesOrPinsPeer(t *testing.T) {
	_, _, _, _, c := fixture(t)
	wrong := NewClient(c.Address, "wrong-code-long")
	defer wrong.Close()
	if _, err := wrong.Connect(context.Background(), nil); !errors.Is(err, ErrPairingRequired) {
		t.Fatalf("pairing hint missing: %v", err)
	}
	if wrong.Pin() != "" || wrong.Info.ID != "" {
		t.Fatal("unverified rejection trusted the server")
	}
	res := &http.Response{StatusCode: 200, Header: http.Header{"X-Proof": []string{strings.Repeat("0", 64)}}, Body: io.NopCloser(bytes.NewReader([]byte(`{"id":"untrusted"}`))), TLS: &tls.ConnectionState{PeerCertificates: []*x509.Certificate{{Raw: []byte("fake-certificate")}}}}
	clean := NewClient(c.Address, "paired-integration-code")
	defer clean.Close()
	var info Info
	if err := clean.response(res, ID(), &info); err == nil || errors.Is(err, ErrPairingRequired) {
		t.Fatal("invalid success proof was accepted as pairing")
	}
	if clean.Pin() != "" || info.ID != "" {
		t.Fatal("invalid proof populated device identity")
	}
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

func mustOpenRoot(t *testing.T, path string) *os.Root {
	t.Helper()
	root, err := OpenSafeRoot(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Close() })
	return root
}
