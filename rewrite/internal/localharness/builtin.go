package localharness

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode"

	"lanprojectsync/internal/taijiweb"
)

const (
	toolMarker    = "GENERALSTORE_TOOL_CALL"
	maxAgentSteps = 16
)

func (m *Manager) sendBuiltinAgent(
	ctx context.Context,
	client webChat,
	capabilities taijiweb.Capabilities,
	workspace Workspace,
	text string,
	options taijiweb.TurnOptions,
) error {
	m.mu.Lock()
	m.history = append(m.history, agentMessage{Role: "user", Content: text})
	historySnapshot := append([]agentMessage{}, m.history...)
	m.mu.Unlock()

	pendingFiles := options.Files
	uploadedSnapshot := false
	if capabilities.AnyFile && len(pendingFiles) == 0 && len(historySnapshot) == 1 {
		if snapshotFiles, snapshotSummary := collectProjectUploadSnapshot(workspace); len(snapshotFiles) > 0 {
			pendingFiles = snapshotFiles
			uploadedSnapshot = true
			m.upsertToolTrace(ctx, ToolTrace{
				ID:      "upload_" + rand.Text(),
				Name:    "upload_context",
				Target:  "项目核心文件",
				Status:  "done",
				Summary: fmt.Sprintf("已通过中转站上传 %d 个项目文件", len(snapshotFiles)),
				Output:  snapshotSummary,
			})
		}
	}
	for step := 0; step < maxAgentSteps; step++ {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		m.mu.Lock()
		model := m.view.Model
		todos := append([]TodoItem{}, m.todos...)
		preText := ""
		if n := len(m.view.Messages); n > 0 {
			preText = m.view.Messages[n-1].Text
		}
		m.mu.Unlock()

		systemPrompt, prompt := buildAgentPrompts(workspace, capabilities, uploadedSnapshot && step == 0, todos, historySnapshot)
		stepOpts := taijiweb.TurnOptions{
			Thinking: options.Thinking,
			Effort:   options.Effort,
			Files:    pendingFiles,
		}
		pendingFiles = nil

		m.setStatus(ctx, "思考与分析中…")
		reply, streamErr := m.completeStep(taijiweb.WithTurnOptions(ctx, stepOpts), client, model, systemPrompt, prompt)
		if streamErr != nil {
			return streamErr
		}

		thought, decision, isTool, parseErr := parseModelStep(reply)
		if parseErr != nil {
			return parseErr
		}
		if !isTool {
			m.mu.Lock()
			m.history = append(m.history, agentMessage{Role: "assistant", Content: reply})
			m.mu.Unlock()
			return nil
		}

		// Ensure raw tool protocol payload never remains in the visible assistant bubble.
		m.mu.Lock()
		if n := len(m.view.Messages); n > 0 {
			nextText := preText
			if thought != "" {
				nextText += thought + "\n"
			}
			m.view.Messages[n-1].Text = nextText
		}
		m.mu.Unlock()
		m.changed()

		callID := "call_" + rand.Text()
		argsStr := string(decision.Arguments)
		trace := ToolTrace{
			ID:     callID,
			Name:   decision.Name,
			Status: "running",
			Input:  truncatePreview(argsStr, 1200),
		}
		m.upsertToolTrace(ctx, trace)

		res, execErr := m.executeTool(ctx, workspace, capabilities, decision.Name, decision.Arguments)
		if ctx.Err() != nil {
			trace.Status = "error"
			trace.Summary = "已停止"
			m.upsertToolTrace(ctx, trace)
			return ctx.Err()
		}

		var toolPayload string
		if execErr != nil {
			trace.Status = "error"
			trace.Target = res.Target
			trace.Summary = execErr.Error()
			trace.Output = execErr.Error()
			toolPayload = "错误：" + execErr.Error()
		} else {
			trace.Status = "done"
			trace.Target = res.Target
			trace.Summary = res.Summary
			trace.Output = truncatePreview(res.Output, 2400)
			toolPayload = res.Output
			if len(res.AttachFiles) > 0 {
				pendingFiles = res.AttachFiles
			}
		}
		m.upsertToolTrace(ctx, trace)

		historySnapshot = append(
			historySnapshot,
			agentMessage{Role: "assistant", Content: thought, ToolName: decision.Name, ToolCallID: callID},
			agentMessage{Role: "tool", Content: toolPayload, ToolCallID: callID},
		)
		m.mu.Lock()
		m.history = append([]agentMessage{}, historySnapshot...)
		m.mu.Unlock()
	}

	return errors.New("工具调用轮次已达上限，请缩小问题范围后继续")
}

