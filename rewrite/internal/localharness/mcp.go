package localharness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"lanprojectsync/internal/agentapi"
	"lanprojectsync/internal/engine"
	"lanprojectsync/internal/mcpserver"
)

type MCPView struct {
	Status string   `json:"status,omitempty"`
	Detail string   `json:"detail,omitempty"`
	Tools  []string `json:"tools,omitempty"`
	Jobs   []MCPJob `json:"jobs,omitempty"`
}

type MCPJob struct {
	ID        string `json:"id"`
	Tool      string `json:"tool"`
	State     string `json:"state"`
	Summary   string `json:"summary"`
	PreviewID string `json:"previewId,omitempty"`
	ExpiresAt string `json:"expiresAt,omitempty"`
}

type desktopMCP struct {
	control *agentapi.Client
	session *mcp.ClientSession
	tools   []*mcp.Tool
}

func (link *desktopMCP) close() {
	if link != nil {
		_ = link.session.Close()
		link.control.Close()
	}
}

func (m *Manager) InspectMCP(jobID string) error {
	return m.runMCPJobAction("gs_job_status", jobID)
}

func (m *Manager) CancelMCPJob(jobID string) error {
	if jobID == "" {
		return errors.New("请指定要取消的协同作业")
	}
	return m.runMCPJobAction("gs_job_cancel", jobID)
}

func (m *Manager) runMCPJobAction(tool, jobID string) error {
	m.mu.Lock()
	workspace := m.workspace
	if workspace.Root == "" {
		m.mu.Unlock()
		return errors.New("请先选择项目会话")
	}
	if jobID != "" && !slices.ContainsFunc(m.view.MCP.Jobs, func(job MCPJob) bool { return job.ID == jobID }) {
		m.mu.Unlock()
		return errors.New("此会话没有该协同作业")
	}
	ctx, err := m.beginLocked("mcp")
	m.mu.Unlock()
	if err != nil {
		return err
	}
	m.changed()
	go func() {
		var err error
		if workspace.Current != nil && !workspace.Current() {
			err = errors.New("项目配置已变更，请重新选择项目")
		} else if link := m.prepareMCP(ctx, workspace); link != nil && jobID != "" {
			var job agentapi.JobOutput
			job, err = m.mcpJobAction(ctx, link, tool, jobID)
			if err == nil {
				m.recordMCPJob(tool, job)
			}
		}
		m.mu.Lock()
		m.finishLocked(ctx, err)
		m.mu.Unlock()
		m.changed()
	}()
	return nil
}

// prepareMCP discovers tools and checks the live desktop before offering any of them to the model.
func (m *Manager) prepareMCP(ctx context.Context, workspace Workspace) *desktopMCP {
	if workspace.MCPEnabled != nil && !workspace.MCPEnabled() {
		m.mu.Lock()
		old := m.mcp
		m.mcp = nil
		m.mu.Unlock()
		if old != nil {
			old.close()
			m.invalidateMCPJobs()
		}
		m.setMCPStatus("disabled", "请在设置 → AI 接入开启本机接入。", nil)
		return nil
	}
	m.mu.Lock()
	link := m.mcp
	m.mu.Unlock()
	if link == nil {
		control := agentapi.NewClient(m.data)
		session, err := mcpserver.ConnectEmbedded(ctx, workspace.MCPVersion, control)
		if err != nil {
			control.Close()
			m.setMCPStatus("unavailable", fmt.Sprintf("MCP 初始化失败：%v", err), nil)
			return nil
		}
		link = &desktopMCP{control: control, session: session}
		for tool, err := range session.Tools(ctx, nil) {
			if err != nil {
				link.close()
				m.setMCPStatus("unavailable", fmt.Sprintf("无法获取 MCP 工具：%v", err), nil)
				return nil
			}
			link.tools = append(link.tools, tool)
		}
		m.mu.Lock()
		if m.closed {
			m.mu.Unlock()
			link.close()
			return nil
		}
		m.mcp = link
		m.mu.Unlock()
	}

	allowed, err := mcpProjectAllowed(ctx, link, workspace.ID)
	if hasAgentError(err, "DESKTOP_RESTARTED") {
		m.invalidateMCPJobs()
		allowed, err = mcpProjectAllowed(ctx, link, workspace.ID)
	}
	if err != nil {
		m.setMCPStatus("unavailable", err.Error(), nil)
		return nil
	}
	var names []string
	for _, tool := range link.tools {
		if allowed || !mcpNeedsProject(tool.Name) {
			names = append(names, tool.Name)
		}
	}
	detail := "已连接桌面端，可调用下列工具。"
	if !allowed {
		detail = "已连接桌面端。请在设置 → AI 接入授权此项目，以使用同步和发送工具。"
	}
	m.setMCPStatus("ready", detail, names)
	return link
}

