package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	webDebugPort = 47833
	webChatURL   = "https://chat.deepseek.com/"
)

// The DevTools HTTP endpoints are local, but a half-dead browser can accept a
// connection and never answer. A timeout keeps a send from hanging forever
// before it ever reaches CDP.
var webHTTPClient = &http.Client{Timeout: 5 * time.Second}

// webBridge owns the dedicated browser profile and its DevTools connection.
// It does not read the account password; it only promotes DeepSeek's
// session-only login cookie to a persistent cookie inside that profile.
type webBridge struct {
	mu      sync.Mutex
	dir     string
	port    int
	browser string
	status  atomic.Value // WebStatus; readable while Send holds mu
	conn    *cdpClient
	watch   context.CancelFunc
	pacer   *webPacer
}

type chatBrowserStatus struct {
	URL           string `json:"url"`
	Title         string `json:"title"`
	Input         bool   `json:"input"`
	LoginRequired bool   `json:"login_required"`
	AssistantText string `json:"assistant_text"`
	Body          string `json:"body"`
}

type chatSendStart struct {
	OK          bool   `json:"ok"`
	Error       string `json:"error"`
	BeforeCount int    `json:"before_count"`
	BeforeText  string `json:"before_text"`
	BeforeUsers int    `json:"before_users"`
	UserCount   int    `json:"user_count"`
	Submitted   bool   `json:"submitted"`
	ValueLength int    `json:"value_length"`
}

type chatSnapshot struct {
	Count int    `json:"count"`
	Users int    `json:"users"`
	Text  string `json:"text"`
	Stop  bool   `json:"stop"`
	URL   string `json:"url"`
	Title string `json:"title"`
	Body  string `json:"body"`
}

func newWebBridge(baseDir string) *webBridge {
	b := &webBridge{
		dir:   filepath.Join(baseDir, "web-profile"),
		port:  webDebugPort,
		pacer: newWebPacer(webPacingFromConfig(DefaultConfig())),
	}
	b.status.Store(WebStatus{Message: "网页版浏览器未启动"})
	return b
}

// Status is intentionally lock-free. Send holds b.mu for the whole model
// response (up to four minutes); if the UI's state polling waited on that
// mutex, the entire assistant panel would appear frozen while working.
func (b *webBridge) Status() WebStatus {
	if status, ok := b.status.Load().(WebStatus); ok {
		return status
	}
	return WebStatus{Message: "网页版浏览器未启动"}
}

func (b *webBridge) statusLocked() WebStatus {
	return b.Status()
}

func (b *webBridge) Close() {
	b.mu.Lock()
	if b.watch != nil {
		b.watch()
		b.watch = nil
	}
	if b.conn != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		b.persistSessionLocked(ctx)
		cancel()
		b.conn.Close()
		b.conn = nil
	}
	b.mu.Unlock()
}

func (b *webBridge) Open(ctx context.Context) (WebStatus, error) {
	if !b.mu.TryLock() {
		status := b.Status()
		status.Message = "网页版正在生成回复，请稍后再试"
		return status, nil
	}
	defer b.mu.Unlock()
	if err := b.ensureBrowserLocked(ctx); err != nil {
		b.setStatusLocked(WebStatus{Message: err.Error(), Browser: b.browser})
		return b.statusLocked(), err
	}
	if err := b.ensurePageLocked(ctx); err != nil {
		b.setStatusLocked(WebStatus{Running: true, Message: err.Error(), Browser: b.browser})
		return b.statusLocked(), err
	}
	status, err := b.refreshLocked(ctx)
	if err != nil {
		b.setStatusLocked(WebStatus{Running: true, Message: err.Error(), Browser: b.browser})
		return b.statusLocked(), err
	}
	if status.Ready {
		b.persistSessionLocked(ctx)
	} else if status.LoginRequired {
		b.startWatchLocked()
	}
	return status, nil
}

// startWatchLocked notices a completed manual login in the background. This
// makes the session cookie persistent immediately, even if the user closes the
// browser before clicking "check status" or sending a message.
func (b *webBridge) startWatchLocked() {
	if b.watch != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	b.watch = cancel
	go func() {
		defer func() {
			b.mu.Lock()
			if b.watch != nil {
				b.watch()
				b.watch = nil
			}
			b.mu.Unlock()
			cancel()
		}()
		ticker := time.NewTicker(3 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
			b.mu.Lock()
			if b.conn == nil {
				b.mu.Unlock()
				return
			}
			status, err := b.refreshLocked(ctx)
			if err == nil && status.Ready {
				b.persistSessionLocked(ctx)
				b.mu.Unlock()
				return
			}
			b.mu.Unlock()
		}
	}()
}

