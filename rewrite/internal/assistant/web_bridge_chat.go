package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

func (b *webBridge) startNewChatLocked(ctx context.Context) error {
	raw, err := b.evalLocked(ctx, newChatScript)
	if err != nil {
		return err
	}
	var result struct {
		Clicked bool `json:"clicked"`
	}
	_ = json.Unmarshal(raw, &result)
	if result.Clicked {
		deadline := time.Now().Add(8 * time.Second)
		for time.Now().Before(deadline) {
			snap, snapErr := b.snapshotLocked(ctx)
			if snapErr == nil && snap.Count == 0 && snap.Users == 0 {
				if err := b.waitForInputLocked(ctx, 3*time.Second); err == nil {
					time.Sleep(300 * time.Millisecond)
					return nil
				}
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(250 * time.Millisecond):
			}
		}
	}
	// Navigating to the chat root is a reliable fallback when the sidebar
	// button is hidden or the page DOM changed.
	if err := b.navigateLocked(ctx, webChatURL); err != nil {
		return err
	}
	snap, err := b.snapshotLocked(ctx)
	if err != nil {
		return err
	}
	if snap.Count != 0 || snap.Users != 0 {
		return errors.New("DeepSeek 网页没有切换到空白对话（可能恢复了上次会话）；请手动点击“开启新对话”后重试")
	}
	return nil
}

// waitForThreadLocked waits until the bound conversation has rendered at
// least one message. A thread URL changes before its history is painted; a
// delta sent during that window can land in an empty page.
func (b *webBridge) waitForThreadLocked(ctx context.Context, threadURL string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		raw, err := b.evalLocked(ctx, chatSnapshotScript)
		if err == nil {
			var snap chatSnapshot
			if json.Unmarshal(raw, &snap) == nil && sameWebThread(snap.URL, threadURL) && (snap.Users > 0 || snap.Count > 0) {
				return nil
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
	return errors.New("网页对话没有加载出历史消息，请手动打开该对话后重试")
}

func (b *webBridge) waitForInputLocked(ctx context.Context, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		raw, err := b.evalLocked(ctx, chatStatusScript)
		if err == nil {
			var got chatBrowserStatus
			if json.Unmarshal(raw, &got) == nil && got.Input {
				return nil
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(350 * time.Millisecond):
		}
	}
	return errors.New("DeepSeek 网页尚未就绪，请确认已经登录并打开对话页面")
}

func (b *webBridge) sendPromptLocked(ctx context.Context, prompt string) (string, error) {
	raw, err := b.evalLocked(ctx, strings.Replace(sendPromptScript, "{{TEXT}}", jsString(prompt), 1))
	if err != nil {
		return "", err
	}
	var start chatSendStart
	if err := json.Unmarshal(raw, &start); err != nil {
		return "", fmt.Errorf("提交网页消息失败：%w", err)
	}
	if !start.OK {
		if start.Error == "" {
			start.Error = "网页输入框不可用"
		}
		return "", errors.New(start.Error)
	}
	if !start.Submitted {
		return "", errors.New("DeepSeek 网页没有接受这条消息，请刷新网页后重试")
	}
	status := b.statusLocked()
	status.Running = true
	status.Message = "网页版正在生成回复…"
	b.setStatusLocked(status)
	deadline := time.Now().Add(4 * time.Minute)
	firstText := time.Now().Add(90 * time.Second)
	last := ""
	stable := 0
	seen := false
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			b.tryStopLocked()
			return "", ctx.Err()
		case <-time.After(300 * time.Millisecond):
		}
		snap, err := b.snapshotLocked(ctx)
		if err != nil {
			return "", err
		}
		if snap.Users < start.UserCount {
			continue
		}
		if !seen {
			// A risk/verification banner can appear while the send button is
			// still present. Check only before any answer text is visible, so
			// an answer that happens to contain 验证码 is not misclassified.
			if risk := classifyWebRisk(snap.Body); risk.Kind != "" && strings.TrimSpace(snap.Text) == "" {
				b.setStatusLocked(WebStatus{
					Running:       true,
					Browser:       b.browser,
					URL:           snap.URL,
					PageState:     risk.Kind,
					Blocked:       true,
					BlockedReason: risk.Reason,
					RetryAfter:    risk.retryAfter(time.Now()),
					Message:       risk.Reason,
				})
				return "", errors.New(risk.Reason)
			}
			if snap.Count > start.BeforeCount || snap.Text != start.BeforeText {
				seen = true
			}
			if !seen {
				if time.Now().After(firstText) {
					b.tryStopLocked()
					return "", errors.New("DeepSeek 网页 90 秒内没有开始回复；请确认页面没有停在验证码、登录或限流页")
				}
				continue
			}
		}
		if strings.TrimSpace(snap.Text) == "" {
			if time.Now().After(firstText) {
				b.tryStopLocked()
				return "", errors.New("DeepSeek 网页 90 秒内没有返回文本；请确认页面没有停在验证码、登录或限流页")
			}
			continue
		}
		// The stop control is the most reliable "still generating" signal.
		// Do not count stability while it is visible; DeepSeek can pause for
		// several seconds while thinking or streaming a long code block.
		if snap.Stop {
			last = snap.Text
			stable = 0
			continue
		}
		if snap.Text == last {
			stable++
			if stable >= 5 {
				return snap.Text, nil
			}
		} else {
			last = snap.Text
			stable = 0
		}
	}
	b.tryStopLocked()
	return "", errors.New("等待 DeepSeek 网页回复超时（4 分钟）；请确认网页没有停在验证码或登录页")
}

func (b *webBridge) snapshotLocked(ctx context.Context) (chatSnapshot, error) {
	raw, err := b.evalLocked(ctx, chatSnapshotScript)
	if err != nil {
		return chatSnapshot{}, err
	}
	var snap chatSnapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		return chatSnapshot{}, fmt.Errorf("读取网页回复失败：%w", err)
	}
	return snap, nil
}
