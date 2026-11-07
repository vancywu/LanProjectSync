package app

import (
	"context"
	"crypto/hmac"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"lanprojectsync/internal/engine"
	"lanprojectsync/internal/terminal"
)

type Control struct {
	app    *App
	server *http.Server
	token  string
	origin string
	URL    string
}

func NewControl(app *App) (*Control, error) {
	listener, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		return nil, e
	}
	c := &Control{app: app, token: engine.ID() + engine.ID(), origin: "http://" + listener.Addr().String()}
	c.URL = c.origin + "/#" + c.token
	fileServer := http.FileServer(http.FS(app.frontendAssets))
	c.server = &http.Server{ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c.handle(fileServer, w, r)
	})}
	go c.server.Serve(listener)
	return c, nil
}
func (c *Control) Close() {
	ctx, cn := context.WithTimeout(context.Background(), time.Second)
	defer cn()
	c.server.Shutdown(ctx)
}

func controlWritePath(path string) bool {
	switch path {
	case "/api/action", "/api/terminal",
		"/api/preview-release",
		"/api/fs/local-op", "/api/fs/remote-op",
		"/api/fs/local-copy", "/api/fs/local-move",
		"/api/fs/remote-copy", "/api/fs/remote-move",
		"/api/fs/write-local-text", "/api/fs/write-remote-text",
		"/api/assistant/action":
		return true
	}
	return false
}

func controlDecode(w http.ResponseWriter, r *http.Request, dst any) bool {
	if mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mediaType != "application/json" {
		http.Error(w, "请求格式无效", http.StatusUnsupportedMediaType)
		return false
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024*1024))
	if err := decoder.Decode(dst); err != nil {
		http.Error(w, "请求格式无效", 400)
		return false
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		http.Error(w, "请求格式无效", 400)
		return false
	}
	return true
}

func controlResult(w http.ResponseWriter, err error) {
	if err != nil {
		w.WriteHeader(400)
		json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
		return
	}
	json.NewEncoder(w).Encode(map[string]bool{"ok": true})
}

func controlResultValue(w http.ResponseWriter, value any, err error) {
	if err != nil {
		w.WriteHeader(400)
		json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
		return
	}
	json.NewEncoder(w).Encode(value)
}

// securityHeaders 关闭缓存并限定脚本来源。
func (c *Control) securityHeaders(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; connect-src 'self'; frame-ancestors 'none'")
}

// handle 先做主机/令牌/来源/方法校验，再分派给 API 或内置前端资源。
//
// 拆分之前这四段校验夹在构造函数的中间，改路由时很容易漏看；
// 现在安全判断集中在一个函数里，路由单独一个函数。
const controlCookie = "lps-control"

func (c *Control) handle(fileServer http.Handler, w http.ResponseWriter, r *http.Request) {
	c.securityHeaders(w)
	if r.Host != strings.TrimPrefix(c.origin, "http://") {
		http.Error(w, "访问被拒绝", 403)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/") {
		token := r.Header.Get("X-LPS-Token")
		if r.URL.Path == "/api/events" {
			// EventSource 不能带自定义头，所以这条路径用 HttpOnly cookie 认证：
			// 把令牌放进 URL 会进浏览器历史、代理日志和 Referer。
			if cookie, cookieErr := r.Cookie(controlCookie); cookieErr == nil {
				token = cookie.Value
			} else {
				token = ""
			}
		}
		origin := r.Header.Get("Origin")
		if !hmac.Equal([]byte(token), []byte(c.token)) || (origin != "" && origin != c.origin) || (controlWritePath(r.URL.Path) && origin != c.origin) {
			http.Error(w, "请从软件重新打开网页版", 403)
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		expectedMethod := http.MethodGet
		if controlWritePath(r.URL.Path) {
			expectedMethod = http.MethodPost
		}
		if r.Method != expectedMethod {
			w.Header().Set("Allow", expectedMethod)
			http.Error(w, "请求方法无效", http.StatusMethodNotAllowed)
			return
		}
		c.serveAPI(w, r)
	} else {
		// 静态页面不种令牌 Cookie。只有已经用 X-LPS-Token 证明过身份的
		// /api/session 才能种，否则本机任意进程 GET / 就能拿到控制令牌。
		fileServer.ServeHTTP(w, r)
	}
}

// serveAPI 分发 /api/* 请求。写接口的方法已经在 handle 里校验过。
// serveAPI 只做查表分发：每条路由一个方法，新增接口时改这里和下面的表。
func (c *Control) serveAPI(w http.ResponseWriter, r *http.Request) {
	if handler, ok := controlRoutes[r.URL.Path]; ok {
		handler(c, w, r)
		return
	}
	http.NotFound(w, r)
}

// /api/session 为 EventSource 种一个 HttpOnly cookie。调用方必须已经通过
// handle 的 X-LPS-Token 校验；静态页面不再无条件发放这个 cookie。
func (c *Control) apiSession(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     controlCookie,
		Value:    c.token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
	})
	w.WriteHeader(http.StatusNoContent)
}

