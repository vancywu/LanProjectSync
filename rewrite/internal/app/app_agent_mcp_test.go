package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"lanprojectsync/internal/agentapi"
	"lanprojectsync/internal/engine"
	"lanprojectsync/internal/mcpserver"
)

func TestHarnessMCPDesktopLifecycle(t *testing.T) {
	const childData = "GENERALSTORE_TEST_MCP_DESKTOP_DATA"
	if data := os.Getenv(childData); data != "" {
		control := agentapi.NewClient(data)
		err := mcpserver.Serve(context.Background(), "desktop-loopback", control)
		control.Close()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	t.Run("stdio", func(t *testing.T) { verifyMCPDesktopLifecycle(t, childData) })
	t.Run("embedded", func(t *testing.T) { verifyMCPDesktopLifecycle(t, "") })
}

func verifyMCPDesktopLifecycle(t *testing.T, childData string) {
	f := newAgentPushFixture(t)
	a, b := f.sender, f.receiver
	local := a.cfg.Projects["local"].Path
	writeAgentTestFiles(t, local, map[string]string{"overwrite.txt": "old"})
	writeAgentTestFiles(t, f.dest, map[string]string{"overwrite.txt": "latest from peer", "added.txt": "new from peer"})
	f.settings.PullEnabled = true
	f.settings.PullGrants = []engine.AgentSyncGrant{{PeerID: b.cfg.ID, LocalProjectID: "local", RemoteProjectID: "remote", Mirror: true}}
	if err := a.Action(Command{Action: "agent-settings", Agent: &f.settings}); err != nil {
		t.Fatal(err)
	}

	launch, _ := a.State()["agent"].(map[string]any)["launch"].(*agentLaunchConfig)
	if launch == nil || !filepath.IsAbs(launch.Command) || !slices.Equal(launch.Args, []string{"--mcp", "--data", a.data}) {
		t.Fatalf("desktop launch configuration = %+v", launch)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	var client *mcp.ClientSession
	var err error
	if childData == "" {
		control := agentapi.NewClient(a.data)
		defer control.Close()
		client, err = mcpserver.ConnectEmbedded(ctx, "desktop-loopback", control)
	} else {
		child := exec.CommandContext(ctx, launch.Command, "-test.run=^TestHarnessMCPDesktopLifecycle$")
		child.Env = append(os.Environ(), childData+"="+launch.Args[2])
		client, err = mcp.NewClient(&mcp.Implementation{Name: "desktop-loopback", Version: "1"}, nil).Connect(ctx, &mcp.CommandTransport{Command: child}, nil)
	}
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	peers := callHarnessTool[agentapi.PeersOutput](t, ctx, client, "gs_list_peers", agentapi.PeersInput{})
	if len(peers.Peers) != 1 || peers.Peers[0].ID != b.cfg.ID {
		t.Fatalf("MCP peers = %+v", peers.Peers)
	}
	preview := callHarnessTool[agentapi.JobAccepted](t, ctx, client, "gs_sync_preview", agentapi.SyncPreviewInput{
		PeerID: b.cfg.ID, LocalProjectID: "local", RemoteProjectID: "remote", Direction: "pull", Mirror: true,
	})
	ready := waitHarnessMCPJob(t, ctx, client, preview.JobID, agentapi.JobCompleted)
	if ready.Preview == nil || ready.Preview.Summary.New != 1 || ready.Preview.Summary.Overwrite != 1 || ready.Preview.Summary.Delete != 1 {
		t.Fatalf("mirror preview = %+v", ready.Preview)
	}
	job := callHarnessTool[agentapi.JobOutput](t, ctx, client, "gs_sync_execute", agentapi.SyncExecuteInput{
		PreviewID: ready.Preview.PreviewID, RequestID: engine.ID(),
	})
	if job.State != agentapi.JobLocalConfirm {
		t.Fatalf("initial job status = %+v", job)
	}
	if err := a.canInstallUpdate(); err == nil {
		t.Fatal("the desktop allowed updates during an active Harness job")
	}
	if err := a.Action(Command{Action: "agent-approve-transfer", ID: job.JobID}); err != nil {
		t.Fatal(err)
	}
	waitHarnessMCPJob(t, ctx, client, job.JobID, agentapi.JobPeerApproval)
	if got, err := os.ReadFile(filepath.Join(local, "overwrite.txt")); err != nil || string(got) != "old" {
		t.Fatalf("content before receiver approval = %q, %v", got, err)
	}
	if err := b.Action(Command{Action: "approve", ID: job.JobID}); err != nil {
		t.Fatal(err)
	}
	done := waitHarnessMCPJob(t, ctx, client, job.JobID, agentapi.JobCompleted)
	if done.Result == nil || done.Result.OK != 3 {
		t.Fatalf("transfer result = %+v", done.Result)
	}
	if err := a.canInstallUpdate(); err != nil {
		t.Fatalf("the Harness job blocked updates after completion: %v", err)
	}
	for name, want := range map[string]string{"overwrite.txt": "latest from peer", "added.txt": "new from peer"} {
		if got, err := os.ReadFile(filepath.Join(local, name)); err != nil || string(got) != want {
			t.Fatalf("%s = %q, %v", name, got, err)
		}
	}
	if _, err := os.Stat(filepath.Join(local, "new.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("obsolete file after mirroring = %v", err)
	}
	for _, desktop := range []*App{a, b} {
		jobs := desktop.State()["jobs"].([]engine.JobView)
		if !slices.ContainsFunc(jobs, func(row engine.JobView) bool {
			return row.ID == job.JobID && row.Initiator == engine.InitiatorAgent && row.State == "complete"
		}) {
			t.Fatalf("missing job in desktop history: %+v", jobs)
		}
	}

	if err := a.Action(Command{Action: "agent-settings", Agent: &f.settings}); err != nil {
		t.Fatal(err)
	}
	call, err := client.CallTool(ctx, &mcp.CallToolParams{Name: "gs_list_peers", Arguments: agentapi.PeersInput{}})
	if err != nil || !call.IsError || len(call.Content) != 1 {
		t.Fatalf("replaced endpoint returned %+v, %v", call, err)
	}
	message, ok := call.Content[0].(*mcp.TextContent)
	var failure agentapi.Error
	if !ok || json.Unmarshal([]byte(message.Text), &failure) != nil || failure.Code != "DESKTOP_RESTARTED" {
		t.Fatalf("unexpected reconnect response: %+v", call.Content)
	}
	peers = callHarnessTool[agentapi.PeersOutput](t, ctx, client, "gs_list_peers", agentapi.PeersInput{})
	if len(peers.Peers) != 1 || peers.Peers[0].ID != b.cfg.ID {
		t.Fatalf("MCP peers after reconnect = %+v", peers.Peers)
	}
}

func callHarnessTool[Output any](t *testing.T, ctx context.Context, client *mcp.ClientSession, name string, input any) Output {
	t.Helper()
	var output Output
	result, err := client.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: input})
	if err != nil || result.IsError {
		t.Fatalf("%s = %+v, %v", name, result, err)
	}
	raw, err := json.Marshal(result.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &output); err != nil {
		t.Fatal(err)
	}
	return output
}

func waitHarnessMCPJob(t *testing.T, ctx context.Context, client *mcp.ClientSession, id, want string) agentapi.JobOutput {
	t.Helper()
	ticker := time.NewTicker(30 * time.Millisecond)
	defer ticker.Stop()
	for {
		status := callHarnessTool[agentapi.JobOutput](t, ctx, client, "gs_job_status", agentapi.JobInput{JobID: id})
		if status.State == want {
			return status
		}
		switch status.State {
		case agentapi.JobCompleted, agentapi.JobPartial, agentapi.JobRejected, agentapi.JobCancelled, agentapi.JobInterrupted, agentapi.JobExpired, agentapi.JobFailed:
			t.Fatalf("job state = %s, want %s, error %v", status.State, want, status.Error)
		}
		select {
		case <-ticker.C:
		case <-ctx.Done():
			t.Fatalf("job remained in %s, want %s", status.State, want)
		}
	}
}
