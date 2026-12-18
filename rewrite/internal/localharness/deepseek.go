package localharness

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode"
)

const deepSeekModel = "deepseek-flash"

var (
	deepSeekToolMarkup    = regexp.MustCompile(`</?[｜|]{1,2}DSML[｜|]{1,2}\s*(tool_calls|calls|invoke|parameter)\b`)
	errDeepSeekToolMarkup = errors.New("DeepSeek 把工具指令作为正文返回")
)

type deepSeekClient struct {
	key, endpoint string
	http          *http.Client
}

type deepSeekTool struct {
	Type     string           `json:"type"`
	Function deepSeekToolSpec `json:"function"`
}

type deepSeekToolSpec struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Parameters  json.RawMessage `json:"parameters"`
}

type deepSeekCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type deepSeekMessage struct {
	Role       string         `json:"role"`
	Content    string         `json:"content"`
	ToolCallID string         `json:"tool_call_id,omitempty"`
	ToolCalls  []deepSeekCall `json:"tool_calls,omitempty"`
}

func (m *Manager) ConfigureDeepSeek(key string) error {
	key = strings.TrimSpace(key)
	if strings.ContainsFunc(key, unicode.IsSpace) {
		return errors.New("DeepSeek API Key 不能包含空白字符")
	}
	m.mu.Lock()
	if m.closed || m.view.Operation != "" {
		m.mu.Unlock()
		return errors.New("请在工作台空闲时设置 DeepSeek")
	}
	next := m.credentials
	next.DeepSeekKey = key
	if err := m.writeCredentialsLocked(next); err != nil {
		m.mu.Unlock()
		return err
	}
	m.executor = nil
	if key != "" {
		m.executor = newDeepSeekClient(key)
	}
	m.view.Error = ""
	m.mu.Unlock()
	m.changed()
	return nil
}

func newDeepSeekClient(key string) *deepSeekClient {
	return &deepSeekClient{
		key: key, endpoint: "https://api.deepseek.com/chat/completions",
		http: &http.Client{
			Timeout:       90 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

func deepSeekToolDefinition(name, description, params string) deepSeekTool {
	return deepSeekTool{Type: "function", Function: deepSeekToolSpec{
		Name: name, Description: description, Parameters: json.RawMessage(params),
	}}
}

func (c *deepSeekClient) complete(ctx context.Context, messages []deepSeekMessage, tools []deepSeekTool) (deepSeekMessage, error) {
	payload := map[string]any{
		"model": deepSeekModel, "messages": messages,
		"thinking": map[string]string{"type": "disabled"}, "max_tokens": 8192,
	}
	if len(tools) > 0 {
		payload["tools"], payload["tool_choice"] = tools, "auto"
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return deepSeekMessage{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(body))
	if err != nil {
		return deepSeekMessage{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.key)
	resp, err := c.http.Do(req)
	if err != nil {
		return deepSeekMessage{}, err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized, http.StatusForbidden:
		return deepSeekMessage{}, errors.New("API Key 无效或无访问权限，请检查智能助手设置")
	case http.StatusPaymentRequired:
		return deepSeekMessage{}, errors.New("DeepSeek 账户余额不足")
	case http.StatusTooManyRequests:
		return deepSeekMessage{}, errors.New("DeepSeek 请求达到频率限制，请稍后继续")
	default:
		return deepSeekMessage{}, fmt.Errorf("DeepSeek API 返回 HTTP %d", resp.StatusCode)
	}
	var result struct {
		Choices []struct {
			Message      deepSeekMessage `json:"message"`
			FinishReason string          `json:"finish_reason"`
		} `json:"choices"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&result); err != nil {
		return deepSeekMessage{}, fmt.Errorf("无法读取 DeepSeek 响应：%w", err)
	}
	if len(result.Choices) == 0 {
		return deepSeekMessage{}, errors.New("DeepSeek 未返回内容")
	}
	reply := result.Choices[0]
	if deepSeekToolMarkup.MatchString(reply.Message.Content) {
		if len(reply.Message.ToolCalls) == 0 {
			return deepSeekMessage{}, errDeepSeekToolMarkup
		}
		reply.Message.Content = ""
	}
	switch reply.FinishReason {
	case "stop":
		if len(reply.Message.ToolCalls) == 0 && strings.TrimSpace(reply.Message.Content) != "" {
			return reply.Message, nil
		}
	case "tool_calls":
		if len(tools) == 0 {
			return deepSeekMessage{}, errors.New("DeepSeek 在汇总时仍返回了工具调用")
		}
		if len(reply.Message.ToolCalls) > 0 {
			ids := make(map[string]bool, len(reply.Message.ToolCalls))
			for _, call := range reply.Message.ToolCalls {
				if call.Type != "function" || call.ID == "" || ids[call.ID] || call.Function.Name == "" {
					return deepSeekMessage{}, errors.New("DeepSeek 返回了不完整或重复的工具调用")
				}
				ids[call.ID] = true
			}
			return reply.Message, nil
		}
	case "length":
		return deepSeekMessage{}, errors.New("DeepSeek 回复达到长度上限，请将任务拆小后继续")
	}
	return deepSeekMessage{}, fmt.Errorf("DeepSeek 未返回完整回复（%s）", reply.FinishReason)
}
