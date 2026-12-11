package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"lanprojectsync/internal/agentapi"
)

func TestStdioTools(t *testing.T) {
	const childData = "GENERALSTORE_MCP_TEST_DATA"
	if data := os.Getenv(childData); data != "" {
		control := agentapi.NewClient(data)
		err := Serve(context.Background(), "test", control)
		control.Close()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	data := filepath.Join(t.TempDir(), "隔离 数据")
	if err := os.Mkdir(data, 0700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	t.Cleanup(cancel)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	command := exec.CommandContext(ctx, exe, "-test.run=^TestStdioTools$")
	command.Env = append(os.Environ(), childData+"="+data)
	client, err := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "1"}, nil).Connect(ctx, &mcp.CommandTransport{Command: command}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	result, err := client.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range result.Tools {
		names = append(names, tool.Name)
		if tool.Annotations == nil || tool.InputSchema == nil || tool.OutputSchema == nil {
			t.Fatalf("tool lacks annotations or schema: %+v", tool)
		}
		if tool.Annotations.ReadOnlyHint != (tool.Name != "gs_job_cancel" && tool.Name != "gs_sync_execute" && tool.Name != "gs_send") || tool.Annotations.IdempotentHint != (tool.Name != "gs_sync_preview") {
			t.Fatalf("incorrect annotations for %s: %+v", tool.Name, tool.Annotations)
		}
	}
	slices.Sort(names)
	if !slices.Equal(names, []string{"gs_host_metrics", "gs_job_cancel", "gs_job_status", "gs_list_peers", "gs_list_projects", "gs_list_remote_files", "gs_send", "gs_sync_execute", "gs_sync_preview"}) {
		t.Fatalf("unexpected tools: %v", names)
	}
	params := &mcp.CallToolParams{Name: "gs_list_peers", Arguments: map[string]any{}}
	call, err := client.CallTool(ctx, params)
	if err != nil || !call.IsError || len(call.Content) != 1 {
		t.Fatalf("call = %+v, err = %v", call, err)
	}
	message, ok := call.Content[0].(*mcp.TextContent)
	var failure agentapi.Error
	if !ok || json.Unmarshal([]byte(message.Text), &failure) != nil || failure.Code != "DESKTOP_NOT_RUNNING" {
		t.Fatalf("unexpected missing desktop response: %+v", call.Content[0])
	}
	server, err := agentapi.Listen(data, func(_ context.Context, _ *agentapi.Session, method string, _ json.RawMessage) (any, error) {
		switch method {
		case agentapi.ListPeers:
			return agentapi.PeersOutput{Peers: []agentapi.Peer{{ID: "permitted"}}}, nil
		case agentapi.SyncPreview:
			return agentapi.JobAccepted{JobID: "scan-1"}, nil
		case agentapi.SyncExecute:
			return agentapi.JobOutput{JobID: "push-1", State: agentapi.JobLocalConfirm}, nil
		case agentapi.Send:
			return agentapi.JobOutput{JobID: "send-1", State: agentapi.JobPreparing}, nil
		default:
			return nil, fmt.Errorf("unexpected query %q", method)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Close)
	call, err = client.CallTool(ctx, params)
	if err != nil || call.IsError || call.StructuredContent == nil {
		t.Fatalf("call = %+v, err = %v", call, err)
	}
	raw, err := json.Marshal(call.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	var output agentapi.PeersOutput
	if err := json.Unmarshal(raw, &output); err != nil || len(output.Peers) != 1 || output.Peers[0].ID != "permitted" {
		t.Fatalf("unexpected structured output: %s, err = %v", raw, err)
	}
	preview := agentapi.SyncPreviewInput{PeerID: "peer", LocalProjectID: "local", RemoteProjectID: "remote", Direction: "push"}
	call, err = client.CallTool(ctx, &mcp.CallToolParams{Name: "gs_sync_preview", Arguments: preview})
	if err != nil || call.IsError {
		t.Fatalf("preview call = %+v, err = %v", call, err)
	}
	accepted, err := json.Marshal(call.StructuredContent)
	if err != nil || string(accepted) != `{"job_id":"scan-1"}` {
		t.Fatalf("preview acceptance = %s, err = %v", accepted, err)
	}
	preview.Direction = "both"
	call, err = client.CallTool(ctx, &mcp.CallToolParams{Name: "gs_sync_preview", Arguments: preview})
	if err == nil && !call.IsError {
		t.Fatalf("schema accepted an unsupported preview direction: %+v", call)
	}
	execute := agentapi.SyncExecuteInput{PreviewID: "preview-1", RequestID: "7e95ed4dd50749fdb54d66c8cfd46aed"}
	call, err = client.CallTool(ctx, &mcp.CallToolParams{Name: "gs_sync_execute", Arguments: execute})
	if err != nil || call.IsError {
		t.Fatalf("execute call = %+v, err = %v", call, err)
	}
	raw, err = json.Marshal(call.StructuredContent)
	var execution agentapi.JobOutput
	if err != nil || json.Unmarshal(raw, &execution) != nil || execution.JobID != "push-1" || execution.State != agentapi.JobLocalConfirm {
		t.Fatalf("execute acceptance = %s, err = %v", raw, err)
	}
	execute.RequestID = "invalid"
	call, err = client.CallTool(ctx, &mcp.CallToolParams{Name: "gs_sync_execute", Arguments: execute})
	if err == nil && !call.IsError {
		t.Fatalf("schema accepted an invalid request ID: %+v", call)
	}
	send := agentapi.SendInput{PeerID: "peer", LocalProjectID: "local", Path: "folder/report.txt", RequestID: "7e95ed4dd50749fdb54d66c8cfd46aed"}
	call, err = client.CallTool(ctx, &mcp.CallToolParams{Name: "gs_send", Arguments: send})
	if err != nil || call.IsError {
		t.Fatalf("send call = %+v, err = %v", call, err)
	}
	raw, err = json.Marshal(call.StructuredContent)
	var scheduled agentapi.JobOutput
	if err != nil || json.Unmarshal(raw, &scheduled) != nil || scheduled.JobID != "send-1" || scheduled.State != agentapi.JobPreparing {
		t.Fatalf("send acceptance = %s, err = %v", raw, err)
	}
}