// Refresh updates the cached status only when the bridge is already attached.
// It never starts a browser, so the UI can poll it cheaply.
func (b *webBridge) Refresh(ctx context.Context) (WebStatus, error) {
	// Never queue behind a send that can run for minutes. The atomic status
	// already carries the useful progress message for the UI.
	if !b.mu.TryLock() {
		status := b.Status()
		if status.Message == "" {
			status.Message = "网页版正在生成回复…"
		}
		return status, nil
	}
	defer b.mu.Unlock()
	if b.conn == nil {
		if !b.cdpAlive(ctx) {
			return b.statusLocked(), nil
		}
		if err := b.attachLocked(ctx); err != nil {
			return b.setStatusErrorLocked(err), err
		}
	}
	status, err := b.refreshLocked(ctx)
	if err != nil {
		return b.setStatusErrorLocked(err), err
	}
	if status.Ready {
		b.persistSessionLocked(ctx)
	} else if status.LoginRequired {
		b.startWatchLocked()
	}
	return status, nil
}

func (b *webBridge) InterruptDelay() {
	if b.pacer != nil {
		b.pacer.Interrupt()
	}
}

// Configure applies the user's pacing settings. It is called on startup and
// after saving assistant settings (saving is already blocked while a run is
// active, so there is no concurrent send).
func (b *webBridge) Configure(cfg Config) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.pacer != nil {
		b.pacer.Configure(webPacingFromConfig(cfg))
	}
}

// waitForPacingLocked is the single gate before every page send. It shows a
// countdown in the cached status and can be interrupted from the UI.
func (b *webBridge) waitForPacingLocked(ctx context.Context, priority int) error {
	if b.pacer == nil {
		return nil
	}
	wait, err := b.pacer.Delay(priority)
	if err != nil {
		status := b.statusLocked()
		status.Running = true
		status.Ready = false
		status.Blocked = true
		status.BlockedReason = err.Error()
		status.Message = err.Error()
		if quota, ok := err.(*webQuotaError); ok {
			status.RetryAfter = quota.RetryAfter.Unix()
		}
		b.setStatusLocked(status)
		return err
	}
	if wait > 0 {
		status := b.statusLocked()
		status.Running = true
		status.Message = fmt.Sprintf("将在 %d 秒后发送…", int(wait.Seconds())+1)
		status.NextSendAt = time.Now().Add(wait).Unix()
		b.setStatusLocked(status)
		select {
		case <-b.pacer.InterruptCh():
		default:
		}
		timer := time.NewTimer(wait)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-b.pacer.InterruptCh():
		case <-timer.C:
		}
	}
	b.pacer.Consume()
	status := b.statusLocked()
	status.NextSendAt = 0
	status.Message = "正在把消息提交给 DeepSeek…"
	status.SendCountHour, status.SendCountDay, _ = b.pacer.Counts()
	status.LastSendAt = time.Now().Unix()
	b.setStatusLocked(status)
	return nil
}

