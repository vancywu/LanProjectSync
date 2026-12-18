package localharness

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"lanprojectsync/internal/agentapi"
	"lanprojectsync/internal/webchat"
)

func TestDeepSeekProviderFailuresEndTheTurn(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
		want   string
	}{
		{"key", http.StatusUnauthorized, "", "API Key"},
		{"credit", http.StatusPaymentRequired, "", "余额不足"},
		{"rate", http.StatusTooManyRequests, "", "频率限制"},
		{"unavailable", http.StatusServiceUnavailable, "", "HTTP 503"},
		{"truncated", http.StatusOK, `{"choices":[`, "无法读取"},
		{"length", http.StatusOK, `{"choices":[{"finish_reason":"length"}]}`, "长度上限"},
		{"unexpected_markup", http.StatusOK, `{"choices":[{"finish_reason":"stop","message":{"role":"assistant","content":"<｜｜DSML｜｜ calls>"}}]}`, "工具指令作为正文"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			var requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				requests.Add(1)
				w.WriteHeader(test.status)
				_, _ = w.Write([]byte(test.body))
			}))
			defer server.Close()
			m, changes := managerFixture(t, t.TempDir(), nil)
			if err := m.ConfigureDeepSeek("fixture-key"); err != nil {
				t.Fatal(err)
			}
			m.executor.endpoint, m.executor.http = server.URL, server.Client()
			openDeepSeekFixture(t, m, t.TempDir(), "测试执行")
			final := waitView(t, m, changes, func(v View) bool { return v.Operation == "" })
			if !strings.Contains(final.Error, test.want) || final.Approval != nil ||
				requests.Load() != 1 || len(final.Messages) != 1 {
				t.Fatalf("模型失败后工作台状态不符：%+v", final)
			}
		})
	}
}

func TestDeepSeekStopClearsApprovalAndCanSendAgain(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		reply, finish := deepSeekMessage{Role: "assistant", Content: "下一轮正常完成"}, "stop"
		if requests.Add(1) == 1 {
			reply.Content, finish = "", "tool_calls"
			reply.ToolCalls = []deepSeekCall{nativeFixtureCall("write-id", "write", `{"file_path":"stop.txt","content":"unexpected"}`)}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": reply, "finish_reason": finish}}})
	}))
	defer server.Close()
	root := t.TempDir()
	m, changes := managerFixture(t, t.TempDir(), nil)
	if err := m.ConfigureDeepSeek("fixture-key"); err != nil {
		t.Fatal(err)
	}
	m.executor.endpoint, m.executor.http = server.URL, server.Client()
	openDeepSeekFixture(t, m, root, "请求修改文件")
	pending := waitView(t, m, changes, func(v View) bool { return v.Approval != nil })
	if err := m.Send("并发发送"); err == nil {
		t.Fatal("等待审批期间启动了另一轮消息")
	}
	m.Stop()
	stopped := waitView(t, m, changes, func(v View) bool { return v.Operation == "" })
	if stopped.Approval != nil || stopped.Status != "已停止" || requests.Load() != 1 {
		t.Fatalf("停止后仍有未关闭的操作：%+v", stopped)
	}
	if err := m.Decide(pending.Approval.ID, true); err == nil {
		t.Fatal("停止后可批准旧操作")
	}
	if _, err := os.Stat(filepath.Join(root, "stop.txt")); !os.IsNotExist(err) {
		t.Fatalf("停止后写入了文件：%v", err)
	}
	if err := m.Send("继续对话"); err != nil {
		t.Fatal(err)
	}
	final := waitView(t, m, changes, func(v View) bool { return v.Operation == "" })
	if final.Error != "" || lastReply(final) != "下一轮正常完成" {
		t.Fatalf("停止后无法继续：%+v", final)
	}
}

