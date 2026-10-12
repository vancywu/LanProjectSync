package engine

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"math"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

func Key(code string) []byte {
	v := sha256.Sum256([]byte("LanProjectSync-v1:" + strings.TrimSpace(code)))
	return v[:]
}
func Digest(body []byte) string { v := sha256.Sum256(body); return hex.EncodeToString(v[:]) }
func MAC(key []byte, text string) string {
	h := hmac.New(sha256.New, key)
	h.Write([]byte(text))
	return hex.EncodeToString(h.Sum(nil))
}
func certificate(data string) (tls.Certificate, string, error) {
	crt := filepath.Join(data, "device.crt")
	keyPath := filepath.Join(data, "device.key")
	pair, e := tls.LoadX509KeyPair(crt, keyPath)
	if e != nil {
		key, e := rsa.GenerateKey(rand.Reader, 2048)
		if e != nil {
			return pair, "", e
		}
		serial, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
		template := x509.Certificate{SerialNumber: serial, Subject: pkix.Name{CommonName: "LanProjectSync"}, NotBefore: time.Now().Add(-24 * time.Hour), NotAfter: time.Now().AddDate(10, 0, 0), KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
		der, e := x509.CreateCertificate(rand.Reader, &template, &template, &key.PublicKey, key)
		if e != nil {
			return pair, "", e
		}
		if e = os.WriteFile(crt, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0600); e != nil {
			return pair, "", e
		}
		encoded, _ := x509.MarshalPKCS8PrivateKey(key)
		if e = os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: encoded}), 0600); e != nil {
			return pair, "", e
		}
		pair, e = tls.LoadX509KeyPair(crt, keyPath)
		if e != nil {
			return pair, "", e
		}
	}
	return pair, Digest(pair.Certificate[0]), nil
}

type Request struct {
	Direction   string   `json:"direction"`
	Project     string   `json:"project,omitempty"`
	Kind        string   `json:"kind,omitempty"`
	Filename    string   `json:"filename,omitempty"`
	Directory   string   `json:"directory_name,omitempty"`
	Requester   string   `json:"requester"`
	RequesterID string   `json:"requester_id"`
	RequestID   string   `json:"request_id"`
	PlanFormat  string   `json:"plan_format,omitempty"`
	Fast        bool     `json:"fast_send"`
	Plan        Plan     `json:"plan"`
	Excludes    []string `json:"excludes"`
}
type Job struct {
	ID       string
	Req      Request
	State    string
	Message  string
	Grant    string
	Root     string
	Created  float64
	Touched  time.Time
	Ctx      context.Context
	Cancel   context.CancelFunc
	Locks    []string
	Busy     int
	Applying bool
	Active   map[string]bool
	Verified map[string]string
	Copy     map[string]*Entry
	Progress Progress
	Summary  Metrics
	Skip     []string
}

func Terminal(state string) bool {
	return state == "complete" || state == "failed" || state == "rejected" || state == "cancelled" || state == "expired"
}

type JobView struct {
	Outgoing  bool     `json:"outgoing,omitempty"`
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	State     string   `json:"state"`
	Message   string   `json:"message"`
	Kind      string   `json:"kind"`
	Direction string   `json:"direction"`
	Requester string   `json:"requester"`
	Created   float64  `json:"created"`
	Summary   Metrics  `json:"summary"`
	Progress  Progress `json:"progress"`
}
type Service struct {
	Mu            sync.Mutex
	Data          string
	Config        *Config
	Cache         *Cache
	Completed     []JobView
	Jobs          map[string]*Job
	Locks         map[string]bool
	Peers         map[string]Peer
	Closed        map[string]map[string]bool
	Nonces        map[string]time.Time
	Key           []byte
	Fingerprint   string
	Listener      net.Listener
	Server        *http.Server
	Notify        func(string, any)
	Progress      Progress
	UDP           *net.UDPConn
	ctx           context.Context
	cancel        context.CancelFunc
	Legacy        string
	Reconfiguring bool
	Scanning      int
}