func mcpProjectAllowed(ctx context.Context, link *desktopMCP, projectID string) (bool, error) {
	var input agentapi.ProjectsInput
	for {
		raw, err := link.call(ctx, "gs_list_projects", input)
		if err != nil {
			return false, err
		}
		var page agentapi.ProjectsOutput
		if err := json.Unmarshal(raw, &page); err != nil {
			return false, err
		}
		if slices.ContainsFunc(page.Projects, func(project agentapi.Project) bool { return project.ID == projectID }) {
			return true, nil
		}
		if page.NextCursor == 0 {
			return false, nil
		}
		input.Cursor = page.NextCursor
	}
}

func mcpNeedsProject(name string) bool {
	return name == "gs_sync_preview" || name == "gs_sync_execute" || name == "gs_send"
}

func (m *Manager) setMCPStatus(status, detail string, names []string) {
	m.mu.Lock()
	m.view.MCP.Status, m.view.MCP.Detail, m.view.MCP.Tools = status, detail, names
	m.mu.Unlock()
	m.changed()
}

func (link *desktopMCP) call(ctx context.Context, name string, args any) (json.RawMessage, error) {
	result, err := link.session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		return nil, fmt.Errorf("MCP 工具 %s 调用失败：%w", name, err)
	}
	if result.IsError {
		for _, item := range result.Content {
			if message, ok := item.(*mcp.TextContent); ok {
				var failure agentapi.Error
				if json.Unmarshal([]byte(message.Text), &failure) == nil && failure.Code != "" {
					return nil, &failure
				}
				return nil, errors.New(message.Text)
			}
		}
		return nil, fmt.Errorf("MCP 工具 %s 执行失败", name)
	}
	return json.Marshal(result.StructuredContent)
}

func hasAgentError(err error, code string) bool {
	var failure *agentapi.Error
	return errors.As(err, &failure) && failure.Code == code
}

func (link *desktopMCP) prompt(names []string) string {
	var text strings.Builder
	text.WriteString("GeneralStore MCP 工具（使用真实返回的设备、项目、预览及作业 ID）：\n")
	for _, tool := range link.tools {
		if !slices.Contains(names, tool.Name) {
			continue
		}
		fmt.Fprintf(&text, "- %s %s %s\n", tool.Name, tool.Description, mcpModelSchema(tool))
	}
	text.WriteString("先用 gs_list_peers 获取设备 ID，再用 gs_list_projects 的 peer_id 查找对端项目 ID。分页使用返回的 next_cursor。同步预览和发送会自动使用当前项目。同步执行和发送由客户端生成请求编号，并由两端桌面审批。仅在用户明确要求执行时提交。若工具返回作业仍在进行或等待批准，报告当前状态，可在会话详情刷新。\n")
	return text.String()
}

func mcpModelSchema(tool *mcp.Tool) json.RawMessage {
	schema, _ := tool.InputSchema.(map[string]any)
	source, _ := schema["properties"].(map[string]any)
	properties := make(map[string]any, len(source))
	for key, value := range source {
		if key != "request_id" && key != "local_project_id" {
			properties[key] = value
		}
	}
	required, _ := schema["required"].([]any)
	required = slices.DeleteFunc(slices.Clone(required), func(field any) bool {
		return field == "request_id" || field == "local_project_id"
	})
	params := map[string]any{"type": "object", "properties": properties}
	if len(required) > 0 {
		params["required"] = required
	}
	data, _ := json.Marshal(params)
	return data
}

func (link *desktopMCP) mutates(name string) bool {
	return slices.ContainsFunc(link.tools, func(tool *mcp.Tool) bool {
		return tool.Name == name && (tool.Annotations == nil || !tool.Annotations.ReadOnlyHint)
	})
}

