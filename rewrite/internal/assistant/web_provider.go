package assistant

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

const (
	maxWebPromptRunes = 50000
	maxWebToolResult  = 12000
)

// webSendRequest is one page turn. ThreadURL pins the DeepSeek conversation;
// NewChat is only used when there is no usable binding.
type webSendRequest struct {
	ConversationID string
	ThreadURL      string
	Prompt         string
	NewChat        bool
	// Files are local artifact paths attached to this page message. The
	// bridge uploads them after navigation and before typing the prompt.
	Files []string
	// Priority 0 is a user turn, 1 is a tool continuation. The pacer uses
	// the upper half of the delay window for the high-frequency tool case.
	Priority int
}

type webPageSnapshot struct {
	URL            string
	ThreadID       string
	Title          string
	UserCount      int
	AssistantCount int
	LastText       string
	Stop           bool
	Ready          bool
	LoginRequired  bool
}

type webSendResult struct {
	Text        string
	Page        webPageSnapshot
	Uploaded    bool
	UploadError string
}

// webSender is the part of webBridge the provider depends on. Keeping it as
// an interface lets session/continuity tests run without a browser.
type webSender interface {
	Send(ctx context.Context, req webSendRequest) (webSendResult, error)
}

type webSession struct {
	binding WebBinding
	seen    []ChatMessage
}

type webProvider struct {
	bridge   webSender
	mu       sync.Mutex
	sessions map[string]*webSession
	load     func(string) *WebBinding
	save     func(string, WebBinding)
}

func newWebProvider(bridge webSender, load func(string) *WebBinding, save func(string, WebBinding)) *webProvider {
	return &webProvider{bridge: bridge, sessions: map[string]*webSession{}, load: load, save: save}
}

func (p *webProvider) sessionLocked(convID string) *webSession {
	if p.sessions == nil {
		p.sessions = map[string]*webSession{}
	}
	sess := p.sessions[convID]
	if sess == nil {
		sess = &webSession{}
		if p.load != nil {
			if binding := p.load(convID); binding != nil {
				sess.binding = *binding
			}
		}
		p.sessions[convID] = sess
	}
	return sess
}

type webPlanMode string

const (
	webPlanFull    webPlanMode = "full"
	webPlanDelta   webPlanMode = "delta"
	webPlanHandoff webPlanMode = "handoff"
)

