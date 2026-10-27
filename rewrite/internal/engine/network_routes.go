package engine

import (
	"bytes"
	"compress/gzip"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"lanprojectsync/internal/terminal"
)

// handle 是入站请求的入口：先认证，再按「自带正文 → 统一读正文 → 分发」三段处理。
//
// 三段顺序是协议的一部分，不能调换：
//  1. routeRaw：自带正文格式的接口（文件收发、增量、建单、快照），自己读 body；
//  2. readBody：其余接口共用的限长读取与摘要校验，压缩也只在这一层解开；
//  3. routeJSON：拿到 body 之后的接口分发。
func (s *Service) handle(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/jobs" && r.Method == http.MethodPost {
		// Without a body deadline a peer can hold the single job slot forever.
		// File transfer routes keep no global write deadline because a large
		// transfer may legitimately take hours.
		controller := http.NewResponseController(w)
		_ = controller.SetReadDeadline(time.Now().Add(5 * time.Minute))
		defer controller.SetReadDeadline(time.Time{})
	}
	sha, ok := s.authorize(w, r)
	if !ok {
		return
	}
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if s.routeRaw(w, r, sha, parts) {
		return
	}
	body, ok := s.readBody(w, r, r.URL.Path, sha)
	if !ok {
		return
	}
	s.routeJSON(w, r, parts, body, sha)
}

// failReply 是统一的 400 回复。
func (s *Service) failReply(w http.ResponseWriter, r *http.Request, e error) {
	s.reply(w, r, 400, map[string]string{"error": e.Error()})
}

// authorize 校验时间戳、随机数、重放与请求签名。失败时已经写好回复，调用方只需返回。
func (s *Service) authorize(w http.ResponseWriter, r *http.Request) (string, bool) {
	ts, err := strconv.ParseFloat(r.Header.Get(headerTime), 64)
	nonce := r.Header.Get(headerNonce)
	sha := r.Header.Get(headerDigest)
	if err != nil || math.IsNaN(ts) || math.IsInf(ts, 0) || ts < Now()-120 || ts > Now()+120 || len(nonce) != 32 || len(sha) != 64 {
		s.failReply(w, r, fmt.Errorf("认证时间或请求无效"))
		return "", false
	}
	if _, err := hex.DecodeString(nonce); err != nil {
		s.failReply(w, r, fmt.Errorf("认证随机数无效"))
		return "", false
	}
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	if ip := net.ParseIP(host); ip != nil {
		host = ip.String()
	}
	if host == "" {
		host = r.RemoteAddr
	}
	if s.authBlocked(host, time.Now()) {
		s.reply(w, r, 403, map[string]string{"error": "认证尝试过多，请稍后重试"})
		return "", false
	}
	in := signedRequest{method: r.Method, uri: r.URL.RequestURI(), timestamp: r.Header.Get(headerTime), nonce: nonce, digest: sha, grant: r.Header.Get(headerGrant), encoding: r.Header.Get(headerEncoding)}
	if !sameProof(in.proof(s.Key), r.Header.Get(headerAuth)) {
		s.recordAuthFailure(host, time.Now())
		s.reply(w, r, 403, map[string]string{"error": "配对码不一致"})
		return "", false
	}
	s.clearAuthFailure(host)
	if err := s.rememberNonce(nonce, time.Now()); err != nil {
		s.failReply(w, r, err)
		return "", false
	}
	return sha, true
}

