// Package webchat adapts authenticated web chat to a local model endpoint.
package webchat

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	webAPI            = "https://ai.zhuangxiuyunying.xyz/api"
	webClientVersion  = "3.5.2"
	maxWebMessageSize = 1 << 20
)

var ErrSignIn = errors.New("网页登录失败或已失效")

// Client sends requests with an authenticated web session.
type Client struct {
	http   *http.Client
	base   string
	token  string
	pacing completionPacing
}

func SignIn(ctx context.Context, account, password string) (*Client, error) {
	return SignInWithProxy(ctx, account, password, "")
}

func SignInWithProxy(ctx context.Context, account, password, proxyURL string) (*Client, error) {
	client, err := openSession(proxyURL, "")
	if err != nil {
		return nil, err
	}
	return signIn(ctx, client, account, password)
}

func RestoreSession(proxyURL, token string) (*Client, error) {
	if token == "" {
		return nil, ErrSignIn
	}
	return openSession(proxyURL, token)
}

func (c *Client) SessionToken() string { return c.token }

func openSession(proxyURL, token string) (*Client, error) {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	// Image/file uploads, multi-step tool turns, and high-effort reasoning on the relay can wait well over 30s before headers flush.
	transport.ResponseHeaderTimeout = 240 * time.Second
	transport.IdleConnTimeout = 60 * time.Second
	if proxyURL != "" {
		proxy, err := url.Parse(proxyURL)
		if err != nil || proxy.Host == "" || (proxy.Scheme != "http" && proxy.Scheme != "https") {
			return nil, errors.New("HTTP 代理地址应以 http:// 或 https:// 开头")
		}
		transport.Proxy = http.ProxyURL(proxy)
	}
	httpClient := &http.Client{
		Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	return &Client{http: httpClient, base: webAPI, token: token}, nil
}

// SignInHTTP logs in through the given web endpoint and transport.
func SignInHTTP(ctx context.Context, httpClient *http.Client, base, account, password string) (*Client, error) {
	return signIn(ctx, &Client{http: httpClient, base: base}, account, password)
}

func signIn(ctx context.Context, c *Client, account, password string) (*Client, error) {
	var session struct {
		Token string `json:"token"`
	}
	input := struct {
		Account   string `json:"account"`
		Password  string `json:"password"`
		Agreement bool   `json:"agreement"`
	}{Account: account, Password: password, Agreement: true}
	if err := c.call(ctx, http.MethodPost, "/user/login", input, &session); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrSignIn, err)
	}
	if session.Token == "" {
		return nil, ErrSignIn
	}
	c.token = session.Token
	return c, nil
}

type Model struct {
	ID   string `json:"value"`
	Name string `json:"label"`
	Attr struct {
		Capabilities Capabilities `json:"capabilities"`
	} `json:"attr"`
}

type Capabilities struct {
	Thinking               bool     `json:"thinking"`
	ReasoningEfforts       []string `json:"reasoningEfforts"`
	DefaultReasoningEffort string   `json:"defaultReasoningEffort"`
	ImageInput             bool     `json:"imageInput"`
	AnyFile                bool     `json:"anyFile"`
}

type File struct {
	Name string `json:"name"`
	Data string `json:"data"`
}

type TurnOptions struct {
	Thinking *bool  `json:"thinking,omitempty"`
	Effort   string `json:"reasoningEffort,omitempty"`
	Files    []File `json:"files,omitempty"`
}

type turnOptionsKey struct{}

func WithTurnOptions(ctx context.Context, options TurnOptions) context.Context {
	return context.WithValue(ctx, turnOptionsKey{}, options)
}

func TurnOptionsFrom(ctx context.Context) TurnOptions {
	options, _ := ctx.Value(turnOptionsKey{}).(TurnOptions)
	return options
}

type Models struct {
	Default string  `json:"defModel"`
	Models  []Model `json:"models"`
}

func (c *Client) Models(ctx context.Context) (Models, error) {
	var template Models
	if err := c.call(ctx, http.MethodGet, "/chat/tmpl", nil, &template); err != nil {
		return template, err
	}
	if template.Default == "" {
		if len(template.Models) == 0 {
			return template, errors.New("网页没有返回可用模型")
		}
		template.Default = template.Models[0].ID
	}
	return template, nil
}

