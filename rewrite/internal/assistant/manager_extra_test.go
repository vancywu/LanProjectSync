package assistant

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRepeatedToolCallIsBlocked(t *testing.T) {
	m, _ := testManager(t)
	m.cfg.MaxSteps = 4
	m.providerFactory = func(Config, string) Provider {
		return ProviderFunc(func(_ context.Context, _ ChatRequest) (ChatResponse, error) {
			return ChatResponse{ToolCalls: []ToolCall{{ID: newID("call"), Name: "list_directory", Arguments: "{}"}}}, nil
		})
	}
	if _, err := m.Send("循环"); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, m)
	conv, err := m.Conversation(m.State().ActiveID)
	if err != nil {
		t.Fatal(err)
	}
	blocked := 0
	for _, message := range conv.Messages {
		if message.Role == RoleTool && strings.Contains(message.Content, "检测到同一工具") {
			blocked++
		}
	}
	if blocked == 0 {
		t.Fatalf("repeated calls were not blocked: %+v", conv.Messages)
	}
}

func TestTestConfigUsesUnsavedFormValues(t *testing.T) {
	m, _ := testManager(t)
	m.key = "stored-key"
	var gotConfig Config
	var gotKey string
	m.providerFactory = func(cfg Config, key string) Provider {
		gotConfig = cfg
		gotKey = key
		return ProviderFunc(func(context.Context, ChatRequest) (ChatResponse, error) {
			return ChatResponse{Content: "pong"}, nil
		})
	}
	result, err := m.TestConfig(context.Background(), Config{
		Mode: ModeAPI, Endpoint: "https://example.com/v1", Model: "form-model", MaxTokens: 1234,
	}, "form-key")
	if err != nil {
		t.Fatal(err)
	}
	if gotConfig.Model != "form-model" || gotConfig.MaxTokens != 1234 || gotKey != "form-key" {
		t.Fatalf("unsaved form values were not used: config=%+v key=%q", gotConfig, gotKey)
	}
	if result.Model != "form-model" || result.Reply != "pong" {
		t.Fatalf("unexpected test result: %+v", result)
	}
	if _, err := m.TestConfig(context.Background(), Config{Mode: ModeAPI, Endpoint: "https://example.com/v1", Model: "form-model"}, ""); err != nil {
		t.Fatal(err)
	}
	if gotKey != "stored-key" {
		t.Fatalf("blank test key should reuse stored key, got %q", gotKey)
	}
}

func TestWireMessagesDropsInterruptedToolCall(t *testing.T) {
	wire := wireMessages([]Message{
		{Role: RoleAssistant, Content: "准备执行", ToolCalls: []ToolCall{{ID: "call-1", Name: "run_powershell", Arguments: "{}"}}},
		{Role: RoleUser, Content: "继续"},
		{Role: RoleAssistant, Content: "好的"},
	})
	if len(wire) != 3 {
		t.Fatalf("unexpected wire messages: %+v", wire)
	}
	if len(wire[0].ToolCalls) != 0 || wire[0].Content != "准备执行" {
		t.Fatalf("interrupted tool call leaked into wire: %+v", wire[0])
	}
}

func TestSaveConversationCapsFileSizeAtTurnBoundary(t *testing.T) {
	store, err := NewStore(filepath.Join(t.TempDir(), "assistant"))
	if err != nil {
		t.Fatal(err)
	}
	conv := &Conversation{ID: "conv-size", Title: "size", Created: 1, Updated: 1}
	for i := 0; i < 120; i++ {
		conv.Messages = append(conv.Messages,
			Message{Role: RoleUser, Content: strings.Repeat("u", maxStoredContent)},
			Message{Role: RoleAssistant, Content: strings.Repeat("a", maxStoredContent)},
		)
	}
	if err := store.SaveConversation(conv); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(store.convPath(conv.ID))
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() > maxConversationBytes {
		t.Fatalf("conversation file too large: %d", info.Size())
	}
	if len(conv.Messages) == 0 || conv.Messages[0].Role != RoleUser {
		t.Fatalf("conversation does not start at a user turn: %+v", conv.Messages)
	}
	if len(conv.Messages) >= 240 {
		t.Fatalf("expected old turns to be dropped, got %d messages", len(conv.Messages))
	}
}