// routeRaw 处理自带正文格式的接口，返回 true 表示请求已被处理。
func (s *Service) routeRaw(w http.ResponseWriter, r *http.Request, sha string, parts []string) bool {
	route := r.URL.Path
	if route == "/fs/download" && r.Method == http.MethodGet {
		if e := s.handleFileDownload(w, r); e != nil {
			s.failReply(w, r, e)
		}
		return true
	}
	if route == "/fs/batch-download" && r.Method == http.MethodPost {
		committed, e := s.handleFileBatchDownload(w, r, sha)
		if e != nil && !committed {
			s.failReply(w, r, e)
		}
		return true
	}
	if route == "/fs/batch-upload" && r.Method == http.MethodPut {
		if e := s.handleFileBatchUpload(w, r, sha); e != nil {
			if errors.Is(e, errWriteDenied) {
				s.reply(w, r, http.StatusForbidden, map[string]string{"error": e.Error()})
			} else if errors.Is(e, ErrFileExists) {
				s.reply(w, r, http.StatusConflict, map[string]string{"error": e.Error()})
			} else {
				s.failReply(w, r, e)
			}
		}
		return true
	}
	if route == "/fs/upload" && r.Method == http.MethodPut {
		if e := s.handleFileUpload(w, r, sha); e != nil {
			s.failReply(w, r, e)
		}
		return true
	}
	if route == "/fs/read-text" && r.Method == http.MethodGet {
		s.handleFileReadText(w, r)
		return true
	}
	if route == "/jobs" {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			http.Error(w, "请求方法无效", http.StatusMethodNotAllowed)
			return true
		}
		select {
		case s.JobSlots <- struct{}{}:
			defer func() { <-s.JobSlots }()
		case <-r.Context().Done():
			return true
		case <-s.ctx.Done():
			return true
		}
	}
	if r.Method == "PUT" && len(parts) == 3 && parts[0] == "jobs" && parts[2] == "delta" {
		if e := s.receiveDelta(w, r, parts[1]); e != nil {
			s.failReply(w, r, e)
		}
		return true
	}
	if r.Method == "PUT" && len(parts) == 3 && parts[0] == "jobs" && (parts[2] == "file" || parts[2] == "batch") {
		if e := s.receive(w, r, parts[1], parts[2] == "batch", sha); e != nil {
			s.failReply(w, r, e)
		}
		return true
	}
	if r.Method == "POST" && len(parts) == 3 && parts[0] == "jobs" && parts[2] == "batch-download" {
		if e := s.sendBatch(w, r, parts[1], sha); e != nil {
			s.failReply(w, r, e)
		}
		return true
	}
	if r.Method == "POST" && len(parts) == 3 && parts[0] == "jobs" && parts[2] == "delta-pull" {
		if e := s.receiveDeltaPull(w, r, parts[1]); e != nil {
			s.failReply(w, r, e)
		}
		return true
	}
	if route == "/jobs" && r.Method == http.MethodPost {
		encoding := strings.TrimSpace(strings.ToLower(r.Header.Get(headerEncoding)))
		if encoding != "" && encoding != "gzip" {
			s.failReply(w, r, fmt.Errorf("不支持的请求压缩格式"))
			return true
		}
		req, decodeErr := decodeJobRequest(r.Context(), r.Body, encoding, sha)
		if decodeErr != nil {
			s.failReply(w, r, decodeErr)
			return true
		}
		id, requestErr := s.Request(req)
		if requestErr != nil {
			s.failReply(w, r, requestErr)
			return true
		}
		s.reply(w, r, 200, map[string]string{"id": id, "state": "waiting"})
		return true
	}
	return false
}

// readBody 读取并校验请求正文：按路由选择上限、比对摘要、按需解压。
func (s *Service) readBody(w http.ResponseWriter, r *http.Request, route, sha string) ([]byte, bool) {
	limit := int64(16 * 1024)
	if route == "/jobs" {
		limit = maxJSONBody
	}
	if route == "/progress" {
		limit = 16 * 1024
	}
	if route == "/terminal" {
		limit = 32 * 1024
	}
	if route == "/fs/write-text" {
		limit = 16 * 1024 * 1024
	}
	body, e := io.ReadAll(io.LimitReader(r.Body, limit+1))
	if e != nil || int64(len(body)) > limit || Digest(body) != sha {
		s.failReply(w, r, fmt.Errorf("请求校验失败"))
		return nil, false
	}
	encoding := strings.TrimSpace(strings.ToLower(r.Header.Get(headerEncoding)))
	if encoding != "" && (route != "/jobs" || encoding != "gzip") {
		s.failReply(w, r, fmt.Errorf("不支持的请求压缩格式"))
		return nil, false
	}
	if encoding == "gzip" {
		gz, e := gzip.NewReader(bytes.NewReader(body))
		if e != nil {
			s.failReply(w, r, e)
			return nil, false
		}
		body, e = io.ReadAll(io.LimitReader(gz, maxJSONBody+1))
		gz.Close()
		if e != nil || int64(len(body)) > maxJSONBody {
			s.failReply(w, r, fmt.Errorf("清单解压失败或过大"))
			return nil, false
		}
	}
	return body, true
}