func (c *Client) DefaultModel(ctx context.Context) (string, error) {
	models, err := c.Models(ctx)
	return models.Default, err
}

// Complete creates a new web conversation and forwards this request's history.
func (c *Client) Complete(ctx context.Context, model, system, prompt string, delta func(string) error) (err error) {
	if err = c.pacing.begin(ctx); err != nil {
		return err
	}
	defer func() { c.pacing.finish(err == nil) }()
	id, err := c.NewConversation(ctx, model)
	if err != nil {
		return err
	}
	return c.send(ctx, id, system, prompt, delta)
}

func (c *Client) NewConversation(ctx context.Context, model string) (int64, error) {
	var conversation struct {
		ID int64 `json:"id"`
	}
	if err := c.call(ctx, http.MethodPost, "/chat/session", map[string]string{"model": model}, &conversation); err != nil {
		return 0, err
	}
	if conversation.ID <= 0 {
		return 0, errors.New("网页没有返回会话编号")
	}
	return conversation.ID, nil
}

func (c *Client) SetConversationModel(ctx context.Context, id int64, model string) error {
	sessionID := strconv.FormatInt(id, 10)
	for page := 1; ; page++ {
		var sessions struct {
			Pages   int                          `json:"pages"`
			Records []map[string]json.RawMessage `json:"records"`
		}
		path := "/chat/session?page=" + strconv.Itoa(page)
		if err := c.call(ctx, http.MethodGet, path, nil, &sessions); err != nil {
			return err
		}
		for _, session := range sessions.Records {
			if string(session["id"]) != sessionID {
				continue
			}
			// The website updates the existing session record, including its current settings.
			session["model"], _ = json.Marshal(model)
			session["nativeToolOptions"] = json.RawMessage(`{}`)
			var updated struct {
				ID    int64  `json:"id"`
				Model string `json:"model"`
			}
			if err := c.call(ctx, http.MethodPut, "/chat/session/"+sessionID, session, &updated); err != nil {
				return err
			}
			if updated.ID != id || updated.Model != model {
				return errors.New("网页没有确认切换模型")
			}
			return nil
		}
		if page >= sessions.Pages {
			return errors.New("网页会话已不存在，请开始新对话")
		}
	}
}

func (c *Client) Send(ctx context.Context, id int64, system, prompt string, delta func(string) error) (err error) {
	if err = c.pacing.begin(ctx); err != nil {
		return err
	}
	defer func() { c.pacing.finish(err == nil) }()
	return c.send(ctx, id, system, prompt, delta)
}

func (c *Client) send(ctx context.Context, id int64, system, prompt string, delta func(string) error) error {
	combinedText := prompt
	if system != "" {
		if combinedText != "" {
			combinedText = "<system_instructions>\n" + system + "\n</system_instructions>\n\n" + combinedText
		} else {
			combinedText = "<system_instructions>\n" + system + "\n</system_instructions>"
		}
	}
	input := struct {
		SessionID    int64  `json:"sessionId"`
		Text         string `json:"text"`
		SystemPrompt string `json:"systemPrompt,omitempty"`
		TurnOptions
	}{SessionID: id, Text: combinedText, SystemPrompt: system, TurnOptions: TurnOptionsFrom(ctx)}
	resp, err := c.request(ctx, http.MethodPost, "/chat/completions", input)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	switch contentType, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type")); contentType {
	case "text/event-stream":
		return readStream(resp.Body, delta)
	case "application/json":
		if err := decodeEnvelope(resp.Body, nil); err != nil {
			return err
		}
	case "text/plain":
		body, err := io.ReadAll(io.LimitReader(resp.Body, 512))
		if err == nil && strings.TrimSpace(string(body)) != "" {
			return fmt.Errorf("网页返回：%s", strings.TrimSpace(string(body)))
		}
	}
	return errors.New("网页未返回对话流")
}

type envelope struct {
	Code *int            `json:"code"`
	Data json.RawMessage `json:"data"`
	Err  string          `json:"err"`
	Msg  string          `json:"msg"`
}

