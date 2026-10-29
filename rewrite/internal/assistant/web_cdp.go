package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

type cdpTarget struct {
	ID                   string `json:"id"`
	Type                 string `json:"type"`
	URL                  string `json:"url"`
	WebSocketDebuggerURL string `json:"webSocketDebuggerUrl"`
}

type cdpEnvelope struct {
	ID     int             `json:"id"`
	Result json.RawMessage `json:"result"`
	Error  *cdpError       `json:"error"`
	Method string          `json:"method"`
}

type cdpError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type cdpClient struct {
	conn    *websocket.Conn
	writeMu sync.Mutex
	mu      sync.Mutex
	next    int
	pending map[int]chan cdpEnvelope
	closed  chan struct{}
	once    sync.Once
}

func newCDPClient(ctx context.Context, wsURL string) (*cdpClient, error) {
	dialer := websocket.Dialer{HandshakeTimeout: 10 * time.Second}
	conn, _, err := dialer.DialContext(ctx, wsURL, nil)
	if err != nil {
		return nil, err
	}
	client := &cdpClient{
		conn:    conn,
		pending: map[int]chan cdpEnvelope{},
		closed:  make(chan struct{}),
	}
	go client.readLoop()
	return client, nil
}

func (c *cdpClient) Close() {
	c.once.Do(func() {
		close(c.closed)
		_ = c.conn.Close()
	})
}

func (c *cdpClient) fail() {
	c.once.Do(func() {
		close(c.closed)
		_ = c.conn.Close()
	})
}

// Closed reports whether the WebSocket reader has failed. A page-level target
// that was closed (tab closed, navigation to a destroyed target) leaves the
// bridge holding a dead connection; callers must drop and re-attach it.
func (c *cdpClient) Closed() bool {
	select {
	case <-c.closed:
		return true
	default:
		return false
	}
}

func (c *cdpClient) readLoop() {
	for {
		_, raw, err := c.conn.ReadMessage()
		if err != nil {
			c.fail()
			return
		}
		var msg cdpEnvelope
		if err := json.Unmarshal(raw, &msg); err != nil {
			continue
		}
		if msg.ID == 0 {
			continue
		}
		c.mu.Lock()
		ch := c.pending[msg.ID]
		delete(c.pending, msg.ID)
		c.mu.Unlock()
		if ch != nil {
			select {
			case ch <- msg:
			default:
			}
		}
	}
}

func (c *cdpClient) Call(ctx context.Context, method string, params any, out any) error {
	c.mu.Lock()
	c.next++
	id := c.next
	ch := make(chan cdpEnvelope, 1)
	c.pending[id] = ch
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
	}()
	payload := map[string]any{"id": id, "method": method}
	if params != nil {
		payload["params"] = params
	}
	c.writeMu.Lock()
	_ = c.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	err := c.conn.WriteJSON(payload)
	c.writeMu.Unlock()
	if err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-c.closed:
		return errors.New("浏览器调试连接已断开")
	case msg := <-ch:
		if msg.Error != nil {
			return fmt.Errorf("浏览器调试错误：%s", msg.Error.Message)
		}
		if out != nil && len(msg.Result) > 0 {
			if err := json.Unmarshal(msg.Result, out); err != nil {
				return err
			}
		}
		return nil
	}
}

type cdpEvalResponse struct {
	Result struct {
		Value       json.RawMessage `json:"value"`
		Type        string          `json:"type"`
		Description string          `json:"description"`
	} `json:"result"`
	ExceptionDetails *struct {
		Text      string `json:"text"`
		Exception *struct {
			Description string `json:"description"`
		} `json:"exception"`
	} `json:"exceptionDetails"`
}

func (c *cdpClient) Eval(ctx context.Context, expression string) (json.RawMessage, error) {
	params := map[string]any{
		"expression":    expression,
		"returnByValue": true,
		"awaitPromise":  true,
		"userGesture":   true,
	}
	var response cdpEvalResponse
	if err := c.Call(ctx, "Runtime.evaluate", params, &response); err != nil {
		return nil, err
	}
	if response.ExceptionDetails != nil {
		message := response.ExceptionDetails.Text
		if response.ExceptionDetails.Exception != nil && response.ExceptionDetails.Exception.Description != "" {
			message = response.ExceptionDetails.Exception.Description
		}
		if message == "" {
			message = "网页脚本执行失败"
		}
		return nil, errors.New(message)
	}
	if len(response.Result.Value) == 0 {
		return nil, errors.New("网页脚本没有返回结果")
	}
	return response.Result.Value, nil
}
