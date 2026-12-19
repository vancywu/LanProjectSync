package localharness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"lanprojectsync/internal/webchat"
)

func TestDeepSeekProjectTurn(t *testing.T) {
	root := t.TempDir()
	data := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "fixture.txt"), []byte("LOCAL_FIXTURE_29\n"), 0600); err != nil {
		t.Fatal(err)
	}
	var webCalls atomic.Int32
	planner := &fixtureWeb{send: func(_ context.Context, id int64, prompt string, delta func(string) error) error {
		if id != 1 {
			t.Errorf("规划与答复应使用同一网页会话，收到 %d", id)
		}
		if webCalls.Add(1) == 1 {
			if prompt != "读取并处理测试文件" {
				t.Error("网页规划收到了本地内容")
			}
			return delta(webExecuteMarker + "\n先读取测试文件并验证结果。")
		}
		for _, value := range []string{"LOCAL_FIXTURE_29", "已写入 output.txt", "COMMAND_FIXTURE"} {
			if !strings.Contains(prompt, value) {
				t.Errorf("网页答复缺少本机证据 %q", value)
			}
		}
		return delta("网页汇总：项目文件已写入，命令验证成功。")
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
			raw, err := os.ReadFile(filepath.Join(data, "assistant-conversations.json"))
			var history conversationHistory
			if err != nil || json.Unmarshal(raw, &history) != nil || history.Active == nil ||
				!strings.Contains(string(raw), "已写入 output.txt") {
				t.Error("写入已生效，后续模型请求发出前本地会话应保存工具结果")
			}
			command := `{"program":"/bin/echo","args":["COMMAND_FIXTURE"],"timeout_seconds":120}`
			if runtime.GOOS == "windows" {
				command = `{"program":"cmd.exe","args":["/d","/c","echo COMMAND_FIXTURE"],"timeout_seconds":120}`
			}
			reply.ToolCalls = []deepSeekCall{
				nativeFixtureCall("command-id", "run_command", command),
				nativeFixtureCall("duplicate-id", "run_command", command),
			}
		case 4:
			checkDeepSeekResult(t, request.Messages[:len(request.Messages)-1], "command-id", "COMMAND_FIXTURE")
			checkDeepSeekResult(t, request.Messages, "duplicate-id", "该操作已处理")
			reply.Content, finish = "已完成操作。", "stop"
		default:
			t.Error("多余的执行请求")
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": reply, "finish_reason": finish}}})
	}))
	defer server.Close()

	m, updates := managerFixture(t, data, planner)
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
		} else if !strings.Contains(pending.Approval.Detail, `"timeout_seconds": 120`) {
			t.Fatalf("命令审批没有显示实际时限：%s", pending.Approval.Detail)
		}
		if err := m.Decide(pending.Approval.ID, true); err != nil {
			t.Fatal(err)
		}
	}
	final := waitView(t, m, updates, func(v View) bool { return v.Operation == "" })
	if final.Error != "" || steps.Load() != 4 || webCalls.Load() != 2 || planner.opened.Load() != 1 ||
		!strings.Contains(lastReply(final), "网页汇总") {
		t.Fatalf("执行结果不符：%+v", final)
	}
	checkDeepSeekOutputFile(t, root)
}