// uploadFilesLocked attaches local artifact files to the DeepSeek composer.
// It must run after any navigation/new-chat and before the text is submitted,
// otherwise the attachment belongs to the wrong page. Failure is non-fatal:
// the prompt already contains a head/tail fallback.
func (b *webBridge) uploadFilesLocked(ctx context.Context, paths []string) (bool, error) {
	if len(paths) == 0 {
		return false, nil
	}
	if b.conn == nil {
		return false, errors.New("浏览器尚未连接")
	}
	absolute := make([]string, 0, len(paths))
	for _, path := range paths {
		abs, err := filepath.Abs(path)
		if err != nil {
			return false, fmt.Errorf("附件路径无效：%w", err)
		}
		info, err := os.Stat(abs)
		if err != nil {
			return false, fmt.Errorf("附件不存在：%w", err)
		}
		if info.IsDir() {
			return false, errors.New("附件不能是目录")
		}
		if info.Size() > 8<<20 {
			return false, errors.New("附件超过 8 MB")
		}
		absolute = append(absolute, abs)
	}
	_ = b.conn.Call(ctx, "DOM.enable", nil, nil)
	expression := "(function(){var inputs=Array.from(document.querySelectorAll('input[type=file]'));if(!inputs.length)return null;var ta=document.querySelector('textarea')||document.querySelector('[contenteditable=true]');if(ta){var box=ta;for(var i=0;i<6&&box;i++){var near=Array.from(box.querySelectorAll('input[type=file]'));if(near.length)return near[near.length-1];box=box.parentElement;}}return inputs[inputs.length-1];})()"
	var evaluated struct {
		Result struct {
			ObjectID string `json:"objectId"`
			Subtype  string `json:"subtype"`
		} `json:"result"`
		ExceptionDetails *struct {
			Text string `json:"text"`
		} `json:"exceptionDetails"`
	}
	params := map[string]any{"expression": expression, "returnByValue": false}
	if err := b.conn.Call(ctx, "Runtime.evaluate", params, &evaluated); err != nil {
		return false, fmt.Errorf("查找网页上传入口失败：%w", err)
	}
	if evaluated.ExceptionDetails != nil {
		return false, errors.New("网页上传入口脚本执行失败")
	}
	if evaluated.Result.ObjectID == "" {
		return false, errors.New("网页没有文件上传入口")
	}
	if err := b.conn.Call(ctx, "DOM.setFileInputFiles", map[string]any{"files": absolute, "objectId": evaluated.Result.ObjectID}, nil); err != nil {
		return false, fmt.Errorf("上传附件失败：%w", err)
	}
	select {
	case <-ctx.Done():
		return false, ctx.Err()
	case <-time.After(3 * time.Second):
	}
	return true, nil
}

func (b *webBridge) Send(ctx context.Context, req webSendRequest) (webSendResult, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.ensureBrowserLocked(ctx); err != nil {
		b.setStatusLocked(WebStatus{Message: err.Error(), Browser: b.browser})
		return webSendResult{}, err
	}
	if err := b.ensurePageLocked(ctx); err != nil {
		b.setStatusLocked(WebStatus{Running: true, Message: err.Error(), Browser: b.browser})
		return webSendResult{}, err
	}
	status, err := b.refreshLocked(ctx)
	if err != nil {
		return webSendResult{}, err
	}
	if !status.Ready {
		return webSendResult{}, errors.New(status.Message)
	}
	b.persistSessionLocked(ctx)

	if req.NewChat {
		b.setStatusLocked(WebStatus{Running: true, Ready: true, Browser: b.browser, URL: status.URL, Message: "正在新建网页对话…"})
		if err := b.startNewChatLocked(ctx); err != nil {
			b.setStatusErrorLocked(err)
			return webSendResult{}, err
		}
		status, err = b.refreshLocked(ctx)
		if err != nil {
			return webSendResult{}, err
		}
		if !status.Ready {
			return webSendResult{}, errors.New(status.Message)
		}
	} else if strings.TrimSpace(req.ThreadURL) != "" && !sameWebThread(status.URL, req.ThreadURL) {
		// The page may have been reloaded, closed, or switched to another
		// conversation. Navigate back to the bound thread before appending a
		// delta; never send a delta into a blank or wrong conversation.
		b.setStatusLocked(WebStatus{Running: true, Ready: true, Browser: b.browser, URL: status.URL, Message: "正在恢复网页对话…"})
		if err := b.navigateLocked(ctx, req.ThreadURL); err != nil {
			b.setStatusErrorLocked(err)
			return webSendResult{}, err
		}
		status, err = b.refreshLocked(ctx)
		if err != nil {
			return webSendResult{}, err
		}
		if !status.Ready {
			return webSendResult{}, errors.New(status.Message)
		}
		if !sameWebThread(status.URL, req.ThreadURL) {
			err := fmt.Errorf("网页对话恢复到了错误页面：%s", status.URL)
			b.setStatusErrorLocked(err)
			return webSendResult{}, err
		}
		if err := b.waitForThreadLocked(ctx, req.ThreadURL, 15*time.Second); err != nil {
			b.setStatusErrorLocked(err)
			return webSendResult{}, err
		}
	}

	if err := b.waitForPacingLocked(ctx, req.Priority); err != nil {
		b.setStatusErrorLocked(err)
		return webSendResult{}, err
	}
	uploaded, uploadErr := b.uploadFilesLocked(ctx, req.Files)
	if uploadErr != nil && ctx.Err() != nil {
		b.setStatusErrorLocked(ctx.Err())
		return webSendResult{}, ctx.Err()
	}
	reply, err := b.sendPromptLocked(ctx, req.Prompt)
	if err != nil {
		// A user stop is not a transport failure; do not add a cooldown to
		// the next message the user sends after stopping.
		if b.pacer != nil && ctx.Err() == nil {
			b.pacer.Fail()
		}
		b.setStatusErrorLocked(err)
		return webSendResult{}, err
	}
	if b.pacer != nil {
		b.pacer.Done(req.Priority)
	}
	page := webPageSnapshot{URL: status.URL, ThreadID: parseWebThreadID(status.URL), Ready: true}
	if snap, snapErr := b.snapshotLocked(ctx); snapErr == nil {
		page.URL = snap.URL
		page.ThreadID = parseWebThreadID(snap.URL)
		page.Title = snap.Title
		page.UserCount = snap.Users
		page.AssistantCount = snap.Count
		page.LastText = snap.Text
		page.Stop = snap.Stop
	}
	final := b.statusLocked()
	final.Running = true
	final.Ready = true
	final.Browser = b.browser
	if page.URL != "" {
		final.URL = page.URL
	}
	if page.ThreadID != "" {
		final.ThreadID = page.ThreadID
	}
	if page.Title != "" {
		final.ThreadTitle = page.Title
	}
	final.PageState = webPageReady
	final.Blocked = false
	final.BlockedReason = ""
	final.RetryAfter = 0
	final.NextSendAt = 0
	final.Message = "网页版已就绪"
	uploadWarning := ""
	if uploadErr != nil {
		uploadWarning = uploadErr.Error()
		final.Message = "网页版已就绪（附件上传失败，已使用头尾内容）"
	}
	b.setStatusLocked(final)
	return webSendResult{Text: reply, Page: page, Uploaded: uploaded, UploadError: uploadWarning}, nil
}