func (m *Manager) toolMCP(ctx context.Context, workspace Workspace, name string, raw json.RawMessage) (toolResult, error) {
	m.mu.Lock()
	link := m.mcp
	available := slices.Contains(m.view.MCP.Tools, name)
	detail := m.view.MCP.Detail
	m.mu.Unlock()
	if !available || link == nil {
		return toolResult{}, fmt.Errorf("当前会话无法使用 %s。%s", name, detail)
	}
	args := make(map[string]json.RawMessage)
	if err := json.Unmarshal(raw, &args); err != nil {
		return toolResult{}, err
	}
	switch name {
	case "gs_sync_preview", "gs_send":
		var project string
		if value := args["local_project_id"]; len(value) != 0 &&
			(json.Unmarshal(value, &project) != nil || project != workspace.ID) {
			return toolResult{}, errors.New("此操作只能使用当前项目")
		}
		args["local_project_id"], _ = json.Marshal(workspace.ID)
		if name == "gs_send" {
			args["request_id"], _ = json.Marshal(engine.ID())
		}
	case "gs_sync_execute":
		// The preview ID is unique and shared across retries of the same execution.
		args["request_id"] = args["preview_id"]
		if len(args["request_id"]) == 0 {
			return toolResult{}, errors.New("请提供已生成的 preview_id")
		}
	}
	data, err := m.callMCP(ctx, link, name, args)
	if err != nil {
		rawID := args["job_id"]
		if name == "gs_sync_execute" {
			rawID = args["preview_id"]
		}
		var id string
		_ = json.Unmarshal(rawID, &id)
		m.recordMCPJobError(id, err)
		return toolResult{}, err
	}
	result := toolResult{Target: name, Summary: "已返回桌面数据", Output: string(data)}
	switch name {
	case "gs_sync_preview", "gs_sync_execute", "gs_send", "gs_job_status", "gs_job_cancel":
		var job agentapi.JobOutput
		if err := json.Unmarshal(data, &job); err != nil {
			return toolResult{}, err
		}
		if name == "gs_sync_preview" {
			job.State = agentapi.JobPreparing
			m.recordMCPJob(name, job)
			if status, err := m.waitMCPPreview(ctx, link, job.JobID); err == nil {
				job = status
				m.recordMCPJob(name, job)
			} else {
				job.Error = &agentapi.Error{Code: "STATUS_UNAVAILABLE", Message: err.Error()}
				if ctx.Err() != nil {
					return toolResult{}, ctx.Err()
				}
			}
		} else {
			m.recordMCPJob(name, job)
		}
		data, _ = json.Marshal(job)
		result.Target, result.Summary, result.Output = job.JobID, mcpJobSummary(job), string(data)
		if name == "gs_sync_preview" && job.State == agentapi.JobPreparing {
			result.Waiting = "同步预览已提交。可在会话详情刷新状态。"
		}
		if name == "gs_send" || name == "gs_sync_execute" {
			switch job.State {
			case agentapi.JobPreparing, agentapi.JobLocalConfirm, agentapi.JobPeerApproval,
				agentapi.JobTransferring, agentapi.JobApplying, agentapi.JobPaused:
				result.Waiting = "协同作业：" + result.Summary + "。可在会话详情刷新进度。"
				if job.State == agentapi.JobPreparing || job.State == agentapi.JobLocalConfirm {
					result.Waiting += "本机审批卡出现后，请核对内容并确认。"
				}
			}
		}
	}
	result.StructuredOutput = data
	return result, nil
}

func (m *Manager) callMCP(ctx context.Context, link *desktopMCP, name string, args any) (json.RawMessage, error) {
	data, err := link.call(ctx, name, args)
	if hasAgentError(err, "DESKTOP_RESTARTED") {
		m.invalidateMCPJobs()
		m.setMCPStatus("unavailable", err.Error(), nil)
	}
	return data, err
}

func (m *Manager) mcpJobAction(ctx context.Context, link *desktopMCP, tool, id string) (agentapi.JobOutput, error) {
	var job agentapi.JobOutput
	raw, err := m.callMCP(ctx, link, tool, agentapi.JobInput{JobID: id})
	if err == nil {
		err = json.Unmarshal(raw, &job)
	} else {
		m.recordMCPJobError(id, err)
	}
	return job, err
}