func (m *Manager) completeStep(ctx context.Context, client webChat, model, system, prompt string) (string, error) {
	var raw strings.Builder
	var buffered strings.Builder
	decidedStream := false

	err := client.Complete(ctx, model, system, prompt, func(fragment string) error {
		if fragment == "" {
			return ctx.Err()
		}
		raw.WriteString(fragment)
		if decidedStream {
			m.addText(ctx, fragment)
			return ctx.Err()
		}

		buffered.WriteString(fragment)
		cur := trimLeadingInvisible(buffered.String())
		if cur == "" {
			return ctx.Err()
		}
		for {
			tag, rest, closed, ok := consumeLeadingThought(cur)
			if !ok {
				break
			}
			if !closed {
				return ctx.Err()
			}
			m.addText(ctx, tag+"\n")
			buffered.Reset()
			if rest == "" {
				return ctx.Err()
			}
			buffered.WriteString(rest)
			cur = rest
		}
		if couldBeThoughtOpening(cur) || couldBeToolCall(cur) {
			return ctx.Err()
		}
		decidedStream = true
		m.addText(ctx, buffered.String())
		buffered.Reset()
		return ctx.Err()
	})
	if err != nil {
		return "", err
	}
	if !decidedStream && buffered.Len() > 0 {
		// If it turns out not to be a valid tool call, parseModelStep will handle it or flush it.
		cur := trimLeadingInvisible(buffered.String())
		_, _, isTool, _ := parseModelStep(cur)
		if !isTool {
			m.addText(ctx, buffered.String())
		}
	}
	return raw.String(), nil
}

var thoughtTagNames = []string{"think", "thinking", "thought", "reasoning", "analysis", "scratchpad", "draft"}

func isInvisibleLeading(r rune) bool {
	return unicode.IsSpace(r) || r == '\u200b' || r == '\u200c' || r == '\u200d' || r == '\u2060' || r == '\ufeff'
}

func trimLeadingInvisible(s string) string {
	return strings.TrimLeftFunc(s, isInvisibleLeading)
}

func couldBeThoughtOpening(s string) bool {
	if !strings.HasPrefix(s, "<") || strings.Contains(s, ">") {
		return false
	}
	lower := strings.ToLower(s[1:])
	if lower == "" {
		return true
	}
	for _, name := range thoughtTagNames {
		if strings.HasPrefix(name, lower) || strings.HasPrefix(lower, name) {
			return true
		}
	}
	return false
}

func consumeLeadingThought(s string) (tagBlock, rest string, closed, matched bool) {
	if !strings.HasPrefix(s, "<") {
		return "", s, true, false
	}
	gt := strings.IndexByte(s, '>')
	if gt < 0 {
		return "", s, true, false
	}
	openTag := s[1:gt]
	tagName, _, _ := strings.Cut(openTag, " ")
	tagName = strings.ToLower(strings.TrimSpace(tagName))
	isThought := false
	for _, candidate := range thoughtTagNames {
		if tagName == candidate {
			isThought = true
			break
		}
	}
	if !isThought {
		return "", s, true, false
	}
	closeMarker := "</" + tagName + ">"
	lowerBody := strings.ToLower(s[gt+1:])
	end := strings.Index(lowerBody, closeMarker)
	if end < 0 {
		return s, "", false, true
	}
	endPos := gt + 1 + end + len(closeMarker)
	normalized := "<think>" + strings.TrimSpace(s[gt+1:gt+1+end]) + "</think>"
	return normalized, trimLeadingInvisible(s[endPos:]), true, true
}

