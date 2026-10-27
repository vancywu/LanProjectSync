package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"
)

const (
	maxWebPromptRunes = 50000
	maxWebToolResult  = 12000
)

type webProvider struct {
	bridge *webBridge
	mu     sync.Mutex
	key    string
	seen   []ChatMessage
}

func (p *webProvider) Chat(ctx context.Context, req ChatRequest) (ChatResponse, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	reset := true
	var delta []ChatMessage
	if req.SessionKey != "" && req.SessionKey == p.key && len(req.Messages) >= len(p.seen) && sameChatPrefix(p.seen, req.Messages) {
		delta = webDeltaMessages(req.Messages[len(p.seen):])
		reset = len(delta) == 0
	}
	prompt := buildWebPrompt(req, delta, reset)
	text, err := p.bridge.Send(ctx, req.SessionKey, prompt, reset)
	if err != nil {
		p.key = ""
		p.seen = nil
		return ChatResponse{}, err
	}
	content, calls := parseWebReply(text, req.Tools)
	if len(calls) == 0 && strings.TrimSpace(content) == "" {
		return ChatResponse{}, errors.New("DeepSeek 网页版没有返回内容，请重试")
	}
	p.key = req.SessionKey
	p.seen = cloneChatMessages(req.Messages)
	return ChatResponse{
		Content:      content,
		ToolCalls:    calls,
		FinishReason: finishReason(calls),
		InputTokens:  estimateTokens(prompt),
		OutputTokens: estimateTokens(text),
	}, nil
}

func finishReason(calls []ToolCall) string {
	if len(calls) > 0 {
		return "tool_calls"
	}
	return "stop"
}

// webDeltaMessages drops assistant replies that the browser already rendered.
// The next page message only needs the new user turn or tool results; sending
// the assistant text again would duplicate the model's own output.
func webDeltaMessages(messages []ChatMessage) []ChatMessage {
	out := make([]ChatMessage, 0, len(messages))
	for _, msg := range messages {
		if msg.Role == RoleAssistant {
			continue
		}
		out = append(out, msg)
	}
	return out
}

func cloneChatMessages(messages []ChatMessage) []ChatMessage {
	out := make([]ChatMessage, len(messages))
	for i, msg := range messages {
		out[i] = msg
		if len(msg.ToolCalls) > 0 {
			out[i].ToolCalls = append([]ToolCall(nil), msg.ToolCalls...)
		}
	}
	return out
}

func sameChatPrefix(old, current []ChatMessage) bool {
	if len(old) > len(current) {
		return false
	}
	for i := range old {
		a, b := old[i], current[i]
		if a.Role != b.Role || a.Content != b.Content || a.ToolCallID != b.ToolCallID || a.Name != b.Name || len(a.ToolCalls) != len(b.ToolCalls) {
			return false
		}
		for j := range a.ToolCalls {
			if a.ToolCalls[j] != b.ToolCalls[j] {
				return false
			}
		}
	}
	return true
}

func buildWebPrompt(req ChatRequest, delta []ChatMessage, reset bool) string {
	fence := "```"
	var system string
	history := make([]ChatMessage, 0, len(req.Messages))
	for _, msg := range req.Messages {
		if msg.Role == "system" {
			if system == "" {
				system = msg.Content
			}
			continue
		}
		history = append(history, msg)
	}
	var b strings.Builder
	if reset {
		b.WriteString("你是 LanProjectSync 的本地编程助手。你通过 DeepSeek 网页版与宿主协作，实际工具由宿主执行。\n")
		b.WriteString("请用简体中文工作。先读后改；破坏性操作必须先说明风险。不要编造文件内容或工具结果。\n\n")
		if strings.TrimSpace(system) != "" {
			b.WriteString("<host_system>\n")
			b.WriteString(strings.TrimSpace(system))
			b.WriteString("\n</host_system>\n\n")
		}
		writeWebToolProtocol(&b, req.Tools, fence)
		b.WriteString("\n<conversation>\n")
		for _, msg := range history {
			writeWebMessage(&b, msg)
		}
		b.WriteString("</conversation>\n")
	} else {
		b.WriteString("【继续任务】下面是新的用户消息或工具结果。请沿用之前的系统约束和工具协议继续。\n")
		b.WriteString("需要调用工具时，只输出一个 ")
		b.WriteString(fence)
		b.WriteString("tool 代码块；不需要工具时直接给出最终答复。\n\n")
		for _, msg := range delta {
			writeWebMessage(&b, msg)
		}
	}
	prompt := strings.TrimSpace(b.String())
	runes := []rune(prompt)
	if len(runes) > maxWebPromptRunes {
		// Keep the instructions at the head and the newest evidence at the
		// tail. The middle is usually older tool output.
		head := 9000
		tail := maxWebPromptRunes - head - 40
		prompt = string(runes[:head]) + "\n…（中间较早内容已省略）…\n" + string(runes[len(runes)-tail:])
	}
	return prompt
}

