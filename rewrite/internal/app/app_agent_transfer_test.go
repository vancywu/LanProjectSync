package app

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"lanprojectsync/internal/agentapi"
	"lanprojectsync/internal/engine"
)

func agentProjectPreview(t *testing.T, f agentPushFixture, direction string, mirror bool) *agentapi.SyncPreviewResult {
	t.Helper()
	var accepted agentapi.JobAccepted
	input := agentapi.SyncPreviewInput{PeerID: f.receiver.cfg.ID, LocalProjectID: "local", RemoteProjectID: "remote", Direction: direction, Mirror: mirror}
	if err := f.client.Call(t.Context(), agentapi.SyncPreview, input, &accepted); err != nil {
		t.Fatal(err)
	}
	job := waitAgentPreviewJob(t, f.client, accepted.JobID)
	if job.State != agentapi.JobCompleted || job.Preview == nil {
		t.Fatalf("preview = %+v", job)
	}
	return job.Preview
}

func TestAgentPullAndMirrorPermissions(t *testing.T) {
	f := newAgentPushFixture(t)
	a := f.sender
	writeAgentTestFiles(t, f.dest, map[string]string{"from-peer.txt": "remote content"})
	if err := a.Action(Command{Action: "agent-settings", Agent: &f.settings}); err != nil {
		t.Fatal(err)
	}
	pull := agentProjectPreview(t, f, "pull", false)
	requireAgentCode(t, f.client.Call(t.Context(), agentapi.SyncExecute, agentapi.SyncExecuteInput{PreviewID: pull.PreviewID, RequestID: engine.ID()}, new(agentapi.JobOutput)), "SCOPE_DENIED")
	f.settings.PullEnabled, f.settings.PullGrants = true, slices.Clone(f.settings.PushGrants)
	if err := a.Action(Command{Action: "agent-settings", Agent: &f.settings}); err != nil {
		t.Fatal(err)
	}
	f.client = agentapi.NewClient(a.data)
	t.Cleanup(f.client.Close)
	for _, direction := range []string{"pull", "push"} {
		mirror := agentProjectPreview(t, f, direction, true)
		if mirror.Summary.Delete != 1 {
			t.Fatalf("expected a mirror deletion for %s, got %+v", direction, mirror.Summary)
		}
		requireAgentCode(t, f.client.Call(t.Context(), agentapi.SyncExecute, agentapi.SyncExecuteInput{PreviewID: mirror.PreviewID, RequestID: engine.ID()}, new(agentapi.JobOutput)), "SCOPE_DENIED")
	}
}