func couldBeToolCall(s string) bool {
	if len(s) < len(toolMarker) {
		return strings.HasPrefix(toolMarker, s) || strings.HasPrefix("```", s)
	}
	return strings.HasPrefix(s, toolMarker) || strings.HasPrefix(s, "```")
}

type parsedToolDecision struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

func parseModelStep(reply string) (thought string, decision parsedToolDecision, isTool bool, err error) {
	text := trimLeadingInvisible(reply)
	var thoughtParts []string
	for {
		block, rest, closed, ok := consumeLeadingThought(text)
		if !ok {
			break
		}
		if !closed {
			return strings.Join(thoughtParts, "\n"), parsedToolDecision{}, false, nil
		}
		thoughtParts = append(thoughtParts, block)
		text = rest
	}
	thought = strings.Join(thoughtParts, "\n")

	cleaned := strings.TrimSpace(text)
	// Strip optional surrounding code fence if the proxy model wrapped the tool call.
	if strings.HasPrefix(cleaned, "```") {
		if nl := strings.IndexByte(cleaned, '\n'); nl >= 0 {
			inner := strings.TrimSpace(cleaned[nl+1:])
			inner = strings.TrimSuffix(inner, "```")
			cleaned = strings.TrimSpace(inner)
		}
	}

	payload, found := extractToolCallPayload(cleaned)
	if !found {
		return thought, parsedToolDecision{}, false, nil
	}

	payload = strings.TrimSpace(payload)
	if strings.HasPrefix(payload, "```") {
		if nl := strings.IndexByte(payload, '\n'); nl >= 0 {
			payload = strings.TrimSpace(payload[nl+1:])
			payload = strings.TrimSpace(strings.TrimSuffix(payload, "```"))
		}
	}
	dec := json.NewDecoder(strings.NewReader(payload))
	if dec.Decode(&decision) != nil || strings.TrimSpace(decision.Name) == "" {
		return thought, parsedToolDecision{}, false, errors.New("模型返回了无法解析的工具调用参数")
	}
	if len(decision.Arguments) == 0 {
		decision.Arguments = json.RawMessage(`{}`)
	}
	return thought, decision, true, nil
}

func extractToolCallPayload(cleaned string) (string, bool) {
	first, payload, hasPayload := strings.Cut(cleaned, "\n")
	if strings.TrimSpace(first) == toolMarker && hasPayload {
		return payload, true
	}
	if idx := strings.Index(cleaned, "\n"+toolMarker+"\n"); idx >= 0 {
		return cleaned[idx+len("\n"+toolMarker+"\n"):], true
	}
	if idx := strings.Index(cleaned, "\n"+toolMarker+"\r\n"); idx >= 0 {
		return cleaned[idx+len("\n"+toolMarker+"\r\n"):], true
	}
	return "", false
}