// routeJSON 分发已经拿到正文的接口：先查精确路径表，再处理带路径段的接口。
func (s *Service) routeJSON(w http.ResponseWriter, r *http.Request, parts []string, body []byte, sha string) {
	route := r.URL.Path
	if route == "/fs/list" && r.Method == http.MethodGet {
		s.handleFileList(w, r)
		return
	}
	if route == "/fs/write-text" && r.Method == http.MethodPost {
		s.handleFileWriteText(w, r, body)
		return
	}
	if route == "/fs/transfer" && r.Method == http.MethodPost {
		s.handleFileTransfer(w, r, body)
		return
	}
	if route == "/fs/op" && r.Method == http.MethodPost {
		s.handleFileOp(w, r, body)
		return
	}
	if len(parts) == 2 && parts[0] == "snapshot" {
		switch r.Method {
		case http.MethodPost:
			id, createErr := s.SnapshotProject(r.Context(), parts[1])
			if createErr != nil {
				if errors.Is(createErr, ErrVSSNetworkPath) {
					w.Header().Set("X-LPS-Snapshot-Unsupported", "network")
				}
				s.failReply(w, r, createErr)
				return
			}
			s.reply(w, r, 200, map[string]string{"id": id})
		case http.MethodDelete:
			if deleteErr := s.DeleteProjectSnapshot(r.Context(), parts[1]); deleteErr != nil {
				s.failReply(w, r, deleteErr)
				return
			}
			s.reply(w, r, 200, map[string]string{"state": "deleted"})
		default:
			w.Header().Set("Allow", "POST, DELETE")
			http.Error(w, "请求方法无效", http.StatusMethodNotAllowed)
		}
		return
	}
	if entry, ok := lookupJSONRoute(r.Method, route); ok {
		entry.serve(s, w, r, body)
		return
	}
	switch {
	case route == "/terminal" && r.Method == http.MethodPost:
		s.routeTerminal(w, r, body)
	case len(parts) == 2 && parts[0] == "manifest" && r.Method == "GET":
		s.routeManifest(w, r, parts)
	case len(parts) >= 2 && parts[0] == "jobs":
		s.routeJob(w, r, parts, body)
	default:
		s.reply(w, r, 404, map[string]string{"error": "接口不存在"})
	}
}

// jsonRoute 是一条「精确路径 + 方法」的分发项。
type jsonRoute struct {
	method string
	path   string
	serve  func(*Service, http.ResponseWriter, *http.Request, []byte)
}

var jsonRoutes = []jsonRoute{
	{http.MethodGet, "/ping", (*Service).routePingGet},
	{http.MethodGet, "/metrics", (*Service).routeMetricsGet},
	{http.MethodGet, "/updates/manifest", (*Service).routeUpdatesManifestGet},
	{http.MethodGet, "/updates/chunk", (*Service).routeUpdatesChunkGet},
	{http.MethodGet, "/info", (*Service).routeInfoGet},
	{http.MethodPost, "/progress", (*Service).routeProgressPost},
	{http.MethodGet, "/progress", (*Service).routeProgressGet},
	{http.MethodPost, "/jobs", (*Service).routeJobsPost},
}

func lookupJSONRoute(method, path string) (jsonRoute, bool) {
	for _, entry := range jsonRoutes {
		if entry.method == method && entry.path == path {
			return entry, true
		}
	}
	return jsonRoute{}, false
}