func (e envelope) check() error {
	switch {
	case e.Code == nil:
		return errors.New("网页响应缺少状态码")
	case *e.Code == 2:
		return ErrSignIn
	case *e.Code != 0:
		if msg := strings.TrimSpace(e.Err); msg != "" {
			return errors.New(msg)
		}
		if msg := strings.TrimSpace(e.Msg); msg != "" {
			return errors.New(msg)
		}
		return fmt.Errorf("网页请求失败（状态码 %d）", *e.Code)
	default:
		return nil
	}
}

func decodeEnvelope(r io.Reader, output any) error {
	var response envelope
	if err := json.NewDecoder(io.LimitReader(r, maxWebMessageSize)).Decode(&response); err != nil {
		return errors.New("无法解析网页响应")
	}
	if err := response.check(); err != nil {
		return err
	}
	if output != nil {
		if err := json.Unmarshal(response.Data, output); err != nil {
			return errors.New("网页响应数据格式有误")
		}
	}
	return nil
}

func (c *Client) call(ctx context.Context, method, path string, input, output any) error {
	resp, err := c.request(ctx, method, path, input)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	return decodeEnvelope(resp.Body, output)
}

func (c *Client) request(ctx context.Context, method, path string, input any) (*http.Response, error) {
	if err := c.pacing.checkCooldown(); err != nil {
		return nil, err
	}
	var body io.Reader
	if input != nil {
		data, err := json.Marshal(input)
		if err != nil {
			return nil, err
		}
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-APP-VERSION", webClientVersion)
	req.Header.Set("X-Locale", "zh-CN")
	if path == "/chat/completions" {
		req.Header.Set("Accept", "text/event-stream")
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.token != "" {
		req.Header.Set("Authorization", c.token)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable {
		resp.Body.Close()
		return nil, c.pacing.pause(resp.StatusCode, resp.Header.Get("Retry-After"))
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		resp.Body.Close()
		return nil, ErrSignIn
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		resp.Body.Close()
		return nil, fmt.Errorf("网页请求返回 HTTP %d", resp.StatusCode)
	}
	return resp, nil
}

func readStream(r io.Reader, delta func(string) error) error {
	scan := bufio.NewScanner(r)
	scan.Buffer(make([]byte, 8192), maxWebMessageSize)
	var lines []string
	var streamed strings.Builder
	var snapshot string
	finish := func() error {
		// An aiText object is a snapshot. Use it only for content not supplied by string deltas.
		if suffix, ok := strings.CutPrefix(snapshot, streamed.String()); ok && suffix != "" {
			return delta(suffix)
		}
		if streamed.Len() > 0 {
			return nil
		}
		return errors.New("网页对话流没有返回内容")
	}
	consume := func(data string) error {
		var event envelope
		if err := json.Unmarshal([]byte(data), &event); err != nil {
			return errors.New("无法解析网页对话流")
		}
		if err := event.check(); err != nil {
			return err
		}
		if len(event.Data) == 0 {
			return nil
		}
		switch event.Data[0] {
		case '"':
			var text string
			if err := json.Unmarshal(event.Data, &text); err != nil {
				return err
			}
			streamed.WriteString(text)
			return delta(text)
		case '{':
			var record struct {
				AIText string `json:"aiText"`
			}
			if json.Unmarshal(event.Data, &record) == nil && record.AIText != "" {
				snapshot = record.AIText
			}
		}
		return nil
	}
	for scan.Scan() {
		line := scan.Text()
		if value, ok := strings.CutPrefix(line, "data:"); ok {
			lines = append(lines, strings.TrimPrefix(value, " "))
		}
		if line != "" || len(lines) == 0 {
			continue
		}
		data := strings.Join(lines, "\n")
		lines = lines[:0]
		if data == "[DONE]" {
			return finish()
		}
		if err := consume(data); err != nil {
			return err
		}
	}
	if err := scan.Err(); err != nil {
		return fmt.Errorf("网页对话流中断: %w", err)
	}
	// The web client also ends a reply when the server closes a complete HTTP body.
	if len(lines) > 0 {
		if data := strings.Join(lines, "\n"); data != "[DONE]" {
			if err := consume(data); err != nil {
				return err
			}
		}
	}
	return finish()
}
