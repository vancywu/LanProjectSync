package localharness

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"lanprojectsync/internal/agentapi"
	"lanprojectsync/internal/taijiweb"
)

type fixtureWeb struct {
	opened   atomic.Int32
	setModel func(context.Context, int64, string) error
	send     func(context.Context, int64, string, func(string) error) error
	reply    func(context.Context, string, string, string, func(string) error) error
}

func (f *fixtureWeb) NewConversation(context.Context, string) (int64, error) {
	return int64(f.opened.Add(1)), nil
}

func (f *fixtureWeb) SetConversationModel(ctx context.Context, id int64, model string) error {
	return f.setModel(ctx, id, model)
}

func (f *fixtureWeb) Send(ctx context.Context, id int64, _, prompt string, delta func(string) error) error {
	return f.send(ctx, id, prompt, delta)
}

func (f *fixtureWeb) Complete(ctx context.Context, model, system, prompt string, delta func(string) error) error {
	return f.reply(ctx, model, system, prompt, delta)
}

func managerFixture(t *testing.T, data string, client webChat) (*Manager, <-chan struct{}) {
	t.Helper()
	changed := make(chan struct{}, 1)
	m := New(context.Background(), data, func() {
		select {
		case changed <- struct{}{}:
		default:
		}
	})
	m.client = client
	m.view.SignedIn, m.view.Default = true, "fixture"
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		m.Close(ctx)
	})
	return m, changed
}

func waitView(t *testing.T, m *Manager, changed <-chan struct{}, ready func(View) bool) View {
	t.Helper()
	timeout := time.After(30 * time.Second)
	for {
		view := m.View()
		if ready(view) {
			return view
		}
		if view.Error != "" {
			t.Fatal(view.Error)
		}
		select {
		case <-changed:
		case <-timeout:
			t.Fatalf("unexpected assistant state %+v", view)
		}
	}
}

func lastReply(view View) string {
	if len(view.Messages) != 0 {
		return view.Messages[len(view.Messages)-1].Text
	}
	return ""
}

func TestWebConversationReusesSessionAndStops(t *testing.T) {
	var model atomic.Value
	model.Store("fixture")
	mock := &fixtureWeb{send: func(ctx context.Context, id int64, prompt string, delta func(string) error) error {
		if id != 1 {
			return errors.New("conversation changed")
		}
		switch prompt {
		case "interrupt":
			_ = delta("partial")
			<-ctx.Done()
			return ctx.Err()
		case "expire":
			return taijiweb.ErrSignIn
		default:
			return delta(model.Load().(string) + " " + prompt)
		}
	}, setModel: func(_ context.Context, id int64, next string) error {
		if id != 1 || next != "other" {
			return errors.New("model switch rejected")
		}
		model.Store(next)
		return nil
	}}
	m, changes := managerFixture(t, t.TempDir(), mock)
	m.view.Models = []taijiweb.Model{{ID: "other"}, {ID: "unavailable"}}
	if err := m.Open("fixture", Workspace{}); err != nil {
		t.Fatal(err)
	}
	for _, prompt := range []string{"first", "second", "interrupt", "expire"} {
		if prompt == "second" {
			if err := m.SwitchModel("unavailable"); err != nil {
				t.Fatal(err)
			}
			refused := waitView(t, m, changes, func(v View) bool { return v.Operation == "" })
			if refused.Model != "fixture" || refused.Error != "model switch rejected" || lastReply(refused) != "fixture first" {
				t.Fatalf("failed switch changed the dialogue: %+v", refused)
			}
			if err := m.SwitchModel("other"); err != nil {
				t.Fatal(err)
			}
			switched := waitView(t, m, changes, func(v View) bool { return v.Operation == "" })
			if switched.Model != "other" || switched.Error != "" || lastReply(switched) != "fixture first" {
				t.Fatalf("switch did not preserve the dialogue: %+v", switched)
			}
		}
		if err := m.Send(prompt); err != nil {
			t.Fatal(err)
		}
		if prompt == "interrupt" {
			waitView(t, m, changes, func(v View) bool { return lastReply(v) == "partial" })
			if err := m.SwitchModel("fixture"); err == nil {
				t.Fatal("switched models during a streamed response")
			}
			m.Stop()
		}
		view := waitView(t, m, changes, func(v View) bool { return v.Operation == "" })
		switch prompt {
		case "interrupt":
			if view.Status != "已停止" || lastReply(view) != "partial" {
				t.Fatalf("lost interrupted turn: %+v", view)
			}
		case "expire":
			if view.SignedIn || view.Error != taijiweb.ErrSignIn.Error() {
				t.Fatalf("session expiration was not reflected in the workbench: %+v", view)
			}
		default:
			if lastReply(view) != view.Model+" "+prompt {
				t.Fatalf("unexpected reply: %+v", view)
			}
		}
	}
	if mock.opened.Load() != 1 {
		t.Fatal("expected one upstream conversation")
	}
}