// sameWebThread compares two DeepSeek page URLs. The conversation id is the
// stable part; the full URL is only a fallback for pages we cannot parse.
func sameWebThread(current, want string) bool {
	if strings.TrimSpace(want) == "" {
		return true
	}
	currentID := parseWebThreadID(current)
	wantID := parseWebThreadID(want)
	if currentID != "" && wantID != "" {
		return currentID == wantID
	}
	return strings.TrimRight(strings.TrimSpace(current), "/") == strings.TrimRight(strings.TrimSpace(want), "/")
}

type cdpCookie struct {
	Name     string  `json:"name"`
	Value    string  `json:"value"`
	Domain   string  `json:"domain"`
	Path     string  `json:"path"`
	Expires  float64 `json:"expires"`
	HTTPOnly bool    `json:"httpOnly"`
	Secure   bool    `json:"secure"`
	Session  bool    `json:"session"`
	SameSite string  `json:"sameSite"`
}

// persistSessionLocked promotes DeepSeek's session-only login cookie to a
// persistent browser cookie. The value never leaves the dedicated browser
// profile and is written by Chromium itself, using its normal cookie
// encryption. This is what lets a user keep the web login across browser
// restarts instead of signing in for every run.
func (b *webBridge) persistSessionLocked(ctx context.Context) {
	if b.conn == nil {
		return
	}
	var listed struct {
		Cookies []cdpCookie `json:"cookies"`
	}
	params := map[string]any{"urls": []string{webChatURL}}
	if err := b.conn.Call(ctx, "Network.getCookies", params, &listed); err != nil {
		return
	}
	expires := float64(time.Now().Add(30 * 24 * time.Hour).Unix())
	for _, cookie := range listed.Cookies {
		if cookie.Name != "ds_session_id" || cookie.Value == "" {
			continue
		}
		if cookie.Expires > 0 && !cookie.Session {
			continue
		}
		payload := map[string]any{
			"url":      webChatURL,
			"name":     cookie.Name,
			"value":    cookie.Value,
			"secure":   cookie.Secure,
			"httpOnly": cookie.HTTPOnly,
			"expires":  expires,
		}
		if cookie.SameSite != "" {
			payload["sameSite"] = cookie.SameSite
		}
		_ = b.conn.Call(ctx, "Network.setCookie", payload, nil)
	}
}

func (b *webBridge) setStatusLocked(status WebStatus) {
	if status.Browser == "" {
		status.Browser = b.browser
	}
	b.status.Store(status)
}

func (b *webBridge) setStatusErrorLocked(err error) WebStatus {
	status := b.statusLocked()
	status.Message = err.Error()
	b.status.Store(status)
	return status
}