func writeWebToolProtocol(b *strings.Builder, tools []ToolSpec, fence string) {
	b.WriteString("<tools>\n")
	if len(tools) == 0 {
		b.WriteString("（本轮没有可用工具；请直接回答。）\n")
	} else {
		for _, tool := range tools {
			b.WriteString("- ")
			b.WriteString(tool.Function.Name)
			b.WriteString("：")
			b.WriteString(strings.TrimSpace(tool.Function.Description))
			b.WriteString("\n  参数：")
			raw, _ := json.Marshal(tool.Function.Parameters)
			b.WriteString(string(raw))
			b.WriteString("\n")
		}
	}
	b.WriteString("</tools>\n\n")
	b.WriteString("<tool_protocol>\n")
	b.WriteString("你只能通过下面的格式请求宿主执行工具：\n")
	b.WriteString(fence + "tool\n")
	b.WriteString("{\"name\":\"工具名\",\"arguments\":{}}\n")
	b.WriteString(fence + "\n\n")
	b.WriteString("规则：\n")
	b.WriteString("1. 一次只请求一个工具，等待宿主返回【工具结果】后再继续。\n")
	b.WriteString("2. 代码块外不要输出解释、前言或伪造的结果。\n")
	b.WriteString("3. 不需要工具时，直接用简体中文给最终答复。\n")
	b.WriteString("4. 工具参数必须是合法 JSON，并严格符合上面的参数说明。\n")
	b.WriteString("5. 绝对不要编造命令输出、文件内容或已经完成的修改。\n")
	b.WriteString("</tool_protocol>\n")
}

func writeWebMessage(b *strings.Builder, msg ChatMessage) {
	switch msg.Role {
	case RoleUser:
		b.WriteString("\n【用户】\n")
		b.WriteString(truncateText(msg.Content, 12000))
		b.WriteString("\n")
	case RoleAssistant:
		b.WriteString("\n【助手】\n")
		if strings.TrimSpace(msg.Content) != "" {
			b.WriteString(truncateText(msg.Content, 12000))
			b.WriteString("\n")
		}
		for _, call := range msg.ToolCalls {
			b.WriteString("【助手工具调用】")
			b.WriteString(call.Name)
			b.WriteString("\n")
			b.WriteString(truncateText(call.Arguments, 4000))
			b.WriteString("\n")
		}
	case RoleTool:
		b.WriteString("\n【工具结果")
		if msg.Name != "" {
			b.WriteString(" ")
			b.WriteString(msg.Name)
		}
		b.WriteString("】\n")
		b.WriteString(truncateText(msg.Content, maxWebToolResult))
		b.WriteString("\n")
	}
}

