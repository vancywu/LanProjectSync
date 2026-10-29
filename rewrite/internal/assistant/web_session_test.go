package assistant

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
)

type fakeWebSender struct {
	mu         sync.Mutex
	prompts    []string
	newChats   []bool
	threadURLs []string
	files      [][]string
	replies    []string
	errs       []error
}

func (f *fakeWebSender) Send(_ context.Context, req webSendRequest) (webSendResult, error) {
	f.mu.Lock()
	f.prompts = append(f.prompts, req.Prompt)
	f.newChats = append(f.newChats, req.NewChat)
	f.threadURLs = append(f.threadURLs, req.ThreadURL)
	f.files = append(f.files, append([]string(nil), req.Files...))
	index := len(f.prompts) - 1
	var reply string
	var err error
	if index < len(f.replies) {
		reply = f.replies[index]
	} else {
		reply = "好的"
	}
	if index < len(f.errs) {
		err = f.errs[index]
	}
	f.mu.Unlock()
	if err != nil {
		return webSendResult{}, err
	}
	threadID := "thread-1"
	return webSendResult{
		Text: reply,
		Page: webPageSnapshot{
			URL:            "https://chat.deepseek.com/a/chat/s/" + threadID,
			ThreadID:       threadID,
			Title:          "demo",
			UserCount:      1,
			AssistantCount: 1,
			LastText:       reply,
			Ready:          true,
		},
	}, nil
}

func TestSystemPromptStableWithinRun(t *testing.T) {
	cfg := DefaultConfig()
	first := buildSystemPrompt(cfg, "C:/work", []Skill{{Name: "demo", Description: "演示"}}, "", 0)
	second := buildSystemPrompt(cfg, "C:/work", []Skill{{Name: "demo", Description: "演示"}}, "", 0)
	if first != second {
		t.Fatal("system prompt changed between steps; every web request would reset the thread")
	}
	if strings.Contains(first, "时间：") {
		t.Fatal("system prompt still contains a volatile clock")
	}
}

func TestSameChatPrefixIgnoresSystemPrompt(t *testing.T) {
	old := []ChatMessage{
		{Role: "system", Content: "host rules v1"},
		{Role: "user", Content: "one"},
	}
	current := []ChatMessage{
		{Role: "system", Content: "host rules v2"},
		{Role: "user", Content: "one"},
		{Role: "assistant", Content: "reply"},
		{Role: "user", Content: "two"},
	}
	if !sameChatPrefix(old, current) {
		t.Fatal("system prompt change must not invalidate the page prefix")
	}
	current[1].Content = "different"
	if sameChatPrefix(old, current) {
		t.Fatal("a changed user message must invalidate the prefix")
	}
}

func TestWebSessionUsesDeltaAcrossTurns(t *testing.T) {
	sender := &fakeWebSender{replies: []string{"第一轮回复", "第二轮回复"}}
	provider := newWebProvider(sender, nil, nil)

	first := ChatRequest{
		SessionKey: "conv-1",
		Messages: []ChatMessage{
			{Role: "system", Content: "rules one"},
			{Role: "user", Content: "first-question"},
		},
	}
	if _, err := provider.Chat(context.Background(), first); err != nil {
		t.Fatal(err)
	}

	second := ChatRequest{
		SessionKey: "conv-1",
		Messages: []ChatMessage{
			{Role: "system", Content: "rules two"},
			{Role: "user", Content: "first-question"},
			{Role: "assistant", Content: "第一轮回复"},
			{Role: "user", Content: "second-question"},
		},
	}
	if _, err := provider.Chat(context.Background(), second); err != nil {
		t.Fatal(err)
	}

	sender.mu.Lock()
	defer sender.mu.Unlock()
	if len(sender.newChats) != 2 {
		t.Fatalf("expected two sends, got %d", len(sender.newChats))
	}
	if !sender.newChats[0] {
		t.Fatal("the first send should create a new web chat")
	}
	if sender.newChats[1] {
		t.Fatal("the second send should reuse the same web chat, not reset")
	}
	if strings.Contains(sender.prompts[1], "first-question") {
		t.Fatal("delta prompt must not replay the earlier user message")
	}
	if !strings.Contains(sender.prompts[1], "second-question") {
		t.Fatal("delta prompt is missing the new user message")
	}
	if sender.threadURLs[1] == "" {
		t.Fatal("the second send must pin the persisted thread URL")
	}
}