func TestResumeWebConversationRestoresItsSession(t *testing.T) {
	client := &fixtureWeb{send: func(_ context.Context, id int64, text string, delta func(string) error) error {
		if id != 1 {
			return errors.New("resuming opened a different web session")
		}
		return delta(text)
	}}
	m, changes := managerFixture(t, t.TempDir(), client)
	if err := m.Open("fixture", Workspace{}); err != nil {
		t.Fatal(err)
	}
	if err := m.Send("first question"); err != nil {
		t.Fatal(err)
	}
	first := waitView(t, m, changes, func(v View) bool { return v.Operation == "" })
	if err := m.Open("fixture", Workspace{}); err != nil {
		t.Fatal(err)
	}
	if err := m.ResumeConversation(first.ConversationID); err != nil {
		t.Fatal(err)
	}
	if resumed := m.View(); resumed.ConversationID != first.ConversationID || len(resumed.Messages) != 2 || lastReply(resumed) != "first question" {
		t.Fatalf("lost the conversation: %+v", resumed)
	}
	if err := m.Send("follow-up"); err != nil {
		t.Fatal(err)
	}
	finished := waitView(t, m, changes, func(v View) bool { return v.Operation == "" })
	if finished.Error != "" || len(finished.Messages) != 4 || lastReply(finished) != "follow-up" || client.opened.Load() != 1 {
		t.Fatalf("could not continue the web session: %+v", finished)
	}
}

func TestProjectBridgeCarriesTurnOptions(t *testing.T) {
	options := taijiweb.TurnOptions{Effort: "high", Files: []taijiweb.File{{Name: "notes.txt", Data: "data:text/plain;base64,YQ=="}}}
	run := &runner{active: taijiweb.WithTurnOptions(t.Context(), options)}
	w := httptest.NewRecorder()
	run.serveTurn(w, httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil), http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got := taijiweb.TurnOptionsFrom(r.Context())
		if got.Effort != options.Effort || len(got.Files) != 1 || got.Files[0] != options.Files[0] {
			t.Fatalf("project bridge lost turn options: %+v", got)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	if w.Code != http.StatusNoContent {
		t.Fatalf("unexpected bridge status %d", w.Code)
	}
}

func TestDeepSeekRuntimeWithWebToolsAndRestart(t *testing.T) {
	data := os.Getenv("GENERALSTORE_TEST_DSH_DATA")
	if data == "" {
		t.Skip("set GENERALSTORE_TEST_DSH_DATA to a data directory containing the installed DeepSeek runtime")
	}
	root := filepath.Join(t.TempDir(), "中文 项目")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "fixture.txt"), []byte("LOCAL-FILE-873"), 0600); err != nil {
		t.Fatal(err)
	}
	modelStarted := make(chan struct{}, 1)
	mock := &fixtureWeb{reply: func(ctx context.Context, model, _ string, prompt string, delta func(string) error) error {
		history, protocol, found := strings.Cut(prompt, "\n\n[杂货铺工具协议]")
		if !found || !strings.Contains(protocol, "GENERALSTORE_TOOL_CALL") {
			return errors.New("missing project tool schema")
		}
		if strings.Contains(history, "SWITCH_TURN") {
			if model != "other" || !strings.Contains(history, "REOPEN_OK") {
				return errors.New("model switch did not preserve and route the project dialogue")
			}
			return delta("SWITCH_OK")
		}
		if strings.Contains(history, "REOPEN_TURN") {
			return delta("REOPEN_OK")
		}
		if strings.Contains(history, "STOP_TURN") {
			modelStarted <- struct{}{}
			<-ctx.Done()
			return ctx.Err()
		}
		if strings.Contains(history, "DENY_TURN") {
			return delta("GENERALSTORE_TOOL_CALL\n{\"name\":\"write\",\"arguments\":{\"file_path\":\"denied.txt\",\"content\":\"DENIED\"}}")
		}
		if index := strings.LastIndex(history, "WRITE_TURN"); index >= 0 {
			if strings.Contains(history[index:], "\n\n工具结果 ") {
				return delta("WRITE_OK")
			}
			return delta("GENERALSTORE_TOOL_CALL\n{\"name\":\"write\",\"arguments\":{\"file_path\":\"approved.txt\",\"content\":\"APPROVED\"}}")
		}
		if strings.Contains(prompt, "LOCAL-FILE-873") {
			return delta("READ_OK")
		}
		return delta(" \u200b<think>准备发起读取\n</think>\nGENERALSTORE_TOOL_CALL\n{\"name\":\"read\",\"arguments\":{\"file_path\":\"fixture.txt\"}}")
	}}
	m, changes := managerFixture(t, data, mock)
	m.view.Models = []taijiweb.Model{{ID: "other"}}
	if err := m.Open("fixture", Workspace{ID: "fixture", Name: "Test project", Root: root}); err != nil {
		t.Fatal(err)
	}
	turn := func(prompt, expected string) {
		t.Helper()
		if err := m.Send(prompt); err != nil {
			t.Fatal(err)
		}
		view := waitView(t, m, changes, func(v View) bool { return v.Operation == "" })
		if view.Error != "" || lastReply(view) != expected {
			t.Fatalf("unexpected turn %q: %+v", prompt, view)
		}
	}
	turn("READ_TURN", "READ_OK")
	if err := m.Send("WRITE_TURN"); err != nil {
		t.Fatal(err)
	}
	pending := waitView(t, m, changes, func(v View) bool { return v.Approval != nil })
	if pending.Approval.Target != "approved.txt" {
		t.Fatalf("unexpected approval: %+v", pending.Approval)
	}
	if _, err := os.Stat(filepath.Join(root, "approved.txt")); !os.IsNotExist(err) {
		t.Fatalf("write executed before approval: %v", err)
	}
	if err := m.Decide(pending.Approval.ID, true); err != nil {
		t.Fatal(err)
	}
	finished := waitView(t, m, changes, func(v View) bool { return v.Operation == "" })
	written, err := os.ReadFile(filepath.Join(root, "approved.txt"))
	if err != nil || string(written) != "APPROVED" || lastReply(finished) != "WRITE_OK" {
		t.Fatalf("approved write did not finish: %q, %v, %+v", written, err, finished)
	}
	if err := m.Send("DENY_TURN"); err != nil {
		t.Fatal(err)
	}
	pending = waitView(t, m, changes, func(v View) bool { return v.Approval != nil })
	if pending.Approval.Target != "denied.txt" {
		t.Fatalf("unexpected approval: %+v", pending.Approval)
	}
	if err := m.Decide(pending.Approval.ID, false); err != nil {
		t.Fatal(err)
	}
	refused := waitView(t, m, changes, func(v View) bool { return v.Operation == "" })
	if _, err := os.Stat(filepath.Join(root, "denied.txt")); !os.IsNotExist(err) || lastReply(refused) != "用户取消了文件修改" {
		t.Fatalf("denied write did not stop: %v, %+v", err, refused)
	}
	if err := m.Send("STOP_TURN"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-modelStarted:
	case <-time.After(20 * time.Second):
		t.Fatal("the model request did not start")
	}
	m.Stop()
	view := waitView(t, m, changes, func(v View) bool { return v.Operation == "" })
	if view.Status != "已停止" {
		t.Fatalf("stop did not end the turn: %+v", view)
	}
	turn("REOPEN_TURN", "REOPEN_OK")
	m.mu.Lock()
	process := m.runner
	m.mu.Unlock()
	process.close()
	turn("REOPEN_TURN", "REOPEN_OK")
	m.mu.Lock()
	process, session := m.runner, m.sdkSession
	m.mu.Unlock()
	if err := m.SwitchModel("other"); err != nil {
		t.Fatal(err)
	}
	waitView(t, m, changes, func(v View) bool { return v.Operation == "" })
	turn("SWITCH_TURN", "SWITCH_OK")
	m.mu.Lock()
	sameSession := m.runner == process && m.sdkSession == session
	m.mu.Unlock()
	if !sameSession {
		t.Fatal("model switch restarted the project assistant")
	}
}

