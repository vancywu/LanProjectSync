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
	for step := 0; step < maxAgentSteps; step++ {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		m.mu.Lock()
		model := m.view.Model
		todos := append([]TodoItem{}, m.todos...)
		m.mu.Unlock()

		systemPrompt, prompt := buildAgentPrompts(workspace, capabilities, todos, historySnapshot)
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

		// Surface any <think> block that preceded the tool decision.
		if thought != "" {
			m.addText(ctx, thought+"\n")
		}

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
	inThink := false
	thinkClosed := false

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
		cur := strings.TrimLeftFunc(buffered.String(), func(r rune) bool { return unicode.IsSpace(r) || r == '\u200b' })
		if cur == "" {
			return ctx.Err()
		}
		if strings.HasPrefix(cur, "<think>") && !thinkClosed {
			inThink = true
			if idx := strings.Index(cur, "</think>"); idx >= 0 {
				inThink = false
				thinkClosed = true
				thoughtPart := cur[:idx+8] + "\n"
				rest := strings.TrimLeftFunc(cur[idx+8:], func(r rune) bool { return unicode.IsSpace(r) || r == '\u200b' })
				if rest == "" {
					return ctx.Err()
				}
				if couldBeToolCall(rest) {
					return ctx.Err()
				}
				decidedStream = true
				m.addText(ctx, thoughtPart+rest)
				buffered.Reset()
			}
			return ctx.Err()
		}
		if inThink {
			return ctx.Err()
		}
		if couldBeToolCall(cur) {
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
		cur := strings.TrimLeftFunc(buffered.String(), func(r rune) bool { return unicode.IsSpace(r) || r == '\u200b' })
		_, _, isTool, _ := parseModelStep(cur)
		if !isTool {
			m.addText(ctx, buffered.String())
		}
	}
	return raw.String(), nil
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
	trimPrefix := func(r rune) bool { return unicode.IsSpace(r) || r == '\u200b' }
	text := strings.TrimLeftFunc(reply, trimPrefix)
	var thoughtParts []string
	for strings.HasPrefix(text, "<think>") {
		end := strings.Index(text, "</think>")
		if end < 0 {
			return strings.Join(thoughtParts, "\n"), parsedToolDecision{}, false, nil
		}
		thoughtParts = append(thoughtParts, text[:end+8])
		text = strings.TrimLeftFunc(text[end+8:], trimPrefix)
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

	first, payload, hasPayload := strings.Cut(cleaned, "\n")
	if strings.TrimSpace(first) != toolMarker || !hasPayload {
		return thought, parsedToolDecision{}, false, nil
	}

	payload = strings.TrimSpace(payload)
	if strings.HasPrefix(payload, "```") {
		if nl := strings.IndexByte(payload, '\n'); nl >= 0 {
			payload = strings.TrimSpace(payload[nl+1:])
			payload = strings.TrimSpace(strings.TrimSuffix(payload, "```"))
		}
	}
	if json.Unmarshal([]byte(payload), &decision) != nil || strings.TrimSpace(decision.Name) == "" {
		return thought, parsedToolDecision{}, false, errors.New("模型返回了无法解析的工具调用参数")
	}
	if len(decision.Arguments) == 0 {
		decision.Arguments = json.RawMessage(`{}`)
	}
	return thought, decision, true, nil
}

func buildAgentPrompts(workspace Workspace, capabilities taijiweb.Capabilities, todos []TodoItem, history []agentMessage) (string, string) {
	catalog, _ := json.Marshal(toolCatalog())
	var sys strings.Builder
	sys.WriteString("你是集成在 GeneralStore 中的智能项目助手。")
	sys.WriteString(fmt.Sprintf("当前工作区为本机项目「%s」（项目 ID：%s）。\n", workspace.Name, workspace.ID))
	sys.WriteString("文件读写严格受限于当前项目目录与排除规则；修改与写入操作会等待用户单次桌面确认。\n")
	if capabilities.AnyFile || capabilities.ImageInput {
		sys.WriteString("当前模型支持通过文件上传通道读取附件；当使用 read 读取图片或文档（或设置 upload=true）时，文件内容会自动上传供你直接查阅。\n")
	}
	if len(todos) > 0 {
		todoJSON, _ := json.Marshal(todos)
		sys.WriteString("当前会话任务清单：")
		sys.Write(todoJSON)
		sys.WriteString("\n")
	}
	sys.WriteString("\n[工具调用协议]\n")
	sys.WriteString("本机负责执行工具。如果需要调用工具，请只输出两行（可放在可选 <think>...</think> 之后）：\n")
	sys.WriteString("第一行写：" + toolMarker + "\n")
	sys.WriteString("第二行写 JSON 对象：{\"name\":\"工具名\",\"arguments\":{...}}\n")
	sys.WriteString("每次只请求一个工具，请勿在工具调用前后添加额外解释或代码围栏。无需工具时直接用自然语言回答。\n")
	sys.WriteString("可用工具列表：\n")
	sys.Write(catalog)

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