func TestWebSessionKeepsBindingOnCancel(t *testing.T) {
	sender := &fakeWebSender{
		replies: []string{"第一轮回复", "", "恢复回复"},
		errs:    []error{nil, context.Canceled, nil},
	}
	provider := newWebProvider(sender, nil, nil)
	base := ChatRequest{
		SessionKey: "conv-cancel",
		Messages: []ChatMessage{
			{Role: "system", Content: "rules"},
			{Role: "user", Content: "first-question"},
		},
	}
	if _, err := provider.Chat(context.Background(), base); err != nil {
		t.Fatal(err)
	}

	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	interrupted := ChatRequest{
		SessionKey: "conv-cancel",
		Messages: []ChatMessage{
			{Role: "system", Content: "rules changed"},
			{Role: "user", Content: "first-question"},
			{Role: "assistant", Content: "第一轮回复"},
			{Role: "user", Content: "second-question"},
		},
	}
	if _, err := provider.Chat(canceled, interrupted); err == nil {
		t.Fatal("a canceled send should return an error")
	}
	provider.mu.Lock()
	sess := provider.sessions["conv-cancel"]
	keptURL := ""
	keptSeen := 0
	if sess != nil {
		keptURL = sess.binding.ThreadURL
		keptSeen = len(sess.seen)
	}
	provider.mu.Unlock()
	if keptURL == "" || keptSeen == 0 {
		t.Fatal("canceling a send must keep the page binding so the next turn can continue")
	}

	resumed := ChatRequest{
		SessionKey: "conv-cancel",
		Messages: []ChatMessage{
			{Role: "system", Content: "rules changed again"},
			{Role: "user", Content: "first-question"},
			{Role: "assistant", Content: "第一轮回复"},
			{Role: "user", Content: "after-stop"},
		},
	}
	if _, err := provider.Chat(context.Background(), resumed); err != nil {
		t.Fatal(err)
	}
	sender.mu.Lock()
	defer sender.mu.Unlock()
	if sender.newChats[len(sender.newChats)-1] {
		t.Fatal("after a stop, the next turn must continue in the same web chat")
	}
	if !strings.Contains(sender.prompts[len(sender.prompts)-1], "已被用户停止") {
		t.Fatal("the next turn should tell the page that the previous turn was stopped")
	}
}

func TestWebSessionResetsForAnotherConversation(t *testing.T) {
	sender := &fakeWebSender{replies: []string{"a", "b"}}
	provider := newWebProvider(sender, nil, nil)
	first := ChatRequest{SessionKey: "conv-a", Messages: []ChatMessage{{Role: "system", Content: "s"}, {Role: "user", Content: "a"}}}
	second := ChatRequest{SessionKey: "conv-b", Messages: []ChatMessage{{Role: "system", Content: "s"}, {Role: "user", Content: "b"}}}
	if _, err := provider.Chat(context.Background(), first); err != nil {
		t.Fatal(err)
	}
	if _, err := provider.Chat(context.Background(), second); err != nil {
		t.Fatal(err)
	}
	sender.mu.Lock()
	defer sender.mu.Unlock()
	if !sender.newChats[1] {
		t.Fatal("a different conversation must not reuse another conversation's thread")
	}
}