func TestDeepSeekUsesDesktopMCP(t *testing.T) {
	data := os.Getenv("GENERALSTORE_TEST_DSH_DATA")
	executable := os.Getenv("GENERALSTORE_TEST_DESKTOP")
	if data == "" || executable == "" {
		t.Skip("set GENERALSTORE_TEST_DSH_DATA and GENERALSTORE_TEST_DESKTOP for the desktop MCP integration test")
	}
	server, err := agentapi.Listen(data, func(_ context.Context, _ *agentapi.Session, method string, _ json.RawMessage) (any, error) {
		if method != agentapi.ListProjects {
			return nil, errors.New("unexpected desktop MCP method")
		}
		return agentapi.ProjectsOutput{Projects: []agentapi.Project{{ID: "fixture", Name: "DESKTOP-MCP-FIXTURE", Side: "local"}}}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Close)
	root := t.TempDir()
	mock := &fixtureWeb{reply: func(_ context.Context, _, _, prompt string, delta func(string) error) error {
		if strings.Contains(prompt, "DESKTOP-MCP-FIXTURE") {
			return delta("DESKTOP_MCP_OK")
		}
		if !strings.Contains(prompt, generalStoreToolPrefix+"gs_list_projects") {
			return errors.New("desktop MCP tools were not registered")
		}
		return delta("GENERALSTORE_TOOL_CALL\n{\"name\":\"mcp__generalstore__gs_list_projects\",\"arguments\":{}}")
	}}
	m, changes := managerFixture(t, data, mock)
	if err := m.Open("fixture", Workspace{ID: "fixture", Name: "Test project", Root: root, MCPExecutable: executable}); err != nil {
		t.Fatal(err)
	}
	if err := m.Send("List local projects using GeneralStore."); err != nil {
		t.Fatal(err)
	}
	view := waitView(t, m, changes, func(v View) bool { return v.Operation == "" || v.Approval != nil })
	if view.Approval != nil {
		if err := m.Decide(view.Approval.ID, true); err != nil {
			t.Fatal(err)
		}
		view = waitView(t, m, changes, func(v View) bool { return v.Operation == "" })
	}
	if view.Error != "" || lastReply(view) != "DESKTOP_MCP_OK" {
		t.Fatalf("desktop MCP result was not returned to the model: %+v", view)
	}
}