func TestDeepSeekAnalysisSummarizesAfterToolMarkup(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "README.md"), []byte("PROJECT_FACT_29\n"), 0600); err != nil {
		t.Fatal(err)
	}
	const markup = `<｜｜DSML｜｜ calls> <｜｜DSML｜｜ invoke name="run_command"> <｜｜DSML｜｜ parameter name="program" string="true">powershell.exe</｜｜DSML｜｜ parameter> </｜｜DSML｜｜ invoke> </｜｜DSML｜｜ calls>`
	var steps atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Messages []deepSeekMessage
			Tools    []deepSeekTool
		}
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		for _, item := range input.Messages {
			if deepSeekToolMarkup.MatchString(item.Content) {
				t.Error("工具协议正文被回传到模型")
			}
		}
		for _, tool := range input.Tools {
			switch tool.Function.Name {
			case "list_dir", "read", "glob", "grep", "todo_write":
			default:
				t.Errorf("只读分析注册了 %s", tool.Function.Name)
			}
		}
		reply, finish := deepSeekMessage{Role: "assistant"}, "stop"
		switch steps.Add(1) {
		case 1:
			finish = "tool_calls"
			reply.ToolCalls = []deepSeekCall{
				nativeFixtureCall("read-id", "read", `{"file_path":"README.md"}`),
				nativeFixtureCall("blocked-id", "write", `{"file_path":"output.txt","content":"forbidden"}`),
			}
		case 2:
			checkDeepSeekResult(t, input.Messages[:len(input.Messages)-1], "read-id", "PROJECT_FACT_29")
			checkDeepSeekResult(t, input.Messages, "blocked-id", "当前项目没有这个工具")
			reply.Content = "现在开始实际验证。\n" + markup
		default:
			t.Error("异常响应导致了额外请求")
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": reply, "finish_reason": finish}}})
	}))
	defer server.Close()

	var webCalls atomic.Int32
	planner := &fixtureWeb{send: func(_ context.Context, _ int64, prompt string, delta func(string) error) error {
		if strings.Contains(prompt, markup) {
			t.Error("网页收到了模型内部的工具标记")
		}
		if webCalls.Add(1) == 1 {
			return delta(webReadMarker + "\n读取 README 后梳理项目。")
		}
		if !strings.Contains(prompt, "PROJECT_FACT_29") {
			t.Error("网页总结没有收到已取得的读取结果")
		}
		return delta("已读取 README，标记为 PROJECT_FACT_29。")
	}}
	m, updates := managerFixture(t, t.TempDir(), planner)
	if err := m.ConfigureDeepSeek("fixture-key"); err != nil {
		t.Fatal(err)
	}
	m.executor.endpoint, m.executor.http = server.URL, server.Client()
	if err := m.Open("", Workspace{ID: "project", Root: root, MCPEnabled: func() bool {
		t.Error("网页已选择只读路线，仍连接了设备协同")
		return false
	}}); err != nil {
		t.Fatal(err)
	}
	m.history = []agentMessage{{Role: "assistant", Content: markup}}
	if err := m.SendTurn("分析当前项目", webchat.TurnOptions{}, false); err != nil {
		t.Fatal(err)
	}
	final := waitView(t, m, updates, func(v View) bool { return v.Operation == "" || v.Approval != nil })
	if final.Approval != nil || final.Error != "" || steps.Load() != 2 || webCalls.Load() != 2 || planner.opened.Load() != 1 ||
		!strings.Contains(lastReply(final), "已读取 README") || strings.Contains(lastReply(final), "DSML") {
		t.Fatalf("异常工具响应没有正确收尾：%+v", final)
	}
	if _, err := os.Stat(filepath.Join(root, "output.txt")); !os.IsNotExist(err) {
		t.Fatalf("只读分析写入了文件：%v", err)
	}
}