func (s *Service) routeTerminal(w http.ResponseWriter, r *http.Request, body []byte) {
	s.Mu.Lock()
	manager := s.RemoteTerminal
	s.Mu.Unlock()
	if manager == nil {
		s.failReply(w, r, fmt.Errorf("此版本不支持远程终端"))
		return
	}
	var cmd terminal.Command
	if json.Unmarshal(body, &cmd) != nil {
		s.failReply(w, r, fmt.Errorf("终端请求格式无效"))
		return
	}
	// The transport authenticates the pairing key, not a client certificate
	// (the server does not request one). Bind the grant to the source address as
	// the best available stable identity; a moved DHCP lease requires reapproval.
	if host, _, splitErr := net.SplitHostPort(r.RemoteAddr); splitErr == nil {
		cmd.Peer = host
	}
	cwd := ""
	projectRoot := ""
	if cmd.Op == "create" {
		if cmd.Project == "" {
			// No project was requested: start in the first shared project so a
			// terminal opens at the project root instead of the user profile.
			s.Mu.Lock()
			chosenName := ""
			var chosen Project
			for name, project := range s.Config.Projects {
				if chosenName == "" || name < chosenName {
					chosenName = name
					chosen = project
				}
			}
			s.Mu.Unlock()
			if chosenName != "" {
				cwd = chosen.Path
				projectRoot = chosen.Path
				if cmd.Name == "" {
					cmd.Name = chosen.Name
				}
			} else {
				cwd, _ = os.UserHomeDir()
			}
		} else {
			s.Mu.Lock()
			project, ok := s.Config.Projects[cmd.Project]
			s.Mu.Unlock()
			if !ok {
				s.failReply(w, r, fmt.Errorf("项目不存在"))
				return
			}
			cwd = project.Path
			projectRoot = project.Path
			if cmd.Name == "" {
				cmd.Name = project.Name
			}
		}
		if cmd.Dir != "" {
			if projectRoot == "" {
				s.failReply(w, r, fmt.Errorf("终端只能在共享项目目录内打开"))
				return
			}
			resolved, err := resolveTerminalDir(projectRoot, cmd.Dir)
			if err != nil {
				s.failReply(w, r, err)
				return
			}
			cwd = resolved
		}
	}
	result, err := manager.Remote(r.Context(), cmd, cwd)
	if err != nil {
		s.failReply(w, r, err)
		return
	}
	s.reply(w, r, 200, result)
}

func (s *Service) routePingGet(w http.ResponseWriter, r *http.Request, body []byte) {
	s.reply(w, r, 200, map[string]any{"time": Now()})
}

func (s *Service) routeMetricsGet(w http.ResponseWriter, r *http.Request, body []byte) {
	s.Mu.Lock()
	provider := s.HostMetrics
	s.Mu.Unlock()
	if provider == nil {
		s.failReply(w, r, fmt.Errorf("此设备不支持主机监控"))
		return
	}
	if s.MetricsSlots != nil {
		select {
		case s.MetricsSlots <- struct{}{}:
			defer func() { <-s.MetricsSlots }()
		default:
			s.reply(w, r, http.StatusTooManyRequests, map[string]string{"error": "指标采样繁忙，请稍后重试"})
			return
		}
	}
	snapshot, err := provider.Snapshot()
	if err != nil {
		s.failReply(w, r, err)
		return
	}
	s.reply(w, r, 200, redactMetrics(snapshot))
}

// redactMetrics keeps aggregate counters useful to a paired device while
// removing command lines and usernames, which routinely contain tokens, paths
// and account names. Local diagnostics still use the full snapshot.
func redactMetrics(snapshot any) any {
	raw, err := json.Marshal(snapshot)
	if err != nil {
		return snapshot
	}
	var value map[string]any
	if json.Unmarshal(raw, &value) != nil {
		return snapshot
	}
	if processes, ok := value["processes"].([]any); ok {
		for _, item := range processes {
			if process, ok := item.(map[string]any); ok {
				delete(process, "user")
				delete(process, "command")
			}
		}
	}
	return value
}