func buildAgentPrompts(workspace Workspace, capabilities taijiweb.Capabilities, uploadedSnapshot bool, todos []TodoItem, history []agentMessage) (string, string) {
	var sys strings.Builder
	sys.WriteString("你是集成在 GeneralStore 桌面端中的本机项目助手运行时。")
	sys.WriteString(fmt.Sprintf("当前工作区为本机项目「%s」（项目 ID：%s）。\n", workspace.Name, workspace.ID))

	if uploadedSnapshot && capabilities.AnyFile {
		sys.WriteString("本轮已通过附件上传当前项目的目录树（project-tree.txt）与核心文件（如 README.md、go.mod、package.json 等）。")
		sys.WriteString("请直接结合已上传的附件内容深入分析并回答，不要启动文件生成任务，也不要说无法访问项目。")
	} else {
		sys.WriteString("本机客户端会自动拦截并执行你输出的结构化工具指令，然后把真实文件内容或执行结果作为下一条消息传回给你。\n")
		sys.WriteString("【核心规则】禁止凭项目名或目录名猜测项目技术栈！分析项目或回答代码问题前，务必先调用工具读取 README.md、go.mod、package.json 或相关源码。\n")
		sys.WriteString("修改与写入操作受项目排除规则限制，并会等待用户单次桌面确认。\n")
		if capabilities.AnyFile {
			sys.WriteString("当前模型支持附件解析；需要读取较大文件、PDF、Word 或图片时，可在 read 中设置 upload=true。\n")
		} else if capabilities.ImageInput {
			sys.WriteString("当前模型仅在附件通道支持图片；源码与文本请使用 read、list_dir、glob、grep 读取文本行，图片可用 read 上传。\n")
		}
		if len(todos) > 0 {
			todoJSON, _ := json.Marshal(todos)
			sys.WriteString("当前任务清单：")
			sys.Write(todoJSON)
			sys.WriteString("\n")
		}
		sys.WriteString("\n[工具调用协议]\n")
		sys.WriteString("需要调用工具时，请直接输出精确两行（可置于 <think>...</think> 之后，禁止代码围栏和额外前缀）：\n")
		sys.WriteString(toolMarker + "\n")
		sys.WriteString("{\"name\":\"工具名\",\"arguments\":{...}}\n")
		sys.WriteString("每次只调用一个工具；已掌握足够信息时直接用自然语言回答。\n")
		sys.WriteString("可用工具：\n")
		sys.WriteString("- list_dir: {\"path\":\"\"} 列出项目目录（留空为根目录）\n")
		sys.WriteString("- read: {\"file_path\":\"README.md\",\"offset\":1,\"limit\":200,\"upload\":false} 读取文件或上传图片/文档\n")
		sys.WriteString("- glob: {\"pattern\":\"**/*.go\",\"path\":\"\"} 按通配符查找文件\n")
		sys.WriteString("- grep: {\"pattern\":\"关键字\",\"path\":\"\",\"glob\":\"*.go\",\"case_insensitive\":false} 搜索文本\n")
		sys.WriteString("- write: {\"file_path\":\"...\",\"content\":\"...\"} 写入新文件（需用户确认）\n")
		sys.WriteString("- edit: {\"file_path\":\"...\",\"old_string\":\"...\",\"new_string\":\"...\"} 精确替换文件片段（需用户确认）\n")
		sys.WriteString("- todo_write: {\"todos\":[{\"id\":\"1\",\"content\":\"...\",\"status\":\"pending|in_progress|completed\"}]} 更新任务清单\n")
		sys.WriteString("- GeneralStore MCP: gs_list_peers, gs_list_projects, gs_list_remote_files, gs_host_metrics, gs_sync_preview, gs_sync_execute, gs_send, gs_job_status, gs_job_cancel\n")
	}

	var conv []string
	for _, item := range history {
		switch item.Role {
		case "user":
			conv = append(conv, "用户：\n"+item.Content)
		case "assistant":
			if item.ToolName != "" {
				conv = append(conv, fmt.Sprintf("助手请求工具 %s (%s)：\n%s", item.ToolName, item.ToolCallID, item.Content))
			} else if item.Content != "" {
				conv = append(conv, "助手：\n"+item.Content)
			}
		case "tool":
			conv = append(conv, fmt.Sprintf("工具结果 %s：\n%s", item.ToolCallID, item.Content))
		}
	}
	prompt := strings.Join(conv, "\n\n")
	if len(conv) == 1 {
		prompt = strings.TrimPrefix(prompt, "用户：\n")
	}
	return sys.String(), prompt
}
