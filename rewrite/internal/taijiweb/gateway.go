package taijiweb

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const LocalModel = "taiji-web-text"

type Completer interface {
	Complete(ctx context.Context, model, system, prompt string, delta func(string) error) error
}

func Gateway(client Completer, model, key string) http.Handler {
	return gateway(client, func() string { return model }, key, nil)
}

// ToolBridge exposes a selected subset of the Harness tools to the web model.
type ToolBridge struct {
	ProjectID string
	Allows    func(string) bool
	Authorize func(context.Context, string, json.RawMessage) error
	Text      func(context.Context, string)
	OnError   func(error)
}

func HarnessGateway(client Completer, model func() string, key string, bridge ToolBridge) http.Handler {
	return gateway(client, model, key, &bridge)
}

func gateway(client Completer, model func() string, key string, bridge *ToolBridge) http.Handler {
	routes := http.NewServeMux()
	routes.HandleFunc("GET /v1/models", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"object": "list",
			"data":   []map[string]string{{"id": LocalModel, "object": "model", "owned_by": "taiji-web"}},
		})
	})
	routes.HandleFunc("POST /v1/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		completions(w, r, client, model(), bridge)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+key {
			writeError(w, http.StatusUnauthorized, "本地网页桥接令牌无效")
			return
		}
		routes.ServeHTTP(w, r)
	})
}

type message struct {
	Role       string          `json:"role"`
	Content    json.RawMessage `json:"content"`
	ToolCalls  []toolCall      `json:"tool_calls,omitempty"`
	ToolCallID string          `json:"tool_call_id,omitempty"`
}

type completionRequest struct {
	Model    string    `json:"model"`
	Messages []message `json:"messages"`
	Stream   bool      `json:"stream"`
	Tools    []tool    `json:"tools"`
}

type chatContent struct {
	Role      string     `json:"role,omitempty"`
	Content   string     `json:"content,omitempty"`
	ToolCalls []toolCall `json:"tool_calls,omitempty"`
}

type choice struct {
	Index        int          `json:"index"`
	Message      *chatContent `json:"message,omitempty"`
	Delta        *chatContent `json:"delta,omitempty"`
	FinishReason *string      `json:"finish_reason"`
}

type completion struct {
	ID      string   `json:"id"`
	Object  string   `json:"object"`
	Created int64    `json:"created"`
	Model   string   `json:"model"`
	Choices []choice `json:"choices"`
}

func completions(w http.ResponseWriter, r *http.Request, client Completer, upstreamModel string, bridge *ToolBridge) {
	var input completionRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxWebMessageSize)).Decode(&input); err != nil {
		writeError(w, http.StatusBadRequest, "无效的对话请求")
		return
	}
	if input.Model != LocalModel {
		writeError(w, http.StatusBadRequest, "此桥接只提供模型 "+LocalModel)
		return
	}
	if bridge == nil && len(input.Tools) != 0 {
		writeError(w, http.StatusBadRequest, "太极AI 网页桥接仅支持文本对话")
		return
	}
	system, prompt, err := buildPrompt(input.Messages, bridge != nil)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	var tools []tool
	if bridge != nil {
		for _, candidate := range input.Tools {
			if candidate.Type == "function" && bridge.Allows(candidate.Function.Name) {
				tools = append(tools, candidate)
			}
		}
	}

	run := func(delta func(string) error) (*toolCall, error) {
		var call *toolCall
		var err error
		if len(tools) != 0 {
			call, err = bridge.complete(r.Context(), client, upstreamModel, system, prompt, tools, delta)
		} else {
			err = client.Complete(r.Context(), upstreamModel, system, prompt, func(text string) error {
				if bridge != nil {
					bridge.Text(r.Context(), text)
				}
				return delta(text)
			})
		}
		if err != nil && bridge != nil && bridge.OnError != nil {
			bridge.OnError(err)
		}
		return call, err
	}
	response := completion{
		ID: "chatcmpl-" + rand.Text(), Created: time.Now().Unix(), Model: LocalModel,
		Choices: make([]choice, 1),
	}
	stop := "stop"
	if !input.Stream {
		var text strings.Builder
		call, err := run(func(fragment string) error {
			text.WriteString(fragment)
			return nil
		})
		if err != nil {
			writeUpstreamError(w, err)
			return
		}
		response.Object = "chat.completion"
		content := chatContent{Role: "assistant", Content: text.String()}
		if call != nil {
			stop = "tool_calls"
			content.ToolCalls = []toolCall{*call}
		}
		response.Choices[0] = choice{
			Message: &content, FinishReason: &stop,
		}
		writeJSON(w, http.StatusOK, response)
		return
	}

	response.Object = "chat.completion.chunk"
	started := false
	send := func(item choice) error {
		if !started {
			w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
			w.Header().Set("Cache-Control", "no-cache")
			started = true
		}
		response.Choices[0] = item
		return writeEvent(w, response)
	}
	call, err := run(func(text string) error {
		item := chatContent{Content: text}
		if !started {
			item.Role = "assistant"
		}
		return send(choice{Delta: &item})
	})
	if err != nil {
		if started {
			_ = writeEvent(w, errorBody(err.Error()))
		} else {
			writeUpstreamError(w, err)
		}
		return
	}
	if call != nil {
		stop = "tool_calls"
		index := 0
		call.Index = &index
		if err := send(choice{Delta: &chatContent{Role: "assistant", ToolCalls: []toolCall{*call}}}); err != nil {
			return
		}
	} else if !started {
		if err := send(choice{Delta: &chatContent{Role: "assistant"}}); err != nil {
			return
		}
	}
	if err := send(choice{Delta: &chatContent{}, FinishReason: &stop}); err == nil {
		_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
	}
}