func parseWebReply(text string, tools []ToolSpec) (string, []ToolCall) {
	allowed := map[string]bool{}
	for _, tool := range tools {
		allowed[tool.Function.Name] = true
	}
	var calls []ToolCall
	var kept strings.Builder
	rest := text
	for {
		loc := webFencePattern.FindStringSubmatchIndex(rest)
		if loc == nil {
			break
		}
		block := rest[loc[2]:loc[3]]
		parsed := parseWebToolPayload(block, allowed)
		if len(parsed) == 0 {
			kept.WriteString(rest[:loc[1]])
			rest = rest[loc[1]:]
			continue
		}
		kept.WriteString(rest[:loc[0]])
		calls = append(calls, parsed...)
		rest = rest[loc[1]:]
		if len(calls) >= 4 {
			break
		}
	}
	kept.WriteString(rest)
	content := strings.TrimSpace(kept.String())
	if len(calls) == 0 {
		// Some web models ignore the fence and print a bare JSON object.
		if obj, name, rawArgs, ok := findWebToolObject(text, allowed); ok {
			calls = append(calls, ToolCall{ID: webCallID(0), Name: name, Arguments: rawArgs})
			content = strings.TrimSpace(strings.Replace(text, obj, "", 1))
		}
	}
	if len(calls) > 0 {
		for i := range calls {
			if calls[i].ID == "" {
				calls[i].ID = webCallID(i)
			}
		}
		// DeepSeek renders a code fence with a small language label and copy
		// controls. Depending on the DOM, innerText can expose the label as a
		// standalone "tool"/"json" line. It is UI chrome, not model prose.
		if content == "tool" || content == "json" {
			content = ""
		}
	}
	return content, calls
}

var webFencePattern = regexp.MustCompile("(?s)```(?:tool|json)?[ \t]*\r?\n?(.*?)```")

func parseWebToolPayload(raw string, allowed map[string]bool) []ToolCall {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	var value any
	if err := json.Unmarshal([]byte(raw), &value); err != nil {
		return nil
	}
	return webCallsFromValue(value, allowed)
}

func webCallsFromValue(value any, allowed map[string]bool) []ToolCall {
	switch typed := value.(type) {
	case []any:
		var out []ToolCall
		for _, item := range typed {
			out = append(out, webCallsFromValue(item, allowed)...)
			if len(out) >= 4 {
				break
			}
		}
		return out
	case map[string]any:
		name, args := webCallFields(typed)
		if name == "" || !allowed[name] {
			return nil
		}
		raw, _ := json.Marshal(args)
		return []ToolCall{{ID: webCallID(0), Name: name, Arguments: string(raw)}}
	default:
		return nil
	}
}

func webCallFields(obj map[string]any) (string, any) {
	if fn, ok := obj["function"].(map[string]any); ok {
		name, args := webCallFields(fn)
		if name != "" {
			return name, args
		}
	}
	name, _ := obj["name"].(string)
	if strings.TrimSpace(name) == "" {
		name, _ = obj["tool"].(string)
	}
	if strings.TrimSpace(name) == "" {
		return "", nil
	}
	args, ok := obj["arguments"]
	if !ok {
		args = obj["args"]
	}
	if args == nil {
		args = map[string]any{}
	}
	if text, ok := args.(string); ok {
		var decoded any
		if json.Unmarshal([]byte(text), &decoded) == nil {
			args = decoded
		}
	}
	return strings.TrimSpace(name), args
}

func findWebToolObject(text string, allowed map[string]bool) (string, string, string, bool) {
	for start := 0; start < len(text); start++ {
		if text[start] != '{' {
			continue
		}
		end := matchingBrace(text, start)
		if end <= start {
			continue
		}
		raw := text[start : end+1]
		var value any
		if json.Unmarshal([]byte(raw), &value) != nil {
			continue
		}
		calls := webCallsFromValue(value, allowed)
		if len(calls) == 0 {
			continue
		}
		return raw, calls[0].Name, calls[0].Arguments, true
	}
	return "", "", "", false
}

func matchingBrace(text string, start int) int {
	depth := 0
	inString := false
	escaped := false
	for i := start; i < len(text); i++ {
		ch := text[i]
		if inString {
			if escaped {
				escaped = false
			} else if ch == '\\' {
				escaped = true
			} else if ch == '"' {
				inString = false
			}
			continue
		}
		switch ch {
		case '"':
			inString = true
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

func webCallID(index int) string {
	return fmt.Sprintf("web-%d-%d", time.Now().UnixNano(), index)
}