func (s *Service) routeUpdatesManifestGet(w http.ResponseWriter, r *http.Request, body []byte) {
	if s.Updates == nil {
		s.failReply(w, r, fmt.Errorf("此设备没有可分享的更新"))
		return
	}
	product := r.URL.Query().Get("product")
	if product == "" {
		product = "lan-project-sync"
	}
	envelope, ok := s.Updates.UpdateManifest(product)
	if !ok || len(envelope) == 0 || len(envelope) > 256*1024 {
		s.failReply(w, r, fmt.Errorf("此设备没有可分享的更新"))
		return
	}
	s.reply(w, r, 200, map[string]json.RawMessage{"manifest": envelope})
}

func (s *Service) routeUpdatesChunkGet(w http.ResponseWriter, r *http.Request, body []byte) {
	if s.Updates == nil {
		s.failReply(w, r, fmt.Errorf("此设备没有可分享的更新"))
		return
	}
	index, parseErr := strconv.Atoi(r.URL.Query().Get("index"))
	if parseErr != nil || index < 0 {
		s.failReply(w, r, fmt.Errorf("更新分块序号无效"))
		return
	}
	product := r.URL.Query().Get("product")
	if product == "" {
		product = "lan-project-sync"
	}
	data, readErr := s.Updates.ReadUpdateChunk(product, r.URL.Query().Get("manifest"), index)
	if readErr != nil {
		s.reply(w, r, 404, map[string]string{"error": readErr.Error()})
		return
	}
	if len(data) > Chunk {
		s.failReply(w, r, fmt.Errorf("更新分块过大"))
		return
	}
	s.replyBytes(w, r, 200, data)
}

func (s *Service) routeInfoGet(w http.ResponseWriter, r *http.Request, body []byte) {
	var v map[string]any
	if json.Unmarshal(body, &v) != nil {
		s.failReply(w, r, fmt.Errorf("请求格式无效"))
		return
	}
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	s.remember(v, host)
	s.reply(w, r, 200, s.info())
}

func (s *Service) routeProgressPost(w http.ResponseWriter, r *http.Request, body []byte) {
	var p Progress
	if json.Unmarshal(body, &p) != nil || p.Done < 0 || p.Total < 0 || len(p.Path) > 4096 {
		s.failReply(w, r, fmt.Errorf("进度无效"))
		return
	}
	s.Mu.Lock()
	for _, j := range s.Jobs {
		if j.Req.RequestID == p.TaskID && !Terminal(j.State) && ShareableProgress(p.Phase) && j.State != "checking" && j.State != "applying" {
			p.TaskID = j.ID
			p.Updated = Now()
			j.Progress = p
			break
		}
	}
	s.Mu.Unlock()
	s.emit("peer-progress", p)
	s.reply(w, r, 200, map[string]bool{"ok": true})
}

func (s *Service) routeProgressGet(w http.ResponseWriter, r *http.Request, body []byte) {
	s.Mu.Lock()
	p := s.Progress
	if task := r.URL.Query().Get("task"); task != "" {
		p = Progress{Phase: "idle"}
		for _, j := range s.Jobs {
			if j.ID == task || j.Req.RequestID == task {
				p = j.Progress
				break
			}
		}
	}
	active := false
	for id, j := range s.Jobs {
		if j.State == "checking" || j.State == "approved" || j.State == "transferring" || j.State == "applying" || j.State == "paused" {
			if p.TaskID == id {
				active = true
				break
			}
		}
	}
	s.Mu.Unlock()
	if !active || !ShareableProgress(p.Phase) {
		p = Progress{TaskID: p.TaskID, Phase: "idle", Updated: p.Updated}
	}
	p.Age = Now() - p.Updated
	s.reply(w, r, 200, p)
}