func (p *webProvider) Chat(ctx context.Context, req ChatRequest) (ChatResponse, error) {
	if p.bridge == nil {
		return ChatResponse{}, errors.New("网页版会话未初始化")
	}
	p.mu.Lock()
	sess := p.sessionLocked(req.SessionKey)
	binding := sess.binding
	seen := cloneChatMessages(sess.seen)
	p.mu.Unlock()

	mode, delta := planWebSend(req, binding, seen)
	if mode == webPlanDelta && strings.Contains(strings.ToLower(binding.LastError), "context canceled") {
		// Tell the page why the previous turn ended, so the model does not
		// assume its interrupted tool call is still pending.
		delta = append([]ChatMessage{{Role: RoleUser, Content: "（上一轮已被用户停止；请从当前消息继续，不要重复未完成的工具调用。）"}}, delta...)
	}
	prompt := buildWebPrompt(req, delta, mode == webPlanFull)
	if mode == webPlanHandoff {
		prompt = buildWebHandoffPrompt(req)
	}
	priority := 0
	var files []string
	seenFiles := map[string]bool{}
	for _, msg := range delta {
		if msg.Role == RoleTool {
			priority = 1
		}
		if msg.Role == RoleTool && msg.ArtifactPath != "" && !seenFiles[msg.ArtifactPath] {
			seenFiles[msg.ArtifactPath] = true
			files = append(files, msg.ArtifactPath)
			if len(files) >= 4 {
				break
			}
		}
	}
	if mode == webPlanHandoff {
		// A handoff starts a new page thread; keep the most recent long
		// results available as attachments instead of only 300-char notes.
		for i := len(req.Messages) - 1; i >= 0 && len(files) < 4; i-- {
			msg := req.Messages[i]
			if msg.Role == RoleTool && msg.ArtifactPath != "" && !seenFiles[msg.ArtifactPath] {
				seenFiles[msg.ArtifactPath] = true
				files = append(files, msg.ArtifactPath)
			}
		}
	}
	result, err := p.bridge.Send(ctx, webSendRequest{
		ConversationID: req.SessionKey,
		ThreadURL:      binding.ThreadURL,
		Prompt:         prompt,
		NewChat:        mode != webPlanDelta,
		Files:          files,
		Priority:       priority,
	})
	if err != nil {
		p.noteError(req.SessionKey, err)
		return ChatResponse{}, err
	}
	content, calls := parseWebReply(result.Text, req.Tools)
	if len(calls) == 0 && strings.TrimSpace(content) == "" {
		// Empty browser replies are usually a transient render/stream glitch.
		// Nudge the same thread once before failing the turn; opening a new
		// chat here would throw away the page context the user just built.
		retryURL := result.Page.URL
		if strings.TrimSpace(retryURL) == "" {
			retryURL = binding.ThreadURL
		}
		retry, retryErr := p.bridge.Send(ctx, webSendRequest{
			ConversationID: req.SessionKey,
			ThreadURL:      retryURL,
			Prompt:         webNudgePrompt(),
			NewChat:        false,
			Priority:       1,
		})
		if retryErr != nil {
			p.noteError(req.SessionKey, retryErr)
			return ChatResponse{}, retryErr
		}
		result = retry
		content, calls = parseWebReply(result.Text, req.Tools)
	}
	if len(calls) == 0 && strings.Contains(result.Text, "<lps_tool_call") {
		// The model tried to call a tool but the payload was not valid JSON.
		// Ask for one corrected block in the same thread before treating the
		// turn as plain text.
		retryURL := result.Page.URL
		if strings.TrimSpace(retryURL) == "" {
			retryURL = binding.ThreadURL
		}
		retry, retryErr := p.bridge.Send(ctx, webSendRequest{
			ConversationID: req.SessionKey,
			ThreadURL:      retryURL,
			Prompt:         webProtocolRepairPrompt(),
			NewChat:        false,
			Priority:       1,
		})
		if retryErr == nil {
			result = retry
			content, calls = parseWebReply(result.Text, req.Tools)
		}
	}
	if len(calls) == 0 && strings.TrimSpace(content) == "" {
		err := errors.New("DeepSeek 网页版连续两次没有返回内容，请重试")
		p.noteError(req.SessionKey, err)
		return ChatResponse{}, err
	}
	p.commit(req, result, mode == webPlanHandoff)
	return ChatResponse{
		Content:      content,
		ToolCalls:    calls,
		FinishReason: finishReason(calls),
		InputTokens:  estimateTokens(prompt),
		OutputTokens: estimateTokens(result.Text),
	}, nil
}

// planWebSend decides between a full prompt (no usable thread) and a delta
// (the thread already holds the earlier host messages). The in-memory prefix
// is preferred; the persisted HostMessages/HostTailID pair covers restarts.
func planWebSend(req ChatRequest, binding WebBinding, seen []ChatMessage) (webPlanMode, []ChatMessage) {
	if len(req.Messages) == 0 || strings.TrimSpace(binding.ThreadURL) == "" {
		return webPlanFull, nil
	}
	if req.AutoHandoffTurns > 0 && binding.Turns >= req.AutoHandoffTurns {
		return webPlanHandoff, nil
	}
	if len(seen) > 0 && len(req.Messages) >= len(seen) && sameChatPrefix(seen, req.Messages) {
		if delta := webDeltaMessages(req.Messages[len(seen):]); len(delta) > 0 {
			return webPlanDelta, delta
		}
	}
	if binding.HostMessages > 0 && binding.HostMessages <= len(req.Messages) && binding.HostTailID != "" {
		tail := req.Messages[binding.HostMessages-1]
		if tail.ID == binding.HostTailID {
			if delta := webDeltaMessages(req.Messages[binding.HostMessages:]); len(delta) > 0 {
				return webPlanDelta, delta
			}
		}
	}
	// A thread exists but the host transcript no longer matches it (trimmed,
	// interrupted, or restored from an older build). Replaying the whole
	// transcript is risky and often exceeds the web input limit; hand off a
	// compact brief into a fresh thread instead.
	return webPlanHandoff, nil
}