func TestDeepSeekSummarizesAtToolBudget(t *testing.T) {
	var steps atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Messages []deepSeekMessage
			Tools    []deepSeekTool
		}
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		step := int(steps.Add(1))
		reply, finish := deepSeekMessage{Role: "assistant"}, "stop"
		if step <= maxProjectTools/maxToolBatch {
			finish = "tool_calls"
			for i := range maxToolBatch {
				id := fmt.Sprintf("list-%d-%d", step, i)
				reply.ToolCalls = append(reply.ToolCalls, nativeFixtureCall(id, "list_dir", fmt.Sprintf(`{"path":%q}`, id)))
			}
		} else {
			if step != maxProjectTools/maxToolBatch+1 || len(input.Tools) != 0 || len(input.Messages) != 2 ||
				strings.Count(input.Messages[1].Content, `"name":"list_dir"`) != maxProjectTools {
				t.Error("达到额度时没有用纯文本汇总已完成的工具")
			}
			reply.Content = "已完成目录检查。"
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": reply, "finish_reason": finish}}})
	}))
	defer server.Close()

	m, updates := managerFixture(t, t.TempDir(), nil)
	if err := m.ConfigureDeepSeek("fixture-key"); err != nil {
		t.Fatal(err)
	}
	m.executor.endpoint, m.executor.http = server.URL, server.Client()
	root := t.TempDir()
	for step := 1; step <= maxProjectTools/maxToolBatch; step++ {
		for i := range maxToolBatch {
			if err := os.Mkdir(filepath.Join(root, fmt.Sprintf("list-%d-%d", step, i)), 0700); err != nil {
				t.Fatal(err)
			}
		}
	}
	openDeepSeekFixture(t, m, root, "检查项目目录")
	final := waitView(t, m, updates, func(v View) bool { return v.Operation == "" })
	if final.Error != "" || lastReply(final) != "已完成目录检查。" ||
		len(final.Messages[len(final.Messages)-1].Tools) != maxProjectTools ||
		final.ProjectProgress == nil || final.ProjectProgress.Detail != projectStageLimit {
		t.Fatalf("工具额度汇总失败：%+v", final)
	}
}

func TestDeepSeekSummarizesRepeatedRead(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "README.md"), []byte("PROJECT_REPEAT_FIXTURE"), 0600); err != nil {
		t.Fatal(err)
	}
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Messages []deepSeekMessage
			Tools    []deepSeekTool
		}
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		step := requests.Add(1)
		reply, finish := deepSeekMessage{Role: "assistant"}, "stop"
		if step <= 2 {
			finish = "tool_calls"
			reply.ToolCalls = []deepSeekCall{nativeFixtureCall(fmt.Sprintf("read-%d", step), "read", `{"file_path":"README.md"}`)}
		} else {
			if step != 3 || len(input.Tools) != 0 || len(input.Messages) != 2 ||
				!strings.Contains(input.Messages[1].Content, "PROJECT_REPEAT_FIXTURE") {
				t.Error("模型重复读取后没有直接使用已有结果汇总")
			}
			reply.Content = "已检查 README。"
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": reply, "finish_reason": finish}}})
	}))
	defer server.Close()

	m, updates := managerFixture(t, t.TempDir(), nil)
	if err := m.ConfigureDeepSeek("fixture-key"); err != nil {
		t.Fatal(err)
	}
	m.executor.endpoint, m.executor.http = server.URL, server.Client()
	openDeepSeekFixture(t, m, root, "分析项目")
	final := waitView(t, m, updates, func(v View) bool { return v.Operation == "" })
	if final.Error != "" || requests.Load() != 3 || len(final.Messages[len(final.Messages)-1].Tools) != 1 {
		t.Fatalf("重复读取占用了额外工具次数：%+v", final)
	}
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
		_, _ = w.Write([]byte(`{"choices":[{"finish_reason":"stop","message":{"role":"assistant","content":"当前任务无需本机操作。"}}]}`))
	}))
	defer server.Close()
	m, updates := managerFixture(t, t.TempDir(), planner)
	if err := m.ConfigureDeepSeek("fixture-key"); err != nil {
		t.Fatal(err)
	}
	m.executor.endpoint, m.executor.http = server.URL, server.Client()
	openDeepSeekFixture(t, m, t.TempDir(), "总结本轮任务")
	final := waitView(t, m, updates, func(v View) bool { return v.Operation == "" })
	if final.Error != "" || !strings.Contains(lastReply(final), "本机执行记录") ||
		!strings.Contains(lastReply(final), "当前任务无需本机操作。") || planner.opened.Load() != 1 {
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