func (s *Service) routeManifest(w http.ResponseWriter, r *http.Request, parts []string) {
	s.Mu.Lock()
	project, ok := s.Config.Projects[parts[1]]
	s.Mu.Unlock()
	if !ok {
		s.failReply(w, r, fmt.Errorf("对端项目不存在"))
		return
	}
	var extra []string
	json.Unmarshal([]byte(r.URL.Query().Get("excludes")), &extra)
	rules, e := MergeRules(project.Excludes, extra)
	if e != nil {
		s.failReply(w, r, e)
		return
	}
	if e := s.RecoveryError(project.Path); e != nil {
		s.failReply(w, r, e)
		return
	}
	scanRoot := project.Path
	if snapshotID := r.URL.Query().Get("snapshot"); snapshotID != "" {
		snapshot, snapshotErr := s.snapshotForProject(snapshotID, parts[1])
		if snapshotErr != nil {
			s.failReply(w, r, snapshotErr)
			return
		}
		scanRoot = snapshot.Root
	}
	s.Mu.Lock()
	if s.Reconfiguring {
		s.Mu.Unlock()
		s.failReply(w, r, fmt.Errorf("设备正在配对，请稍后重试"))
		return
	}
	s.Scanning++
	s.Mu.Unlock()
	defer func() { s.Mu.Lock(); s.Scanning--; s.Mu.Unlock(); s.emit("state", nil) }()
	m, skipped, e := Scan(r.Context(), scanRoot, rules, r.URL.Query().Get("quick") == "1", s.Config.Parallel, s.Cache, s.Report)
	if e != nil {
		s.failReply(w, r, e)
		return
	}
	s.Report(Progress{Phase: "plan"})
	s.replyManifest(w, r, m, skipped)
}

func (s *Service) routeJobsPost(w http.ResponseWriter, r *http.Request, body []byte) {
	var req Request
	if e := json.Unmarshal(body, &req); e != nil {
		s.failReply(w, r, e)
		return
	}
	id, e := s.Request(req)
	if e != nil {
		s.failReply(w, r, e)
		return
	}
	s.reply(w, r, 200, map[string]string{"id": id, "state": "waiting"})
}

