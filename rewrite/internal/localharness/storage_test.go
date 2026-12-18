package localharness

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"lanprojectsync/internal/webchat"
)

func TestRestoreWebLoginAndConversation(t *testing.T) {
	data := t.TempDir()
	var opened atomic.Int32
	var expired atomic.Bool
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/user/login":
			_, _ = w.Write([]byte(`{"code":0,"data":{"token":"fixture-session-token"}}`))
		case "/chat/tmpl":
			_, _ = w.Write([]byte(`{"code":0,"data":{"defModel":"fixture","models":[{"value":"fixture"}]}}`))
		case "/chat/session":
			opened.Add(1)
			_, _ = w.Write([]byte(`{"code":0,"data":{"id":42}}`))
		case "/chat/completions":
			var input struct{ SessionID int64 }
			if err := json.NewDecoder(r.Body).Decode(&input); err != nil || input.SessionID != 42 ||
				r.Header.Get("Authorization") != "fixture-session-token" {
				t.Error("网页请求没有复用原登录令牌和会话 ID")
			}
			if expired.Load() {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("data: {\"code\":0,\"data\":\"fixture reply\"}\n\ndata: [DONE]\n\n"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()
	client, err := webchat.SignInHTTP(t.Context(), upstream.Client(), upstream.URL, "fixture-account", "fixture-password")
	if err != nil {
		t.Fatal(err)
	}
	models, err := client.Models(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	first, updates := newStorageFixture(t, data, nil)
	if err := first.saveWebLoginLocked(client, "fixture-account", "", models); err != nil {
		t.Fatal(err)
	}
	first.activateWebLocked(client, models)
	if err := first.ConfigureDeepSeek("fixture-deepseek-key"); err != nil {
		t.Fatal(err)
	}
	if err := first.Open("", Workspace{}); err != nil {
		t.Fatal(err)
	}
	if err := first.Send("fixture question"); err != nil {
		t.Fatal(err)
	}
	before := waitView(t, first, updates, func(v View) bool { return v.Operation == "" })
	first.Close(t.Context())

	sealed, err := os.ReadFile(filepath.Join(data, "assistant-credentials.dat"))
	if err != nil {
		t.Fatal(err)
	}
	for _, sensitive := range []string{"fixture-account", "fixture-password", "fixture-session-token", "fixture-deepseek-key"} {
		if bytes.Contains(sealed, []byte(sensitive)) {
			t.Fatal("助手凭据未加密")
		}
	}
	second, updates := newStorageFixture(t, data, nil)
	got := second.View()
	restored, ok := second.client.(*webchat.Client)
	if !ok || restored.SessionToken() != "fixture-session-token" || !got.SignedIn ||
		got.DeepSeekModel != deepSeekModel || got.ConversationID != before.ConversationID ||
		lastReply(got) != "fixture reply" || got.Model != "fixture" {
		t.Fatalf("重启后未恢复工作台：%+v", got)
	}
	second.client = client
	if err := second.Send("second question"); err != nil {
		t.Fatal(err)
	}
	waitView(t, second, updates, func(v View) bool { return v.Operation == "" })
	if opened.Load() != 1 {
		t.Fatal("恢复后的网页对话创建了额外会话")
	}
	expired.Store(true)
	if err := second.Send("expired question"); err != nil {
		t.Fatal(err)
	}
	waitView(t, second, updates, func(v View) bool { return v.Operation == "" })
	second.Close(t.Context())

	third, _ := newStorageFixture(t, data, nil)
	if got := third.View(); got.SignedIn || len(got.Messages) != 5 || got.DeepSeekModel != deepSeekModel {
		t.Fatalf("令牌失效后未保留会话与执行设置：%+v", got)
	}
	if err := third.saveWebLoginLocked(client, "another-account", "", models); err != nil {
		t.Fatal(err)
	}
	third.activateWebLocked(client, models)
	if third.ownedWebSessionLocked() != 0 {
		t.Fatal("另一个账号复用了原账号的网页会话")
	}
	if err := third.SignOut(); err != nil {
		t.Fatal(err)
	}
	if err := third.ConfigureDeepSeek(""); err != nil {
		t.Fatal(err)
	}
	if err := third.DeleteConversation(before.ConversationID); err != nil {
		t.Fatal(err)
	}
	third.Close(t.Context())
	last, _ := newStorageFixture(t, data, nil)
	if got := last.View(); got.SignedIn || got.DeepSeekModel != "" || len(got.Conversations) != 0 {
		t.Fatalf("退出、移除 Key 或删除会话没有保存：%+v", got)
	}
}

func TestRestoredProjectUsesCurrentWorkspaceConfiguration(t *testing.T) {
	data, oldRoot, currentRoot := t.TempDir(), t.TempDir(), t.TempDir()
	first, _ := newStorageFixture(t, data, nil)
	if err := first.ConfigureDeepSeek("fixture-key"); err != nil {
		t.Fatal(err)
	}
	if err := first.Open("", Workspace{ID: "project", Name: "旧名称", Root: oldRoot}); err != nil {
		t.Fatal(err)
	}
	first.view.Messages = []Message{{Role: "assistant", Text: "本机记录", Tools: []ToolTrace{{Name: "read", Status: "done"}}}}
	first.todos = []TodoItem{{ID: "1", Content: "继续检查", Status: "pending"}}
	if err := first.Open("", Workspace{ID: "second", Root: oldRoot}); err != nil {
		t.Fatal(err)
	}
	first.Close(t.Context())
	second, _ := newStorageFixture(t, data, func(id string) (Workspace, error) {
		if id == "project" {
			return Workspace{ID: id, Name: "当前名称", Root: currentRoot}, nil
		}
		return Workspace{}, errors.New("项目已移除")
	})
	if err := second.Send("读取项目"); err == nil {
		t.Fatal("已移除的项目会话仍能发出请求")
	}
	state := second.View()
	project := state.Conversations[1]
	if project.ProjectID != "project" {
		t.Fatalf("项目会话缺少项目绑定：%+v", project)
	}
	if err := second.ResumeConversation(project.ID); err != nil {
		t.Fatal(err)
	}
	state = second.View()
	if second.workspace.Root != currentRoot || state.Project != "当前名称" ||
		len(state.Todos) != 1 || len(state.Messages) != 1 || len(state.Messages[0].Tools) != 1 {
		t.Fatalf("未按当前项目配置恢复会话：%+v", state)
	}
}

func newStorageFixture(t *testing.T, data string, resolve func(string) (Workspace, error)) (*Manager, <-chan struct{}) {
	t.Helper()
	updates := make(chan struct{}, 1)
	m := New(t.Context(), data, func() {
		select {
		case updates <- struct{}{}:
		default:
		}
	}, resolve)
	t.Cleanup(func() { m.Close(context.Background()) })
	return m, updates
}