func TestAgentProjectTransfersAndMirrorRestore(t *testing.T) {
	for _, tc := range []struct {
		direction string
		mirror    bool
	}{{"pull", false}, {"pull", true}, {"push", true}} {
		name := tc.direction
		if tc.mirror {
			name += "-mirror"
		}
		t.Run(name, func(t *testing.T) {
			f := newAgentPushFixture(t)
			a, b := f.sender, f.receiver
			local := a.cfg.Projects["local"].Path
			writeAgentTestFiles(t, f.dest, map[string]string{"from-peer.txt": "remote content"})
			f.settings.PullEnabled, f.settings.PullGrants = true, slices.Clone(f.settings.PushGrants)
			f.settings.PushGrants[0].Mirror, f.settings.PullGrants[0].Mirror = tc.mirror, tc.mirror
			writer, target, added, obsolete, want := a, local, "from-peer.txt", "new.txt", "remote content"
			if tc.direction == "push" {
				writer, target, added, obsolete, want = b, f.dest, "new.txt", "from-peer.txt", "Harness test data"
			}
			writer.service.Mu.Lock()
			writer.cfg.BackupEnabled = true
			writer.service.Mu.Unlock()
			if err := a.Action(Command{Action: "agent-settings", Agent: &f.settings}); err != nil {
				t.Fatal(err)
			}
			preview := agentProjectPreview(t, f, tc.direction, tc.mirror)
			job := f.start(t, agentapi.SyncExecuteInput{PreviewID: preview.PreviewID, RequestID: engine.ID()})
			confirmation, _ := a.agentActivity()
			if confirmation == nil || confirmation.Direction != tc.direction || confirmation.Mirror != tc.mirror || confirmation.Preview.Summary.Delete != preview.Summary.Delete {
				t.Fatalf("local review = %+v", confirmation)
			}
			if err := a.Action(Command{Action: "agent-approve-transfer", ID: job.JobID}); err != nil {
				t.Fatal(err)
			}
			waitAgentPush(t, f.client, job.JobID, agentapi.JobPeerApproval)
			if _, err := os.Stat(filepath.Join(target, added)); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("destination changed before second approval: %v", err)
			}
			if err := b.Action(Command{Action: "approve", ID: job.JobID}); err != nil {
				t.Fatal(err)
			}
			waitAgentPush(t, f.client, job.JobID, agentapi.JobCompleted)
			if got, err := os.ReadFile(filepath.Join(target, added)); err != nil || string(got) != want {
				t.Fatalf("transfer = %q, %v", got, err)
			}
			if _, err := os.Stat(filepath.Join(target, obsolete)); tc.mirror && !errors.Is(err, os.ErrNotExist) || !tc.mirror && err != nil {
				t.Fatalf("obsolete path after mirror=%v: %v", tc.mirror, err)
			}
			if tc.mirror {
				backups := engine.Backups(writer.data, writer.legacy)
				if len(backups) != 1 || backups[0].ID != job.JobID {
					t.Fatalf("mirror backups = %+v", backups)
				}
				if _, err := engine.Restore(t.Context(), backups[0].Record, false, nil); err != nil {
					t.Fatal(err)
				}
				if _, err := os.Stat(filepath.Join(target, obsolete)); err != nil {
					t.Fatalf("mirror deletion was not restored: %v", err)
				}
			}
		})
	}
}

func standaloneAgentFixture(t *testing.T) agentPushFixture {
	t.Helper()
	f := newAgentPushFixture(t)
	id := f.receiver.cfg.ID
	f.settings.Peers[id] = []string{}
	f.settings.PushEnabled, f.settings.PushGrants = false, nil
	f.settings.SendEnabled = true
	f.settings.SendGrants = []engine.AgentSendGrant{{PeerID: id, LocalProjectID: "local"}}
	f.settings.Excludes = []string{"deep/archive/excluded.txt"}
	if err := f.sender.Action(Command{Action: "agent-settings", Agent: &f.settings}); err != nil {
		t.Fatal(err)
	}
	return f
}

func agentSend(t *testing.T, f agentPushFixture, input agentapi.SendInput) agentapi.JobOutput {
	t.Helper()
	var acceptance agentapi.JobOutput
	if err := f.client.Call(t.Context(), agentapi.Send, input, &acceptance); err != nil {
		t.Fatal(err)
	}
	return acceptance
}