func (s *Service) routeJob(w http.ResponseWriter, r *http.Request, parts []string, body []byte) {
	id := parts[1]
	if len(parts) == 2 && r.Method == "GET" {
		v, e := s.Status(id)
		if e != nil {
			s.failReply(w, r, e)
		} else {
			s.reply(w, r, 200, v)
		}
		return
	}
	if len(parts) != 3 {
		s.failReply(w, r, fmt.Errorf("接口不存在"))
		return
	}
	switch parts[2] {
	case "cancel":
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			http.Error(w, "请求方法无效", http.StatusMethodNotAllowed)
			return
		}
		if !s.Suspend(id, "用户取消，可从历史继续") {
			s.Cancel(id, false)
		}
		s.reply(w, r, 200, map[string]bool{"ok": true})
	case "pause", "resume":
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			http.Error(w, "请求方法无效", http.StatusMethodNotAllowed)
			return
		}
		grant := r.Header.Get(headerGrant)
		if grant == "" {
			s.failReply(w, r, fmt.Errorf("传输授权已失效"))
			return
		}
		if e := s.SetPaused(id, "", grant, parts[2] == "pause"); e != nil {
			s.failReply(w, r, e)
			return
		}
		s.reply(w, r, 200, map[string]bool{"ok": true})
	case "fail":
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			http.Error(w, "请求方法无效", http.StatusMethodNotAllowed)
			return
		}
		var payload struct {
			Message string `json:"message"`
		}
		if json.Unmarshal(body, &payload) != nil {
			s.failReply(w, r, fmt.Errorf("失败信息无效"))
			return
		}
		if e := s.FailAuthorized(id, r.Header.Get(headerGrant), payload.Message); e != nil {
			s.failReply(w, r, e)
			return
		}
		s.reply(w, r, 200, map[string]bool{"ok": true})
	case "file":
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			http.Error(w, "请求方法无效", http.StatusMethodNotAllowed)
			return
		}
		if e := s.send(w, r, id); e != nil {
			s.failReply(w, r, e)
		}
	case "delta-signature":
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			http.Error(w, "请求方法无效", http.StatusMethodNotAllowed)
			return
		}
		signature, signatureErr := s.deltaSignature(r.Context(), id, r.Header.Get(headerGrant), r.URL.Query().Get("path"))
		if signatureErr != nil {
			s.failReply(w, r, signatureErr)
			return
		}
		s.reply(w, r, 200, signature)
	case "offset":
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			http.Error(w, "请求方法无效", http.StatusMethodNotAllowed)
			return
		}
		state, offsetErr := s.resumeOffset(id, r.Header.Get(headerGrant), r.URL.Query().Get("path"))
		if offsetErr != nil {
			s.failReply(w, r, offsetErr)
			return
		}
		s.reply(w, r, 200, state)
	case "chunks":
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			http.Error(w, "请求方法无效", http.StatusMethodNotAllowed)
			return
		}
		state, stateErr := s.parallelChunkStatus(id, r.Header.Get(headerGrant), r.URL.Query().Get("path"))
		if stateErr != nil {
			s.failReply(w, r, stateErr)
			return
		}
		s.reply(w, r, 200, state)
	case "resume-request":
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			http.Error(w, "请求方法无效", http.StatusMethodNotAllowed)
			return
		}
		if resumeErr := s.RequestResume(id, r.Header.Get(headerGrant)); resumeErr != nil {
			s.failReply(w, r, resumeErr)
			return
		}
		s.reply(w, r, 200, map[string]string{"state": "resume-waiting"})
	case "resume-info":
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			http.Error(w, "请求方法无效", http.StatusMethodNotAllowed)
			return
		}
		reply, resumeErr := s.ResumeInfo(id, r.Header.Get(headerGrant))
		if resumeErr != nil {
			s.failReply(w, r, resumeErr)
			return
		}
		s.reply(w, r, 200, reply)
	case "discard":
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			http.Error(w, "请求方法无效", http.StatusMethodNotAllowed)
			return
		}
		if discardErr := s.DiscardInterrupted(id, r.Header.Get(headerGrant)); discardErr != nil {
			s.failReply(w, r, discardErr)
			return
		}
		s.reply(w, r, 200, map[string]string{"state": "cancelled"})
	case "commit":
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			http.Error(w, "请求方法无效", http.StatusMethodNotAllowed)
			return
		}
		job, e := s.authorized(id, r.Header.Get(headerGrant), "push")
		if e != nil {
			s.failReply(w, r, e)
			return
		}
		if e = s.Commit(job); e != nil {
			s.failReply(w, r, e)
			return
		}
		v, _ := s.Status(id)
		s.reply(w, r, 200, v)
	case "finish":
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			http.Error(w, "请求方法无效", http.StatusMethodNotAllowed)
			return
		}
		job, e := s.authorized(id, r.Header.Get(headerGrant), "pull")
		if e != nil {
			s.failReply(w, r, e)
			return
		}
		s.Finish(job, "complete", "对端已完成接收")
		s.reply(w, r, 200, map[string]string{"state": "complete"})
	default:
		s.failReply(w, r, fmt.Errorf("接口不存在"))
	}
}

func (s *Service) RecoveryError(root string) error {
	for _, data := range []string{s.Data, s.Legacy} {
		if data == "" {
			continue
		}
		left, _ := filepath.Abs(root)
		right, _ := filepath.Abs(data)
		left = strings.ToLower(filepath.Clean(left))
		right = strings.ToLower(filepath.Clean(right))
		if left == right || strings.HasPrefix(left, right+string(os.PathSeparator)) || strings.HasPrefix(right, left+string(os.PathSeparator)) {
			return fmt.Errorf("请选择软件数据目录以外的位置")
		}
	}
	for _, base := range []string{s.Data, s.Legacy} {
		if base == "" {
			continue
		}
		records, _ := filepath.Glob(filepath.Join(base, "backups", "*", "journal.json"))
		for _, record := range records {
			body, e := os.ReadFile(record)
			if e != nil {
				continue
			}
			var j Journal
			if json.Unmarshal(body, &j) == nil && strings.EqualFold(filepath.Clean(j.Root), filepath.Clean(root)) && (j.State == "applying" || j.State == "restoring" || j.State == "recovery_required") {
				s.Mu.Lock()
				active := s.Jobs[j.ID] != nil && s.Jobs[j.ID].Applying
				s.Mu.Unlock()
				if active && j.State == "applying" {
					continue
				}
				return fmt.Errorf("该项目有中断事务，请先到历史恢复")
			}
		}
	}
	return nil
}

