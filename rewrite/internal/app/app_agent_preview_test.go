package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"lanprojectsync/internal/agentapi"
	"lanprojectsync/internal/engine"
)

func connectAgentTestPeer(t *testing.T, a *App, projectID string, project engine.Project) (*engine.Service, string) {
	t.Helper()
	cfg := &engine.Config{ID: engine.ID(), Name: project.Name, Code: a.cfg.Code, Projects: map[string]engine.Project{projectID: project}}
	peer, err := engine.NewService(t.TempDir(), cfg, nil, 0, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(peer.Close)
	if err := a.connect(t.Context(), fmt.Sprintf("127.0.0.1:%d", peer.Port()), false, ""); err != nil {
		t.Fatal(err)
	}
	return peer, cfg.ID
}

func writeAgentTestFiles(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		filename := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(filename), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filename, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
}

func waitAgentPreviewJob(t *testing.T, client *agentapi.Client, id string) agentapi.JobOutput {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		var status agentapi.JobOutput
		if err := client.Call(ctx, agentapi.JobStatus, agentapi.JobInput{JobID: id}, &status); err != nil {
			t.Fatal(err)
		}
		if status.State != agentapi.JobPreparing && status.State != agentapi.JobCancelRequested {
			return status
		}
		select {
		case <-ticker.C:
		case <-ctx.Done():
			t.Fatalf("preview stayed in %s (%s)", status.State, status.Phase)
		}
	}
}

func requireAgentCode(t *testing.T, err error, code string) {
	t.Helper()
	var failure *agentapi.Error
	if !errors.As(err, &failure) || failure.Code != code {
		t.Fatalf("error = %v, want %s", err, code)
	}
}