func webNudgePrompt() string {
	return "【系统提示】你上一条没有返回可见内容。请直接继续上一条任务；如果需要工具，只输出一个 <lps_tool_call>{\"name\":\"工具名\",\"arguments\":{}}</lps_tool_call>；否则给出最终答复。"
}

func webProtocolRepairPrompt() string {
	return "【系统提示】上一条里的 <lps_tool_call> 格式无效（JSON 无法解析，或 arguments 不是对象）。请只重新输出一个合法的 <lps_tool_call>{\"name\":\"工具名\",\"arguments\":{...}}</lps_tool_call>；如果不需要工具，直接给出最终答复。"
}

// buildWebHandoffPrompt replaces a full transcript replay when the bound page
// is gone or no longer matches the host record. The new thread gets a compact
// brief instead of tens of thousands of characters of old tool output.
func buildWebHandoffPrompt(req ChatRequest) string {
	var system string
	var users []string
	var toolNotes []string
	for _, msg := range req.Messages {
		switch msg.Role {
		case "system":
			if system == "" {
				system = msg.Content
			}
		case RoleUser:
			users = append(users, truncateText(msg.Content, 1200))
			if len(users) > 4 {
				users = users[len(users)-4:]
			}
		case RoleTool:
			name := "工具结果"
			if msg.Name != "" {
				name = msg.Name
			}
			note := "- " + name + "：" + truncateText(msg.Content, 300)
			if msg.ArtifactPath != "" {
				note += "（附件：" + webArtifactDisplay(msg.ArtifactPath) + "）"
			}
			toolNotes = append(toolNotes, note)
			if len(toolNotes) > 5 {
				toolNotes = toolNotes[len(toolNotes)-5:]
			}
		}
	}
	var b strings.Builder
	b.WriteString("<lps_handoff>\n")
	b.WriteString("这是一次网页对话交接：原网页对话不可用或与本地记录不一致，下面是宿主保存的进度。\n")
	if strings.TrimSpace(system) != "" {
		b.WriteString("<lps_system>\n")
		b.WriteString(truncateText(system, 3000))
		b.WriteString("\n</lps_system>\n")
	}
	b.WriteString("<lps_goal>继续完成用户当前任务。</lps_goal>\n")
	b.WriteString("<lps_recent>\n")
	for _, text := range users {
		b.WriteString("【用户】")
		b.WriteString(text)
		b.WriteString("\n")
	}
	b.WriteString("</lps_recent>\n")
	if len(toolNotes) > 0 {
		b.WriteString("<lps_progress>\n")
		b.WriteString("最近执行的工具（仅供参考，不要重复副作用操作）：\n")
		for _, note := range toolNotes {
			b.WriteString(note)
			b.WriteString("\n")
		}
		b.WriteString("</lps_progress>\n")
	}
	writeWebToolProtocol(&b, req.Tools)
	b.WriteString("<lps_task>先复述目标（一句），然后直接继续最后一条用户消息；信息不足先问一个关键问题；不要重复已完成的副作用操作。</lps_task>\n")
	b.WriteString("</lps_handoff>")
	prompt := strings.TrimSpace(b.String())
	runes := []rune(prompt)
	if len(runes) > 8000 {
		prompt = string(runes[:8000]) + "\n…（交接简报已截断）"
	}
	return prompt
}

func (p *webProvider) noteError(convID string, err error) {
	p.mu.Lock()
	sess := p.sessionLocked(convID)
	sess.binding.LastError = err.Error()
	sess.binding.LastUsed = now()
	binding := sess.binding
	p.mu.Unlock()
	if p.save != nil {
		p.save(convID, binding)
	}
}

