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
	"strings"
	"sync/atomic"
	"testing"

	"lanprojectsync/internal/taijiweb"
)

func TestProjectTurnOverWebReadsEditsAndWrites(t *testing.T) {
	root := t.TempDir()
	const source = "项目.txt"
	initial := "第一行\r\nLOCAL_ONLY_MARKER\r\n结尾\r\n"
	if err := os.WriteFile(filepath.Join(root, source), []byte(initial), 0600); err != nil {
		t.Fatal(err)
	}
	var sessions, requests atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "POST /api/user/login":
			fmt.Fprint(w, `{"code":0,"data":{"token":"test-session"}}`)
		case "GET /api/chat/tmpl":
			fmt.Fprint(w, `{"code":0,"data":{"defModel":"fixture","models":[{"value":"fixture","attr":{"capabilities":{"anyFile":true}}}]}}`)
		case "POST /api/chat/session":
			sessions.Add(1)
			fmt.Fprint(w, `{"code":0,"data":{"id":42}}`)
		case "POST /api/chat/completions":
			var input struct {
				SessionID int64 `json:"sessionId"`
				Text      string
				Files     []taijiweb.File
			}
			if err := json.NewDecoder(r.Body).Decode(&input); err != nil || input.SessionID != 42 ||
				len(input.Files) > 0 || r.Header.Get("Authorization") != "test-session" || !strings.Contains(input.Text, toolMarker) ||
				!strings.Contains(input.Text, "edit") || strings.Contains(input.Text, "project-tree.txt") {
				t.Errorf("incorrect project web request: %+v, %v", input, err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			var reply string
			switch requests.Add(1) {
			case 1:
				reply = "GENERALSTORE_TOOL_CALL\n{\"name\":"
			case 2:
				if !strings.Contains(input.Text, "上条回复的工具指令未执行") {
					t.Error("reply format correction did not reach the model")
				}
				reply = "\u200b<think>查找文件</think>\n我先查看文件。\nGENERALSTORE_TOOL_CALL\n" +
					`[{"name":"Read","arguments":{"path":"./项目.txt"}},{"name":"glob","arguments":{"pattern":"**/项目.txt"}}]`
			case 3:
				if !strings.Contains(input.Text, "LOCAL_ONLY_MARKER") || !strings.Contains(input.Text, `"name":"glob"`) ||
					!strings.Contains(input.Text, "项目.txt") {
					t.Error("the first tool batch did not return its results together")
				}
				reply = "GENERALSTORE_TOOL_CALL\n" +
					`{"name":"edit","arguments":{"file_path":"项目.txt","old_string":"LOCAL_ONLY_MARKER\n结尾","new_string":"修改成功\n结束"}}`
			case 4:
				if !strings.Contains(input.Text, "已修改 项目.txt") || strings.Contains(input.Text, "LOCAL_ONLY_MARKER") {
					t.Error("follow-up repeated earlier files or missed the edit result")
				}
				reply = "GENERALSTORE_TOOL_CALL\n" +
					`{"name":"write","arguments":"{\"path\":\"out/新文件.txt\",\"content\":\"完成\"}"}`
			case 5:
				if !strings.Contains(input.Text, "已写入 out/新文件.txt") {
					t.Error("write result was not returned")
				}
				reply = "已修改原文件并创建新文件。"
			default:
				t.Error("unexpected extra completion request")
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			event, _ := json.Marshal(map[string]any{"code": 0, "data": reply})
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprintf(w, "data: %s\n\ndata: [DONE]\n\n", event)
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()

	client, err := taijiweb.SignInHTTP(t.Context(), upstream.Client(), upstream.URL+"/api", "fixture-account", "fixture-password")
	if err != nil {
		t.Fatal(err)
	}
	models, err := client.Models(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	m, changes := managerFixture(t, t.TempDir(), client)
	m.view.Models = models.Models
	if err := m.Open("fixture", Workspace{ID: "p1", Name: "Fixture", Root: root}); err != nil {
		t.Fatal(err)
	}
	if err := m.Send("读取项目文件，修改末尾，再创建输出文件"); err != nil {
		t.Fatal(err)
	}
	for _, tool := range []string{"edit", "write"} {
		pending := waitView(t, m, changes, func(v View) bool { return v.Approval != nil && v.Approval.Tool == tool })
		if tool == "edit" {
			data, err := os.ReadFile(filepath.Join(root, source))
			if err != nil || string(data) != initial {
				t.Fatalf("edit ran before approval: %q, %v", data, err)
			}
		}
		if err := m.Decide(pending.Approval.ID, true); err != nil {
			t.Fatal(err)
		}
	}
	final := waitView(t, m, changes, func(v View) bool { return v.Operation == "" })
	if final.Error != "" || !strings.Contains(lastReply(final), "已修改原文件并创建新文件") ||
		len(final.Messages[len(final.Messages)-1].Tools) != 4 || requests.Load() != 5 || sessions.Load() != 1 {
		t.Fatalf("unexpected project turn result: %+v, requests %d, sessions %d", final, requests.Load(), sessions.Load())
	}
	if data, err := os.ReadFile(filepath.Join(root, source)); err != nil || string(data) != "第一行\r\n修改成功\r\n结束\r\n" {
		t.Fatalf("edit did not preserve CRLF: %q, %v", data, err)
	}
	if data, err := os.ReadFile(filepath.Join(root, "out", "新文件.txt")); err != nil || string(data) != "完成" {
		t.Fatalf("write did not create the approved file: %q, %v", data, err)
	}
}

func TestReadLargeTextByLineWithoutUploading(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "large.txt"), []byte(strings.Repeat("line\r\n", 200000)+"TARGET\r\n"), 0600); err != nil {
		t.Fatal(err)
	}
	m, _ := managerFixture(t, t.TempDir(), &fixtureWeb{})
	result, err := m.toolRead(t.Context(), Workspace{Root: root}, taijiweb.Capabilities{AnyFile: true},
		json.RawMessage(`{"file_path":"./large.txt","offset":200000,"limit":1}`))
	if err != nil || len(result.AttachFiles) != 0 || !strings.Contains(result.Output, "200000 | line") ||
		!strings.Contains(result.Output, "offset=200001") {
		t.Fatalf("large text read did not return a bounded window: %+v, %v", result, err)
	}
}

func TestEditPreservesChangesMadeWhileAwaitingApproval(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "note.txt")
	if err := os.WriteFile(path, []byte("original\n"), 0600); err != nil {
		t.Fatal(err)
	}
	mock := &fixtureWeb{reply: func(_ context.Context, _, _, text string, delta func(string) error) error {
		if strings.Contains(text, "文件在确认期间已发生变化") {
			return delta("保留用户的改动。")
		}
		if strings.Contains(text, "本机工具执行结果") {
			return errors.New("edit did not detect the intervening file change")
		}
		return delta("GENERALSTORE_TOOL_CALL\n" + `{"name":"edit","arguments":{"file_path":"note.txt","old_string":"original","new_string":"assistant"}}`)
	}}
	m, changes := managerFixture(t, t.TempDir(), mock)
	if err := m.Open("fixture", Workspace{ID: "p1", Root: root}); err != nil {
		t.Fatal(err)
	}
	if err := m.Send("编辑文件"); err != nil {
		t.Fatal(err)
	}
	pending := waitView(t, m, changes, func(v View) bool { return v.Approval != nil })
	if err := os.WriteFile(path, []byte("user edit\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := m.Decide(pending.Approval.ID, true); err != nil {
		t.Fatal(err)
	}
	view := waitView(t, m, changes, func(v View) bool { return v.Operation == "" })
	if data, err := os.ReadFile(path); err != nil || string(data) != "user edit\n" || lastReply(view) != "保留用户的改动。" {
		t.Fatalf("approval lost a concurrent edit: %q, %v, %+v", data, err, view)
	}
}

func TestToolExamplesInNormalRepliesAreNotExecuted(t *testing.T) {
	reply := "工具示例：\n\n```text\nGENERALSTORE_TOOL_CALL\n" +
		`{"name":"read","arguments":{"file_path":"README.md"}}` + "\n```"
	_, answer, calls, err := parseProjectReply(reply)
	if err != nil || answer != reply || len(calls) != 0 {
		t.Fatalf("ordinary code example was interpreted as a command: %q, %+v, %v", answer, calls, err)
	}
}

func TestRepeatedWriteStopsWithoutAnotherApproval(t *testing.T) {
	root := t.TempDir()
	var calls atomic.Int32
	mock := &fixtureWeb{reply: func(_ context.Context, _, _, _ string, delta func(string) error) error {
		calls.Add(1)
		return delta("GENERALSTORE_TOOL_CALL\n" + `{"name":"write","arguments":{"file_path":"once.txt","content":"only once"}}`)
	}}
	m, changes := managerFixture(t, t.TempDir(), mock)
	if err := m.Open("fixture", Workspace{ID: "p1", Root: root}); err != nil {
		t.Fatal(err)
	}
	if err := m.Send("新建一个文件"); err != nil {
		t.Fatal(err)
	}
	pending := waitView(t, m, changes, func(v View) bool { return v.Approval != nil })
	if err := m.Decide(pending.Approval.ID, true); err != nil {
		t.Fatal(err)
	}
	finished := waitView(t, m, changes, func(v View) bool { return v.Operation == "" })
	if !strings.Contains(finished.Error, "本机文件操作完成") || !strings.Contains(finished.Error, "重复") || calls.Load() != 2 {
		t.Fatalf("repeated write did not stop the user turn: %+v, model calls %d", finished, calls.Load())
	}
	if data, err := os.ReadFile(filepath.Join(root, "once.txt")); err != nil || string(data) != "only once" {
		t.Fatalf("approved write was lost: %q, %v", data, err)
	}
}