func TestAgentStandaloneSendUsesSelectedDirectoryAndReceiverDestination(t *testing.T) {
	f := standaloneAgentFixture(t)
	a, b := f.sender, f.receiver
	local, saveTo := a.cfg.Projects["local"].Path, t.TempDir()
	writeAgentTestFiles(t, local, map[string]string{"deep/archive/same.txt": "same", "deep/archive/excluded.txt": "excluded", "deep/archive/new.txt": "new"})
	writeAgentTestFiles(t, saveTo, map[string]string{"archive/same.txt": "same"})
	stamp := time.Now().Add(-time.Hour).Truncate(time.Second)
	for _, file := range []string{filepath.Join(local, "deep", "archive", "same.txt"), filepath.Join(saveTo, "archive", "same.txt")} {
		if err := os.Chtimes(file, stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	input := agentapi.SendInput{PeerID: b.cfg.ID, LocalProjectID: "local", Path: "deep/archive", RequestID: engine.ID()}
	job := agentSend(t, f, input)
	if retry := agentSend(t, f, input); retry.JobID != job.JobID {
		t.Fatalf("duplicate send = %+v", retry)
	}
	changed := input
	changed.Path = "new.txt"
	requireAgentCode(t, f.client.Call(t.Context(), agentapi.Send, changed, new(agentapi.JobOutput)), "REQUEST_CONFLICT")
	changed.Path, changed.RequestID = "../escape.txt", engine.ID()
	requireAgentCode(t, f.client.Call(t.Context(), agentapi.Send, changed, new(agentapi.JobOutput)), "PATH_DENIED")
	waitAgentPush(t, f.client, job.JobID, agentapi.JobLocalConfirm)
	view, _ := a.agentActivity()
	if view == nil || view.SourcePath != input.Path || view.Preview.Kind != "directory" || view.Preview.Summary.Copy != 2 {
		t.Fatalf("standalone review = %+v", view)
	}
	if err := a.Action(Command{Action: "agent-approve-transfer", ID: job.JobID}); err != nil {
		t.Fatal(err)
	}
	waitAgentPush(t, f.client, job.JobID, agentapi.JobPeerApproval)
	lock := b.service.PathLocks(saveTo, "archive")[0]
	b.service.Mu.Lock()
	b.service.Locks[lock] = true
	b.service.Mu.Unlock()
	if err := b.service.Approve(job.JobID, saveTo); err == nil {
		t.Fatal("an occupied destination accepted the send")
	}
	b.service.Mu.Lock()
	delete(b.service.Locks, lock)
	b.service.Mu.Unlock()
	if err := b.Action(Command{Action: "approve", ID: job.JobID, Path: saveTo}); err != nil {
		t.Fatal(err)
	}
	status := waitAgentPush(t, f.client, job.JobID, agentapi.JobPartial)
	if status.Result == nil || status.Result.OK != 1 || status.Result.Skipped != 2 || !slices.ContainsFunc(status.Result.Entries, func(entry agentapi.JobResultEntry) bool {
		return entry.Path == "archive/same.txt" && entry.State == engine.ResultSkipped
	}) {
		t.Fatalf("standalone result = %+v", status.Result)
	}
	if body, err := os.ReadFile(filepath.Join(saveTo, "archive", "new.txt")); err != nil || string(body) != "new" {
		t.Fatalf("copied file = %q, %v", body, err)
	}
	for _, filename := range []string{filepath.Join(saveTo, "archive", "excluded.txt"), filepath.Join(f.dest, "archive")} {
		if _, err := os.Stat(filename); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("unexpected destination path %s: %v", filename, err)
		}
	}
}

func TestAgentStandaloneFileSourceChangesAfterReview(t *testing.T) {
	f := standaloneAgentFixture(t)
	input := agentapi.SendInput{PeerID: f.receiver.cfg.ID, LocalProjectID: "local", Path: "new.txt", RequestID: engine.ID()}
	job := agentSend(t, f, input)
	waitAgentPush(t, f.client, job.JobID, agentapi.JobLocalConfirm)
	writeAgentTestFiles(t, f.sender.cfg.Projects["local"].Path, map[string]string{"new.txt": "changed after confirmation plan"})
	if err := f.sender.Action(Command{Action: "agent-approve-transfer", ID: job.JobID}); err != nil {
		t.Fatal(err)
	}
	waitAgentPush(t, f.client, job.JobID, agentapi.JobPeerApproval)
	if err := f.receiver.Action(Command{Action: "approve", ID: job.JobID, Path: f.dest}); err != nil {
		t.Fatal(err)
	}
	result := waitAgentPush(t, f.client, job.JobID, agentapi.JobPartial).Result
	if result == nil || result.OK != 0 || result.Failed != 1 {
		t.Fatalf("changed source result = %+v", result)
	}
	if _, err := os.Stat(filepath.Join(f.dest, "new.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("changed source reached destination: %v", err)
	}
}

func TestAgentStandaloneFileRejectRetryAndIdenticalDestination(t *testing.T) {
	f := standaloneAgentFixture(t)
	a, b := f.sender, f.receiver
	blocked := filepath.Join(f.dest, "regular-file")
	writeAgentTestFiles(t, f.dest, map[string]string{"regular-file": "not a directory"})
	for _, want := range []string{agentapi.JobRejected, agentapi.JobCompleted, agentapi.JobPartial} {
		job := agentSend(t, f, agentapi.SendInput{PeerID: b.cfg.ID, LocalProjectID: "local", Path: "new.txt", RequestID: engine.ID()})
		waitAgentPush(t, f.client, job.JobID, agentapi.JobLocalConfirm)
		if err := a.Action(Command{Action: "agent-approve-transfer", ID: job.JobID}); err != nil {
			t.Fatal(err)
		}
		waitAgentPush(t, f.client, job.JobID, agentapi.JobPeerApproval)
		if want == agentapi.JobRejected {
			if err := b.Action(Command{Action: "reject", ID: job.JobID}); err != nil {
				t.Fatal(err)
			}
			waitAgentPush(t, f.client, job.JobID, want)
			continue
		}
		if err := b.service.Approve(job.JobID, blocked); err == nil {
			t.Fatal("a file was accepted as the save directory")
		}
		if err := b.Action(Command{Action: "approve", ID: job.JobID, Path: f.dest}); err != nil {
			t.Fatal(err)
		}
		result := waitAgentPush(t, f.client, job.JobID, want).Result
		if result == nil || want == agentapi.JobCompleted && result.OK != 1 || want == agentapi.JobPartial && (result.OK != 0 || result.Skipped != 1) {
			t.Fatalf("standalone result for %s = %+v", want, result)
		}
		if body, err := os.ReadFile(filepath.Join(f.dest, "new.txt")); err != nil || string(body) != "Harness test data" {
			t.Fatalf("standalone file = %q, %v", body, err)
		}
	}
}

type holdAgentControlRequest struct {
	http.RoundTripper
	entered chan struct{}
	suffix  string
	once    sync.Once
}

func (h *holdAgentControlRequest) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Method != http.MethodPost || !strings.HasSuffix(req.URL.Path, h.suffix) {
		return h.RoundTripper.RoundTrip(req)
	}
	h.once.Do(func() { close(h.entered) })
	<-req.Context().Done()
	return nil, req.Context().Err()
}

func TestAgentTransferCancellationKeepsResumeAndTracksCompletion(t *testing.T) {
	f := standaloneAgentFixture(t)
	a, b := f.sender, f.receiver
	writeAgentTestFiles(t, a.cfg.Projects["local"].Path, map[string]string{"archive/new.txt": "Harness test data"})
	if err := os.Mkdir(filepath.Join(f.dest, "archive"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, app := range []*App{a, b} {
		app.service.Mu.Lock()
		app.cfg.ResumeEnabled = true
		app.service.Mu.Unlock()
	}
	blocked := &holdAgentControlRequest{entered: make(chan struct{}), suffix: "/commit"}
	f.wrapPeerTransport(t, func(base http.RoundTripper) http.RoundTripper {
		blocked.RoundTripper = base
		return blocked
	})
	job := agentSend(t, f, agentapi.SendInput{PeerID: b.cfg.ID, LocalProjectID: "local", Path: "archive", RequestID: engine.ID()})
	waitAgentPush(t, f.client, job.JobID, agentapi.JobLocalConfirm)
	if err := a.Action(Command{Action: "agent-approve-transfer", ID: job.JobID}); err != nil {
		t.Fatal(err)
	}
	waitAgentPush(t, f.client, job.JobID, agentapi.JobPeerApproval)
	if err := b.Action(Command{Action: "approve", ID: job.JobID, Path: f.dest}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-blocked.entered:
	case <-time.After(10 * time.Second):
		var current agentapi.JobOutput
		_ = f.client.Call(t.Context(), agentapi.JobStatus, agentapi.JobInput{JobID: job.JobID}, &current)
		t.Fatalf("transfer did not reach commit after staging: %+v", current)
	}
	statusInput := agentapi.JobInput{JobID: job.JobID}
	if err := f.client.Call(t.Context(), agentapi.JobCancel, statusInput, new(agentapi.JobOutput)); err != nil {
		t.Fatal(err)
	}
	interrupted := waitAgentPush(t, f.client, job.JobID, agentapi.JobInterrupted)
	if interrupted.Result == nil || !interrupted.Result.CanResume {
		t.Fatalf("interruption = %+v", interrupted)
	}
	if _, err := os.Stat(filepath.Join(f.dest, "archive", "new.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("cancelled transfer reached the destination: %v", err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- a.resumeTransfer(ctx, job.JobID) }()
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	for {
		remote, _ := b.service.Status(job.JobID)
		if remote["state"] == "resume-waiting" {
			break
		}
		select {
		case err := <-done:
			t.Fatalf("resume ended before receiver approval: %v", err)
		case <-ctx.Done():
			t.Fatal("receiver did not get the resume request")
		case <-ticker.C:
		}
	}
	if err := b.Action(Command{Action: "approve", ID: job.JobID}); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("desktop resume did not finish")
	}
	result := waitAgentPush(t, f.client, job.JobID, agentapi.JobPartial).Result
	if result == nil || result.OK != 1 || result.Skipped != 1 || result.CanResume {
		t.Fatalf("resume result = %+v", result)
	}
	if body, err := os.ReadFile(filepath.Join(f.dest, "archive", "new.txt")); err != nil || string(body) != "Harness test data" {
		t.Fatalf("resumed file = %q, %v", body, err)
	}
}

func TestAgentPullPreservesLocalResultWhenReceiptIsInterrupted(t *testing.T) {
	f := newAgentPushFixture(t)
	a, b := f.sender, f.receiver
	local := a.cfg.Projects["local"].Path
	writeAgentTestFiles(t, f.dest, map[string]string{"from-peer.txt": "remote content"})
	f.settings.PullEnabled, f.settings.PullGrants = true, slices.Clone(f.settings.PushGrants)
	if err := a.Action(Command{Action: "agent-settings", Agent: &f.settings}); err != nil {
		t.Fatal(err)
	}
	blocked := &holdAgentControlRequest{entered: make(chan struct{}), suffix: "/finish"}
	f.wrapPeerTransport(t, func(base http.RoundTripper) http.RoundTripper {
		blocked.RoundTripper = base
		return blocked
	})
	preview := agentProjectPreview(t, f, "pull", false)
	job := f.start(t, agentapi.SyncExecuteInput{PreviewID: preview.PreviewID, RequestID: engine.ID()})
	if err := a.Action(Command{Action: "agent-approve-transfer", ID: job.JobID}); err != nil {
		t.Fatal(err)
	}
	waitAgentPush(t, f.client, job.JobID, agentapi.JobPeerApproval)
	if err := b.Action(Command{Action: "approve", ID: job.JobID}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-blocked.entered:
	case <-time.After(10 * time.Second):
		t.Fatal("pull did not reach the peer receipt step")
	}
	if err := f.client.Call(t.Context(), agentapi.JobCancel, agentapi.JobInput{JobID: job.JobID}, new(agentapi.JobOutput)); err != nil {
		t.Fatal(err)
	}
	status := waitAgentPush(t, f.client, job.JobID, agentapi.JobCompleted)
	if status.Error == nil || status.Error.Code != "FINISH_UNCONFIRMED" || status.Result == nil || status.Result.OK != 1 {
		t.Fatalf("local apply result = %+v (error %v)", status, status.Error)
	}
	if body, err := os.ReadFile(filepath.Join(local, "from-peer.txt")); err != nil || string(body) != "remote content" {
		t.Fatalf("local applied file = %q, %v", body, err)
	}
}
