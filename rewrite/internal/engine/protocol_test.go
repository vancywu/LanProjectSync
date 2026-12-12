package engine

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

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
	s.Cancel(id, false)
	s.Mu.Lock()
	delete(s.Config.Projects, "project")
	s.Mu.Unlock()
	if replay, err := s.Request(req); err != nil || replay != id {
		t.Fatalf("replay of a known request was revalidated against current projects: %q, %v", replay, err)
	}
}

func TestJobSubmissionStopsWhenLinkStalls(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("requires the actual submission idle timeout")
	}
	client := NewClient("127.0.0.1:1", "fixture code")
	t.Cleanup(client.Close)
	client.Info.Capabilities = map[string]bool{"compact_jobs": true}
	client.HTTP.Transport = roundTripperFunc(func(req *http.Request) (*http.Response, error) {
		if _, err := io.Copy(io.Discard, req.Body); err != nil {
			return nil, err
		}
		_ = req.Body.Close()
		<-req.Context().Done()
		return nil, req.Context().Err()
	})
	ctx, cancel := context.WithTimeout(t.Context(), 51*time.Second)
	defer cancel()
	err := client.Call(ctx, http.MethodPost, "/jobs", Request{Project: "project", Direction: "push"}, nil, "")
	var timeout stallTimeoutError
	if !errors.As(err, &timeout) || !IsRetryableTransferError(err) {
		t.Fatalf("stalled submission = %v, want retryable stall timeout", err)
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

func TestAuthenticatedUpdatePeerRoutes(t *testing.T) {
	_, _, _, service, client := fixture(t)
	defer client.Close()
	chunk := []byte("verified update fragment")
	digest := strings.Repeat("a", 64)
	service.Updates = testUpdateProvider{manifest: []byte(`{"payload":{"version":"1.0.1"},"signature":"signature"}`), chunk: chunk, digest: digest}
	if _, err := client.Connect(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	manifest, err := client.UpdateManifest(context.Background(), "lan-project-sync")
	if err != nil || len(manifest) == 0 {
		t.Fatalf("manifest transfer failed: %v", err)
	}
	got, err := client.UpdateChunk(context.Background(), "lan-project-sync", digest, 0, int64(len(chunk)))
	if err != nil || !bytes.Equal(got, chunk) {
		t.Fatalf("chunk transfer failed: %v", err)
	}
	if _, err := client.UpdateChunk(context.Background(), "lan-project-sync", digest, 1, int64(len(chunk))); err == nil {
		t.Fatal("unavailable chunk was accepted")
	}
}

func TestCompactJobPreservesResumeAndExclusions(t *testing.T) {
	_, _, _, service, client := fixture(t)
	service.Mu.Lock()
	service.Config.ResumeEnabled = true
	service.Mu.Unlock()
	if _, err := client.Connect(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	keepSHA := HashPtr(Digest([]byte("keep")))
	skipSHA := HashPtr(Digest([]byte("skip")))
	source := Manifest{
		"keep.txt":          {Kind: "file", Size: 4, SHA: keepSHA},
		"excluded":          {Kind: "dir"},
		"excluded/skip.txt": {Kind: "file", Size: 4, SHA: skipSHA},
	}
	built, err := BuildPlanModeSkippedExcluded(source, Manifest{}, []string{""}, []string{"excluded"}, false, false, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	var res struct {
		ID string `json:"id"`
	}
	req := Request{
		Direction: "push", Project: "project", RequestID: ID(),
		Requester: "sender", RequesterID: "sender-id",
		Resume: true, Plan: built,
	}
	if err := client.Call(context.Background(), http.MethodPost, "/jobs", req, &res, ""); err != nil {
		t.Fatal(err)
	}
	service.Mu.Lock()
	job := service.Jobs[res.ID]
	service.Mu.Unlock()
	if job == nil {
		t.Fatal("compact job missing on server")
	}
	if !job.Req.Resume || !job.Resumable {
		t.Fatalf("compact job dropped resume flag: req.Resume=%t job.Resumable=%t", job.Req.Resume, job.Resumable)
	}
	if len(job.Req.Plan.Exclusions) != 1 || job.Req.Plan.Exclusions[0] != "excluded" {
		t.Fatalf("compact job dropped plan exclusions: %+v", job.Req.Plan.Exclusions)
	}
	if len(job.Req.Plan.Actions) != 1 || job.Req.Plan.Actions[0].Path != "keep.txt" {
		t.Fatalf("compact job plan did not enforce exclusions: %+v", job.Req.Plan.Actions)
	}
}