// /api/state
func (c *Control) apiState(w http.ResponseWriter, r *http.Request) {
	json.NewEncoder(w).Encode(c.app.State())
}

// /api/logs
func (c *Control) apiLogs(w http.ResponseWriter, r *http.Request) {
	json.NewEncoder(w).Encode(c.app.Logs())
}

// /api/files
func (c *Control) apiFiles(w http.ResponseWriter, r *http.Request) {
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	json.NewEncoder(w).Encode(c.app.Files(r.URL.Query().Get("id"), page))
}

// /api/preview-files
func (c *Control) apiPreviewFiles(w http.ResponseWriter, r *http.Request) {
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	json.NewEncoder(w).Encode(c.app.PreviewFiles(
		r.URL.Query().Get("id"),
		page,
		r.URL.Query().Get("search"),
		r.URL.Query().Get("status"),
		r.URL.Query().Get("kind"),
		r.URL.Query().Get("dir"),
	))
}

func (c *Control) apiPreviewChildren(w http.ResponseWriter, r *http.Request) {
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	json.NewEncoder(w).Encode(c.app.PreviewChildren(
		r.URL.Query().Get("id"),
		r.URL.Query().Get("parent"),
		page,
	))
}

func (c *Control) apiPreviewRelease(w http.ResponseWriter, r *http.Request) {
	c.app.ReleasePreview(r.URL.Query().Get("id"))
	w.WriteHeader(http.StatusNoContent)
}

func (c *Control) apiResultChildren(w http.ResponseWriter, r *http.Request) {
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	json.NewEncoder(w).Encode(c.app.ResultChildren(r.URL.Query().Get("id"), r.URL.Query().Get("parent"), page))
}

func (c *Control) apiResultFiles(w http.ResponseWriter, r *http.Request) {
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	json.NewEncoder(w).Encode(c.app.ResultFiles(r.URL.Query().Get("id"), page, r.URL.Query().Get("search"), r.URL.Query().Get("status"), r.URL.Query().Get("kind")))
}

// /api/fs/roots
func (c *Control) apiFSRoots(w http.ResponseWriter, r *http.Request) {
	json.NewEncoder(w).Encode(c.app.FileRoots())
}

// /api/fs/local
func (c *Control) apiFSLocal(w http.ResponseWriter, r *http.Request) {
	listing, err := c.app.LocalFiles(r.URL.Query().Get("path"))
	if err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	json.NewEncoder(w).Encode(listing)
}

// /api/fs/remote
func (c *Control) apiFSRemote(w http.ResponseWriter, r *http.Request) {
	listing, err := c.app.RemoteFiles(r.URL.Query().Get("project"), r.URL.Query().Get("path"))
	if err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	json.NewEncoder(w).Encode(listing)
}

// /api/fs/local-op
func (c *Control) apiFSLocalOp(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Action string `json:"action"`
		Path   string `json:"path"`
		Name   string `json:"name"`
	}
	if !controlDecode(w, r, &req) {
		return
	}
	var err error
	switch req.Action {
	case "mkdir":
		_, err = c.app.LocalMkdir(req.Path, req.Name)
	case "rename":
		_, err = c.app.LocalRename(req.Path, req.Name)
	case "delete":
		err = c.app.LocalDelete(req.Path)
	default:
		err = fmt.Errorf("不支持的操作")
	}
	controlResult(w, err)
}

