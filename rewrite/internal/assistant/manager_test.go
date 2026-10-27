package assistant

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func testManager(t *testing.T) (*Manager, string) {
	t.Helper()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("hello from test"), 0o600); err != nil {
		t.Fatal(err)
	}
	m, err := New(t.TempDir(), []Root{{Name: "demo", Path: root}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	m.cfg.Mode = ModeAPI
	m.cfg.MaxSteps = 4
	m.key = "test-key"
	m.cfg.ApprovalMode = ApprovalAsk
	if _, err := m.CreateWorkspace("demo", root); err != nil {
		t.Fatal(err)
	}
	return m, root
}

func waitIdle(t *testing.T, m *Manager) State {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		state := m.State()
		if !state.Run.Running {
			return state
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("assistant run did not finish")
	return State{}
}

func waitApproval(t *testing.T, m *Manager) Approval {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if approval := m.State().Run.Approval; approval != nil {
			return *approval
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("assistant did not request approval")
	return Approval{}
}

func TestReadToolRoundTrip(t *testing.T) {
	m, _ := testManager(t)
	calls := 0
	m.providerFactory = func(Config, string) Provider {
		return ProviderFunc(func(_ context.Context, req ChatRequest) (ChatResponse, error) {
			calls++
			if calls == 1 {
				return ChatResponse{ToolCalls: []ToolCall{{ID: "call-1", Name: "read_file", Arguments: "{\"path\":\"a.txt\"}"}}}, nil
			}
			found := false
			for _, message := range req.Messages {
				if message.Role == RoleTool && strings.Contains(message.Content, "hello from test") {
					found = true
				}
			}
			if !found {
				t.Errorf("tool result missing from second request")
			}
			return ChatResponse{Content: "读取完成。"}, nil
		})
	}
	if _, err := m.Send("看看 a.txt"); err != nil {
		t.Fatal(err)
	}
	state := waitIdle(t, m)
	if state.Run.Error != "" {
		t.Fatalf("unexpected error: %s", state.Run.Error)
	}
	conversation, err := m.Conversation("")
	if err != nil {
		t.Fatal(err)
	}
	var sawTool bool
	for _, message := range conversation.Messages {
		if message.Role == RoleTool && message.Name == "read_file" {
			sawTool = true
			if message.Error || !strings.Contains(message.Content, "hello from test") {
				t.Fatalf("unexpected tool result: %+v", message)
			}
		}
	}
	if !sawTool {
		t.Fatal("missing persisted tool message")
	}
	if conversation.Messages[len(conversation.Messages)-1].Content != "读取完成。" {
		t.Fatalf("unexpected final message: %+v", conversation.Messages[len(conversation.Messages)-1])
	}
}

func TestWriteToolRequiresApproval(t *testing.T) {
	m, root := testManager(t)
	calls := 0
	m.providerFactory = func(Config, string) Provider {
		return ProviderFunc(func(_ context.Context, _ ChatRequest) (ChatResponse, error) {
			calls++
			if calls == 1 {
				return ChatResponse{ToolCalls: []ToolCall{{ID: "write-1", Name: "write_file", Arguments: "{\"path\":\"b.txt\",\"content\":\"written\"}"}}}, nil
			}
			return ChatResponse{Content: "写好了。"}, nil
		})
	}
	if _, err := m.Send("写一个文件"); err != nil {
		t.Fatal(err)
	}
	approval := waitApproval(t, m)
	if approval.Risk != RiskWrite {
		t.Fatalf("unexpected risk: %s", approval.Risk)
	}
	if err := m.Approve(approval.ID, true, false); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, m)
	body, err := os.ReadFile(filepath.Join(root, "b.txt"))
	if err != nil || string(body) != "written" {
		t.Fatalf("file not written: %v %q", err, body)
	}
}

func TestDeniedWriteIsReportedToModel(t *testing.T) {
	m, root := testManager(t)
	calls := 0
	m.providerFactory = func(Config, string) Provider {
		return ProviderFunc(func(_ context.Context, req ChatRequest) (ChatResponse, error) {
			calls++
			if calls == 1 {
				return ChatResponse{ToolCalls: []ToolCall{{ID: "write-2", Name: "write_file", Arguments: "{\"path\":\"c.txt\",\"content\":\"no\"}"}}}, nil
			}
			for _, message := range req.Messages {
				if message.Role == RoleTool && strings.Contains(message.Content, "拒绝了该操作") {
					return ChatResponse{Content: "已取消写入。"}, nil
				}
			}
			t.Error("denial was not reported to the model")
			return ChatResponse{Content: "结束"}, nil
		})
	}
	if _, err := m.Send("写 c.txt"); err != nil {
		t.Fatal(err)
	}
	approval := waitApproval(t, m)
	if err := m.Approve(approval.ID, false, false); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, m)
	if _, err := os.Stat(filepath.Join(root, "c.txt")); !os.IsNotExist(err) {
		t.Fatalf("denied write created a file: %v", err)
	}
}

func TestReadonlyDeniesWriteWithoutApproval(t *testing.T) {
	m, root := testManager(t)
	m.cfg.ApprovalMode = ApprovalReadonly
	calls := 0
	m.providerFactory = func(Config, string) Provider {
		return ProviderFunc(func(_ context.Context, req ChatRequest) (ChatResponse, error) {
			calls++
			if calls == 1 {
				return ChatResponse{ToolCalls: []ToolCall{{ID: "write-3", Name: "write_file", Arguments: "{\"path\":\"d.txt\",\"content\":\"no\"}"}}}, nil
			}
			for _, message := range req.Messages {
				if message.Role == RoleTool && strings.Contains(message.Content, "只读模式") {
					return ChatResponse{Content: "只读模式不能写。"}, nil
				}
			}
			return ChatResponse{Content: "结束"}, nil
		})
	}
	if _, err := m.Send("写 d.txt"); err != nil {
		t.Fatal(err)
	}
	state := waitIdle(t, m)
	if state.Run.Error != "" {
		t.Fatalf("unexpected error: %s", state.Run.Error)
	}
	if _, err := os.Stat(filepath.Join(root, "d.txt")); !os.IsNotExist(err) {
		t.Fatalf("readonly write created a file: %v", err)
	}
}

func TestMaxStepsStopsRun(t *testing.T) {
	m, _ := testManager(t)
	m.cfg.MaxSteps = 2
	m.providerFactory = func(Config, string) Provider {
		return ProviderFunc(func(_ context.Context, _ ChatRequest) (ChatResponse, error) {
			return ChatResponse{ToolCalls: []ToolCall{{ID: newID("call"), Name: "list_directory", Arguments: "{}"}}}, nil
		})
	}
	if _, err := m.Send("循环"); err != nil {
		t.Fatal(err)
	}
	state := waitIdle(t, m)
	if state.Run.Error == "" || !strings.Contains(state.Run.Error, "上限") {
		t.Fatalf("unexpected run state: %+v", state.Run)
	}
}

func TestConversationPersistence(t *testing.T) {
	m, _ := testManager(t)
	m.providerFactory = func(Config, string) Provider {
		return ProviderFunc(func(_ context.Context, _ ChatRequest) (ChatResponse, error) {
			return ChatResponse{Content: "ok"}, nil
		})
	}
	if _, err := m.Send("hello"); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, m)
	id := m.State().ActiveID
	reopened, err := New(m.store.dir, []Root{{Name: "demo", Path: m.cfg.Root}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	conv, err := reopened.Conversation(id)
	if err != nil {
		t.Fatal(err)
	}
	if len(conv.Messages) != 2 || conv.Messages[1].Content != "ok" {
		t.Fatalf("unexpected persisted transcript: %+v", conv.Messages)
	}
}

func TestApproveRejectsStaleID(t *testing.T) {
	m, _ := testManager(t)
	m.providerFactory = func(Config, string) Provider {
		return ProviderFunc(func(_ context.Context, _ ChatRequest) (ChatResponse, error) {
			return ChatResponse{Content: "ok"}, nil
		})
	}
	if err := m.Approve("missing", true, false); err == nil {
		t.Fatal("expected stale approval error")
	}
}