func (b *webBridge) ensureBrowserLocked(ctx context.Context) error {
	if b.conn != nil {
		if b.conn.Closed() {
			b.conn = nil
		} else {
			return nil
		}
	}
	if !b.cdpAlive(ctx) {
		browser, err := findChatBrowser()
		if err != nil {
			return err
		}
		b.browser = browserName(browser)
		if b.portBusy() {
			return fmt.Errorf("网页版调试端口 %d 已被占用，请关闭占用该端口的程序后重试", b.port)
		}
		if err := os.MkdirAll(b.dir, 0o700); err != nil {
			return fmt.Errorf("创建网页版浏览器配置失败：%w", err)
		}
		b.setStatusLocked(WebStatus{Running: true, Browser: b.browser, Message: "正在启动浏览器…"})
		if err := startChatBrowser(browser, b.dir, b.port); err != nil {
			return err
		}
		if err := b.waitForCDP(ctx); err != nil {
			return err
		}
	}
	if err := b.attachLocked(ctx); err != nil {
		return err
	}
	if b.browser == "" {
		b.browser = b.browserFromCDP(ctx)
	}
	b.setStatusLocked(WebStatus{Running: true, Browser: b.browser, Message: "正在连接 DeepSeek 网页…"})
	return nil
}

func (b *webBridge) browserFromCDP(ctx context.Context) string {
	var version struct {
		Browser string `json:"Browser"`
	}
	if err := b.readJSON(fmt.Sprintf("http://127.0.0.1:%d/json/version", b.port), &version); err != nil {
		return ""
	}
	lower := strings.ToLower(version.Browser)
	switch {
	case strings.HasPrefix(lower, "edg"):
		return "Microsoft Edge"
	case strings.HasPrefix(lower, "chrome"):
		return "Google Chrome"
	default:
		return ""
	}
}

func (b *webBridge) cdpAlive(ctx context.Context) bool {
	reqCtx, cancel := context.WithTimeout(ctx, 1200*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/json/version", b.port), nil)
	if err != nil {
		return false
	}
	resp, err := webHTTPClient.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64*1024))
	return resp.StatusCode == http.StatusOK
}