func (p *webProvider) commit(req ChatRequest, result webSendResult, handoff bool) {
	p.mu.Lock()
	sess := p.sessionLocked(req.SessionKey)
	sess.seen = cloneChatMessages(req.Messages)
	binding := sess.binding
	if result.Page.URL != "" {
		binding.ThreadURL = result.Page.URL
	}
	if result.Page.ThreadID != "" {
		binding.ThreadID = result.Page.ThreadID
	} else if id := parseWebThreadID(binding.ThreadURL); id != "" {
		binding.ThreadID = id
	}
	if result.Page.Title != "" {
		binding.Title = result.Page.Title
	}
	binding.HostMessages = len(req.Messages)
	binding.HostTailID = lastChatMessageID(req.Messages)
	binding.UserCount = result.Page.UserCount
	binding.AssistantCount = result.Page.AssistantCount
	binding.LastReplyHash = hashWebText(result.Page.LastText)
	if handoff {
		binding.Epoch++
		binding.Turns = 1
	} else {
		binding.Turns++
	}
	binding.State = "active"
	binding.LastUsed = now()
	binding.LastError = ""
	if binding.BoundAt == 0 {
		binding.BoundAt = binding.LastUsed
	}
	sess.binding = binding
	p.mu.Unlock()
	if p.save != nil {
		p.save(req.SessionKey, binding)
	}
}

func lastChatMessageID(messages []ChatMessage) string {
	for i := len(messages) - 1; i >= 0; i-- {
		if id := strings.TrimSpace(messages[i].ID); id != "" {
			return id
		}
	}
	return ""
}

// parseWebThreadID extracts the DeepSeek conversation id from a page URL.
// Keep a couple of fallbacks so a URL format tweak does not silently disable
// resume; the caller falls back to a handoff when nothing matches.
func parseWebThreadID(rawURL string) string {
	for _, pattern := range []*regexp.Regexp{
		regexp.MustCompile(`/a/chat/s/([A-Za-z0-9_-]+)`),
		regexp.MustCompile(`/chat/s/([A-Za-z0-9_-]+)`),
		regexp.MustCompile(`/s/([A-Za-z0-9_-]{8,})`),
	} {
		if match := pattern.FindStringSubmatch(rawURL); len(match) == 2 {
			return match[1]
		}
	}
	return ""
}

func hashWebText(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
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
		// The system prompt is host policy, not part of the page
		// conversation. It can legitimately change (skills, summary,
		// compaction notice) without meaning the browser thread changed.
		if a.Role == "system" || b.Role == "system" {
			if a.Role != b.Role {
				return false
			}
			continue
		}
		// Persisted message IDs are stable even when wireMessages strips an
		// interrupted tool call or the stored text is capped. Prefer them over
		// text equality when both sides carry an ID.
		if a.ID != "" && b.ID != "" {
			if a.Role != b.Role || a.ID != b.ID {
				return false
			}
			continue
		}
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
		writeWebToolProtocol(&b, req.Tools)
		b.WriteString("\n<conversation>\n")
		for _, msg := range history {
			writeWebMessage(&b, msg)
		}
		b.WriteString("</conversation>\n")
	} else {
		b.WriteString("【继续任务】下面是新的用户消息或工具结果。请沿用之前的系统约束和工具协议继续。\n")
		b.WriteString("需要调用工具时，只输出一个 <lps_tool_call>{\"name\":\"工具名\",\"arguments\":{}}</lps_tool_call>；不需要工具时直接给出最终答复。\n\n")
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

func writeWebToolProtocol(b *strings.Builder, tools []ToolSpec) {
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
	b.WriteString("<lps_tool_call>{\"name\":\"工具名\",\"arguments\":{}}</lps_tool_call>\n\n")
	b.WriteString("规则：\n")
	b.WriteString("1. 一次只请求一个工具，等待宿主返回【工具结果】后再继续。\n")
	b.WriteString("2. 标签外不要输出解释、前言或伪造的结果；不要用 Markdown 代码块伪装工具调用。\n")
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
		if msg.ArtifactPath != "" {
			b.WriteString("（完整结果已保存为本地文件）】\n")
			b.WriteString("文件：")
			b.WriteString(webArtifactDisplay(msg.ArtifactPath))
			b.WriteString("（宿主本地文件）\n如果网页附件已上传，请优先读取附件；下面是头尾兜底内容：\n")
			b.WriteString(truncateWebArtifactResult(msg.Content))
		} else {
			b.WriteString("】\n")
			b.WriteString(truncateWebToolResult(msg.Content))
		}
		b.WriteString("\n")
	}
}

