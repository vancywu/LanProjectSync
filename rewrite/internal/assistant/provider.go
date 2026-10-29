package assistant

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type ChatMessage struct {
	// ID mirrors the persisted Message.ID. It is internal bookkeeping for
	// deciding whether the browser already has this turn; it is never sent
	// to the model API.
	ID           string     `json:"-"`
	Role         string     `json:"role"`
	Content      string     `json:"content,omitempty"`
	ToolCalls    []ToolCall `json:"tool_calls,omitempty"`
	ToolCallID   string     `json:"tool_call_id,omitempty"`
	Name         string     `json:"name,omitempty"`
	ArtifactPath string     `json:"-"`
}

type ToolSpec struct {
	Type     string       `json:"type"`
	Function FunctionSpec `json:"function"`
}

type FunctionSpec struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters"`
}

type ChatRequest struct {
	Model            string
	SessionKey       string
	AutoHandoffTurns int
	Messages         []ChatMessage
	Tools            []ToolSpec
	Temperature      float64
	MaxTokens        int
}

type ChatResponse struct {
	Content      string
	Reasoning    string
	ToolCalls    []ToolCall
	FinishReason string
	InputTokens  int
	OutputTokens int
}

type Provider interface {
	Chat(ctx context.Context, req ChatRequest) (ChatResponse, error)
}

type ProviderFunc func(ctx context.Context, req ChatRequest) (ChatResponse, error)

func (f ProviderFunc) Chat(ctx context.Context, req ChatRequest) (ChatResponse, error) {
	return f(ctx, req)
}

// NormalizeEndpoint accepts an API base or a full chat-completions URL.
func NormalizeEndpoint(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		raw = DefaultConfig().Endpoint
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return raw
	}
	u.Path = strings.TrimRight(u.Path, "/")
	if !strings.HasSuffix(u.Path, "/chat/completions") {
		u.Path += "/chat/completions"
	}
	return u.String()
}

func ValidateEndpoint(raw string) error {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return errors.New("模型地址无效")
	}
	if u.User != nil {
		return errors.New("模型地址不能包含用户名或密码")
	}
	if u.Scheme != "https" && u.Scheme != "http" {
		return errors.New("模型地址只支持 http 或 https")
	}
	if u.Scheme == "http" && !isLoopbackHost(u.Hostname()) {
		return errors.New("模型地址必须使用 HTTPS；只有本机地址允许 HTTP")
	}
	if u.Fragment != "" {
		return errors.New("模型地址不能包含片段")
	}
	return nil
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

type httpProvider struct {
	endpoint string
	key      string
	client   *http.Client
}

func newHTTPProvider(cfg Config, key string) Provider {
	return &httpProvider{
		endpoint: NormalizeEndpoint(cfg.Endpoint),
		key:      strings.TrimSpace(key),
		client: &http.Client{
			Timeout: 150 * time.Second,
			Transport: &http.Transport{
				Proxy:                 http.ProxyFromEnvironment,
				MaxIdleConns:          8,
				IdleConnTimeout:       60 * time.Second,
				TLSHandshakeTimeout:   15 * time.Second,
				ResponseHeaderTimeout: 120 * time.Second,
			},
		},
	}
}