func (m *Manager) waitMCPPreview(ctx context.Context, link *desktopMCP, id string) (agentapi.JobOutput, error) {
	deadline := time.NewTimer(6 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(350 * time.Millisecond)
	defer ticker.Stop()
	for {
		job, err := m.mcpJobAction(ctx, link, "gs_job_status", id)
		if err != nil || job.State != agentapi.JobPreparing {
			return job, err
		}
		select {
		case <-ctx.Done():
			return job, ctx.Err()
		case <-deadline.C:
			return job, nil
		case <-ticker.C:
		}
	}
}

func (m *Manager) recordMCPJob(tool string, status agentapi.JobOutput) {
	row := MCPJob{ID: status.JobID, Tool: tool, State: status.State, Summary: mcpJobSummary(status)}
	if status.Preview != nil {
		row.PreviewID, row.ExpiresAt = status.Preview.PreviewID, status.Preview.ExpiresAt
	}
	m.mu.Lock()
	jobs := m.view.MCP.Jobs
	for i := range jobs {
		if jobs[i].ID == row.ID {
			row.Tool = jobs[i].Tool
		}
		if tool == "gs_sync_execute" && jobs[i].PreviewID != "" && jobs[i].PreviewID == status.RequestID {
			jobs[i].State, jobs[i].Summary = agentapi.JobExpired, "预览已提交执行"
			jobs[i].PreviewID = ""
		}
	}
	jobs = slices.DeleteFunc(jobs, func(item MCPJob) bool { return item.ID == row.ID })
	m.view.MCP.Jobs = slices.Insert(jobs, 0, row)
	if len(m.view.MCP.Jobs) > 6 {
		m.view.MCP.Jobs = m.view.MCP.Jobs[:6]
	}
	m.mu.Unlock()
	m.changed()
}

func (m *Manager) recordMCPJobError(id string, err error) {
	state := ""
	switch {
	case hasAgentError(err, "PREVIEW_EXPIRED"):
		state = agentapi.JobExpired
	case hasAgentError(err, "JOB_NOT_FOUND"):
		state = "unavailable"
	}
	if state == "" || id == "" {
		return
	}
	m.mu.Lock()
	for i := range m.view.MCP.Jobs {
		job := &m.view.MCP.Jobs[i]
		if job.ID == id || job.PreviewID == id {
			job.State, job.Summary, job.PreviewID = state, err.Error(), ""
		}
	}
	m.mu.Unlock()
	m.changed()
}

func (m *Manager) invalidateMCPJobs() {
	m.mu.Lock()
	for i := range m.view.MCP.Jobs {
		job := &m.view.MCP.Jobs[i]
		if job.PreviewID == "" {
			switch job.State {
			case agentapi.JobCompleted, agentapi.JobPartial, agentapi.JobCancelled, agentapi.JobRejected,
				agentapi.JobFailed, agentapi.JobExpired:
				continue
			}
		}
		job.State, job.Summary, job.PreviewID = "unavailable", "桌面接入会话已结束，请在桌面任务记录查看结果。", ""
	}
	m.mu.Unlock()
}

func mcpJobSummary(job agentapi.JobOutput) string {
	if job.Preview != nil {
		counts := job.Preview.Summary
		return fmt.Sprintf("预览就绪 · 新建 %d · 覆盖 %d · 删除 %d · 建目录 %d · 跳过 %d",
			counts.New, counts.Overwrite, counts.Delete, counts.Mkdir, counts.Skipped)
	}
	if job.Error != nil {
		return job.Error.Message
	}
	switch job.State {
	case agentapi.JobPreparing:
		return "正在准备"
	case agentapi.JobLocalConfirm:
		return "等待本机审批"
	case agentapi.JobPeerApproval:
		return "等待对端批准"
	case agentapi.JobTransferring:
		if job.Total > 0 {
			return fmt.Sprintf("传输中 · %d/%d", job.Done, job.Total)
		}
		return "传输中"
	case agentapi.JobPaused:
		return "已暂停"
	case agentapi.JobApplying:
		return "正在应用"
	case agentapi.JobInterrupted:
		return "传输已中断"
	case agentapi.JobCancelRequested:
		return "正在取消"
	case agentapi.JobCompleted:
		if job.Result != nil {
			return fmt.Sprintf("已完成 · 成功 %d · 跳过 %d", job.Result.OK, job.Result.Skipped)
		}
		return "已完成"
	case agentapi.JobPartial:
		if job.Result != nil {
			return fmt.Sprintf("部分完成 · 成功 %d · 失败 %d · 未执行 %d", job.Result.OK, job.Result.Failed, job.Result.NotRun)
		}
		return "部分完成"
	case agentapi.JobRejected:
		return "审批未通过"
	case agentapi.JobCancelled:
		return "已取消"
	case agentapi.JobFailed:
		return "失败"
	case agentapi.JobExpired:
		return "已过期"
	default:
		return job.State
	}
}
