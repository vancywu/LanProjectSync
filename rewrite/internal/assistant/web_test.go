package assistant

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestConfigDefaultsToWebMode(t *testing.T) {
	cfg := Config{}
	cfg.Normalize()
	if cfg.Mode != ModeWeb {
		t.Fatalf("new config should default to web mode, got %q", cfg.Mode)
	}
	cfg.Mode = "unknown"
	cfg.Normalize()
	if cfg.Mode != ModeWeb {
		t.Fatalf("unknown mode should fall back to web, got %q", cfg.Mode)
	}
	cfg.Mode = ModeAPI
	cfg.Normalize()
	if cfg.Mode != ModeAPI {
		t.Fatalf("api mode should be preserved, got %q", cfg.Mode)
	}
}

func TestManagerWebModeNeedsNoAPIKey(t *testing.T) {
	m, _ := testManager(t)
	m.cfg.Mode = ModeWeb
	m.key = ""
	m.webFactory = func(Config) Provider {
		return ProviderFunc(func(_ context.Context, _ ChatRequest) (ChatResponse, error) {
			return ChatResponse{Content: "网页版完成。"}, nil
		})
	}
	if !m.State().Configured {
		t.Fatal("web mode with a work root should be configured without an API key")
	}
	if _, err := m.Send("测试网页版"); err != nil {
		t.Fatal(err)
	}
	state := waitIdle(t, m)
	if state.Run.Error != "" {
		t.Fatalf("unexpected web run error: %s", state.Run.Error)
	}
	conv, err := m.Conversation("")
	if err != nil {
		t.Fatal(err)
	}
	if conv.Messages[len(conv.Messages)-1].Content != "网页版完成。" {
		t.Fatalf("unexpected final message: %+v", conv.Messages)
	}
}

func TestParseWebReplyFencedToolCall(t *testing.T) {
	fence := strings.Repeat(string(rune(96)), 3)
	tools := []ToolSpec{{Function: FunctionSpec{Name: "read_file"}}}
	reply := "我先读取文件。\n\n" + fence + "tool\n{\"name\":\"read_file\",\"arguments\":{\"path\":\"a.txt\"}}\n" + fence
	content, calls := parseWebReply(reply, tools)
	if content != "我先读取文件。" {
		t.Fatalf("unexpected content: %q", content)
	}
	if len(calls) != 1 || calls[0].Name != "read_file" || calls[0].Arguments != "{\"path\":\"a.txt\"}" {
		t.Fatalf("unexpected calls: %+v", calls)
	}
	if calls[0].ID == "" {
		t.Fatal("web tool call should have an id")
	}
}

func TestParseWebReplyDropsCodeFenceLabel(t *testing.T) {
	fence := strings.Repeat(string(rune(96)), 3)
	tools := []ToolSpec{{Function: FunctionSpec{Name: "list_directory"}}}
	reply := "tool\n" + fence + "tool\n{\"name\":\"list_directory\",\"arguments\":{}}\n" + fence
	content, calls := parseWebReply(reply, tools)
	if content != "" {
		t.Fatalf("code-fence UI label leaked into content: %q", content)
	}
	if len(calls) != 1 || calls[0].Name != "list_directory" {
		t.Fatalf("unexpected calls: %+v", calls)
	}
}

func TestParseWebReplyRejectsBareJSON(t *testing.T) {
	tools := []ToolSpec{{Function: FunctionSpec{Name: "list_directory"}}}
	content, calls := parseWebReply("结果如下：{\"tool\":\"list_directory\",\"args\":{\"path\":\".\"}}", tools)
	if len(calls) != 0 {
		t.Fatalf("bare JSON must not be dispatched as a tool call: %+v", calls)
	}
	if !strings.Contains(content, "结果如下") {
		t.Fatalf("surrounding answer was lost: %q", content)
	}
	_, unknown := parseWebReply("{\"name\":\"delete_everything\",\"arguments\":{}}", tools)
	if len(unknown) != 0 {
		t.Fatalf("unknown tool must not be dispatched: %+v", unknown)
	}
}