type wireToolCall struct {
	Index    int    `json:"index,omitempty"`
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type wireMessage struct {
	Role       string         `json:"role"`
	Content    string         `json:"content"`
	ToolCalls  []wireToolCall `json:"tool_calls,omitempty"`
	ToolCallID string         `json:"tool_call_id,omitempty"`
	Name       string         `json:"name,omitempty"`
}

type wireRequest struct {
	Model       string        `json:"model"`
	Messages    []wireMessage `json:"messages"`
	Tools       []ToolSpec    `json:"tools,omitempty"`
	ToolChoice  string        `json:"tool_choice,omitempty"`
	Temperature float64       `json:"temperature"`
	MaxTokens   int           `json:"max_tokens,omitempty"`
	Stream      bool          `json:"stream"`
}

type wireResponse struct {
	Choices []struct {
		Message struct {
			Content          string         `json:"content"`
			ReasoningContent string         `json:"reasoning_content"`
			ToolCalls        []wireToolCall `json:"tool_calls"`
		} `json:"message"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
	Usage struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
	} `json:"usage"`
	Error struct {
		Message string `json:"message"`
	} `json:"error"`
}

func (p *httpProvider) Chat(ctx context.Context, req ChatRequest) (ChatResponse, error) {
	if p.key == "" {
		return ChatResponse{}, errors.New("尚未填写模型 API Key")
	}
	if strings.TrimSpace(req.Model) == "" {
		return ChatResponse{}, errors.New("尚未填写模型名称")
	}
	if err := ValidateEndpoint(p.endpoint); err != nil {
		return ChatResponse{}, err
	}
	body := wireRequest{
		Model:       req.Model,
		Tools:       req.Tools,
		Temperature: req.Temperature,
		MaxTokens:   req.MaxTokens,
	}
	if len(req.Tools) > 0 {
		body.ToolChoice = "auto"
	}
	for _, m := range req.Messages {
		wm := wireMessage{Role: m.Role, Content: m.Content, ToolCallID: m.ToolCallID, Name: m.Name}
		for _, call := range m.ToolCalls {
			wm.ToolCalls = append(wm.ToolCalls, wireToolCall{
				ID: call.ID, Type: "function",
				Function: struct {
					Name      string `json:"name"`
					Arguments string `json:"arguments"`
				}{Name: call.Name, Arguments: call.Arguments},
			})
		}
		body.Messages = append(body.Messages, wm)
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return ChatResponse{}, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, p.endpoint, bytes.NewReader(raw))
	if err != nil {
		return ChatResponse{}, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+p.key)
	httpReq.Header.Set("User-Agent", "LanProjectSync-Assistant/1")
	resp, err := p.client.Do(httpReq)
	if err != nil {
		if ctx.Err() != nil {
			return ChatResponse{}, ctx.Err()
		}
		return ChatResponse{}, fmt.Errorf("连接模型服务失败：%s", redactError(err))
	}
	defer resp.Body.Close()
	limited := io.LimitReader(resp.Body, 8*1024*1024)
	payload, err := io.ReadAll(limited)
	if err != nil {
		return ChatResponse{}, fmt.Errorf("读取模型响应失败：%w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var wr wireResponse
		_ = json.Unmarshal(payload, &wr)
		msg := strings.TrimSpace(wr.Error.Message)
		if msg == "" {
			msg = strings.TrimSpace(string(payload))
		}
		if len(msg) > 500 {
			msg = msg[:500] + "…"
		}
		return ChatResponse{}, fmt.Errorf("模型服务返回 HTTP %d：%s", resp.StatusCode, msg)
	}
	var wr wireResponse
	if err := json.Unmarshal(payload, &wr); err != nil {
		return ChatResponse{}, errors.New("模型服务返回了无法解析的响应")
	}
	if len(wr.Choices) == 0 {
		return ChatResponse{}, errors.New("模型服务没有返回候选回复")
	}
	choice := wr.Choices[0]
	out := ChatResponse{
		Content:      choice.Message.Content,
		Reasoning:    choice.Message.ReasoningContent,
		FinishReason: choice.FinishReason,
		InputTokens:  wr.Usage.PromptTokens,
		OutputTokens: wr.Usage.CompletionTokens,
	}
	for _, call := range choice.Message.ToolCalls {
		name := strings.TrimSpace(call.Function.Name)
		if name == "" {
			continue
		}
		id := call.ID
		if id == "" {
			id = newID("call")
		}
		out.ToolCalls = append(out.ToolCalls, ToolCall{ID: id, Name: name, Arguments: call.Function.Arguments})
	}
	return out, nil
}

func redactError(err error) string {
	if err == nil {
		return ""
	}
	s := err.Error()
	for _, marker := range []string{"Authorization", "Bearer ", "api_key", "api-key"} {
		if i := strings.Index(strings.ToLower(s), strings.ToLower(marker)); i >= 0 {
			return s[:i] + "（凭据已隐藏）"
		}
	}
	return s
}