func NewService(data string, cfg *Config, cache *Cache, port int, discovery bool, notify func(string, any)) (*Service, error) {
	pair, fp, e := certificate(data)
	if e != nil {
		return nil, e
	}
	listener, e := net.Listen("tcp", fmt.Sprintf(":%d", port))
	if e != nil {
		return nil, fmt.Errorf("监听启动失败，请先关闭旧版：%w", e)
	}
	ctx, cancel := context.WithCancel(context.Background())
	s := &Service{Data: data, Config: cfg, Cache: cache, Jobs: map[string]*Job{}, Locks: map[string]bool{}, Peers: map[string]Peer{}, Closed: map[string]map[string]bool{}, Nonces: map[string]time.Time{}, Key: Key(cfg.Code), Fingerprint: fp, Notify: notify, ctx: ctx, cancel: cancel}
	if raw, err := os.ReadFile(filepath.Join(data, "incoming.json")); err == nil {
		json.Unmarshal(raw, &s.Completed)
	}
	s.Listener = tls.NewListener(listener, &tls.Config{Certificates: []tls.Certificate{pair}, MinVersion: tls.VersionTLS12})
	s.Server = &http.Server{Handler: http.HandlerFunc(s.handle), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 120 * time.Second, MaxHeaderBytes: 64 * 1024}
	go s.Server.Serve(s.Listener)
	go s.maintain()
	if discovery {
		go s.discovery()
	}
	return s, nil
}
func (s *Service) Port() int { return s.Listener.Addr().(*net.TCPAddr).Port }
func (s *Service) Close() {
	s.cancel()
	s.Mu.Lock()
	for _, j := range s.Jobs {
		j.Cancel()
	}
	s.Mu.Unlock()
	if s.UDP != nil {
		s.UDP.Close()
	}
	s.Server.Close()
}
func (s *Service) emit(kind string, value any) {
	if s.Notify != nil {
		s.Notify(kind, value)
	}
}
func (s *Service) Report(p Progress) {
	p.Updated = Now()
	s.Mu.Lock()
	s.Progress = p
	s.Mu.Unlock()
	s.emit("progress", p)
}
func (s *Service) info() Info {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	ps := []RemoteProject{}
	for id, p := range s.Config.Projects {
		ps = append(ps, RemoteProject{id, p.Name, p.Excludes})
	}
	sort.Slice(ps, func(i, j int) bool {
		if ps[i].Name == ps[j].Name {
			return ps[i].ID < ps[j].ID
		}
		return ps[i].Name < ps[j].Name
	})
	return Info{ID: s.Config.ID, Name: s.Config.Name, Projects: ps, Parallel: s.Config.Parallel, Capabilities: map[string]bool{"compact_jobs": true, "idempotent_jobs": true, "fast_send": true, "batch_files": true, "phase_progress": true}}
}
func (s *Service) remember(v map[string]any, host string) {
	id, _ := v["id"].(string)
	name, _ := v["name"].(string)
	port, _ := v["port"].(float64)
	if id == "" || id == s.Config.ID || len(id) > 64 || name == "" || len(name) > 240 || port < 1024 || port > 65535 {
		return
	}
	session, _ := v["session"].(string)
	active, _ := v["connected"].(bool)
	announce, _ := v["announce"].(bool)
	s.Mu.Lock()
	p := s.Peers[id]
	notifyDisconnect := false
	p.ID = id
	p.Name = name
	p.Host = host
	p.Port = int(port)
	p.Address = net.JoinHostPort(host, strconv.Itoa(p.Port))
	p.Seen = Now()
	p.Verified = true
	if len(session) >= 16 && len(session) <= 64 {
		closed := s.Closed[id]
		if active && !closed[session] && (announce || p.Session == "" || p.Session == session) {
			p.Connected = true
			p.Session = session
			p.ConnectionSeen = Now()
		} else if !active {
			notifyDisconnect = p.Connected && p.Session == session
			if p.Session == session {
				p.Connected = false
				p.Session = ""
			}
			if closed == nil {
				closed = map[string]bool{}
			}
			if len(closed) > 32 {
				closed = map[string]bool{}
			}
			closed[session] = true
			s.Closed[id] = closed
		}
	}
	s.Peers[id] = p
	s.Mu.Unlock()
	s.emit("devices", nil)
	if announce && active && p.Connected {
		s.emit("peer-connected", p)
	} else if notifyDisconnect {
		p.Session = session
		s.emit("peer-disconnected", p)
	}
}
func (s *Service) reply(w http.ResponseWriter, r *http.Request, status int, v any) {
	body, e := json.Marshal(v)
	if e != nil {
		status = 500
		body = []byte(`{"error":"响应编码失败"}`)
	}
	if len(body) > 512*1024*1024 {
		status = 413
		body = []byte(`{"error":"清单过大"}`)
	}
	if len(body) > 4096 && strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
		var b bytes.Buffer
		gz, _ := gzip.NewWriterLevel(&b, gzip.BestSpeed)
		gz.Write(body)
		gz.Close()
		if b.Len() < len(body) {
			body = b.Bytes()
			w.Header().Set("Content-Encoding", "gzip")
		}
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.Header().Set("X-Proof", MAC(s.Key, r.Header.Get("X-Nonce")+"|"+strconv.Itoa(status)+"|"+Digest(body)+"|"+s.Fingerprint))
	w.WriteHeader(status)
	w.Write(body)
}
func (s *Service) handle(w http.ResponseWriter, r *http.Request) {
	fail := func(e error) { s.reply(w, r, 400, map[string]string{"error": e.Error()}) }
	ts, err := strconv.ParseFloat(r.Header.Get("X-Time"), 64)
	nonce := r.Header.Get("X-Nonce")
	sha := r.Header.Get("X-Digest")
	if err != nil || math.IsNaN(ts) || math.IsInf(ts, 0) || ts < Now()-120 || ts > Now()+120 || len(nonce) != 32 || len(sha) != 64 {
		fail(fmt.Errorf("认证时间或请求无效"))
		return
	}
	proof := MAC(s.Key, r.Method+"|"+r.URL.RequestURI()+"|"+r.Header.Get("X-Time")+"|"+nonce+"|"+sha)
	if !hmac.Equal([]byte(proof), []byte(r.Header.Get("X-Auth"))) {
		s.reply(w, r, 403, map[string]string{"error": "配对码不一致"})
		return
	}
	s.Mu.Lock()
	_, replay := s.Nonces[nonce]
	s.Nonces[nonce] = time.Now()
	s.Mu.Unlock()
	if replay {
		fail(fmt.Errorf("拒绝重复请求"))
		return
	}
	route := r.URL.Path
	parts := strings.Split(strings.Trim(route, "/"), "/")
	if r.Method == "PUT" && len(parts) == 3 && parts[0] == "jobs" && (parts[2] == "file" || parts[2] == "batch") {
		if e := s.receive(w, r, parts[1], parts[2] == "batch", sha); e != nil {
			fail(e)
		}
		return
	}
	limit := int64(64 * 1024 * 1024)
	if route == "/jobs" {
		limit = 256 * 1024 * 1024
	}
	if route == "/progress" {
		limit = 16 * 1024
	}
	body, e := io.ReadAll(io.LimitReader(r.Body, limit+1))
	if e != nil || int64(len(body)) > limit || Digest(body) != sha {
		fail(fmt.Errorf("请求校验失败"))
		return
	}
	if r.Header.Get("Content-Encoding") == "gzip" {
		gz, e := gzip.NewReader(bytes.NewReader(body))
		if e != nil {
			fail(e)
			return
		}
		body, e = io.ReadAll(io.LimitReader(gz, 512*1024*1024+1))
		gz.Close()
		if e != nil || len(body) > 512*1024*1024 {
			fail(fmt.Errorf("清单解压失败或过大"))
			return
		}
	}
	switch {
	case route == "/info" && r.Method == "GET":
		var v map[string]any
		if json.Unmarshal(body, &v) != nil {
			fail(fmt.Errorf("请求格式无效"))
			return
		}
		host, _, _ := net.SplitHostPort(r.RemoteAddr)
		s.remember(v, host)
		s.reply(w, r, 200, s.info())
	case route == "/progress" && r.Method == "POST":
		var p Progress
		if json.Unmarshal(body, &p) != nil || p.Done < 0 || p.Total < 0 || len(p.Path) > 4096 {
			fail(fmt.Errorf("进度无效"))
			return
		}
		s.emit("peer-progress", p)
		s.reply(w, r, 200, map[string]bool{"ok": true})
	case route == "/progress" && r.Method == "GET":
		s.Mu.Lock()
		p := s.Progress
		active := false
		for id, j := range s.Jobs {
			if j.State == "checking" || j.State == "approved" || j.State == "transferring" || j.State == "applying" {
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
	case len(parts) == 2 && parts[0] == "manifest" && r.Method == "GET":
		s.Mu.Lock()
		project, ok := s.Config.Projects[parts[1]]
		s.Mu.Unlock()
		if !ok {
			fail(fmt.Errorf("对端项目不存在"))
			return
		}
		var extra []string
		json.Unmarshal([]byte(r.URL.Query().Get("excludes")), &extra)
		rules, e := MergeRules(project.Excludes, extra)
		if e != nil {
			fail(e)
			return
		}
		if e := s.RecoveryError(project.Path); e != nil {
			fail(e)
			return
		}
		s.Mu.Lock()
		if s.Reconfiguring {
			s.Mu.Unlock()
			fail(fmt.Errorf("设备正在配对，请稍后重试"))
			return
		}
		s.Scanning++
		s.Mu.Unlock()
		defer func() { s.Mu.Lock(); s.Scanning--; s.Mu.Unlock(); s.emit("state", nil) }()
		m, skipped, e := Scan(r.Context(), project.Path, rules, false, s.Config.Parallel, s.Cache, s.Report)
		if e != nil {
			fail(e)
			return
		}
		s.Report(Progress{Phase: "plan"})
		s.reply(w, r, 200, map[string]any{"manifest": m, "skipped_names": skipped})
	case route == "/jobs" && r.Method == "POST":
		var req Request
		if e = json.Unmarshal(body, &req); e != nil {
			fail(e)
			return
		}
		id, e := s.Request(req)
		if e != nil {
			fail(e)
			return
		}
		s.reply(w, r, 200, map[string]string{"id": id, "state": "waiting"})
	case len(parts) >= 2 && parts[0] == "jobs":
		id := parts[1]
		if len(parts) == 2 && r.Method == "GET" {
			v, e := s.Status(id)
			if e != nil {
				fail(e)
			} else {
				s.reply(w, r, 200, v)
			}
			return
		}
		if len(parts) != 3 {
			fail(fmt.Errorf("接口不存在"))
			return
		}
		switch parts[2] {
		case "cancel":
			s.Cancel(id, false)
			s.reply(w, r, 200, map[string]bool{"ok": true})
		case "file":
			if e = s.send(w, r, id); e != nil {
				fail(e)
			}
		case "commit":
			job, e := s.authorized(id, r.Header.Get("X-Grant"), "push")
			if e != nil {
				fail(e)
				return
			}
			if e = s.Commit(job); e != nil {
				fail(e)
				return
			}
			v, _ := s.Status(id)
			s.reply(w, r, 200, v)
		case "finish":
			job, e := s.authorized(id, r.Header.Get("X-Grant"), "pull")
			if e != nil {
				fail(e)
				return
			}
			s.Finish(job, "complete", "对端已完成接收")
			s.reply(w, r, 200, map[string]string{"state": "complete"})
		default:
			fail(fmt.Errorf("接口不存在"))
		}
	default:
		s.reply(w, r, 404, map[string]string{"error": "接口不存在"})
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
				return fmt.Errorf("该项目有中断事务，请先到历史恢复")
			}
		}
	}
	return nil
}
func (s *Service) Request(req Request) (string, error) {
	if req.Direction != "push" && req.Direction != "pull" {
		return "", fmt.Errorf("方向无效")
	}
	if req.PlanFormat == "compact-v1" {
		p, e := BuildPlan(req.Plan.Source, req.Plan.Target, req.Plan.Selections, req.Plan.Mirror)
		if e != nil {
			return "", e
		}
		req.Plan = p
	} else if req.PlanFormat != "" {
		return "", fmt.Errorf("不支持的清单格式")
	}
	if req.Kind == "" {
		req.Kind = "project"
	}
	if req.Fast && (req.Kind == "project" || req.Direction != "push") {
		return "", fmt.Errorf("快速发送请求无效")
	}
	if e := ValidatePlan(req.Plan, req.Fast); e != nil {
		return "", e
	}
	if len(req.Plan.Actions) == 0 {
		return "", fmt.Errorf("无需同步")
	}
	root := ""
	if req.Kind == "project" {
		s.Mu.Lock()
		p, ok := s.Config.Projects[req.Project]
		s.Mu.Unlock()
		if !ok {
			return "", fmt.Errorf("对端项目不存在")
		}
		root = p.Path
		if e := s.RecoveryError(root); e != nil {
			return "", e
		}
		rules, e := MergeRules(p.Excludes, req.Excludes)
		if e != nil {
			return "", e
		}
		req.Excludes = rules
	} else {
		if (req.Kind != "single-file" && req.Kind != "single-directory") || req.Direction != "push" || req.Plan.Mirror || len(req.Plan.Selections) != 1 || len(req.Plan.Target) != 0 {
			return "", fmt.Errorf("发送请求无效")
		}
		name := req.Plan.Selections[0]
		if _, e := Relative(name); e != nil || strings.Contains(name, "/") {
			return "", fmt.Errorf("发送名称无效")
		}
		if req.Kind == "single-file" {
			if len(req.Plan.Source) != 1 || req.Plan.Source[name].Kind != "file" {
				return "", fmt.Errorf("单文件清单无效")
			}
			req.Filename = name
		} else {
			if req.Directory != name || req.Plan.Source[name].Kind != "dir" {
				return "", fmt.Errorf("目录清单无效")
			}
			for p := range req.Plan.Source {
				if p != name && !strings.HasPrefix(p, name+"/") {
					return "", fmt.Errorf("目录清单越界")
				}
			}
		}
		req.Excludes = []string{}
	}
	if req.RequestID != "" && (len(req.RequestID) != 32 || strings.Trim(req.RequestID, "0123456789abcdef") != "") {
		return "", fmt.Errorf("申请编号无效")
	}
	s.Mu.Lock()
	if s.Reconfiguring {
		s.Mu.Unlock()
		return "", fmt.Errorf("设备正在配对，请稍后重试")
	}
	for _, j := range s.Jobs {
		if req.RequestID != "" && req.RequestID == j.Req.RequestID && req.RequesterID == j.Req.RequesterID {
			s.Mu.Unlock()
			return j.ID, nil
		}
	}
	count := 0
	for _, j := range s.Jobs {
		if !Terminal(j.State) {
			count++
		}
	}
	if count >= 20 {
		s.Mu.Unlock()
		return "", fmt.Errorf("待处理申请过多")
	}
	ctx, cancel := context.WithCancel(s.ctx)
	j := &Job{ID: ID(), Req: req, State: "waiting", Message: "等待对端批准", Root: root, Created: Now(), Touched: time.Now(), Ctx: ctx, Cancel: cancel, Active: map[string]bool{}, Verified: map[string]string{}, Copy: map[string]*Entry{}, Summary: Summary(req.Plan)}
	for i := range j.Req.Plan.Actions {
		a := &j.Req.Plan.Actions[i]
		if a.Op == "copy" {
			j.Copy[a.Path] = a.After
		}
	}
	s.Jobs[j.ID] = j
	s.Mu.Unlock()
	s.Report(Progress{Phase: "approval"})
	s.emit("incoming", j.ID)
	return j.ID, nil
}
func (s *Service) Status(id string) (map[string]any, error) {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	j := s.Jobs[id]
	if j == nil {
		return nil, fmt.Errorf("任务不存在")
	}
	out := map[string]any{"id": id, "state": j.State, "message": j.Message, "grant": j.Grant, "direction": j.Req.Direction, "project": j.Req.Project, "created": j.Created, "apply_progress": j.Progress}
	if j.State == "approved" && j.Req.Kind == "single-directory" {
		out["skip_paths"] = j.Skip
	}
	return out, nil
}
func (s *Service) PathLocks(root, name string) []string {
	target := filepath.Join(root, filepath.FromSlash(name))
	keys := []string{"@path:" + strings.ToLower(target)}
	for id, p := range s.Config.Projects {
		rel, e := filepath.Rel(p.Path, target)
		reverse, re := filepath.Rel(target, p.Path)
		inside := e == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator))
		parent := re == nil && reverse != ".." && !strings.HasPrefix(reverse, ".."+string(os.PathSeparator))
		if inside || parent {
			keys = append(keys, id)
		}
	}
	return keys
}
func (s *Service) Approve(id, destination string) error {
	s.Mu.Lock()
	j := s.Jobs[id]
	if j == nil || j.State != "waiting" {
		s.Mu.Unlock()
		return fmt.Errorf("申请已失效")
	}
	standalone := j.Req.Kind != "project"
	locks := []string{j.Req.Project}
	if standalone {
		abs, e := filepath.Abs(destination)
		if destination == "" || e != nil || rootValid(abs) != nil {
			s.Mu.Unlock()
			return fmt.Errorf("请选择有效保存位置")
		}
		j.Root = abs
		locks = s.PathLocks(j.Root, j.Req.Plan.Selections[0])
	}
	for _, key := range locks {
		if s.Locks[key] {
			s.Mu.Unlock()
			return fmt.Errorf("该内容正在处理中")
		}
	}
	for _, key := range locks {
		s.Locks[key] = true
	}
	j.Locks = locks
	j.State = "checking"
	s.Mu.Unlock()
	report := func(p Progress) { p.TaskID = j.ID; s.Mu.Lock(); j.Progress = p; s.Mu.Unlock(); s.Report(p) }
	s.emit("state", nil)
	work := func() error {
		if e := s.RecoveryError(j.Root); e != nil {
			return e
		}
		if standalone {
			current, e := ScanSelected(j.Ctx, j.Root, j.Req.Plan.Selections[0], nil, s.Cache, report)
			if e != nil {
				return e
			}
			p, e := BuildPlan(j.Req.Plan.Source, current, j.Req.Plan.Selections, false)
			if e != nil {
				return e
			}
			if len(p.Actions) == 0 {
				return fmt.Errorf("目标内容相同，无需传输")
			}
			j.Skip = []string{}
			newCopy := map[string]*Entry{}
			for i := range p.Actions {
				a := &p.Actions[i]
				if a.Op == "copy" {
					newCopy[a.Path] = a.After
				}
			}
			for name, v := range p.Source {
				if v.Kind == "file" && newCopy[name] == nil {
					j.Skip = append(j.Skip, name)
				}
			}
			s.Mu.Lock()
			j.Req.Plan = p
			j.Copy = newCopy
			j.Summary = Summary(p)
			s.Mu.Unlock()
		} else {
			current, _, e := Scan(j.Ctx, j.Root, j.Req.Excludes, false, s.Config.Parallel, s.Cache, report)
			if e != nil {
				return e
			}
			expected := j.Req.Plan.Target
			if j.Req.Direction == "pull" {
				expected = j.Req.Plan.Source
			}
			if !Equivalent(Scope(current, j.Req.Plan.Selections), expected) {
				return fmt.Errorf("审批期间文件已变化，请重新申请")
			}
		}
		if j.Req.Direction == "push" {
			if e := Backup(j.Ctx, j.Root, j.Req.Plan, filepath.Join(s.Data, "backups", id), report); e != nil {
				return e
			}
			if e := VerifyTarget(j.Ctx, j.Root, j.Req.Plan, j.Req.Excludes, standalone, s.Cache, report); e != nil {
				return e
			}
			if e := createStage(s.Data, j.Root, id, j.Req.Plan); e != nil {
				return e
			}
		}
		if e := ContextError(j.Ctx); e != nil {
			return e
		}
		s.Mu.Lock()
		j.Grant = ID() + ID()
		j.State = "approved"
		j.Message = "已批准，等待传输"
		j.Touched = time.Now()
		s.Mu.Unlock()
		s.emit("state", nil)
		return nil
	}()
	if work != nil {
		s.Finish(j, "failed", work.Error())
	}
	return work
}
func (s *Service) authorized(id, grant, direction string) (*Job, error) {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	j := s.Jobs[id]
	if j == nil || (j.State != "approved" && j.State != "transferring" && j.State != "applying") || j.Req.Direction != direction || grant == "" || !hmac.Equal([]byte(grant), []byte(j.Grant)) || j.Ctx.Err() != nil {
		return nil, fmt.Errorf("传输尚未批准或授权已失效")
	}
	j.Touched = time.Now()
	return j, nil
}
func (s *Service) reserve(j *Job, names []string) error {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	if j.Applying || j.Ctx.Err() != nil {
		return ErrCancelled
	}
	for _, name := range names {
		if j.Active[name] {
			return fmt.Errorf("文件正在传输")
		}
	}
	for _, name := range names {
		j.Active[name] = true
	}
	j.Busy++
	j.State = "transferring"
	return nil
}
func (s *Service) release(j *Job, names []string) {
	s.Mu.Lock()
	for _, name := range names {
		delete(j.Active, name)
	}
	j.Busy--
	finish := j.Ctx.Err() != nil && j.Busy == 0 && !j.Applying
	s.Mu.Unlock()
	if finish {
		s.Finish(j, "cancelled", "操作已取消")
	}
}
func (s *Service) receive(w http.ResponseWriter, r *http.Request, id string, batch bool, sha string) error {
	j, e := s.authorized(id, r.Header.Get("X-Grant"), "push")
	if e != nil {
		return e
	}
	stage, e := StageDir(j.Root, id)
	if e != nil {
		return e
	}
	if batch {
		body, e := io.ReadAll(io.LimitReader(r.Body, 9*Chunk+1))
		if e != nil || len(body) < 4 || len(body) > 9*Chunk || Digest(body) != sha {
			return fmt.Errorf("批次校验失败")
		}
		header := int(binary.BigEndian.Uint32(body[:4]))
		if header < 1 || header > Chunk || header+4 > len(body) {
			return fmt.Errorf("批次清单无效")
		}
		var names []string
		if json.Unmarshal(body[4:4+header], &names) != nil || len(names) == 0 || len(names) > 256 {
			return fmt.Errorf("批次清单无效")
		}
		seen := map[string]bool{}
		offset := 4 + header
		contents := [][]byte{}
		hashes := []string{}
		for _, name := range names {
			expected := j.Copy[name]
			if seen[name] || expected == nil || expected.Size > 256*1024 {
				return fmt.Errorf("文件不在获批范围")
			}
			seen[name] = true
			end := int64(offset) + expected.Size
			if end > int64(len(body)) {
				return fmt.Errorf("批次长度无效")
			}
			content := body[offset:int(end)]
			hash := Digest(content)
			if !j.Req.Fast && hash != expected.Hash() {
				return fmt.Errorf("文件校验失败")
			}
			if _, e = Safe(stage, name); e != nil {
				return e
			}
			contents = append(contents, content)
			hashes = append(hashes, hash)
			offset = int(end)
		}
		if offset != len(body) {
			return fmt.Errorf("批次含多余数据")
		}
		if e = s.reserve(j, names); e != nil {
			return e
		}
		defer s.release(j, names)
		for i, name := range names {
			if e = ContextError(j.Ctx); e != nil {
				return e
			}
			file, _ := Safe(stage, name)
			if e = os.MkdirAll(filepath.Dir(file), 0700); e != nil {
				return e
			}
			tmp := file + ".partial"
			if e = os.WriteFile(tmp, contents[i], 0600); e != nil {
				return e
			}
			if e = replaceFile(tmp, file); e != nil {
				return e
			}
			s.received(j, name, file, hashes[i])
		}
		s.reply(w, r, 200, map[string]bool{"ok": true})
		return nil
	}
	name := r.URL.Query().Get("path")
	expected := j.Copy[name]
	if expected == nil || r.ContentLength != expected.Size || (!j.Req.Fast && sha != expected.Hash()) || (j.Req.Fast && sha != strings.Repeat("0", 64)) {
		return fmt.Errorf("文件与获批版本不一致")
	}
	file, e := Safe(stage, name)
	if e != nil {
		return e
	}
	if e = s.reserve(j, []string{name}); e != nil {
		return e
	}
	defer s.release(j, []string{name})
	if e = os.MkdirAll(filepath.Dir(file), 0700); e != nil {
		return e
	}
	tmp := file + ".partial"
	defer os.Remove(tmp)
	out, e := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
	if e != nil {
		return e
	}
	h := sha256.New()
	remaining := expected.Size
	buf := make([]byte, Chunk)
	for remaining > 0 {
		if e = ContextError(j.Ctx); e != nil {
			out.Close()
			return e
		}
		n, er := r.Body.Read(buf[:min(int64(len(buf)), remaining)])
		if n > 0 {
			if _, e = out.Write(buf[:n]); e != nil {
				out.Close()
				return e
			}
			h.Write(buf[:n])
			remaining -= int64(n)
		}
		if er != nil && remaining > 0 {
			out.Close()
			return fmt.Errorf("传输中断：%w", er)
		}
	}
	actual := hex.EncodeToString(h.Sum(nil))
	if !j.Req.Fast && actual != expected.Hash() {
		out.Close()
		return fmt.Errorf("文件校验失败")
	}
	if e = out.Sync(); e != nil {
		out.Close()
		return e
	}
	if e = out.Close(); e != nil {
		return e
	}
	if e = replaceFile(tmp, file); e != nil {
		return e
	}
	s.received(j, name, file, actual)
	s.reply(w, r, 200, map[string]any{"ok": true, "sha256": actual})
	return nil
}
func (s *Service) received(j *Job, name, file, hash string) {
	stamp, _ := entryIdentity(file)
	s.Mu.Lock()
	defer s.Mu.Unlock()
	entry := j.Req.Plan.Source[name]
	entry.SHA = HashPtr(hash)
	j.Req.Plan.Source[name] = entry
	j.Copy[name].SHA = entry.SHA
	j.Verified[name] = stamp
}
func (s *Service) send(w http.ResponseWriter, r *http.Request, id string) error {
	j, e := s.authorized(id, r.Header.Get("X-Grant"), "pull")
	if e != nil {
		return e
	}
	name := r.URL.Query().Get("path")
	expected := j.Copy[name]
	if expected == nil {
		return fmt.Errorf("文件不在获批范围")
	}
	file, e := Safe(j.Root, name)
	if e != nil {
		return e
	}
	fi, e := os.Stat(file)
	if e != nil || fi.Size() != expected.Size {
		return fmt.Errorf("发送文件已变化")
	}
	if e = s.reserve(j, []string{name}); e != nil {
		return e
	}
	defer s.release(j, []string{name})
	f, e := os.Open(file)
	if e != nil {
		return e
	}
	defer f.Close()
	w.Header().Set("Content-Length", strconv.FormatInt(expected.Size, 10))
	w.Header().Set("X-Proof", MAC(s.Key, r.Header.Get("X-Nonce")+"|200|"+expected.Hash()+"|"+s.Fingerprint))
	w.WriteHeader(200)
	buf := make([]byte, Chunk)
	for {
		if e = ContextError(j.Ctx); e != nil {
			return e
		}
		n, er := f.Read(buf)
		if n > 0 {
			if _, e = w.Write(buf[:n]); e != nil {
				return e
			}
		}
		if er == io.EOF {
			return nil
		}
		if er != nil {
			return er
		}
	}
}
func (s *Service) Commit(j *Job) error {
	s.Mu.Lock()
	if j.Busy > 0 || j.Applying {
		s.Mu.Unlock()
		return fmt.Errorf("文件仍在传输")
	}
	j.Applying = true
	j.State = "applying"
	j.Message = "正在校验并应用文件"
	s.Mu.Unlock()
	s.emit("state", nil)
	report := func(p Progress) { p.TaskID = j.ID; s.Mu.Lock(); j.Progress = p; s.Mu.Unlock(); s.Report(p) }
	verified := j.Verified
	if !j.Req.Fast {
		verified = nil
	}
	_, e := Apply(j.Ctx, j.Root, s.Data, j.ID, j.Req.Plan, j.Req.Excludes, j.Req.Kind != "project", verified, s.Cache, report)
	s.Mu.Lock()
	j.Applying = false
	s.Mu.Unlock()
	if e != nil {
		s.Finish(j, "failed", e.Error())
		return e
	}
	s.Finish(j, "complete", "同步完成，旧版本已保留")
	return nil
}
func (s *Service) Finish(j *Job, state, message string) {
	s.Mu.Lock()
	j.State = state
	j.Message = message
	j.Grant = ""
	j.Cancel()
	for _, key := range j.Locks {
		delete(s.Locks, key)
	}
	j.Locks = nil
	busy := j.Busy > 0 || j.Applying
	name := j.Req.Filename
	if j.Req.Kind == "single-directory" {
		name = j.Req.Directory
	}
	if j.Req.Kind == "project" {
		name = s.Config.Projects[j.Req.Project].Name
	}
	record := JobView{ID: j.ID, Name: name, State: state, Message: message, Kind: j.Req.Kind, Direction: j.Req.Direction, Requester: j.Req.Requester, Created: j.Created, Summary: j.Summary, Progress: j.Progress}
	found := false
	for i, v := range s.Completed {
		if v.ID == j.ID {
			s.Completed[i] = record
			found = true
			break
		}
	}
	if !found {
		s.Completed = append(s.Completed, record)
	}
	sort.Slice(s.Completed, func(i, j int) bool { return s.Completed[i].Created > s.Completed[j].Created })
	if len(s.Completed) > 100 {
		s.Completed = s.Completed[:100]
	}
	AtomicJSON(filepath.Join(s.Data, "incoming.json"), s.Completed)
	if !busy {
		j.Req.Plan = Plan{}
		j.Copy = nil
		j.Verified = nil
		j.Active = nil
	}
	s.Mu.Unlock()
	if !busy && j.Root != "" {
		cleanupStage(s.Data, j.Root, j.ID)
		folder := filepath.Join(s.Data, "backups", j.ID)
		if _, e := os.Stat(filepath.Join(folder, "journal.json")); os.IsNotExist(e) {
			os.RemoveAll(folder)
		}
	}
	s.Report(Progress{Phase: "idle"})
	s.emit("state", nil)
}
func (s *Service) Cancel(id string, reject bool) {
	s.Mu.Lock()
	j := s.Jobs[id]
	if j == nil || Terminal(j.State) {
		s.Mu.Unlock()
		return
	}
	j.Cancel()
	can := j.Busy == 0 && !j.Applying && j.State != "checking"
	s.Mu.Unlock()
	if can {
		state := "cancelled"
		if reject {
			state = "rejected"
		}
		s.Finish(j, state, "操作已取消")
	}
}
func (s *Service) maintain() {
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-ticker.C:
			s.Mu.Lock()
			expired := []*Job{}
			for nonce, t := range s.Nonces {
				if time.Since(t) > 130*time.Second {
					delete(s.Nonces, nonce)
				}
			}
			for id, j := range s.Jobs {
				if Terminal(j.State) && j.Busy == 0 && !j.Applying && time.Since(j.Touched) > 30*time.Minute {
					delete(s.Jobs, id)
					continue
				}
				if !Terminal(j.State) && !j.Applying && j.Busy == 0 && time.Since(j.Touched) > 10*time.Minute {
					expired = append(expired, j)
				}
			}
			for id, p := range s.Peers {
				if Now()-p.ConnectionSeen > 12 && p.Connected {
					p.Connected = false
					s.Peers[id] = p
					go s.emit("peer-disconnected", p)
				}
			}
			s.Mu.Unlock()
			for _, j := range expired {
				s.Cancel(j.ID, false)
			}
			s.emit("devices", nil)
		}
	}
}

// Stop admitting requests while changing a shared key; active work is never cancelled.
func (s *Service) BeginReconfigure() error {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	if s.Reconfiguring || s.Scanning > 0 || len(s.Locks) > 0 {
		return fmt.Errorf("请先结束当前任务")
	}
	for _, job := range s.Jobs {
		if !Terminal(job.State) {
			return fmt.Errorf("请先处理待审批申请")
		}
	}
	s.Reconfiguring = true
	return nil
}
func (s *Service) EndReconfigure() { s.Mu.Lock(); s.Reconfiguring = false; s.Mu.Unlock() }