func TestWebSessionUsesPersistedBindingAfterRestart(t *testing.T) {
	stored := map[string]WebBinding{}
	load := func(id string) *WebBinding {
		binding, ok := stored[id]
		if !ok {
			return nil
		}
		copy := binding
		return &copy
	}
	save := func(id string, binding WebBinding) { stored[id] = binding }

	firstSender := &fakeWebSender{replies: []string{"first"}}
	first := newWebProvider(firstSender, load, save)
	request := ChatRequest{
		SessionKey: "conv-restart",
		Messages: []ChatMessage{
			{Role: "system", Content: "rules"},
			{Role: "user", Content: "first-question", ID: "m1"},
		},
	}
	if _, err := first.Chat(context.Background(), request); err != nil {
		t.Fatal(err)
	}
	if stored["conv-restart"].ThreadURL == "" || stored["conv-restart"].HostTailID != "m1" {
		t.Fatalf("binding was not persisted: %+v", stored["conv-restart"])
	}

	secondSender := &fakeWebSender{replies: []string{"second"}}
	second := newWebProvider(secondSender, load, save)
	continued := ChatRequest{
		SessionKey: "conv-restart",
		Messages: []ChatMessage{
			{Role: "system", Content: "rules"},
			{Role: "user", Content: "first-question", ID: "m1"},
			{Role: "assistant", Content: "first", ID: "m2"},
			{Role: "user", Content: "second-question", ID: "m3"},
		},
	}
	if _, err := second.Chat(context.Background(), continued); err != nil {
		t.Fatal(err)
	}
	secondSender.mu.Lock()
	defer secondSender.mu.Unlock()
	if secondSender.newChats[0] {
		t.Fatal("a persisted binding must be resumed, not replaced with a new chat")
	}
	if secondSender.threadURLs[0] != stored["conv-restart"].ThreadURL {
		t.Fatal("the resumed send did not pin the persisted thread URL")
	}
}

func TestWebSessionKeepsBindingOnTransportError(t *testing.T) {
	sender := &fakeWebSender{
		replies: []string{"ok", ""},
		errs:    []error{nil, errors.New("browser disconnected")},
	}
	provider := newWebProvider(sender, nil, nil)
	base := ChatRequest{SessionKey: "conv-e", Messages: []ChatMessage{{Role: "system", Content: "s"}, {Role: "user", Content: "one", ID: "m1"}}}
	if _, err := provider.Chat(context.Background(), base); err != nil {
		t.Fatal(err)
	}
	if _, err := provider.Chat(context.Background(), base); err == nil {
		t.Fatal("expected the fake bridge failure")
	}
	provider.mu.Lock()
	sess := provider.sessions["conv-e"]
	keptURL := ""
	lastError := ""
	if sess != nil {
		keptURL = sess.binding.ThreadURL
		lastError = sess.binding.LastError
	}
	provider.mu.Unlock()
	if keptURL == "" {
		t.Fatal("a transport failure must keep the binding so the bridge can reconnect")
	}
	if lastError == "" {
		t.Fatal("the transport failure should be recorded on the binding")
	}
}