func TestAgentPreviewMatchesDesktopAndPinsPeer(t *testing.T) {
	a := newTestApp(t)
	local, firstRoot, secondRoot := t.TempDir(), t.TempDir(), t.TempDir()
	writeAgentTestFiles(t, local, map[string]string{"update.txt": "new content", "Case.txt": "local", "nested/private/include.txt": "include", "nested/private/exclude.txt": "exclude", "local.ignore": "local rule", "remote.ignore": "remote rule"})
	writeAgentTestFiles(t, firstRoot, map[string]string{"update.txt": "old", "case.txt": "remote", "obsolete.txt": "old"})
	secondFiles := map[string]string{"harness.env": "excluded"}
	for i := range 20 {
		secondFiles[fmt.Sprintf("pull-%02d.txt", i)] = "remote"
	}
	writeAgentTestFiles(t, secondRoot, secondFiles)
	second, secondID := connectAgentTestPeer(t, a, "second", engine.Project{Name: "Second", Path: secondRoot})
	_, firstID := connectAgentTestPeer(t, a, "first", engine.Project{Name: "First", Path: firstRoot, Excludes: []string{"remote.ignore"}})
	a.service.Mu.Lock()
	a.cfg.Projects["local"] = engine.Project{Name: "Local", Path: local, Excludes: []string{"local.ignore"}}
	a.cfg.Projects["missing"] = engine.Project{Name: "Missing", Path: filepath.Join(local, "gone")}
	a.service.Mu.Unlock()
	settings := &engine.AgentConfig{Enabled: true, LocalProjects: []string{"local", "missing"}, Peers: map[string][]string{firstID: {"first"}, secondID: {"second"}}, Excludes: []string{"harness.env"}}
	if err := a.Action(Command{Action: "agent-settings", Agent: settings}); err != nil {
		t.Fatal(err)
	}
	client, other := agentapi.NewClient(a.data), agentapi.NewClient(a.data)
	t.Cleanup(client.Close)
	t.Cleanup(other.Close)
	ctx := t.Context()
	input := agentapi.SyncPreviewInput{PeerID: firstID, LocalProjectID: "local", RemoteProjectID: "first", Direction: "push",
		Mirror: true, Selections: []string{"", "nested/private/include.txt"}, Exclusions: []string{"nested/private"}}
	if err := a.prepare(ctx, Command{Project: input.LocalProjectID, Remote: input.RemoteProjectID, Direction: input.Direction,
		Mirror: input.Mirror, Selections: input.Selections, Exclusions: input.Exclusions}); err != nil {
		t.Fatal(err)
	}
	a.mu.Lock()
	desktop, cacheKey := a.preview, a.scanKey
	a.mu.Unlock()
	var job agentapi.JobAccepted
	if err := client.Call(ctx, agentapi.SyncPreview, input, &job); err != nil {
		t.Fatal(err)
	}
	firstJob := agentapi.JobInput{JobID: job.JobID}
	requireAgentCode(t, other.Call(ctx, agentapi.JobStatus, firstJob, new(agentapi.JobOutput)), "JOB_NOT_FOUND")
	status := waitAgentPreviewJob(t, client, job.JobID)
	if status.State != agentapi.JobCompleted || status.Preview == nil {
		t.Fatalf("first preview = %+v", status)
	}
	a.agentPreviewMu.Lock()
	prepared := a.agentPreview.plan
	a.agentPreviewMu.Unlock()
	if !reflect.DeepEqual(desktop.Plan, prepared.Plan) {
		t.Fatalf("desktop and Harness plans differ: %v / %v", desktop.Plan.Actions, prepared.Plan.Actions)
	}
	if !slices.Contains(prepared.Plan.Skipped, "Case.txt") || !slices.Contains(prepared.Plan.Skipped, "case.txt") {
		t.Fatalf("missing case conflicts: %v", prepared.Plan.Skipped)
	}
	for _, action := range status.Preview.SampleActions {
		if slices.Contains([]string{"nested/private/exclude.txt", "local.ignore", "remote.ignore"}, action.Path) {
			t.Fatalf("excluded action appeared in preview: %+v", action)
		}
	}
	if status.Preview.Summary.New != 1 || status.Preview.Summary.Overwrite != 1 || status.Preview.Summary.Delete != 1 {
		t.Fatalf("incorrect push and mirror summary: %+v", status.Preview.Summary)
	}
	a.mu.Lock()
	viewStable := a.preview == desktop && a.scanKey == cacheKey && a.peer.ID == firstID
	a.mu.Unlock()
	if !viewStable {
		t.Fatal("Harness replaced the desktop preview, focus, or scan cache")
	}
	if err := a.connect(ctx, fmt.Sprintf("127.0.0.1:%d", second.Port()), false, ""); err != nil {
		t.Fatal(err)
	}
	if status := waitAgentPreviewJob(t, client, firstJob.JobID); status.Preview == nil || status.Preview.PeerID != firstID || status.Preview.RemoteProjectID != "first" {
		t.Fatalf("switching desktop devices changed preview binding: %+v", status)
	}
	input.PeerID, input.RemoteProjectID, input.Direction, input.Mirror = secondID, "second", "pull", false
	input.Selections, input.Exclusions = nil, nil
	if err := client.Call(ctx, agentapi.SyncPreview, input, &job); err != nil {
		t.Fatal(err)
	}
	requireAgentCode(t, client.Call(ctx, agentapi.JobStatus, firstJob, new(agentapi.JobOutput)), "JOB_NOT_FOUND")
	status = waitAgentPreviewJob(t, client, job.JobID)
	if status.State != agentapi.JobCompleted || status.Preview == nil || status.Preview.Direction != "pull" || status.Preview.Summary.New != 20 || len(status.Preview.SampleActions) != 12 {
		t.Fatalf("pull preview used the wrong source, filter or sample budget: %+v", status)
	}
	for _, action := range status.Preview.SampleActions {
		if !strings.HasPrefix(action.Path, "pull-") {
			t.Fatalf("unexpected pull action: %+v", action)
		}
	}
	if _, err := os.Stat(filepath.Join(local, "pull-00.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("preview wrote to the target: %v", err)
	}
	var discarded agentapi.JobOutput
	if err := client.Call(ctx, agentapi.JobCancel, agentapi.JobInput{JobID: job.JobID}, &discarded); err != nil || discarded.State != agentapi.JobCancelled || discarded.Preview != nil {
		t.Fatalf("discarding the ready preview returned %+v, err = %v", discarded, err)
	}
	input.LocalProjectID = "missing"
	if err := client.Call(ctx, agentapi.SyncPreview, input, &job); err != nil {
		t.Fatal(err)
	}
	status = waitAgentPreviewJob(t, client, job.JobID)
	if status.State != agentapi.JobFailed || status.Preview != nil || status.Error == nil || status.Error.Code != "PREVIEW_FAILED" {
		t.Fatalf("preview for missing source = %+v", status)
	}
}

func TestAgentForgetPeerCancelsItsPreview(t *testing.T) {
	f := newAgentPushFixture(t)
	a := f.sender
	if err := a.Action(Command{Action: "agent-settings", Agent: &f.settings}); err != nil {
		t.Fatal(err)
	}
	f.preview(t)
	a.agentPreviewMu.Lock()
	job := a.agentPreview
	a.agentPreviewMu.Unlock()
	a.cancelAgentTransferForPeer(engine.ID())
	input := agentapi.JobInput{JobID: job.status.JobID}
	var ready agentapi.JobOutput
	if err := f.client.Call(t.Context(), agentapi.JobStatus, input, &ready); err != nil || ready.Preview == nil {
		t.Fatalf("forgetting another peer affected the preview: %+v, %v", ready, err)
	}
	if err := a.Action(Command{Action: "forget-peer", Address: testAddress(f.receiver)}); err != nil {
		t.Fatal(err)
	}
	requireAgentCode(t, f.client.Call(t.Context(), agentapi.JobStatus, input, new(agentapi.JobOutput)), "JOB_NOT_FOUND")
	select {
	case <-job.done:
	case <-time.After(3 * time.Second):
		t.Fatal("forgetting the peer did not stop its preview")
	}
}

func TestAgentPreviewCancelsAndDisconnects(t *testing.T) {
	a := newTestApp(t)
	peer, peerID := connectAgentTestPeer(t, a, "remote", engine.Project{Name: "Remote", Path: t.TempDir()})
	local := t.TempDir()
	a.service.Mu.Lock()
	a.cfg.Projects["local"] = engine.Project{Name: "Local", Path: local}
	a.service.Mu.Unlock()
	input := agentapi.SyncPreviewInput{PeerID: peerID, LocalProjectID: "local", RemoteProjectID: "remote", Direction: "push"}
	if err := a.Action(Command{Action: "agent-settings", Agent: &engine.AgentConfig{Enabled: true, LocalProjects: []string{"local"}, Peers: map[string][]string{peerID: {"remote"}}}}); err != nil {
		t.Fatal(err)
	}
	client, other := agentapi.NewClient(a.data), agentapi.NewClient(a.data)
	t.Cleanup(client.Close)
	t.Cleanup(other.Close)
	// Keep the remote manifest request pending while exercising cancellation.
	peer.Mu.Lock()
	defer peer.Mu.Unlock()
	var job agentapi.JobAccepted
	ctx := t.Context()
	if err := client.Call(ctx, agentapi.SyncPreview, input, &job); err != nil {
		t.Fatal(err)
	}
	jobID := agentapi.JobInput{JobID: job.JobID}
	requireAgentCode(t, other.Call(ctx, agentapi.SyncPreview, input, new(agentapi.JobAccepted)), "BUSY")
	requireAgentCode(t, other.Call(ctx, agentapi.JobCancel, jobID, new(agentapi.JobOutput)), "JOB_NOT_FOUND")
	var status agentapi.JobOutput
	if err := client.Call(ctx, agentapi.JobCancel, jobID, &status); err != nil || status.State != agentapi.JobCancelRequested {
		t.Fatalf("cancel returned %+v, err = %v", status, err)
	}
	if status := waitAgentPreviewJob(t, client, job.JobID); status.State != agentapi.JobCancelled || status.Preview != nil {
		t.Fatalf("cancelled job = %+v", status)
	}
	if err := client.Call(ctx, agentapi.SyncPreview, input, &job); err != nil {
		t.Fatal(err)
	}
	a.agentPreviewMu.Lock()
	worker := a.agentPreview.done
	a.agentPreviewMu.Unlock()
	client.Close()
	select {
	case <-worker:
	case <-time.After(8 * time.Second):
		t.Fatal("closing IPC did not stop the preview worker")
	}
	requireAgentCode(t, other.Call(ctx, agentapi.JobStatus, agentapi.JobInput{JobID: job.JobID}, new(agentapi.JobOutput)), "JOB_NOT_FOUND")
	a.mu.Lock()
	busy := a.busy
	a.mu.Unlock()
	if busy {
		t.Fatal("disconnected preview retained the desktop task slot")
	}
}
