package app

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"lanprojectsync/internal/engine"
)

type stalledSyncCall struct {
	http.RoundTripper
	prefix  string
	started chan struct{}
	once    sync.Once
}

func (s *stalledSyncCall) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Method == http.MethodGet && strings.HasPrefix(req.URL.Path, s.prefix) {
		s.once.Do(func() { close(s.started) })
		<-req.Context().Done()
		return nil, context.Cause(req.Context())
	}
	return s.RoundTripper.RoundTrip(req)
}

func TestDisconnectStopsReadingPartialManifest(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	peer := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("{"))
		w.(http.Flusher).Flush()
		close(started)
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	t.Cleanup(peer.Close)
	t.Cleanup(func() { close(release) })
	client := engine.NewClient(strings.TrimPrefix(peer.URL, "https://"), "fixture")
	t.Cleanup(client.Close)
	result := make(chan error, 1)
	go func() {
		_, _, err := client.Manifest(t.Context(), "project", nil)
		result <- err
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("peer did not start sending its manifest")
	}
	client.Close()
	select {
	case err := <-result:
		if !errors.Is(err, engine.ErrPeerDisconnected) {
			t.Fatalf("partial manifest returned %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("closing the peer did not stop the manifest body read")
	}
}

func TestDesktopSyncStopsWhenPeerDisconnects(t *testing.T) {
	for _, test := range []struct {
		phase  string
		prefix string
	}{
		{phase: "preview", prefix: "/manifest/"},
		{phase: "approval", prefix: "/jobs/"},
	} {
		t.Run(test.phase, func(t *testing.T) {
			f := newAgentPushFixture(t)
			a := f.sender
			command := Command{Kind: "project", Project: "local", Remote: "remote", Direction: "push"}
			var previewID string
			if test.phase == "approval" {
				if err := a.prepare(t.Context(), command); err != nil {
					t.Fatal(err)
				}
				previewID = a.preview.ID
			}
			a.mu.Lock()
			generation := a.generation
			client := a.client
			a.mu.Unlock()
			stall := &stalledSyncCall{RoundTripper: client.HTTP.Transport, prefix: test.prefix, started: make(chan struct{})}
			client.HTTP.Transport = stall

			done := make(chan struct{})
			var failure error
			go func() {
				defer close(done)
				failure = a.runTask("同步项目", func(ctx context.Context) error {
					if previewID == "" {
						return a.prepare(ctx, command)
					}
					_, err := a.submit(ctx, previewID)
					return err
				})
			}()
			t.Cleanup(func() {
				_ = a.actionCancelTransfer(Command{})
				<-done
			})
			select {
			case <-stall.started:
			case <-time.After(5 * time.Second):
				t.Fatal("sync did not reach the stalled request")
			}

			a.mu.Lock()
			jobID := a.transferID
			a.mu.Unlock()
			a.disconnectGeneration(generation)
			select {
			case <-done:
			case <-time.After(3 * time.Second):
				t.Fatal("peer disconnect left the desktop task busy")
			}
			if failure == nil || !strings.Contains(failure.Error(), "连接") || errors.Is(failure, engine.ErrCancelled) {
				t.Fatalf("sync error = %v", failure)
			}
			if test.phase == "approval" {
				if jobID == "" {
					t.Fatal("approval had no job to clear")
				}
				ageDisconnectedJob(f, jobID)
				waitReceiverState(t, f, jobID, "cancelled")
			}
			if err := a.runTask("重新连接", func(ctx context.Context) error {
				return a.connect(ctx, testAddress(f.receiver), false, "")
			}); err != nil {
				t.Fatal(err)
			}
			if err := a.runTask("重新检查", func(ctx context.Context) error { return a.prepare(ctx, command) }); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func ageDisconnectedJob(f agentPushFixture, id string) {
	service := f.receiver.service
	service.Mu.Lock()
	defer service.Mu.Unlock()
	service.Jobs[id].Touched = time.Now().Add(-time.Minute)
	peer := service.Peers[f.sender.cfg.ID]
	peer.Connected = false
	service.Peers[f.sender.cfg.ID] = peer
}

func waitReceiverState(t *testing.T, f agentPushFixture, id, want string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		f.receiver.service.Mu.Lock()
		state := f.receiver.service.Jobs[id].State
		f.receiver.service.Mu.Unlock()
		if state == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("receiver state = %s, want %s", state, want)
		}
		time.Sleep(25 * time.Millisecond)
	}
}

func TestReceiverPreservesApprovedWorkWhenRequesterDisappears(t *testing.T) {
	f := newAgentPushFixture(t)
	a, b := f.sender, f.receiver
	if err := a.prepare(t.Context(), Command{Kind: "project", Project: "local", Remote: "remote", Direction: "push"}); err != nil {
		t.Fatal(err)
	}
	request := a.syncRequest(a.preview, engine.ID())
	request.Resume = true
	b.service.Mu.Lock()
	b.cfg.ResumeEnabled = true
	b.service.Mu.Unlock()
	var submitted engine.Status
	if err := a.client.Call(t.Context(), http.MethodPost, "/jobs", request, &submitted, ""); err != nil {
		t.Fatal(err)
	}
	if err := b.service.Approve(submitted.ID, ""); err != nil {
		t.Fatal(err)
	}
	var approved engine.Status
	if err := queryJobStatus(t.Context(), a.client, submitted.ID, &approved); err != nil {
		t.Fatal(err)
	}
	ageDisconnectedJob(f, submitted.ID)
	waitReceiverState(t, f, submitted.ID, "interrupted")
	if err := b.service.RequestResume(submitted.ID, approved.Grant); err != nil {
		t.Fatalf("approved work could not be resumed: %v", err)
	}
}

func TestApprovalEndsWhenPeerStopsReplying(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("requires the real control link timeout")
	}
	client := engine.NewClient("127.0.0.1:47831", "fixture")
	t.Cleanup(client.Close)
	client.HTTP.Transport = &stalledSyncCall{RoundTripper: client.HTTP.Transport, prefix: "/jobs/", started: make(chan struct{})}
	ctx, cancel := context.WithTimeout(t.Context(), 23*time.Second)
	defer cancel()
	_, err := waitApproval(ctx, client, engine.ID())
	if !errors.Is(err, engine.ErrPeerDisconnected) {
		t.Fatalf("waiting for an unresponsive peer: %v", err)
	}
}

type missingCommitReply struct {
	http.RoundTripper
	commits  atomic.Int32
	onCommit func()
}

func (m *missingCommitReply) RoundTrip(req *http.Request) (*http.Response, error) {
	response, err := m.RoundTripper.RoundTrip(req)
	if err == nil && req.Method == http.MethodPost && strings.HasSuffix(req.URL.Path, "/commit") {
		m.commits.Add(1)
		response.Body.Close()
		if m.onCommit != nil {
			m.onCommit()
		}
		<-req.Context().Done()
		return nil, req.Context().Err()
	}
	return response, err
}

func TestPushConfirmsCommitWhenReplyIsLost(t *testing.T) {
	if testing.Short() {
		t.Skip("requires the real commit reply timeout")
	}
	for _, mode := range []string{"timeout", "disconnect"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			checkPushCommitReply(t, mode == "disconnect")
		})
	}
}