func TestWebSessionRetriesEmptyReplyInSameThread(t *testing.T) {
	sender := &fakeWebSender{replies: []string{"", "recovered"}}
	provider := newWebProvider(sender, nil, nil)
	request := ChatRequest{
		SessionKey: "conv-empty",
		Messages: []ChatMessage{
			{Role: "system", Content: "rules"},
			{Role: "user", Content: "do it", ID: "m1"},
		},
	}
	response, err := provider.Chat(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	if response.Content != "recovered" {
		t.Fatalf("unexpected retry response: %q", response.Content)
	}
	sender.mu.Lock()
	defer sender.mu.Unlock()
	if len(sender.newChats) != 2 {
		t.Fatalf("expected one retry, got %d sends", len(sender.newChats))
	}
	if !sender.newChats[0] {
		t.Fatal("the first send should create the thread")
	}
	if sender.newChats[1] {
		t.Fatal("the empty-reply retry must stay in the same thread")
	}
	if !strings.Contains(sender.prompts[1], "没有返回可见内容") {
		t.Fatalf("retry prompt missing the nudge: %q", sender.prompts[1])
	}
}

func TestWebSessionHandoffWhenHostTranscriptBreaks(t *testing.T) {
	sender := &fakeWebSender{replies: []string{"first", "handoff"}}
	provider := newWebProvider(sender, nil, nil)
	first := ChatRequest{
		SessionKey: "conv-handoff",
		Messages: []ChatMessage{
			{Role: "system", Content: "rules"},
			{Role: "user", Content: "old question", ID: "m1"},
		},
	}
	if _, err := provider.Chat(context.Background(), first); err != nil {
		t.Fatal(err)
	}
	second := ChatRequest{
		SessionKey: "conv-handoff",
		Messages: []ChatMessage{
			{Role: "system", Content: "rules"},
			{Role: "user", Content: "a different old question", ID: "m9"},
			{Role: "user", Content: "new question", ID: "m10"},
		},
	}
	if _, err := provider.Chat(context.Background(), second); err != nil {
		t.Fatal(err)
	}
	sender.mu.Lock()
	defer sender.mu.Unlock()
	if !sender.newChats[1] {
		t.Fatal("a broken host prefix should hand off to a fresh thread")
	}
	if !strings.Contains(sender.prompts[1], "<lps_handoff>") {
		t.Fatalf("handoff prompt missing marker: %q", sender.prompts[1])
	}
	if strings.Contains(sender.prompts[1], "old question") && strings.Contains(sender.prompts[1], "<lps_conversation>") {
		t.Fatal("handoff should not be a full transcript replay")
	}
	provider.mu.Lock()
	epoch := provider.sessions["conv-handoff"].binding.Epoch
	provider.mu.Unlock()
	if epoch == 0 {
		t.Fatal("handoff should increment the binding epoch")
	}
}

func TestWebSessionRepairsMalformedToolCall(t *testing.T) {
	sender := &fakeWebSender{replies: []string{
		"broken <lps_tool_call>not-json</lps_tool_call>",
		"<lps_tool_call>{\"name\":\"list_directory\",\"arguments\":{}}</lps_tool_call>",
	}}
	provider := newWebProvider(sender, nil, nil)
	request := ChatRequest{
		SessionKey: "conv-repair",
		Messages: []ChatMessage{
			{Role: "system", Content: "rules"},
			{Role: "user", Content: "list", ID: "m1"},
		},
		Tools: []ToolSpec{{Function: FunctionSpec{Name: "list_directory"}}},
	}
	response, err := provider.Chat(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	if len(response.ToolCalls) != 1 || response.ToolCalls[0].Name != "list_directory" {
		t.Fatalf("protocol repair did not yield a tool call: %+v", response)
	}
	sender.mu.Lock()
	defer sender.mu.Unlock()
	if len(sender.newChats) != 2 || sender.newChats[1] {
		t.Fatal("protocol repair must stay in the same thread")
	}
	if !strings.Contains(sender.prompts[1], "格式无效") {
		t.Fatalf("repair prompt missing explanation: %q", sender.prompts[1])
	}
}

func TestWebSessionHandsOffAtTurnLimit(t *testing.T) {
	sender := &fakeWebSender{replies: []string{"first", "second"}}
	provider := newWebProvider(sender, nil, nil)
	first := ChatRequest{
		SessionKey: "conv-turns",
		Messages: []ChatMessage{
			{Role: "system", Content: "rules"},
			{Role: "user", Content: "one", ID: "m1"},
		},
	}
	if _, err := provider.Chat(context.Background(), first); err != nil {
		t.Fatal(err)
	}
	second := ChatRequest{
		SessionKey:       "conv-turns",
		AutoHandoffTurns: 1,
		Messages: []ChatMessage{
			{Role: "system", Content: "rules"},
			{Role: "user", Content: "one", ID: "m1"},
			{Role: "assistant", Content: "first", ID: "m2"},
			{Role: "user", Content: "two", ID: "m3"},
		},
	}
	if _, err := provider.Chat(context.Background(), second); err != nil {
		t.Fatal(err)
	}
	sender.mu.Lock()
	defer sender.mu.Unlock()
	if !sender.newChats[1] {
		t.Fatal("turn limit should start a handoff thread")
	}
	if !strings.Contains(sender.prompts[1], "<lps_handoff>") {
		t.Fatalf("turn-limit prompt is not a handoff: %q", sender.prompts[1])
	}
}

func TestWebSessionPassesArtifactFiles(t *testing.T) {
	sender := &fakeWebSender{replies: []string{"first", "second"}}
	provider := newWebProvider(sender, nil, nil)
	first := ChatRequest{
		SessionKey: "conv-files",
		Messages: []ChatMessage{
			{Role: "system", Content: "rules"},
			{Role: "user", Content: "one", ID: "m1"},
		},
	}
	if _, err := provider.Chat(context.Background(), first); err != nil {
		t.Fatal(err)
	}
	second := ChatRequest{
		SessionKey: "conv-files",
		Messages: []ChatMessage{
			{Role: "system", Content: "rules"},
			{Role: "user", Content: "one", ID: "m1"},
			{Role: "assistant", ToolCalls: []ToolCall{{ID: "m2", Name: "read_file", Arguments: "{}"}}, ID: "m2"},
			{Role: "tool", Content: "result", ToolCallID: "m2", Name: "read_file", ID: "m3", ArtifactPath: "C:/outbox/result.txt"},
		},
	}
	if _, err := provider.Chat(context.Background(), second); err != nil {
		t.Fatal(err)
	}
	sender.mu.Lock()
	defer sender.mu.Unlock()
	if len(sender.files) != 2 {
		t.Fatalf("expected two sends, got %d", len(sender.files))
	}
	if len(sender.files[0]) != 0 {
		t.Fatalf("first send should not attach old files: %+v", sender.files[0])
	}
	if len(sender.files[1]) != 1 || sender.files[1][0] != "C:/outbox/result.txt" {
		t.Fatalf("artifact path was not passed to the bridge: %+v", sender.files[1])
	}
}

func TestBuildWebPromptUsesArtifactReference(t *testing.T) {
	content := strings.Repeat("x", 12000)
	prompt := buildWebPrompt(ChatRequest{
		Messages: []ChatMessage{
			{Role: "system", Content: "rules"},
			{Role: "user", Content: "read"},
			{Role: "tool", Name: "read_file", Content: content, ArtifactPath: "C:/outbox/result.txt"},
		},
	}, nil, true)
	if !strings.Contains(prompt, "已保存为本地文件") || !strings.Contains(prompt, "result.txt") {
		t.Fatal("artifact reference missing from web prompt")
	}
	if strings.Contains(prompt, "C:/outbox") {
		t.Fatal("absolute local artifact path must not be sent to the web page")
	}
	if len([]rune(prompt)) > 12000 {
		t.Fatalf("artifact prompt should be compact, got %d runes", len([]rune(prompt)))
	}
}

func TestParseWebThreadID(t *testing.T) {
	cases := map[string]string{
		"https://chat.deepseek.com/a/chat/s/abc-123": "abc-123",
		"https://chat.deepseek.com/chat/s/xyz_9":     "xyz_9",
		"https://chat.deepseek.com/":                 "",
		"https://chat.deepseek.com/a/chat/s/":        "",
	}
	for raw, want := range cases {
		if got := parseWebThreadID(raw); got != want {
			t.Fatalf("parseWebThreadID(%q) = %q, want %q", raw, got, want)
		}
	}
}

func TestWireMessagesPreservesIDs(t *testing.T) {
	wire := wireMessages([]Message{
		{Role: RoleUser, Content: "hi", ID: "m1"},
		{Role: RoleAssistant, Content: "hello", ID: "m2"},
	})
	if len(wire) != 2 || wire[0].ID != "m1" || wire[1].ID != "m2" {
		t.Fatalf("wire messages lost ids: %+v", wire)
	}
}
