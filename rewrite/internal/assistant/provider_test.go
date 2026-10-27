package assistant

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestHTTPProviderParsesToolCalls(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat/completions" {
			t.Errorf("unexpected path: %s", r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer test-key" {
			t.Errorf("missing authorization header")
		}
		var body wireRequest
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode request: %v", err)
			return
		}
		if body.Model != "test-model" || len(body.Tools) != 0 || len(body.Messages) != 1 {
			t.Errorf("unexpected request: %+v", body)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"working","tool_calls":[{"id":"c1","type":"function","function":{"name":"read_file","arguments":"{\"path\":\"a.txt\"}"}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":12,"completion_tokens":7}}`))
	}))
	defer server.Close()
	provider := newHTTPProvider(Config{Endpoint: server.URL, Model: "test-model"}, "test-key")
	response, err := provider.Chat(context.Background(), ChatRequest{
		Model:    "test-model",
		Messages: []ChatMessage{{Role: "user", Content: "hello"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if response.Content != "working" || len(response.ToolCalls) != 1 || response.ToolCalls[0].Name != "read_file" {
		t.Fatalf("unexpected response: %+v", response)
	}
	if response.ToolCalls[0].Arguments != `{"path":"a.txt"}` {
		t.Fatalf("unexpected arguments: %q", response.ToolCalls[0].Arguments)
	}
	if response.InputTokens != 12 || response.OutputTokens != 7 {
		t.Fatalf("unexpected usage: %+v", response)
	}
}

func TestNormalizeEndpoint(t *testing.T) {
	for raw, want := range map[string]string{
		"https://api.deepseek.com":                     "https://api.deepseek.com/chat/completions",
		"https://api.deepseek.com/v1/":                 "https://api.deepseek.com/v1/chat/completions",
		"https://api.deepseek.com/v1/chat/completions": "https://api.deepseek.com/v1/chat/completions",
	} {
		if got := NormalizeEndpoint(raw); got != want {
			t.Errorf("NormalizeEndpoint(%q)=%q, want %q", raw, got, want)
		}
	}
}
