package app

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"lanprojectsync/internal/agentapi"
	"lanprojectsync/internal/engine"
)

type agentPushFixture struct {
	sender, receiver *App
	client           *agentapi.Client
	settings         engine.AgentConfig
	dest             string
}

func newAgentPushFixture(t *testing.T) agentPushFixture {
	t.Helper()
	sender, receiver := newTestApp(t), newTestApp(t)
	local, dest := t.TempDir(), t.TempDir()
	writeAgentTestFiles(t, local, map[string]string{"new.txt": "Harness test data"})
	if err := receiver.manageSettings(t.Context(), Command{Action: "settings", Name: "Receiver", Code: sender.cfg.Code, Parallel: receiver.cfg.Parallel}); err != nil {
		t.Fatal(err)
	}
	receiver.service.Mu.Lock()
	receiver.cfg.Projects["remote"] = engine.Project{Name: "Remote", Path: dest}
	receiver.service.Mu.Unlock()
	sender.service.Mu.Lock()
	sender.cfg.Projects["local"] = engine.Project{Name: "Local", Path: local}
	sender.service.Mu.Unlock()
	if err := sender.connect(t.Context(), testAddress(receiver), false, ""); err != nil {
		t.Fatal(err)
	}
	client := agentapi.NewClient(sender.data)
	t.Cleanup(client.Close)
	return agentPushFixture{sender: sender, receiver: receiver, client: client, dest: dest, settings: engine.AgentConfig{
		Enabled: true, PushEnabled: true, LocalProjects: []string{"local"}, Peers: map[string][]string{receiver.cfg.ID: {"remote"}},
		PushGrants: []engine.AgentSyncGrant{{PeerID: receiver.cfg.ID, LocalProjectID: "local", RemoteProjectID: "remote"}},
	}}
}

func (f agentPushFixture) preview(t *testing.T) agentapi.SyncExecuteInput {
	t.Helper()
	var accepted agentapi.JobAccepted
	input := agentapi.SyncPreviewInput{PeerID: f.receiver.cfg.ID, LocalProjectID: "local", RemoteProjectID: "remote", Direction: "push"}
	if err := f.client.Call(t.Context(), agentapi.SyncPreview, input, &accepted); err != nil {
		t.Fatal(err)
	}
	result := waitAgentPreviewJob(t, f.client, accepted.JobID)
	if result.State != agentapi.JobCompleted || result.Preview == nil {
		t.Fatalf("preview = %+v", result)
	}
	return agentapi.SyncExecuteInput{PreviewID: result.Preview.PreviewID, RequestID: engine.ID()}
}

func (f agentPushFixture) start(t *testing.T, input agentapi.SyncExecuteInput) agentapi.JobOutput {
	t.Helper()
	var job agentapi.JobOutput
	if err := f.client.Call(t.Context(), agentapi.SyncExecute, input, &job); err != nil {
		t.Fatal(err)
	}
	return job
}

func waitAgentPush(t *testing.T, client *agentapi.Client, id, want string) agentapi.JobOutput {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for {
		var job agentapi.JobOutput
		if err := client.Call(ctx, agentapi.JobStatus, agentapi.JobInput{JobID: id}, &job); err != nil {
			t.Fatal(err)
		}
		if job.State == want {
			return job
		}
		switch job.State {
		case agentapi.JobCompleted, agentapi.JobPartial, agentapi.JobCancelled, agentapi.JobRejected, agentapi.JobFailed, agentapi.JobExpired, agentapi.JobInterrupted:
			t.Fatalf("job = %+v (error %v), want %q", job, job.Error, want)
		}
		select {
		case <-ticker.C:
		case <-ctx.Done():
			t.Fatalf("job stayed at %s (%s, error %v), want %q", job.State, job.Phase, job.Error, want)
		}
	}
}

type dropFirstJobReply struct {
	http.RoundTripper
	dropped atomic.Bool
}

func (d *dropFirstJobReply) RoundTrip(req *http.Request) (*http.Response, error) {
	reply, err := d.RoundTripper.RoundTrip(req)
	if err == nil && reply.StatusCode == http.StatusOK && req.Method == http.MethodPost && req.URL.Path == "/jobs" && d.dropped.CompareAndSwap(false, true) {
		reply.Body.Close()
		return nil, io.ErrUnexpectedEOF
	}
	return reply, err
}

