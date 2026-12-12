package mcpserver

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"lanprojectsync/internal/agentapi"
)

func Serve(ctx context.Context, version string, client *agentapi.Client) error {
	return newServer(version, client).Run(ctx, &mcp.StdioTransport{MaxLineLength: 256 << 10})
}

// ConnectEmbedded connects the workbench to the same MCP tools as the stdio server.
func ConnectEmbedded(ctx context.Context, version string, control *agentapi.Client) (*mcp.ClientSession, error) {
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	server, err := newServer(version, control).Connect(ctx, serverTransport, nil)
	if err != nil {
		return nil, err
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "generalstore-workbench", Version: version}, nil)
	session, err := client.Connect(ctx, clientTransport, nil)
	if err != nil {
		_ = server.Close()
	}
	return session, err
}

func newServer(version string, client *agentapi.Client) *mcp.Server {
	server := mcp.NewServer(&mcp.Implementation{Name: "generalstore", Title: "GeneralStore", Version: version}, nil)
	addQuery[agentapi.PeersInput, agentapi.PeersOutput](server, client, "gs_list_peers", agentapi.ListPeers, "List the paired devices allowed for Harness access.")
	addQuery[agentapi.ProjectsInput, agentapi.ProjectsOutput](server, client, "gs_list_projects", agentapi.ListProjects, "List allowed local projects and, with a device ID, its allowed remote projects.")
	addQuery[agentapi.RemoteFilesInput, agentapi.RemoteFilesOutput](server, client, "gs_list_remote_files", agentapi.ListRemoteFiles, "Browse directory metadata in an allowed remote project.")
	addQuery[agentapi.MetricsInput, agentapi.MetricsOutput](server, client, "gs_host_metrics", agentapi.HostMetrics, "Read aggregate CPU, memory, disk and network usage for an allowed device.")
	addQuery[agentapi.JobInput, agentapi.JobOutput](server, client, "gs_job_status", agentapi.JobStatus, "Read progress and the result of a job owned by this session.")
	previewSchema, err := jsonschema.For[agentapi.SyncPreviewInput](nil)
	if err != nil {
		panic(err)
	}
	previewSchema.Properties["direction"].Enum = []any{"push", "pull"}
	addTool[agentapi.SyncPreviewInput, agentapi.JobAccepted](server, client, agentapi.SyncPreview, &mcp.Tool{
		Name: "gs_sync_preview", Description: "Scan allowed local and remote projects to preview synchronization. Poll gs_job_status with the returned job ID.",
		InputSchema: previewSchema, Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
	})
	executeSchema, err := jsonschema.For[agentapi.SyncExecuteInput](nil)
	if err != nil {
		panic(err)
	}
	executeSchema.Properties["request_id"].Pattern = "^[0-9a-f]{32}$"
	destructive := true
	addTool[agentapi.SyncExecuteInput, agentapi.JobOutput](server, client, agentapi.SyncExecute, &mcp.Tool{
		Name: "gs_sync_execute", Description: "Request both desktop approvals for a ready sync preview. Retry with the same request ID to retrieve the existing job.",
		InputSchema: executeSchema, Annotations: &mcp.ToolAnnotations{IdempotentHint: true, DestructiveHint: &destructive},
	})
	sendSchema, err := jsonschema.For[agentapi.SendInput](nil)
	if err != nil {
		panic(err)
	}
	sendSchema.Properties["request_id"].Pattern = "^[0-9a-f]{32}$"
	addTool[agentapi.SendInput, agentapi.JobOutput](server, client, agentapi.Send, &mcp.Tool{
		Name: "gs_send", Description: "Send a project-relative file or directory after both desktop approvals. The receiver chooses where to save it. Retry with the original request ID and inputs.",
		InputSchema: sendSchema, Annotations: &mcp.ToolAnnotations{IdempotentHint: true, DestructiveHint: &destructive},
	})
	nonDestructive := false
	addTool[agentapi.JobInput, agentapi.JobOutput](server, client, agentapi.JobCancel, &mcp.Tool{
		Name: "gs_job_cancel", Description: "Cancel a job or discard a ready preview owned by this session.",
		Annotations: &mcp.ToolAnnotations{IdempotentHint: true, DestructiveHint: &nonDestructive},
	})
	return server
}

func addQuery[Input, Output any](server *mcp.Server, client *agentapi.Client, name, method, description string) {
	addTool[Input, Output](server, client, method, &mcp.Tool{
		Name:        name,
		Description: description,
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, IdempotentHint: true},
	})
}

func addTool[Input, Output any](server *mcp.Server, client *agentapi.Client, method string, tool *mcp.Tool) {
	mcp.AddTool(server, tool, func(ctx context.Context, _ *mcp.CallToolRequest, input Input) (*mcp.CallToolResult, Output, error) {
		var output Output
		if err := client.Call(ctx, method, input, &output); err != nil {
			var failure *agentapi.Error
			if !errors.As(err, &failure) {
				failure = &agentapi.Error{Code: "QUERY_FAILED", Message: "GeneralStore 查询未完成"}
			}
			content, _ := json.Marshal(failure)
			return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: string(content)}}}, output, nil
		}
		return nil, output, nil
	})
}
