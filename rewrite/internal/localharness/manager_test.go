package localharness

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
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
	model    atomic.Value
	setModel func(context.Context, int64, string) error
	send     func(context.Context, int64, string, func(string) error) error
	reply    func(context.Context, string, string, string, func(string) error) error
}

func (f *fixtureWeb) NewConversation(_ context.Context, model string) (int64, error) {
	f.model.Store(model)
	return int64(f.opened.Add(1)), nil
}

func (f *fixtureWeb) SetConversationModel(ctx context.Context, id int64, model string) error {
	return f.setModel(ctx, id, model)
}

func (f *fixtureWeb) Send(ctx context.Context, id int64, system, prompt string, delta func(string) error) error {
	if f.reply != nil {
		return f.reply(ctx, f.model.Load().(string), system, prompt, delta)
	}
	return f.send(ctx, id, prompt, delta)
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

func TestResumeAndDeleteConversation(t *testing.T) {
	client := &fixtureWeb{send: func(_ context.Context, id int64, text string, delta func(string) error) error {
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
	if err := m.Send("second question"); err != nil {
		t.Fatal(err)
	}
	second := waitView(t, m, changes, func(v View) bool { return v.Operation == "" })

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
	if finished.Error != "" || len(finished.Messages) != 4 || lastReply(finished) != "follow-up" {
		t.Fatalf("could not continue the web session: %+v", finished)
	}

	// Delete recent conversation
	if err := m.DeleteConversation(second.ConversationID); err != nil {
		t.Fatal(err)
	}
	afterDeleteRecent := m.View()
	if len(afterDeleteRecent.Conversations) != 1 || afterDeleteRecent.Conversations[0].ID != first.ConversationID {
		t.Fatalf("unexpected conversations after deleting recent: %+v", afterDeleteRecent.Conversations)
	}

	// Delete current active conversation resets back to clean state
	if err := m.DeleteConversation(first.ConversationID); err != nil {
		t.Fatal(err)
	}
	afterDeleteCurrent := m.View()
	if afterDeleteCurrent.ConversationID != "" || len(afterDeleteCurrent.Conversations) != 0 || len(afterDeleteCurrent.Messages) != 0 {
		t.Fatalf("expected clean state after deleting current conversation: %+v", afterDeleteCurrent)
	}
}

func TestBuiltinProjectToolsWithoutExternalRuntime(t *testing.T) {
	root := filepath.Join(t.TempDir(), "中文 项目")
	if err := os.MkdirAll(filepath.Join(root, "sub"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "fixture.txt"), []byte("alpha\nLOCAL-FILE-873\nomega\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "sub", "note.md"), []byte("hello world\n"), 0600); err != nil {
		t.Fatal(err)
	}

	modelStarted := make(chan struct{}, 1)
	mock := &fixtureWeb{reply: func(ctx context.Context, model, system, prompt string, delta func(string) error) error {
		if idx := strings.LastIndex(prompt, "本轮任务："); idx >= 0 {
			prompt = prompt[idx:]
		}
		if !strings.Contains(system, "list_dir") || !strings.Contains(system, "grep") || !strings.Contains(system, "edit") {
			return errors.New("missing built-in tool catalog in system prompt")
		}
		if strings.Contains(prompt, "SWITCH_TURN") {
			if model != "other" {
				return errors.New("model switch did not take effect")
			}
			return delta("SWITCH_OK")
		}
		if strings.Contains(prompt, "STOP_TURN") {
			modelStarted <- struct{}{}
			<-ctx.Done()
			return ctx.Err()
		}
		if idx := strings.LastIndex(prompt, "DENY_TURN"); idx >= 0 {
			if strings.Contains(prompt[idx:], "用户取消了文件修改") {
				return delta("已取消写入")
			}
			return delta("GENERALSTORE_TOOL_CALL\n{\"name\":\"write\",\"arguments\":{\"file_path\":\"denied.txt\",\"content\":\"DENIED\"}}")
		}
		if strings.Contains(prompt, "EDIT_TURN") {
			if strings.Contains(prompt, "已修改 fixture.txt") {
				return delta("EDIT_OK")
			}
			return delta("GENERALSTORE_TOOL_CALL\n{\"name\":\"edit\",\"arguments\":{\"file_path\":\"fixture.txt\",\"old_string\":\"omega\",\"new_string\":\"OMEGA_2\"}}")
		}
		if strings.Contains(prompt, "WRITE_TURN") {
			if strings.Contains(prompt, "已写入 approved.txt") {
				return delta("WRITE_OK")
			}
			return delta("GENERALSTORE_TOOL_CALL\n{\"name\":\"write\",\"arguments\":{\"file_path\":\"approved.txt\",\"content\":\"APPROVED\"}}")
		}
		if strings.Contains(prompt, "SEARCH_TURN") {
			if strings.Contains(prompt, "fixture.txt:2: LOCAL-FILE-873") {
				return delta("SEARCH_OK")
			}
			if strings.Contains(prompt, "sub/note.md") {
				return delta("GENERALSTORE_TOOL_CALL\n{\"name\":\"grep\",\"arguments\":{\"pattern\":\"LOCAL-FILE-873\"}}")
			}
			return delta("GENERALSTORE_TOOL_CALL\n{\"name\":\"glob\",\"arguments\":{\"pattern\":\"**/*.md\"}}")
		}
		if strings.Contains(prompt, "REPEATED_TOOL_TURN") {
			if strings.Contains(prompt, "fixture.txt (") {
				return delta("REPEATED_OK")
			}
			return delta(" \u200b<think>查看目录\n</think>\nGENERALSTORE_TOOL_CALL\n{\"name\":\"list_dir\",\"arguments\":{\"path\":\"\"}}GENERALSTORE_TOOL_CALL\n{\"name\":\"list_dir\",\"arguments\":{\"path\":\"\"}}")
		}
		if strings.Contains(prompt, "LOCAL-FILE-873") {
			return delta("READ_OK")
		}
		return delta("<think>准备读取\n</think>\nGENERALSTORE_TOOL_CALL\n{\"name\":\"read\",\"arguments\":{\"file_path\":\"fixture.txt\"}}")
	}}

	m, changes := managerFixture(t, t.TempDir(), mock)
	m.view.Models = []taijiweb.Model{{ID: "other"}}
	if !m.View().Runtime.Installed {
		t.Fatal("expected built-in runtime to be ready without external install")
	}
	if err := m.Open("fixture", Workspace{ID: "fixture", Name: "Test project", Root: root}); err != nil {
		t.Fatal(err)
	}

	runTurn := func(prompt, expected string) {
		t.Helper()
		if err := m.Send(prompt); err != nil {
			t.Fatal(err)
		}
		view := waitView(t, m, changes, func(v View) bool { return v.Operation == "" })
		if view.Error != "" || !strings.Contains(lastReply(view), expected) {
			t.Fatalf("unexpected turn %q: %+v", prompt, view)
		}
	}

	runTurn("READ_TURN", "READ_OK")
	runTurn("REPEATED_TOOL_TURN", "REPEATED_OK")
	runTurn("SEARCH_TURN", "SEARCH_OK")

	// Approved write
	if err := m.Send("WRITE_TURN"); err != nil {
		t.Fatal(err)
	}
	pending := waitView(t, m, changes, func(v View) bool { return v.Approval != nil })
	if pending.Approval.Target != "approved.txt" {
		t.Fatalf("unexpected approval: %+v", pending.Approval)
	}
	if err := m.Decide(pending.Approval.ID, true); err != nil {
		t.Fatal(err)
	}
	finished := waitView(t, m, changes, func(v View) bool { return v.Operation == "" })
	if written, err := os.ReadFile(filepath.Join(root, "approved.txt")); err != nil || string(written) != "APPROVED" || lastReply(finished) != "WRITE_OK" {
		t.Fatalf("approved write failed: %q, %v, %+v", written, err, finished)
	}

	// Approved edit
	if err := m.Send("EDIT_TURN"); err != nil {
		t.Fatal(err)
	}
	pending = waitView(t, m, changes, func(v View) bool { return v.Approval != nil })
	if err := m.Decide(pending.Approval.ID, true); err != nil {
		t.Fatal(err)
	}
	finished = waitView(t, m, changes, func(v View) bool { return v.Operation == "" })
	if edited, err := os.ReadFile(filepath.Join(root, "fixture.txt")); err != nil || !strings.Contains(string(edited), "OMEGA_2") || lastReply(finished) != "EDIT_OK" {
		t.Fatalf("approved edit failed: %q, %v, %+v", edited, err, finished)
	}

	// Denied write
	if err := m.Send("DENY_TURN"); err != nil {
		t.Fatal(err)
	}
	pending = waitView(t, m, changes, func(v View) bool { return v.Approval != nil })
	if err := m.Decide(pending.Approval.ID, false); err != nil {
		t.Fatal(err)
	}
	refused := waitView(t, m, changes, func(v View) bool { return v.Operation == "" })
	if _, err := os.Stat(filepath.Join(root, "denied.txt")); !os.IsNotExist(err) || len(refused.Messages[len(refused.Messages)-1].Tools) == 0 {
		t.Fatalf("denied write did not record refusal cleanly: %+v", refused)
	}

	// Stop and switch model
	if err := m.Send("STOP_TURN"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-modelStarted:
	case <-time.After(10 * time.Second):
		t.Fatal("model request did not start")
	}
	m.Stop()
	stopped := waitView(t, m, changes, func(v View) bool { return v.Operation == "" })
	if stopped.Status != "已停止" {
		t.Fatalf("expected stopped status, got %+v", stopped)
	}

	if err := m.SwitchModel("other"); err != nil {
		t.Fatal(err)
	}
	waitView(t, m, changes, func(v View) bool { return v.Operation == "" })
	runTurn("SWITCH_TURN", "SWITCH_OK")
}

func TestBuiltinProjectReadUploadsBinaryFileToWebModel(t *testing.T) {
	root := t.TempDir()
	pngSample := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 1}
	if err := os.WriteFile(filepath.Join(root, "diagram.png"), pngSample, 0600); err != nil {
		t.Fatal(err)
	}

	var uploadedFiles []taijiweb.File
	mock := &fixtureWeb{reply: func(ctx context.Context, _, _, prompt string, delta func(string) error) error {
		opts := taijiweb.TurnOptionsFrom(ctx)
		if len(opts.Files) > 0 {
			uploadedFiles = opts.Files
			return delta("IMAGE_UPLOADED_AND_READ")
		}
		return delta("GENERALSTORE_TOOL_CALL\n{\"name\":\"read\",\"arguments\":{\"file_path\":\"diagram.png\"}}")
	}}

	m, changes := managerFixture(t, t.TempDir(), mock)
	m.view.Models = []taijiweb.Model{{ID: "vision", Attr: struct {
		Capabilities taijiweb.Capabilities `json:"capabilities"`
	}{Capabilities: taijiweb.Capabilities{ImageInput: true}}}}

	if err := m.Open("vision", Workspace{ID: "p1", Name: "VisionProj", Root: root}); err != nil {
		t.Fatal(err)
	}
	if err := m.Send("请查看 diagram.png"); err != nil {
		t.Fatal(err)
	}
	view := waitView(t, m, changes, func(v View) bool { return v.Operation == "" })
	if view.Error != "" || lastReply(view) != "IMAGE_UPLOADED_AND_READ" {
		t.Fatalf("unexpected reply: %+v", view)
	}
	wantData := "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngSample)
	if len(uploadedFiles) != 1 || uploadedFiles[0].Name != "diagram.png" || uploadedFiles[0].Data != wantData {
		t.Fatalf("expected uploaded file to reach web model, got %+v", uploadedFiles)
	}
}

func TestBuiltinProjectCallsGeneralStoreMCP(t *testing.T) {
	data := t.TempDir()
	const previewID = "65fe84b5a265401eb3058d145d012f73"
	var enabled, allowed, cancelled atomic.Bool
	var scans, statusReads, executionCalls, modelCalls atomic.Int32
	var owner atomic.Pointer[agentapi.Session]
	server, err := agentapi.Listen(data, func(_ context.Context, session *agentapi.Session, method string, raw json.RawMessage) (any, error) {
		switch method {
		case agentapi.ListProjects:
			var input agentapi.ProjectsInput
			if err := json.Unmarshal(raw, &input); err != nil {
				return nil, err
			}
			if input.Cursor == 0 {
				return agentapi.ProjectsOutput{NextCursor: 1}, nil
			}
			if !allowed.Load() {
				return agentapi.ProjectsOutput{}, nil
			}
			return agentapi.ProjectsOutput{Projects: []agentapi.Project{{ID: "fixture", Name: "Test project", Side: "local"}}}, nil
		case agentapi.SyncPreview:
			scans.Add(1)
			var input agentapi.SyncPreviewInput
			if err := json.Unmarshal(raw, &input); err != nil || input.LocalProjectID != "fixture" || input.Direction != "push" {
				t.Errorf("bad preview input: %s", raw)
				return nil, errors.New("bad preview")
			}
			owner.Store(session)
			return agentapi.JobAccepted{JobID: "scan-1"}, nil
		case agentapi.JobStatus:
			if session != owner.Load() {
				return nil, &agentapi.Error{Code: "JOB_NOT_FOUND", Message: "incorrect job owner"}
			}
			var input agentapi.JobInput
			if err := json.Unmarshal(raw, &input); err != nil {
				return nil, err
			}
			if input.JobID == "scan-1" {
				if statusReads.Add(1) == 1 {
					return agentapi.JobOutput{JobID: "scan-1", State: agentapi.JobPreparing}, nil
				}
				return agentapi.JobOutput{JobID: "scan-1", State: agentapi.JobCompleted,
					Preview: &agentapi.SyncPreviewResult{PreviewID: previewID, Summary: agentapi.PreviewSummary{New: 1}}}, nil
			}
			if input.JobID == "send-1" {
				state := agentapi.JobLocalConfirm
				if cancelled.Load() {
					state = agentapi.JobCancelled
				}
				return agentapi.JobOutput{JobID: "send-1", State: state}, nil
			}
			return nil, &agentapi.Error{Code: "JOB_NOT_FOUND", Message: "unknown test job"}
		case agentapi.JobCancel:
			var input agentapi.JobInput
			if err := json.Unmarshal(raw, &input); err != nil || input.JobID != "send-1" || session != owner.Load() {
				return nil, errors.New("invalid cancel target")
			}
			cancelled.Store(true)
			return agentapi.JobOutput{JobID: "send-1", State: agentapi.JobCancelled}, nil
		case agentapi.SyncExecute:
			executionCalls.Add(1)
			var input agentapi.SyncExecuteInput
			if err := json.Unmarshal(raw, &input); err != nil || input.PreviewID != previewID || input.RequestID != previewID || session != owner.Load() {
				t.Errorf("bad execution input or lost preview owner: %s", raw)
				return nil, errors.New("bad execution")
			}
			return agentapi.JobOutput{JobID: "send-1", RequestID: input.RequestID, State: agentapi.JobLocalConfirm}, nil
		default:
			return nil, errors.New("unexpected desktop MCP method")
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Close)

	mock := &fixtureWeb{reply: func(_ context.Context, _, system, prompt string, delta func(string) error) error {
		switch modelCalls.Add(1) {
		case 1:
			if !strings.Contains(system, `"enum":["push","pull"]`) || !strings.Contains(system, `"remote_project_id"`) ||
				strings.Contains(system, `"local_project_id"`) || strings.Contains(system, `"request_id"`) {
				t.Errorf("unexpected discovered schema: %s", system)
			}
			return delta("GENERALSTORE_TOOL_CALL\n" + `{"name":"mcp__generalstore__gs_sync_preview","arguments":{"peer_id":"peer","remote_project_id":"remote","direction":"wrong"}}`)
		case 2:
			if !strings.Contains(prompt, `"status":"error"`) || scans.Load() != 0 {
				t.Errorf("invalid MCP arguments reached the desktop or error was hidden: %s", prompt)
			}
			return delta("GENERALSTORE_TOOL_CALL\n" + `{"name":"gs_sync_preview","arguments":{"peer_id":"peer","remote_project_id":"remote","direction":"push"}}`)
		case 3:
			if !strings.Contains(prompt, previewID) || !strings.Contains(prompt, "completed") {
				t.Errorf("ready preview was not returned: %s", prompt)
			}
			return delta("已生成预览。")
		case 4, 5:
			if !strings.Contains(prompt, "scan-1") {
				t.Errorf("resumed conversation lost the previous job: %s", prompt)
			}
			return delta("GENERALSTORE_TOOL_CALL\n" + `{"name":"gs_sync_execute","arguments":{"preview_id":"` + previewID + `","request_id":"ignore-model-id"}}`)
		default:
			t.Error("MCP wait spent an extra model request")
			return errors.New("unexpected model request")
		}
	}}
	m, changes := managerFixture(t, data, mock)
	if err := m.Open("fixture", Workspace{ID: "fixture", Name: "Test project", Root: t.TempDir(), MCPEnabled: enabled.Load}); err != nil {
		t.Fatal(err)
	}
	inspect := func(id string) View {
		t.Helper()
		if err := m.InspectMCP(id); err != nil {
			t.Fatal(err)
		}
		return waitView(t, m, changes, func(v View) bool { return v.Operation == "" })
	}
	view := inspect("")
	if view.MCP.Status != "disabled" || len(view.MCP.Tools) != 0 {
		t.Fatalf("disabled MCP = %+v", view.MCP)
	}
	enabled.Store(true)
	view = inspect("")
	if view.MCP.Status != "ready" || len(view.MCP.Tools) != 6 {
		t.Fatalf("MCP for an unauthorized project = %+v", view.MCP)
	}
	allowed.Store(true)
	view = inspect("")
	if view.MCP.Status != "ready" || len(view.MCP.Tools) != 9 || mock.opened.Load() != 0 {
		t.Fatalf("MCP discovery or local-only check failed: %+v", view.MCP)
	}
	if err := m.Send("预览将当前项目推送到对端"); err != nil {
		t.Fatal(err)
	}
	view = waitView(t, m, changes, func(v View) bool { return v.Operation == "" })
	if view.Error != "" || lastReply(view) != "已生成预览。" || scans.Load() != 1 || len(view.MCP.Jobs) != 1 || view.MCP.Jobs[0].PreviewID != previewID {
		t.Fatalf("unexpected MCP preview: %+v", view)
	}
	if err := m.Open("fixture", Workspace{}); err != nil {
		t.Fatal(err)
	}
	if err := m.ResumeConversation(view.ConversationID); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := m.Send("执行此预览"); err != nil {
			t.Fatal(err)
		}
		view = waitView(t, m, changes, func(v View) bool { return v.Operation == "" })
		if view.Error != "" || !strings.Contains(lastReply(view), "等待本机审批") || len(view.MCP.Jobs) != 2 || view.MCP.Jobs[0].ID != "send-1" {
			t.Fatalf("unexpected MCP execution: %+v", view)
		}
	}
	view = inspect("send-1")
	if view.MCP.Jobs[0].State != agentapi.JobLocalConfirm {
		t.Fatalf("refresh lost the active job: %+v", view)
	}
	if err := m.CancelMCPJob("send-1"); err != nil {
		t.Fatal(err)
	}
	waitView(t, m, changes, func(v View) bool { return v.Operation == "" })
	view = inspect("send-1")
	if executionCalls.Load() != 2 || modelCalls.Load() != 5 || mock.opened.Load() != 3 || !cancelled.Load() || view.MCP.Jobs[0].State != agentapi.JobCancelled {
		t.Fatalf("MCP cancellation and refresh should use the same desktop job without a model call: %+v", view)
	}
	if err := m.DeleteConversation(view.ConversationID); err != nil {
		t.Fatal(err)
	}
	select {
	case <-owner.Load().Done():
	case <-time.After(2 * time.Second):
		t.Fatal("deleting the conversation did not close the desktop session")
	}
}