func checkPushCommitReply(t *testing.T, disconnect bool) {
	t.Helper()
	f := newAgentPushFixture(t)
	a := f.sender
	for _, app := range []*App{f.sender, f.receiver} {
		app.service.Mu.Lock()
		app.cfg.ResumeEnabled = true
		app.service.Mu.Unlock()
	}
	if err := a.connect(t.Context(), testAddress(f.receiver), false, ""); err != nil {
		t.Fatal(err)
	}
	if err := a.prepare(t.Context(), Command{Kind: "project", Project: "local", Remote: "remote", Direction: "push"}); err != nil {
		t.Fatal(err)
	}
	a.mu.Lock()
	previewID, client, generation := a.preview.ID, a.client, a.generation
	delete(client.Info.Capabilities, "multipath")
	a.mu.Unlock()
	transport := &missingCommitReply{RoundTripper: client.HTTP.Transport}
	if disconnect {
		transport.onCommit = func() { a.disconnectGeneration(generation) }
	}
	client.HTTP.Transport = transport
	ctx, cancel := context.WithTimeout(t.Context(), 24*time.Second)
	defer cancel()
	type outcome struct {
		status engine.Status
		err    error
	}
	stopped := make(chan outcome, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		status, err := a.submit(ctx, previewID)
		stopped <- outcome{status: status, err: err}
	}()
	t.Cleanup(func() { <-done })
	var id string
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
		a.mu.Lock()
		id = a.transferID
		a.mu.Unlock()
		if id != "" {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if id == "" {
		t.Fatal("push did not reach approval")
	}
	if err := f.receiver.service.Approve(id, ""); err != nil {
		t.Fatal(err)
	}
	select {
	case result := <-stopped:
		if disconnect {
			if !errors.Is(result.err, engine.ErrPeerDisconnected) {
				t.Fatalf("push with lost connection: %+v, err = %v", result.status, result.err)
			}
			if err := a.connect(ctx, testAddress(f.receiver), false, ""); err != nil {
				t.Fatal(err)
			}
			if err := a.resumeTransfer(ctx, id); err != nil {
				t.Fatalf("resume could not confirm an already applied job: %v", err)
			}
			a.mu.Lock()
			finalState := a.outgoing[id].State
			a.mu.Unlock()
			if finalState != "complete" {
				t.Fatalf("reconciled job = %s, want complete", finalState)
			}
		} else if result.err != nil || result.status.State != "complete" {
			t.Fatalf("push result = %+v, err = %v", result.status, result.err)
		}
	case <-ctx.Done():
		t.Fatal("lost commit reply left push waiting for the HTTP response")
	}
	if count := transport.commits.Load(); count != 1 {
		t.Fatalf("commit requests = %d, want 1", count)
	}
	if content, err := os.ReadFile(filepath.Join(f.dest, "new.txt")); err != nil || string(content) != "Harness test data" {
		t.Fatalf("received data = %q, err = %v", content, err)
	}
}