// /api/fs/remote-op
func (c *Control) apiFSRemoteOp(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Project string `json:"project"`
		Op      string `json:"op"`
		Path    string `json:"path"`
		Name    string `json:"name"`
		Target  string `json:"target"`
	}
	if !controlDecode(w, r, &req) {
		return
	}
	var err error
	switch req.Op {
	case "mkdir", "rename", "delete":
		err = c.app.RemoteFileOp(req.Project, req.Op, req.Path, req.Name)
	case "copy":
		err = c.app.RemoteCopy(req.Project, req.Path, req.Target)
	case "move":
		err = c.app.RemoteMove(req.Project, req.Path, req.Target)
	default:
		err = fmt.Errorf("不支持的操作")
	}
	controlResult(w, err)
}

// /api/fs/local-copy / /api/fs/local-move
func (c *Control) apiFSLocalCopyOrMove(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Src string `json:"src"`
		Dst string `json:"dst"`
	}
	if !controlDecode(w, r, &req) {
		return
	}
	var err error
	if r.URL.Path == "/api/fs/local-copy" {
		err = c.app.LocalCopy(req.Src, req.Dst)
	} else {
		err = c.app.LocalMove(req.Src, req.Dst)
	}
	controlResult(w, err)
}

// /api/fs/remote-copy / /api/fs/remote-move
func (c *Control) apiFSRemoteCopyOrMove(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Project string `json:"project"`
		Src     string `json:"src"`
		Dst     string `json:"dst"`
	}
	if !controlDecode(w, r, &req) {
		return
	}
	var err error
	if r.URL.Path == "/api/fs/remote-copy" {
		err = c.app.RemoteCopy(req.Project, req.Src, req.Dst)
	} else {
		err = c.app.RemoteMove(req.Project, req.Src, req.Dst)
	}
	controlResult(w, err)
}

// /api/fs/read-local-text
func (c *Control) apiFSReadLocalText(w http.ResponseWriter, r *http.Request) {
	file, err := c.app.ReadLocalText(r.URL.Query().Get("path"))
	controlResultValue(w, file, err)
}

// /api/fs/read-remote-text
func (c *Control) apiFSReadRemoteText(w http.ResponseWriter, r *http.Request) {
	file, err := c.app.ReadRemoteText(r.URL.Query().Get("project"), r.URL.Query().Get("path"))
	controlResultValue(w, file, err)
}

// /api/fs/write-local-text
func (c *Control) apiFSWriteLocalText(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Path    string `json:"path"`
		Content string `json:"content"`
		Hash    string `json:"hash"`
	}
	if !controlDecode(w, r, &req) {
		return
	}
	controlResult(w, c.app.WriteLocalText(req.Path, req.Content, req.Hash))
}

// /api/fs/write-remote-text
func (c *Control) apiFSWriteRemoteText(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Project string `json:"project"`
		Path    string `json:"path"`
		Content string `json:"content"`
		Hash    string `json:"hash"`
	}
	if !controlDecode(w, r, &req) {
		return
	}
	controlResult(w, c.app.WriteRemoteText(req.Project, req.Path, req.Content, req.Hash))
}

// /api/action
func (c *Control) apiAction(w http.ResponseWriter, r *http.Request) {
	if mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mediaType != "application/json" {
		http.Error(w, "请求格式无效", http.StatusUnsupportedMediaType)
		return
	}
	var cmd Command
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2*1024*1024))
	if decoder.Decode(&cmd) != nil {
		http.Error(w, "请求格式无效", 400)
		return
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		http.Error(w, "请求格式无效", 400)
		return
	}
	if e := c.app.Action(cmd); e != nil {
		w.WriteHeader(400)
		json.NewEncoder(w).Encode(map[string]string{"error": e.Error()})
	} else {
		json.NewEncoder(w).Encode(map[string]bool{"ok": true})
	}
}