func (f agentPushFixture) wrapPeerTransport(t *testing.T, wrap func(http.RoundTripper) http.RoundTripper) {
	t.Helper()
	a, b := f.sender, f.receiver
	a.mu.Lock()
	original := a.links[b.cfg.ID]
	link := *original
	a.mu.Unlock()
	link.client = engine.NewClient(testAddress(b), a.cfg.Code)
	link.client.Fingerprint = original.client.Pin()
	t.Cleanup(link.client.Close)
	link.client.HTTP.Transport = wrap(link.client.HTTP.Transport)
	info, err := link.client.Connect(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	// Exercise the injected transport for both control and data requests.
	delete(info.Capabilities, "multipath")
	link.info = info
	a.mu.Lock()
	a.links[b.cfg.ID] = &link
	a.mu.Unlock()
	t.Cleanup(original.client.Close)
}

func TestAgentPushRequiresBothApprovalsAndRetriesOneJob(t *testing.T) {
	f := newAgentPushFixture(t)
	a, b := f.sender, f.receiver
	if err := a.Action(Command{Action: "agent-settings", Agent: &f.settings}); err != nil {
		t.Fatal(err)
	}
	// Lose a real receipt after the receiver accepted the request.
	transport := &dropFirstJobReply{}
	f.wrapPeerTransport(t, func(base http.RoundTripper) http.RoundTripper {
		transport.RoundTripper = base
		return transport
	})
	input := f.preview(t)
	if err := f.client.Call(t.Context(), agentapi.SyncExecute, input, new(string)); err == nil {
		t.Fatal("expected the caller to discard the first confirmation receipt")
	} else {
		var decode *json.UnmarshalTypeError
		if !errors.As(err, &decode) {
			t.Fatalf("first call was not accepted: %v", err)
		}
	}
	job := f.start(t, input)
	if job.State != agentapi.JobLocalConfirm || job.RequestID != input.RequestID || job.JobID == "" {
		t.Fatalf("job = %+v", job)
	}
	if repeated := f.start(t, input); repeated.JobID != job.JobID {
		t.Fatalf("repeat allocated another job: %+v", repeated)
	}
	ctx := t.Context()
	requireAgentCode(t, f.client.Call(ctx, agentapi.SyncExecute, agentapi.SyncExecuteInput{PreviewID: "another", RequestID: input.RequestID}, new(agentapi.JobOutput)), "REQUEST_CONFLICT")
	requireAgentCode(t, f.client.Call(ctx, agentapi.SyncExecute, agentapi.SyncExecuteInput{PreviewID: input.PreviewID, RequestID: engine.ID()}, new(agentapi.JobOutput)), "PREVIEW_EXPIRED")
	other := agentapi.NewClient(a.data)
	t.Cleanup(other.Close)
	requireAgentCode(t, other.Call(ctx, agentapi.JobStatus, agentapi.JobInput{JobID: job.JobID}, new(agentapi.JobOutput)), "JOB_NOT_FOUND")
	view, _ := a.agentActivity()
	if view == nil || view.JobID != job.JobID || view.Preview.ID != input.PreviewID || view.PeerName != "Receiver" || view.RemoteName != "Remote" {
		t.Fatalf("confirmation = %+v", view)
	}
	rows := a.PreviewChildren(view.Preview.ID, "", 0)["rows"].([]FileRow)
	if len(rows) != 1 || rows[0].Path != "new.txt" {
		t.Fatalf("review rows = %+v", rows)
	}
	if _, err := b.service.Status(job.JobID); err == nil {
		t.Fatal("peer job created before local approval")
	}
	token := strings.Repeat("a", 64)
	b.service.Mu.Lock()
	b.cfg.SyncAuthorizations = map[string]engine.SyncAuthorization{"known": {ID: "known", Device: a.cfg.ID, Project: "remote", Root: f.dest, TokenHash: engine.Digest([]byte(token))}}
	b.service.Mu.Unlock()
	if err := a.Action(Command{Action: "agent-approve-transfer", ID: job.JobID}); err != nil {
		t.Fatal(err)
	}
	waitAgentPush(t, f.client, job.JobID, agentapi.JobPeerApproval)
	if !transport.dropped.Load() {
		t.Fatal("test did not drop the first peer response")
	}
	remoteJobs := b.State()["jobs"].([]engine.JobView)
	if len(remoteJobs) != 1 || remoteJobs[0].ID != job.JobID || remoteJobs[0].State != "waiting" || remoteJobs[0].CanAuthorize || remoteJobs[0].AutoApproved || remoteJobs[0].Initiator != engine.InitiatorAgent {
		t.Fatalf("receiver jobs = %+v", remoteJobs)
	}
	if _, err := os.Stat(filepath.Join(f.dest, "new.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("destination changed before receiver approval: %v", err)
	}
	if err := b.Action(Command{Action: "approve", ID: job.JobID}); err != nil {
		t.Fatal(err)
	}
	result := waitAgentPush(t, f.client, job.JobID, agentapi.JobCompleted)
	if result.Result == nil || result.Result.OK != 1 || result.Result.Failed+result.Result.Skipped+result.Result.NotRun != 0 {
		t.Fatalf("unexpected result: %+v", result.Result)
	}
	if replay := f.start(t, input); replay.JobID != job.JobID || replay.State != agentapi.JobCompleted {
		t.Fatalf("completed request replay = %+v", replay)
	}
	if body, err := os.ReadFile(filepath.Join(f.dest, "new.txt")); err != nil || string(body) != "Harness test data" {
		t.Fatalf("copied file = %q, err = %v", body, err)
	}
	for _, desktop := range []*App{a, b} {
		jobs := desktop.State()["jobs"].([]engine.JobView)
		if !slices.ContainsFunc(jobs, func(row engine.JobView) bool {
			return row.ID == job.JobID && row.Initiator == engine.InitiatorAgent && row.State == "complete"
		}) {
			t.Fatalf("missing Harness history: %+v", jobs)
		}
	}
}

func TestAgentPushReportsSkippedPaths(t *testing.T) {
	f := newAgentPushFixture(t)
	a, b := f.sender, f.receiver
	writeAgentTestFiles(t, a.cfg.Projects["local"].Path, map[string]string{"Case.txt": "source"})
	writeAgentTestFiles(t, f.dest, map[string]string{"case.txt": "destination"})
	if err := a.Action(Command{Action: "agent-settings", Agent: &f.settings}); err != nil {
		t.Fatal(err)
	}
	job := f.start(t, f.preview(t))
	if err := a.Action(Command{Action: "agent-approve-transfer", ID: job.JobID}); err != nil {
		t.Fatal(err)
	}
	waitAgentPush(t, f.client, job.JobID, agentapi.JobPeerApproval)
	if err := b.Action(Command{Action: "approve", ID: job.JobID}); err != nil {
		t.Fatal(err)
	}
	result := waitAgentPush(t, f.client, job.JobID, agentapi.JobPartial).Result
	if result == nil || result.OK != 1 || result.Skipped != 2 || len(result.Entries) != 2 || result.Entries[0].Path != "Case.txt" || result.Entries[1].Path != "case.txt" {
		t.Fatalf("unexpected partial result: %+v", result)
	}
	if body, err := os.ReadFile(filepath.Join(f.dest, "case.txt")); err != nil || string(body) != "destination" {
		t.Fatalf("skipped path content = %q, err = %v", body, err)
	}
}

func TestAgentPushCannotUseDesktopApprovalToken(t *testing.T) {
	f := newAgentPushFixture(t)
	a, b := f.sender, f.receiver
	if err := a.Action(Command{Action: "agent-settings", Agent: &f.settings}); err != nil {
		t.Fatal(err)
	}
	f.preview(t)
	a.agentPreviewMu.Lock()
	plan := a.agentPreview.plan
	a.agentPreviewMu.Unlock()
	req := a.syncRequest(plan, engine.ID())
	req.AutoToken = strings.Repeat("a", 64)
	regular, err := b.service.Request(req)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.service.AuthorizeSync(regular); err != nil {
		t.Fatal(err)
	}
	b.service.Cancel(regular, false)
	req.Initiator, req.RequestID = engine.InitiatorAgent, engine.ID()
	var reply struct {
		ID string `json:"id"`
	}
	if err := plan.Client.Call(t.Context(), "POST", "/jobs", req, &reply, ""); err != nil || reply.ID != req.RequestID {
		t.Fatalf("request reply = %+v, %v", reply, err)
	}
	status, err := b.service.Status(reply.ID)
	if err != nil || status["state"] != "waiting" || status["auto_approved"] != false {
		t.Fatalf("Harness request reused a desktop grant: %v, %v", status, err)
	}
	if err := b.service.AuthorizeSync(reply.ID); err == nil {
		t.Fatal("Harness request was allowed to create a desktop grant")
	}
}

func TestAgentPushDeclineAndCancel(t *testing.T) {
	for _, stage := range []string{"local-reject", "peer-reject", "caller-cancel"} {
		t.Run(stage, func(t *testing.T) {
			f := newAgentPushFixture(t)
			a, b := f.sender, f.receiver
			if err := a.Action(Command{Action: "agent-settings", Agent: &f.settings}); err != nil {
				t.Fatal(err)
			}
			job := f.start(t, f.preview(t))
			expected := agentapi.JobRejected
			switch stage {
			case "local-reject":
				if err := a.Action(Command{Action: "agent-reject-transfer", ID: job.JobID}); err != nil {
					t.Fatal(err)
				}
			default:
				if err := a.Action(Command{Action: "agent-approve-transfer", ID: job.JobID}); err != nil {
					t.Fatal(err)
				}
				waitAgentPush(t, f.client, job.JobID, agentapi.JobPeerApproval)
				if stage == "peer-reject" {
					if err := b.Action(Command{Action: "reject", ID: job.JobID}); err != nil {
						t.Fatal(err)
					}
				} else {
					expected = agentapi.JobCancelled
					var pending agentapi.JobOutput
					if err := f.client.Call(t.Context(), agentapi.JobCancel, agentapi.JobInput{JobID: job.JobID}, &pending); err != nil || pending.State != agentapi.JobCancelRequested {
						t.Fatalf("cancel request = %+v, %v", pending, err)
					}
				}
			}
			waitAgentPush(t, f.client, job.JobID, expected)
			remote, err := b.service.Status(job.JobID)
			if stage == "local-reject" {
				if err == nil {
					t.Fatalf("locally rejected job reached the peer: %v", remote)
				}
			} else if err != nil || remote["state"] != expected {
				t.Fatalf("receiver state = %v, %v, want %q", remote, err, expected)
			}
		})
	}
}

func TestAgentPushConfirmationExpires(t *testing.T) {
	a := &App{}
	job := &agentTransferJob{owner: &agentapi.Session{Context: t.Context()}, expiresAt: time.Now().Add(-time.Second)}
	result, err := a.executeAgentTransfer(t.Context(), job, "expired")
	if err != nil || result.State != agentapi.JobExpired || result.Error != agentConfirmationExpired {
		t.Fatalf("expired confirmation = %+v, %v", result, err)
	}
}

func TestAgentPushPeerOfflineBeforeSubmission(t *testing.T) {
	f := newAgentPushFixture(t)
	if err := f.sender.Action(Command{Action: "agent-settings", Agent: &f.settings}); err != nil {
		t.Fatal(err)
	}
	job := f.start(t, f.preview(t))
	f.receiver.service.Close()
	if err := f.sender.Action(Command{Action: "agent-approve-transfer", ID: job.JobID}); err != nil {
		t.Fatal(err)
	}
	result := waitAgentPush(t, f.client, job.JobID, agentapi.JobFailed)
	if result.Error == nil || result.Error.Code != "PEER_OFFLINE" {
		t.Fatalf("offline push = %+v", result.Error)
	}
	if _, err := f.receiver.service.Status(job.JobID); err == nil {
		t.Fatal("an offline receiver registered the job")
	}
}

func TestAgentPushSessionDisconnectBeforeAndAfterSubmission(t *testing.T) {
	f := newAgentPushFixture(t)
	a, b := f.sender, f.receiver
	if err := a.Action(Command{Action: "agent-settings", Agent: &f.settings}); err != nil {
		t.Fatal(err)
	}
	pending := f.start(t, f.preview(t))
	a.agentPreviewMu.Lock()
	done := a.activeAgentTransfer.done
	a.agentPreviewMu.Unlock()
	f.client.Close()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("local confirmation remained active after disconnect")
	}
	requireAgentCode(t, a.Action(Command{Action: "agent-approve-transfer", ID: pending.JobID}), "CONFIRMATION_EXPIRED")
	job := f.start(t, f.preview(t))
	if err := a.Action(Command{Action: "agent-approve-transfer", ID: job.JobID}); err != nil {
		t.Fatal(err)
	}
	waitAgentPush(t, f.client, job.JobID, agentapi.JobPeerApproval)
	a.agentPreviewMu.Lock()
	done = a.activeAgentTransfer.done
	a.agentPreviewMu.Unlock()
	f.client.Close()
	if err := b.Action(Command{Action: "approve", ID: job.JobID}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(8 * time.Second):
		t.Fatal("submitted job did not finish")
	}
	if body, err := os.ReadFile(filepath.Join(f.dest, "new.txt")); err != nil || string(body) != "Harness test data" {
		t.Fatalf("submitted job did not survive disconnect: %q, %v", body, err)
	}
}

func TestAgentSyncGrantAndSessionRevocation(t *testing.T) {
	f := newAgentPushFixture(t)
	a := f.sender
	readOnly := f.settings
	readOnly.PushGrants = nil
	if err := a.Action(Command{Action: "agent-settings", Agent: &readOnly}); err != nil {
		t.Fatal(err)
	}
	requireAgentCode(t, f.client.Call(t.Context(), agentapi.SyncExecute, f.preview(t), new(agentapi.JobOutput)), "SCOPE_DENIED")
	f.client.Close()
	if err := a.Action(Command{Action: "agent-settings", Agent: &f.settings}); err != nil {
		t.Fatal(err)
	}
	f.client = agentapi.NewClient(a.data)
	t.Cleanup(f.client.Close)
	job := f.start(t, f.preview(t))
	if err := a.Action(Command{Action: "agent-settings", Agent: &readOnly}); err != nil {
		t.Fatal(err)
	}
	requireAgentCode(t, a.Action(Command{Action: "agent-approve-transfer", ID: job.JobID}), "CONFIRMATION_EXPIRED")
	if _, err := f.receiver.service.Status(job.JobID); err == nil {
		t.Fatal("revoked confirmation reached the peer")
	}
}
