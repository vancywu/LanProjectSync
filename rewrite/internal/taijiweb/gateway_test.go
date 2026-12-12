package taijiweb

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestGatewayTranslatesWebChat(t *testing.T) {
	var created atomic.Int64
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Header.Get("X-APP-VERSION") != webClientVersion {
			t.Error("missing web client version")
		}
		if r.URL.Path != "/api/user/login" && r.Header.Get("Authorization") != "fixture-web-session" {
			t.Error("missing upstream web session")
		}
		switch r.URL.Path {
		case "/api/user/login":
			var login struct {
				Account   string
				Password  string
				Agreement bool
			}
			if err := json.NewDecoder(r.Body).Decode(&login); err != nil || login.Account != "fixture" ||
				login.Password != "fixture-password" || !login.Agreement {
				t.Error("missing login fields")
			}
			fmt.Fprint(w, "{\"code\":0,\"data\":{\"token\":\"fixture-web-session\"}}")
		case "/api/chat/tmpl":
			fmt.Fprint(w, "{\"code\":0,\"data\":{\"defModel\":\"fixture-model\"}}")
		case "/api/chat/session":
			var request map[string]string
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil || request["model"] != "fixture-model" {
				t.Error("unrecognized web model")
			}
			fmt.Fprintf(w, "{\"code\":0,\"data\":{\"id\":%d}}", created.Add(1))
		case "/api/chat/completions":
			var request struct {
				SessionID    int64
				Text         string
				SystemPrompt string
			}
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil || request.SessionID != created.Load() ||
				!strings.Contains(request.Text, "相连") || !strings.Contains(request.Text, "用中文回复") || request.SystemPrompt != "用中文回复" {
				t.Error("incorrect web conversation payload")
			}
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "data: {\"code\":0,\"data\":{\"task\":\"fixture\"}}\r\n\r\n")
			fmt.Fprint(w, "data: {\"code\":0,\ndata: \"data\":\"你\"}\n\ndata: {\"code\":0,\"data\":\"好\"}\n\n")
			if request.SessionID == 1 {
				fmt.Fprint(w, "data: [DONE]\n\n")
			}
		default:
			t.Errorf("unexpected web route %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()

	client, err := SignInHTTP(context.Background(), upstream.Client(), upstream.URL+"/api", "fixture", "fixture-password")
	if err != nil {
		t.Fatal(err)
	}
	model, err := client.DefaultModel(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	gateway := Gateway(client, model, "fixture-local-key")
	textRequest := "{\"model\":\"" + LocalModel + "\",\"messages\":[" +
		"{\"role\":\"system\",\"content\":\"用中文回复\"}," +
		"{\"role\":\"user\",\"content\":[{\"type\":\"text\",\"text\":\"相连\"}]}]"
	request := func(key, suffix string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(textRequest+suffix))
		r.Header.Set("Authorization", "Bearer "+key)
		w := httptest.NewRecorder()
		gateway.ServeHTTP(w, r)
		return w
	}

	w := request("wrong-key", "}")
	if w.Code != http.StatusUnauthorized || created.Load() != 0 {
		t.Fatalf("unauthorized caller created a web session: %d, %d", w.Code, created.Load())
	}
	w = request("fixture-local-key", ",\"tools\":[{\"type\":\"function\"}]}")
	if w.Code != http.StatusBadRequest || created.Load() != 0 {
		t.Fatalf("unsupported tool request created a web session: %d, %d", w.Code, created.Load())
	}
	w = request("fixture-local-key", "}")
	var output completion
	if err := json.Unmarshal(w.Body.Bytes(), &output); err != nil || w.Code != http.StatusOK ||
		len(output.Choices) != 1 || output.Choices[0].Message == nil || output.Choices[0].Message.Content != "你好" {
		t.Fatalf("unexpected completion %d %s", w.Code, w.Body.String())
	}
	w = request("fixture-local-key", ",\"stream\":true}")
	for _, fragment := range []string{"chat.completion.chunk", "\"content\":\"你\"", "\"content\":\"好\"", "data: [DONE]"} {
		if !strings.Contains(w.Body.String(), fragment) {
			t.Fatalf("stream missing %s: %s", fragment, w.Body.String())
		}
	}
	if w.Code != http.StatusOK || created.Load() != 2 {
		t.Fatalf("expected a separate web session per completion: %d, %d", w.Code, created.Load())
	}
}

func TestGatewayDoesNotFinishInterruptedStream(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/chat/session" {
			fmt.Fprint(w, "{\"code\":0,\"data\":{\"id\":1}}")
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Content-Length", "1024")
		fmt.Fprint(w, "data: {\"code\":0,\"data\":\"开头\"}\n\n")
	}))
	defer upstream.Close()
	client := &Client{http: upstream.Client(), base: upstream.URL + "/api"}
	gateway := Gateway(client, "fixture-model", "key")
	r := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(
		"{\"model\":\"taiji-web-text\",\"stream\":true,\"messages\":[{\"role\":\"user\",\"content\":\"test\"}]}"))
	r.Header.Set("Authorization", "Bearer key")
	w := httptest.NewRecorder()
	gateway.ServeHTTP(w, r)
	for _, text := range []string{"开头", "对话流中断"} {
		if !strings.Contains(w.Body.String(), text) {
			t.Fatalf("missing %q from %s", text, w.Body.String())
		}
	}
	if strings.Contains(w.Body.String(), "[DONE]") {
		t.Fatal("interrupted stream reported completion")
	}
}