func webArtifactDisplay(path string) string {
	name := filepath.Base(path)
	if name == "" || name == "." || name == string(filepath.Separator) {
		return "附件"
	}
	return name
}

func truncateWebArtifactResult(text string) string {
	text = sanitizeWebData(text)
	runes := []rune(text)
	if len(runes) <= 3700 {
		return text
	}
	head, tail := 2500, 1200
	omitted := len(runes) - head - tail
	return string(runes[:head]) + fmt.Sprintf("\n…（中间 %d 字符已省略；完整内容见附件/本地文件）…\n", omitted) + string(runes[len(runes)-tail:])
}

func truncateWebToolResult(text string) string {
	text = sanitizeWebData(text)
	runes := []rune(text)
	if len(runes) <= maxWebToolResult {
		return text
	}
	head := 6000
	tail := 3000
	if head > len(runes) {
		head = len(runes)
	}
	if tail > len(runes)-head {
		tail = len(runes) - head
	}
	omitted := len(runes) - head - tail
	if omitted < 0 {
		omitted = 0
	}
	return string(runes[:head]) + fmt.Sprintf("\n…（中间 %d 字符已省略；需要更多内容请读取工作区文件）…\n", omitted) + string(runes[len(runes)-tail:])
}

// sanitizeWebData prevents tool output from forging the host protocol or a
// conversation role marker. It is not a general HTML sanitizer; the prompt
// already tells the model to treat tool output as data.
func sanitizeWebData(text string) string {
	text = strings.ReplaceAll(text, "<lps_tool_call", "&lt;lps_tool_call")
	text = strings.ReplaceAll(text, "<lps_tool_result", "&lt;lps_tool_result")
	text = strings.ReplaceAll(text, "【用户】", "［用户］")
	text = strings.ReplaceAll(text, "【助手】", "［助手］")
	return text
}

func parseWebReply(text string, tools []ToolSpec) (string, []ToolCall) {
	allowed := map[string]bool{}
	for _, tool := range tools {
		allowed[tool.Function.Name] = true
	}
	var calls []ToolCall
	content := text
	content, calls = extractWebCalls(content, webToolTagPattern, allowed, calls)
	if len(calls) < 4 {
		content, calls = extractWebCalls(content, webToolFencePattern, allowed, calls)
	}
	content = strings.TrimSpace(content)
	if len(calls) > 0 {
		for i := range calls {
			if calls[i].ID == "" {
				calls[i].ID = webCallID(i)
			}
		}
		if content == "tool" || content == "json" {
			content = ""
		}
	}
	return content, calls
}

// extractWebCalls removes valid protocol blocks from the visible answer and
// returns the parsed calls. Invalid blocks are left in place so the user can
// see what the model actually wrote.
func extractWebCalls(text string, pattern *regexp.Regexp, allowed map[string]bool, calls []ToolCall) (string, []ToolCall) {
	var kept strings.Builder
	rest := text
	for len(calls) < 4 {
		loc := pattern.FindStringSubmatchIndex(rest)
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
	}
	kept.WriteString(rest)
	return kept.String(), calls
}

var (
	webToolTagPattern   = regexp.MustCompile("(?s)<lps_tool_call[^>]*>(.*?)</lps_tool_call>")
	webToolFencePattern = regexp.MustCompile("(?s)```tool\\s*(.*?)```")
)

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

func webCallID(index int) string {
	return fmt.Sprintf("web-%d-%d", time.Now().UnixNano(), index)
}