func buildPrompt(messages []message, toolHistory bool) (string, string, error) {
	var system, conversation []string
	hasUser := false
	for _, item := range messages {
		var text string
		if len(item.Content) != 0 {
			var err error
			text, err = messageText(item.Content)
			if err != nil {
				return "", "", err
			}
		}
		switch item.Role {
		case "system", "developer":
			system = append(system, text)
		case "user":
			hasUser = hasUser || strings.TrimSpace(text) != ""
			conversation = append(conversation, "用户：\n"+text)
		case "assistant":
			conversation = append(conversation, "助手：\n"+text)
			if toolHistory && len(item.ToolCalls) > 0 {
				calls, err := json.Marshal(item.ToolCalls)
				if err != nil {
					return "", "", err
				}
				conversation = append(conversation, "先前的工具调用：\n"+string(calls))
			}
		case "tool":
			if !toolHistory {
				return "", "", errors.New("太极AI 网页桥接仅支持文本对话")
			}
			conversation = append(conversation, "工具结果 "+item.ToolCallID+"：\n"+text)
		default:
			return "", "", errors.New("太极AI 网页桥接无法转发角色 " + item.Role)
		}
	}
	if !hasUser {
		return "", "", errors.New("请提供用户消息")
	}
	if len(conversation) == 1 {
		conversation[0] = strings.TrimPrefix(conversation[0], "用户：\n")
	}
	return strings.Join(system, "\n\n"), strings.Join(conversation, "\n\n"), nil
}

func messageText(content json.RawMessage) (string, error) {
	var text string
	if json.Unmarshal(content, &text) == nil {
		return text, nil
	}
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(content, &parts) != nil {
		return "", errors.New("无效的消息内容")
	}
	var result strings.Builder
	for _, part := range parts {
		if part.Type != "text" {
			return "", errors.New("太极AI 网页桥接只接收文本消息")
		}
		result.WriteString(part.Text)
	}
	return result.String(), nil
}

func writeEvent(w http.ResponseWriter, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintf(w, "data: %s\n\n", data); err != nil {
		return err
	}
	return http.NewResponseController(w).Flush()
}

func writeUpstreamError(w http.ResponseWriter, err error) {
	status := http.StatusBadGateway
	var wait *relayWait
	if errors.Is(err, ErrSignIn) {
		status = http.StatusUnauthorized
	} else if errors.As(err, &wait) {
		status = wait.status
		if status == 0 {
			status = http.StatusTooManyRequests
		}
		w.Header().Set("Retry-After", strconv.FormatInt(wait.seconds(), 10))
	}
	writeError(w, status, err.Error())
}

func errorBody(message string) map[string]any {
	return map[string]any{"error": map[string]string{"message": message}}
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, errorBody(message))
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