// /api/terminal
func (c *Control) apiTerminal(w http.ResponseWriter, r *http.Request) {
	if mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mediaType != "application/json" {
		http.Error(w, "请求格式无效", http.StatusUnsupportedMediaType)
		return
	}
	var cmd terminal.Command
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32*1024))
	if decoder.Decode(&cmd) != nil {
		http.Error(w, "请求格式无效", 400)
		return
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		http.Error(w, "请求格式无效", 400)
		return
	}
	result, err := c.app.Terminal(r.URL.Query().Get("host"), cmd)
	if err != nil {
		w.WriteHeader(400)
		json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
	} else {
		json.NewEncoder(w).Encode(result)
	}
}

// /api/metrics
func (c *Control) apiMetrics(w http.ResponseWriter, r *http.Request) {
	snapshot, err := c.app.HostMetrics(r.URL.Query().Get("host"))
	controlResultValue(w, snapshot, err)
}

// /api/ping
func (c *Control) apiPing(w http.ResponseWriter, r *http.Request) {
	ms, err := c.app.PingHost(r.URL.Query().Get("host"))
	controlResultValue(w, map[string]int64{"ms": ms}, err)
}

// /api/events
func (c *Control) apiEvents(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Connection", "keep-alive")
	f, ok := w.(http.Flusher)
	if !ok {
		return
	}
	channel := make(chan []byte, 1)
	c.app.hubMu.Lock()
	c.app.subscribers[channel] = true
	c.app.hubMu.Unlock()
	defer func() { c.app.hubMu.Lock(); delete(c.app.subscribers, channel); c.app.hubMu.Unlock() }()
	c.app.changed()
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case raw := <-channel:
			fmt.Fprintf(w, "data: %s\n\n", raw)
			f.Flush()
		case <-ticker.C:
			fmt.Fprint(w, ": keepalive\n\n")
			f.Flush()
		}
	}
}

// controlRoutes 是路径到处理方法的映射；同一实现服务多条路径时在表里重复登记。
var controlRoutes map[string]func(*Control, http.ResponseWriter, *http.Request)

// 在 init 里填表：map 字面量直接引用方法会触发 Go 的初始化环检测
// （方法体里又会绕回 NewControl → handle → serveAPI）。
func init() {
	controlRoutes = map[string]func(*Control, http.ResponseWriter, *http.Request){
		"/api/session":                (*Control).apiSession,
		"/api/state":                  (*Control).apiState,
		"/api/logs":                   (*Control).apiLogs,
		"/api/files":                  (*Control).apiFiles,
		"/api/preview-files":          (*Control).apiPreviewFiles,
		"/api/preview-children":       (*Control).apiPreviewChildren,
		"/api/result-children":        (*Control).apiResultChildren,
		"/api/result-files":           (*Control).apiResultFiles,
		"/api/preview-release":        (*Control).apiPreviewRelease,
		"/api/fs/roots":               (*Control).apiFSRoots,
		"/api/fs/local":               (*Control).apiFSLocal,
		"/api/fs/remote":              (*Control).apiFSRemote,
		"/api/fs/local-op":            (*Control).apiFSLocalOp,
		"/api/fs/remote-op":           (*Control).apiFSRemoteOp,
		"/api/fs/local-copy":          (*Control).apiFSLocalCopyOrMove,
		"/api/fs/local-move":          (*Control).apiFSLocalCopyOrMove,
		"/api/fs/remote-copy":         (*Control).apiFSRemoteCopyOrMove,
		"/api/fs/remote-move":         (*Control).apiFSRemoteCopyOrMove,
		"/api/fs/read-local-text":     (*Control).apiFSReadLocalText,
		"/api/fs/read-remote-text":    (*Control).apiFSReadRemoteText,
		"/api/fs/write-local-text":    (*Control).apiFSWriteLocalText,
		"/api/fs/write-remote-text":   (*Control).apiFSWriteRemoteText,
		"/api/action":                 (*Control).apiAction,
		"/api/terminal":               (*Control).apiTerminal,
		"/api/assistant":              (*Control).apiAssistantState,
		"/api/assistant/conversation": (*Control).apiAssistantConversation,
		"/api/assistant/action":       (*Control).apiAssistantAction,
		"/api/metrics":                (*Control).apiMetrics,
		"/api/ping":                   (*Control).apiPing,
		"/api/events":                 (*Control).apiEvents,
	}
}