func planEntryWeight(plan Plan) int64 {
	return int64(len(plan.Source)) + int64(len(plan.Target)) + int64(len(plan.Actions)) + int64(len(plan.Skipped))
}

func normalizeWireManifest(manifest Manifest) (Manifest, error) {
	changed := false
	for name := range manifest {
		if strings.Contains(name, `\`) {
			changed = true
			break
		}
	}
	if !changed {
		return manifest, nil
	}
	out := make(Manifest, len(manifest))
	for name, entry := range manifest {
		canonical := strings.ReplaceAll(name, `\`, "/")
		if _, err := Relative(canonical); err != nil {
			return nil, err
		}
		if _, exists := out[canonical]; exists {
			return nil, fmt.Errorf("路径规范化后重复：%s", canonical)
		}
		out[canonical] = entry
	}
	return out, nil
}

func normalizeWirePlan(plan *Plan) error {
	var err error
	if plan.Source, err = normalizeWireManifest(plan.Source); err != nil {
		return err
	}
	if plan.Target, err = normalizeWireManifest(plan.Target); err != nil {
		return err
	}
	selections := make(map[string]bool, len(plan.Selections))
	for i, name := range plan.Selections {
		canonical := strings.ReplaceAll(name, `\`, "/")
		if canonical != "" {
			if _, err := Relative(canonical); err != nil {
				return err
			}
		}
		if selections[canonical] {
			return fmt.Errorf("同步范围路径规范化后重复：%s", canonical)
		}
		selections[canonical] = true
		plan.Selections[i] = canonical
	}
	skipped := make(map[string]bool, len(plan.Skipped))
	for i, name := range plan.Skipped {
		canonical := strings.ReplaceAll(name, `\`, "/")
		if canonical == "" {
			return fmt.Errorf("跳过路径无效")
		}
		if err := validateSkippedPath(canonical); err != nil {
			return err
		}
		if skipped[canonical] {
			return fmt.Errorf("跳过路径规范化后重复：%s", canonical)
		}
		skipped[canonical] = true
		plan.Skipped[i] = canonical
	}
	actionsChanged := false
	for i := range plan.Actions {
		if strings.Contains(plan.Actions[i].Path, `\`) {
			actionsChanged = true
		}
		canonical := strings.ReplaceAll(plan.Actions[i].Path, `\`, "/")
		if _, err := Relative(canonical); err != nil {
			return err
		}
		plan.Actions[i].Path = canonical
	}
	if actionsChanged {
		// Older Windows senders may sort action paths before replacing their
		// backslashes. That order can differ from the canonical slash order
		// expected by ValidatePlan (for example, `a\\z` and `a1`). Restore the
		// deterministic BuildPlan order after normalizing those wire paths.
		sort.SliceStable(plan.Actions, func(i, j int) bool {
			a, b := plan.Actions[i], plan.Actions[j]
			aDelete, bDelete := a.Op == "delete", b.Op == "delete"
			if aDelete != bDelete {
				return !aDelete
			}
			if !aDelete {
				return a.Path < b.Path
			}
			aDepth, bDepth := strings.Count(a.Path, "/"), strings.Count(b.Path, "/")
			if aDepth != bDepth {
				return aDepth > bDepth
			}
			return a.Path < b.Path
		})
	}
	return nil
}

func (s *Service) retainedPlanEntriesLocked() int64 {
	var total int64
	for _, job := range s.Jobs {
		if job != nil {
			total += planEntryWeight(job.Req.Plan)
		}
	}
	return total
}
