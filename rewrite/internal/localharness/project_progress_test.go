package localharness

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"lanprojectsync/internal/webchat"
)

func TestContinueProjectAfterInterruptedReadOnlyStage(t *testing.T) {
	data, root := t.TempDir(), t.TempDir()
	const objective = "用固定的数据划分复核实验结果"
	const evidence = "OBSERVED_METRIC=0.812"
	if err := os.WriteFile(filepath.Join(root, "results.csv"), []byte(evidence+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	readingDone := make(chan struct{})
	var calls atomic.Int32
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
		reply, finish := deepSeekMessage{Role: "assistant"}, "stop"
		switch calls.Add(1) {
		case 1:
			finish = "tool_calls"
			reply.ToolCalls = []deepSeekCall{
				nativeFixtureCall("todo-id", "todo_write", `{"todos":[{"id":"review","status":"in_progress","content":"核对实验记录"}]}`),
				nativeFixtureCall("read-id", "read", `{"file_path":"results.csv"}`),
			}
		case 2:
			close(readingDone)
			<-r.Context().Done()
			return
		case 3, 4:
			for _, tool := range input.Tools {
				if !isLocalRead(tool.Function.Name) && tool.Function.Name != "todo_write" {
					t.Errorf("续接未沿用只读模式：%s", tool.Function.Name)
				}
			}
			if len(input.Messages) != 2 || !strings.Contains(input.Messages[0].Content, "核对实验记录") ||
				!strings.Contains(input.Messages[1].Content, objective) ||
				!strings.Contains(input.Messages[1].Content, evidence) {
				t.Errorf("续接缺少原目标、实验读数或任务：%+v", input.Messages)
			}
			reply.Content = "已从实验记录继续。"
		default:
			t.Error("续接触发了意外的模型请求")
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": reply, "finish_reason": finish}}})
	}))
	t.Cleanup(server.Close)
	first, firstUpdates := managerFixture(t, data, nil)
	if err := first.ConfigureDeepSeek("fixture-key"); err != nil {
		t.Fatal(err)
	}
	first.executor.endpoint, first.executor.http = server.URL, server.Client()
	workspace := Workspace{ID: "research", Root: root}
	if err := first.Open("", workspace); err != nil {
		t.Fatal(err)
	}
	// A project conversation can contain several different tasks before a restart.
	first.view.Messages = []Message{
		{Role: "user", Text: "整理 README"},
		{Role: "assistant", Text: "文档已核对。"},
	}
	first.history = []agentMessage{
		{Role: "user", Content: "整理 README"},
		{Role: "assistant", Content: "文档已核对。"},
	}
	if err := first.SendTurn(objective, webchat.TurnOptions{}, true); err != nil {
		t.Fatal(err)
	}
	select {
	case <-readingDone:
	case <-time.After(5 * time.Second):
		t.Fatal("读文件后没有进入下一次模型请求")
	}
	second, updates := newStorageFixture(t, data, func(id string) (Workspace, error) { return workspace, nil })
	restored := second.View()
	if restored.ProjectProgress == nil || restored.ProjectProgress.Running || !restored.ProjectProgress.AnalysisOnly ||
		len(restored.Messages) != 4 || len(restored.Messages[3].Tools) != 2 || restored.Approval != nil {
		t.Fatalf("运行中重启后没有恢复可续接的阶段：%+v", restored)
	}
	first.Stop()
	waitView(t, first, firstUpdates, func(v View) bool { return v.Operation == "" })
	second.executor.endpoint, second.executor.http = server.URL, server.Client()
	if err := second.ContinueProject(webchat.TurnOptions{}, false); err != nil {
		t.Fatal(err)
	}
	final := waitView(t, second, updates, func(v View) bool { return v.Operation == "" })
	if final.Error != "" || final.Approval != nil || lastReply(final) != "已从实验记录继续。" || calls.Load() != 3 {
		t.Fatalf("续接结果不符：%+v", final)
	}
	if err := second.ContinueProject(webchat.TurnOptions{}, false); err != nil {
		t.Fatal(err)
	}
	final = waitView(t, second, updates, func(v View) bool { return v.Operation == "" })
	if final.Error != "" || lastReply(final) != "已从实验记录继续。" || calls.Load() != 4 {
		t.Fatalf("重复续接偏离了原任务：%+v", final)
	}
}

func TestCommandPreviewRetainsFinalResultAfterLongLog(t *testing.T) {
	output := commandOutput{limit: 160}
	for _, chunk := range []string{"START\n", strings.Repeat("intermediate log\n", 30), "FINAL_METRIC=0.812\n"} {
		if n, err := output.Write([]byte(chunk)); err != nil || n != len(chunk) {
			t.Fatalf("Write = %d, %v", n, err)
		}
	}
	if text := output.String(); !strings.HasPrefix(text, "START\n") || !strings.HasSuffix(text, "FINAL_METRIC=0.812\n") ||
		!strings.Contains(text, "[省略中间命令输出]") || len(text) > 200 {
		t.Fatalf("长日志没有保留开头和最终读数：%s", text)
	}
}