func TestDeepSeekAttachmentPlanningFailureStopsExecution(t *testing.T) {
	const attachment = "data:text/plain;base64,c2FtcGxl"
	planner := &fixtureWeb{send: func(ctx context.Context, _ int64, _ string, _ func(string) error) error {
		files := webchat.TurnOptionsFrom(ctx).Files
		if len(files) != 1 || files[0].Data != attachment {
			t.Error("上传的附件没有送达网页规划模型")
		}
		return webchat.ErrSignIn
	}}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("网页附件分析失败后仍发起了 DeepSeek 请求")
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer server.Close()
	m, changes := managerFixture(t, t.TempDir(), planner)
	if err := m.ConfigureDeepSeek("fixture-key"); err != nil {
		t.Fatal(err)
	}
	m.executor.endpoint, m.executor.http = server.URL, server.Client()
	var model webchat.Model
	model.ID, model.Attr.Capabilities.AnyFile = "fixture", true
	m.view.Models = []webchat.Model{model}
	if err := m.Open("fixture", Workspace{ID: "fixture", Root: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	options := webchat.TurnOptions{Files: []webchat.File{{Name: "sample.txt", Data: attachment}}}
	if err := m.SendTurn("分析附件", options, true); err != nil {
		t.Fatal(err)
	}
	final := waitView(t, m, changes, func(v View) bool { return v.Operation == "" })
	if final.SignedIn || !strings.Contains(final.Error, "未能分析已上传的附件") ||
		len(final.Messages) != 1 || len(final.Messages[0].Files) != 1 {
		t.Fatalf("附件失败后工作台状态不符：%+v", final)
	}
}

func TestDeepSeekCallsDesktopMCPThroughNativeTools(t *testing.T) {
	data, root := t.TempDir(), t.TempDir()
	desktop, err := agentapi.Listen(data, func(_ context.Context, _ *agentapi.Session, method string, raw json.RawMessage) (any, error) {
		switch method {
		case agentapi.ListProjects:
			return agentapi.ProjectsOutput{Projects: []agentapi.Project{{ID: "fixture", Name: "项目"}}}, nil
		case agentapi.SyncPreview:
			var input agentapi.SyncPreviewInput
			if err := json.Unmarshal(raw, &input); err != nil || input.LocalProjectID != "fixture" ||
				input.RemoteProjectID != "remote" || input.Direction != "push" {
				t.Errorf("MCP 没有收到当前项目：%s", raw)
			}
			return agentapi.JobAccepted{JobID: "fixture-job"}, nil
		case agentapi.JobStatus:
			return agentapi.JobOutput{JobID: "fixture-job", State: agentapi.JobCompleted,
				Preview: &agentapi.SyncPreviewResult{PreviewID: "fixture-preview", Summary: agentapi.PreviewSummary{New: 2}}}, nil
		default:
			return nil, &agentapi.Error{Code: "UNEXPECTED", Message: method}
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	defer desktop.Close()
	var steps atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Messages []deepSeekMessage
			Tools    []deepSeekTool
		}
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		reply, finish := deepSeekMessage{Role: "assistant", Content: "同步预览有两个新增文件"}, "stop"
		if steps.Add(1) == 1 {
			found := false
			for _, tool := range input.Tools {
				if tool.Function.Name == "gs_sync_preview" {
					found = strings.Contains(string(tool.Function.Parameters), "remote_project_id") &&
						!strings.Contains(string(tool.Function.Parameters), "local_project_id")
				}
			}
			if !found {
				t.Error("DeepSeek 未接收到项目授权后的 MCP 工具定义")
			}
			reply.Content, finish = "", "tool_calls"
			reply.ToolCalls = []deepSeekCall{nativeFixtureCall("mcp-id", "gs_sync_preview",
				`{"peer_id":"peer","remote_project_id":"remote","direction":"push"}`)}
		} else {
			checkDeepSeekResult(t, input.Messages, "mcp-id", "fixture-preview")
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": reply, "finish_reason": finish}}})
	}))
	defer upstream.Close()

	m, changes := managerFixture(t, data, nil)
	if err := m.ConfigureDeepSeek("fixture-key"); err != nil {
		t.Fatal(err)
	}
	m.executor.endpoint, m.executor.http = upstream.URL, upstream.Client()
	if err := m.Open("", Workspace{ID: "fixture", Root: root, MCPEnabled: func() bool { return true }}); err != nil {
		t.Fatal(err)
	}
	if err := m.Send("预览项目推送"); err != nil {
		t.Fatal(err)
	}
	final := waitView(t, m, changes, func(v View) bool { return v.Operation == "" })
	if final.Error != "" || final.MCP.Status != "ready" || len(final.MCP.Jobs) != 1 ||
		final.MCP.Jobs[0].PreviewID != "fixture-preview" || steps.Load() != 2 {
		t.Fatalf("MCP 工具没有完成：%+v", final)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	m.Close(ctx)
}