func (b *webBridge) portBusy() bool {
	conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", b.port), 400*time.Millisecond)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

func (b *webBridge) waitForCDP(ctx context.Context) error {
	deadline := time.Now().Add(45 * time.Second)
	for time.Now().Before(deadline) {
		if b.cdpAlive(ctx) {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(300 * time.Millisecond):
		}
	}
	return errors.New("浏览器已启动，但调试端口没有响应；请关闭助手专用的浏览器窗口后重试")
}

func (b *webBridge) attachLocked(ctx context.Context) error {
	target, err := b.chatTarget()
	if err != nil {
		return err
	}
	if target.WebSocketDebuggerURL == "" {
		return errors.New("浏览器页面没有可用的调试连接")
	}
	client, err := newCDPClient(ctx, target.WebSocketDebuggerURL)
	if err != nil {
		return fmt.Errorf("连接浏览器失败：%w", err)
	}
	b.conn = client
	if err := client.Call(ctx, "Page.enable", nil, nil); err != nil {
		b.conn = nil
		client.Close()
		return fmt.Errorf("启用浏览器页面失败：%w", err)
	}
	if err := client.Call(ctx, "Runtime.enable", nil, nil); err != nil {
		b.conn = nil
		client.Close()
		return fmt.Errorf("启用浏览器脚本失败：%w", err)
	}
	// Chromium pauses or heavily throttles a page when its window is hidden
	// behind the app. Bring the chat page forward and emulate focus so the
	// streamed answer is rendered while we poll it.
	_ = client.Call(ctx, "Page.bringToFront", nil, nil)
	_ = client.Call(ctx, "Emulation.setFocusEmulationEnabled", map[string]any{"enabled": true}, nil)
	// Network is needed to make DeepSeek's session cookie persistent. The
	// cookie is otherwise session-only and disappears when the browser exits.
	_ = client.Call(ctx, "Network.enable", nil, nil)
	if !strings.Contains(target.URL, "chat.deepseek.com") {
		if err := b.navigateLocked(ctx, webChatURL); err != nil {
			return err
		}
	}
	return nil
}

func (b *webBridge) chatTarget() (cdpTarget, error) {
	var targets []cdpTarget
	if err := b.readJSON(fmt.Sprintf("http://127.0.0.1:%d/json/list", b.port), &targets); err != nil {
		return cdpTarget{}, err
	}
	for _, target := range targets {
		if target.Type == "page" && strings.Contains(target.URL, "chat.deepseek.com") && target.WebSocketDebuggerURL != "" {
			return target, nil
		}
	}
	// The profile is dedicated to this app, but a non-DeepSeek page is still
	// not a conversation target. Open a real chat page instead of silently
	// attaching the delta to an unrelated tab.
	req, err := http.NewRequest(http.MethodPut, fmt.Sprintf("http://127.0.0.1:%d/json/new?%s", b.port, url.QueryEscape(webChatURL)), nil)
	if err != nil {
		return cdpTarget{}, err
	}
	resp, err := webHTTPClient.Do(req)
	if err != nil {
		return cdpTarget{}, fmt.Errorf("打开浏览器页面失败：%w", err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64*1024))
	for i := 0; i < 25; i++ {
		time.Sleep(200 * time.Millisecond)
		if err := b.readJSON(fmt.Sprintf("http://127.0.0.1:%d/json/list", b.port), &targets); err != nil {
			continue
		}
		for _, target := range targets {
			if target.Type == "page" && target.WebSocketDebuggerURL != "" && strings.Contains(target.URL, "chat.deepseek.com") {
				return target, nil
			}
		}
	}
	return cdpTarget{}, errors.New("无法打开 DeepSeek 网页标签页")
}

func (b *webBridge) readJSON(endpoint string, out any) error {
	req, err := http.NewRequest(http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	resp, err := webHTTPClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("浏览器调试接口返回 %d", resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 4*1024*1024)).Decode(out)
}

func (b *webBridge) ensurePageLocked(ctx context.Context) error {
	if b.conn != nil && b.conn.Closed() {
		b.conn = nil
	}
	if b.conn == nil {
		if !b.cdpAlive(ctx) {
			if err := b.ensureBrowserLocked(ctx); err != nil {
				return err
			}
		} else if err := b.attachLocked(ctx); err != nil {
			return err
		}
	}
	_, err := b.refreshLocked(ctx)
	return err
}

func (b *webBridge) refreshLocked(ctx context.Context) (WebStatus, error) {
	raw, err := b.evalLocked(ctx, chatStatusScript)
	if err != nil {
		return b.statusLocked(), err
	}
	var got chatBrowserStatus
	if err := json.Unmarshal(raw, &got); err != nil {
		return b.statusLocked(), fmt.Errorf("读取网页状态失败：%w", err)
	}
	state, message := classifyWebPage(got.Input, got.Body)
	previous := b.statusLocked()
	status := WebStatus{
		Running:       true,
		Browser:       b.browser,
		URL:           got.URL,
		ThreadID:      parseWebThreadID(got.URL),
		ThreadTitle:   got.Title,
		PageState:     state,
		Message:       message,
		LastSendAt:    previous.LastSendAt,
		NextSendAt:    previous.NextSendAt,
		SendCountHour: previous.SendCountHour,
		SendCountDay:  previous.SendCountDay,
	}
	if state == webPageReady {
		status.Ready = true
	} else if state == webPageLogin {
		status.LoginRequired = true
	} else {
		risk := webRisk{Kind: state, Reason: message}
		status.Blocked = true
		status.BlockedReason = message
		status.RetryAfter = risk.retryAfter(time.Now())
	}
	b.status.Store(status)
	return status, nil
}

func (b *webBridge) evalLocked(ctx context.Context, expression string) (json.RawMessage, error) {
	if b.conn == nil {
		return nil, errors.New("浏览器尚未连接")
	}
	raw, err := b.conn.Eval(ctx, expression)
	if err != nil && b.conn != nil && b.conn.Closed() {
		b.conn = nil
	}
	return raw, err
}

func (b *webBridge) navigateLocked(ctx context.Context, targetURL string) error {
	if b.conn == nil {
		return errors.New("浏览器尚未连接")
	}
	params := map[string]any{"url": targetURL}
	if err := b.conn.Call(ctx, "Page.navigate", params, nil); err != nil {
		return fmt.Errorf("打开网页失败：%w", err)
	}
	return b.waitForInputLocked(ctx, 20*time.Second)
}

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

func (b *webBridge) tryStopLocked() {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_, _ = b.evalLocked(ctx, stopGenerationScript)
}

func jsString(value string) string {
	raw, _ := json.Marshal(value)
	return string(raw)
}