func TestProjectCommandStopsAtApprovedDeadline(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reply, finish := deepSeekMessage{Role: "assistant", Content: "命令按批准时限结束。"}, "stop"
		if calls.Add(1) == 1 {
			args := `{"program":"sleep","args":["6"],"timeout_seconds":1}`
			if runtime.GOOS == "windows" {
				args = `{"program":"cmd.exe","args":["/d","/c","ping -n 6 127.0.0.1"],"timeout_seconds":1}`
			}
			reply.Content, finish = "", "tool_calls"
			reply.ToolCalls = []deepSeekCall{nativeFixtureCall("deadline", "run_command", args)}
		} else {
			var input struct{ Messages []deepSeekMessage }
			if err := json.NewDecoder(r.Body).Decode(&input); err != nil || len(input.Messages) < 4 {
				t.Errorf("命令超时后没有返回工具记录：%v", err)
			} else {
				checkDeepSeekResult(t, input.Messages, "deadline", "超过 1 秒的批准时限")
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": reply, "finish_reason": finish}}})
	}))
	t.Cleanup(server.Close)
	m, updates := managerFixture(t, t.TempDir(), nil)
	if err := m.ConfigureDeepSeek("fixture-key"); err != nil {
		t.Fatal(err)
	}
	m.executor.endpoint, m.executor.http = server.URL, server.Client()
	openDeepSeekFixture(t, m, t.TempDir(), "验证命令时限")
	pending := waitView(t, m, updates, func(v View) bool { return v.Approval != nil })
	if !strings.Contains(pending.Approval.Detail, `"timeout_seconds": 1`) {
		t.Fatalf("批准前未展示运行时限：%s", pending.Approval.Detail)
	}
	if err := m.Decide(pending.Approval.ID, true); err != nil {
		t.Fatal(err)
	}
	final := waitView(t, m, updates, func(v View) bool { return v.Operation == "" })
	last := final.Messages[len(final.Messages)-1]
	if final.Error != "" || calls.Load() != 2 || len(last.Tools) != 1 || last.Tools[0].Status != "error" ||
		!strings.Contains(last.Tools[0].Summary, "超过 1 秒") {
		t.Fatalf("命令超时结果不符：%+v", final)
	}
}

func TestProjectStopCancelsCommandTree(t *testing.T) {
	const pattern = "-test.run=^TestProjectStopCancelsCommandTree$"
	if len(os.Args) == 6 && os.Args[1] == pattern && os.Args[2] == "--" {
		stage, ready, finished := os.Args[3], os.Args[4], os.Args[5]
		if stage == "command-parent" {
			cmd := exec.Command(os.Args[0], pattern, "--", "command-child", ready, finished)
			if err := cmd.Run(); err != nil {
				t.Fatal(err)
			}
			return
		}
		if stage == "command-child" {
			if err := os.WriteFile(ready, []byte("running"), 0600); err != nil {
				t.Fatal(err)
			}
			time.Sleep(3 * time.Second)
			if err := os.WriteFile(finished, []byte("finished"), 0600); err != nil {
				t.Fatal(err)
			}
			return
		}
	}

	root, data := t.TempDir(), t.TempDir()
	ready, finished := filepath.Join(root, "ready"), filepath.Join(root, "finished")
	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	arguments, err := json.Marshal(map[string]any{
		"program": program, "args": []string{pattern, "--", "command-parent", ready, finished}, "timeout_seconds": 30,
	})
	if err != nil {
		t.Fatal(err)
	}
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if requests.Add(1) != 1 {
			t.Error("停止任务后仍请求执行模型")
		}
		call := nativeFixtureCall("cancel-command", "run_command", string(arguments))
		reply := deepSeekMessage{Role: "assistant", ToolCalls: []deepSeekCall{call}}
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": reply, "finish_reason": "tool_calls"}}})
	}))
	t.Cleanup(server.Close)
	m, changes := managerFixture(t, data, nil)
	if err := m.ConfigureDeepSeek("fixture-key"); err != nil {
		t.Fatal(err)
	}
	m.executor.endpoint, m.executor.http = server.URL, server.Client()
	openDeepSeekFixture(t, m, root, "验证停止后的子进程状态")
	pending := waitView(t, m, changes, func(v View) bool { return v.Approval != nil })

	reopened, _ := newStorageFixture(t, data, func(id string) (Workspace, error) {
		return Workspace{ID: id, Root: root}, nil
	})
	restored := reopened.View()
	if restored.Approval != nil || restored.ProjectProgress == nil || restored.ProjectProgress.Running ||
		len(restored.Messages) != 2 || len(restored.Messages[1].Tools) != 1 ||
		restored.Messages[1].Tools[0].Status != "interrupted" {
		t.Fatalf("等待审批时重启恢复了旧授权或待执行命令：%+v", restored)
	}
	if err := reopened.Decide(pending.Approval.ID, true); err == nil {
		t.Fatal("重开会话后旧审批仍可使用")
	}
	if err := m.Decide(pending.Approval.ID, true); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Stat(ready); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("子进程没有启动：%+v", m.View())
		}
		time.Sleep(20 * time.Millisecond)
	}
	m.Stop()
	stopped := waitView(t, m, changes, func(v View) bool { return v.Operation == "" })
	if stopped.Status != "已停止" || stopped.Approval != nil || stopped.ProjectProgress == nil || requests.Load() != 1 {
		t.Fatalf("停止命令后没有保留可续接状态：%+v", stopped)
	}
	// A surviving child would write its completion marker within three seconds.
	time.Sleep(3200 * time.Millisecond)
	if _, err := os.Stat(finished); !os.IsNotExist(err) {
		t.Fatalf("停止后子进程仍写出了完成标记：%v", err)
	}
}
