package taijiweb

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestWebSessionModelSwitchKeepsHistory(t *testing.T) {
	var created atomic.Int32
	var selected atomic.Value
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "POST /api/chat/session":
			var input struct{ Model string }
			if err := json.NewDecoder(r.Body).Decode(&input); err != nil || input.Model != "starter" {
				t.Errorf("unexpected session creation: %+v, %v", input, err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			created.Add(1)
			selected.Store(input.Model)
			fmt.Fprint(w, `{"code":0,"data":{"id":32}}`)
		case "GET /api/chat/session":
			switch r.URL.Query().Get("page") {
			case "1":
				fmt.Fprint(w, `{"code":0,"data":{"page":1,"pages":2,"records":[{"id":45,"model":"starter"}]}}`)
			case "2":
				fmt.Fprint(w, `{"code":0,"data":{"page":2,"pages":2,"records":[{"id":32,"name":"Prior dialogue","model":"starter","contextCount":12,"nativeToolOptions":null}]}}`)
			default:
				t.Errorf("unexpected session list query %s", r.URL.RawQuery)
				w.WriteHeader(http.StatusBadRequest)
			}
		case "PUT /api/chat/session/32":
			var input struct {
				ID                int64
				Name, Model       string
				ContextCount      int
				NativeToolOptions json.RawMessage
			}
			if err := json.NewDecoder(r.Body).Decode(&input); err != nil || input.ID != 32 ||
				input.Name != "Prior dialogue" || input.Model != "alternate" || input.ContextCount != 12 ||
				string(input.NativeToolOptions) != "{}" {
				t.Errorf("unexpected session settings: %+v, %v", input, err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			selected.Store(input.Model)
			fmt.Fprint(w, `{"code":0,"data":{"id":32,"model":"alternate"}}`)
		case "POST /api/chat/completions":
			var input struct {
				SessionID int64
				TurnOptions
			}
			if err := json.NewDecoder(r.Body).Decode(&input); err != nil || input.SessionID != 32 {
				t.Errorf("follow-up used the wrong session: %+v, %v", input, err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if selected.Load() == "alternate" && (input.Effort != "high" || input.Thinking == nil || !*input.Thinking ||
				len(input.Files) != 1 || input.Files[0].Name != "notes.txt" || input.Files[0].Data != "data:text/plain;base64,YQ==") {
				t.Error("the web completion did not receive the selected effort and attachment")
			}
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprintf(w, "data: {\"code\":0,\"data\":%q}\n\ndata: [DONE]\n\n", selected.Load())
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()
	client := &Client{http: upstream.Client(), base: upstream.URL + "/api"}
	id, err := client.NewConversation(t.Context(), "starter")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"starter", "alternate"} {
		ctx := t.Context()
		if want == "alternate" {
			if err := client.SetConversationModel(t.Context(), id, want); err != nil {
				t.Fatal(err)
			}
			thinking := true
			ctx = WithTurnOptions(ctx, TurnOptions{Effort: "high", Thinking: &thinking, Files: []File{{Name: "notes.txt", Data: "data:text/plain;base64,YQ=="}}})
		}
		var got string
		err := client.Send(ctx, id, "", "Same conversation", func(part string) error {
			got += part
			return nil
		})
		if err != nil || got != want {
			t.Fatalf("same session sent to %q, want %q: %v", got, want, err)
		}
	}
	if created.Load() != 1 {
		t.Fatal("changing model created another session")
	}
}

func TestSendIncludesSystemInstructionsAndSurfacesServerError(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/chat/session":
			fmt.Fprint(w, `{"code":0,"data":{"id":9}}`)
		case "/api/chat/completions":
			var req struct {
				SessionID    int64  `json:"sessionId"`
				Text         string `json:"text"`
				SystemPrompt string `json:"systemPrompt"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(req.Text, "SYSTEM_RULE") || !strings.Contains(req.Text, "USER_MSG") || req.SystemPrompt != "SYSTEM_RULE" {
				t.Errorf("unexpected payload: %+v", req)
			}
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "data: {\"code\":1,\"err\":\"模型未开启文件输入，不支持附件【info.txt】\"}\n\ndata: [DONE]\n\n")
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()

	client := &Client{http: upstream.Client(), base: upstream.URL + "/api"}
	err := client.Complete(t.Context(), "m", "SYSTEM_RULE", "USER_MSG", func(string) error { return nil })
	if err == nil || !strings.Contains(err.Error(), "模型未开启文件输入") {
		t.Fatalf("expected server err message, got %v", err)
	}
}

func TestReadStreamExtractsFallbackObjectAIText(t *testing.T) {
	body := strings.NewReader("data: {\"code\":0,\"type\":\"object\",\"data\":{\"aiText\":\"最终结果\"}}\n\ndata: [DONE]\n\n")
	var got string
	if err := readStream(body, func(s string) error {
		got += s
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if got != "最终结果" {
		t.Fatalf("expected fallback aiText, got %q", got)
	}
}