func TestParseWebReplyTaggedToolCall(t *testing.T) {
	tools := []ToolSpec{{Function: FunctionSpec{Name: "list_directory"}}}
	reply := "先读取。\n<lps_tool_call nonce=\"n1\">{\"name\":\"list_directory\",\"arguments\":{}}</lps_tool_call>"
	content, calls := parseWebReply(reply, tools)
	if content != "先读取。" {
		t.Fatalf("unexpected content: %q", content)
	}
	if len(calls) != 1 || calls[0].Name != "list_directory" {
		t.Fatalf("tagged tool call was not parsed: %+v", calls)
	}
}

func TestParseWebReplyRejectsJSONFence(t *testing.T) {
	fence := strings.Repeat(string(rune(96)), 3)
	tools := []ToolSpec{{Function: FunctionSpec{Name: "list_directory"}}}
	reply := fence + "json\n{\"name\":\"list_directory\",\"arguments\":{}}\n" + fence
	if _, calls := parseWebReply(reply, tools); len(calls) != 0 {
		t.Fatalf("json code fence must not be dispatched: %+v", calls)
	}
}

func TestWebStatusReadableWhileSendHoldsLock(t *testing.T) {
	bridge := newWebBridge(t.TempDir())
	bridge.mu.Lock()
	done := make(chan WebStatus, 1)
	go func() { done <- bridge.Status() }()
	select {
	case status := <-done:
		if status.Message == "" {
			t.Fatal("status should have a message")
		}
	case <-time.After(time.Second):
		bridge.mu.Unlock()
		t.Fatal("Status blocked on the Send mutex; state polling would freeze during a web reply")
	}
	bridge.mu.Unlock()
}

func TestManagerStateDoesNotBlockOnWebSend(t *testing.T) {
	m, err := New(t.TempDir(), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	m.web.mu.Lock()
	done := make(chan State, 1)
	go func() { done <- m.State() }()
	select {
	case <-done:
	case <-time.After(time.Second):
		m.web.mu.Unlock()
		t.Fatal("Manager.State blocked while a web send held the bridge lock")
	}
	m.web.mu.Unlock()
}

func TestWebRefreshDoesNotBlockDuringSend(t *testing.T) {
	bridge := newWebBridge(t.TempDir())
	bridge.mu.Lock()
	done := make(chan struct{})
	go func() {
		_, _ = bridge.Refresh(context.Background())
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		bridge.mu.Unlock()
		t.Fatal("Refresh queued behind the send lock; the status button would hang")
	}
	bridge.mu.Unlock()
}

func TestBuildWebPromptIncludesProtocolAndSkipsRenderedAssistant(t *testing.T) {
	req := ChatRequest{
		Messages: []ChatMessage{
			{Role: "system", Content: "HOST RULES"},
			{Role: "user", Content: "看看目录"},
			{Role: "assistant", Content: "我来调用工具", ToolCalls: []ToolCall{{ID: "c1", Name: "list_directory", Arguments: "{}"}}},
			{Role: "tool", Name: "list_directory", Content: "a.txt"},
		},
		Tools: []ToolSpec{{
			Type: "function",
			Function: FunctionSpec{
				Name:        "list_directory",
				Description: "列出目录",
				Parameters:  map[string]any{"type": "object"},
			},
		}},
	}
	full := buildWebPrompt(req, nil, true)
	for _, want := range []string{"HOST RULES", "<tool_protocol>", "list_directory", "看看目录"} {
		if !strings.Contains(full, want) {
			t.Fatalf("full prompt missing %q", want)
		}
	}
	delta := buildWebPrompt(req, webDeltaMessages(req.Messages[2:]), false)
	if strings.Contains(delta, "我来调用工具") {
		t.Fatal("delta prompt repeated the browser's assistant response")
	}
	if !strings.Contains(delta, "a.txt") {
		t.Fatal("delta prompt missing the tool result")
	}
}
