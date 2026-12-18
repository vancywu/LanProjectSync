package localharness

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
)

func TestDeepSeekProjectTurn(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "fixture.txt"), []byte("LOCAL_FIXTURE_29\n"), 0600); err != nil {
		t.Fatal(err)
	}
	planner := &fixtureWeb{reply: func(_ context.Context, _, system, prompt string, delta func(string) error) error {
		if strings.Contains(system, toolMarker) || prompt != "读取并处理测试文件" {
			t.Error("网页规划请求收到了工具协议或本地内容")
		}
		return delta("先读取测试文件并验证结果。")
	}}
	var steps atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Model    string            `json:"model"`
			Messages []deepSeekMessage `json:"messages"`
			Tools    []deepSeekTool    `json:"tools"`
			Thinking map[string]string `json:"thinking"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if r.Header.Get("Authorization") != "Bearer fixture-key" || request.Model != deepSeekModel ||
			request.Thinking["type"] != "disabled" || !strings.Contains(request.Messages[1].Content, "先读取测试文件") {
			t.Error("请求缺少认证、执行模型或网页计划")
		}
		reply, finish := deepSeekMessage{Role: "assistant"}, "tool_calls"
		switch steps.Add(1) {
		case 1:
			reply.ToolCalls = []deepSeekCall{nativeFixtureCall("read-id", "read", `{"file_path":"fixture.txt"}`)}
		case 2:
			checkDeepSeekResult(t, request.Messages, "read-id", "LOCAL_FIXTURE_29")
			reply.ToolCalls = []deepSeekCall{nativeFixtureCall("write-id", "write", `{"file_path":"output.txt","content":"LOCAL_FIXTURE_29"}`)}
		case 3:
			checkDeepSeekResult(t, request.Messages, "write-id", "已写入 output.txt")
			command := `{"program":"/bin/echo","args":["COMMAND_FIXTURE"]}`
			if runtime.GOOS == "windows" {
				command = `{"program":"cmd.exe","args":["/d","/c","echo COMMAND_FIXTURE"]}`
			}
			reply.ToolCalls = []deepSeekCall{nativeFixtureCall("command-id", "run_command", command)}
		case 4:
			checkDeepSeekResult(t, request.Messages, "command-id", "COMMAND_FIXTURE")
			reply.Content, finish = "项目文件已写入，命令验证成功。", "stop"
		default:
			t.Error("多余的执行请求")
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": reply, "finish_reason": finish}}})
	}))
	defer server.Close()

	m, updates := managerFixture(t, t.TempDir(), planner)
	if err := m.ConfigureDeepSeek("fixture-key"); err != nil {
		t.Fatal(err)
	}
	m.executor.endpoint, m.executor.http = server.URL, server.Client()
	openDeepSeekFixture(t, m, root, "读取并处理测试文件")
	for _, tool := range []string{"write", "run_command"} {
		pending := waitView(t, m, updates, func(v View) bool { return v.Approval != nil && v.Approval.Tool == tool })
		if tool == "write" {
			if _, err := os.Stat(filepath.Join(root, "output.txt")); !os.IsNotExist(err) {
				t.Fatalf("文件在批准前已写入：%v", err)
			}
		}
		if err := m.Decide(pending.Approval.ID, true); err != nil {
			t.Fatal(err)
		}
	}
	final := waitView(t, m, updates, func(v View) bool { return v.Operation == "" })
	if final.Error != "" || steps.Load() != 4 || planner.opened.Load() != 1 ||
		!strings.Contains(lastReply(final), "命令验证成功") {
		t.Fatalf("执行结果不符：%+v", final)
	}
	checkDeepSeekOutputFile(t, root)
}

func TestDeepSeekLiveProjectReadWrite(t *testing.T) {
	key := os.Getenv("GENERALSTORE_TEST_DEEPSEEK_KEY")
	if key == "" {
		t.Skip("Set GENERALSTORE_TEST_DEEPSEEK_KEY to test the official API with a temporary project")
	}
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "fixture.txt"), []byte("LOCAL_FIXTURE_29\n"), 0600); err != nil {
		t.Fatal(err)
	}
	m, updates := managerFixture(t, t.TempDir(), nil)
	if err := m.ConfigureDeepSeek(key); err != nil {
		t.Fatal(err)
	}
	openDeepSeekFixture(t, m, root, "请先用 read 读取 fixture.txt，再用 write 将首行内容原样写到 output.txt，不要写入换行符。不要执行任何命令。最后简短报告。")
	state := waitView(t, m, updates, func(v View) bool { return v.Approval != nil || v.Operation == "" })
	if state.Approval == nil || state.Approval.Tool != "write" || state.Approval.Target != "output.txt" {
		t.Fatalf("DeepSeek 没有提出预期的文件写入：%+v", state)
	}
	if err := m.Decide(state.Approval.ID, true); err != nil {
		t.Fatal(err)
	}
	final := waitView(t, m, updates, func(v View) bool { return v.Operation == "" })
	if final.Error != "" || len(final.Messages[len(final.Messages)-1].Tools) != 2 {
		t.Fatalf("执行结果不符：%+v", final)
	}
	checkDeepSeekOutputFile(t, root)
}

func TestDeepSeekContinuesWithoutWebPlan(t *testing.T) {
	planner := &fixtureWeb{send: func(context.Context, int64, string, func(string) error) error {
		return errors.New("fixture web service unavailable")
	}}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var input struct{ Messages []deepSeekMessage }
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil ||
			len(input.Messages) != 2 || input.Messages[1].Content != "总结本轮任务" {
			t.Error("网页服务失败后没有完整移交原任务")
		}
		_, _ = w.Write([]byte(`{"choices":[{"finish_reason":"stop","message":{"role":"assistant","content":"DeepSeek 已直接响应。"}}]}`))
	}))
	defer server.Close()
	m, updates := managerFixture(t, t.TempDir(), planner)
	if err := m.ConfigureDeepSeek("fixture-key"); err != nil {
		t.Fatal(err)
	}
	m.executor.endpoint, m.executor.http = server.URL, server.Client()
	openDeepSeekFixture(t, m, t.TempDir(), "总结本轮任务")
	final := waitView(t, m, updates, func(v View) bool { return v.Operation == "" })
	if final.Error != "" || !strings.Contains(lastReply(final), "DeepSeek 已直接响应。") || planner.opened.Load() != 1 {
		t.Fatalf("网页规划失败后没有继续执行：%+v", final)
	}
}

func openDeepSeekFixture(t *testing.T, m *Manager, root, prompt string) {
	t.Helper()
	if err := m.Open("", Workspace{
		ID: "fixture", Root: root, Name: "Fixture", MCPEnabled: func() bool { return false },
	}); err != nil {
		t.Fatal(err)
	}
	if err := m.Send(prompt); err != nil {
		t.Fatal(err)
	}
}

func nativeFixtureCall(id, name, arguments string) deepSeekCall {
	call := deepSeekCall{ID: id, Type: "function"}
	call.Function.Name, call.Function.Arguments = name, arguments
	return call
}

func checkDeepSeekResult(t *testing.T, messages []deepSeekMessage, id, want string) {
	t.Helper()
	last := messages[len(messages)-1]
	if last.Role != "tool" || last.ToolCallID != id || !strings.Contains(last.Content, want) {
		t.Errorf("工具结果未与 DeepSeek 调用正确配对：%+v", last)
	}
}

func checkDeepSeekOutputFile(t *testing.T, root string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, "output.txt"))
	if err != nil || string(data) != "LOCAL_FIXTURE_29" {
		t.Fatalf("测试文件内容不符：%q, %v", data, err)
	}
}
