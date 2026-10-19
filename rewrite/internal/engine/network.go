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
	"errors"
	"fmt"
	"io"
	"lanprojectsync/internal/terminal"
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
func requestMAC(key []byte, method, route, timestamp, nonce, digest, grant, encoding string) string {
	return MAC(key, strings.Join([]string{method, route, timestamp, nonce, digest, grant, encoding}, "|"))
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
		serial, e := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
		if e != nil {
			return pair, "", e
		}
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
	AutoToken   string   `json:"auto_approval_token,omitempty"`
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
	BackupEnabled bool
	AutoApproved  bool
	ID            string
	Req           Request
	State         string
	Message       string
	Grant         string
	Root          string
	Created       float64
	Touched       time.Time
	Ctx           context.Context
	Cancel        context.CancelFunc
	Locks         []string
	Busy          int
	Applying      bool
	Active        map[string]bool
	Verified      map[string]string
	Copy          map[string]*Entry
	SourceStamps  map[string]string
	RangeStates   map[string]*parallelChunkState
	RangeActive   map[string]map[int64]bool
	Progress      Progress
	Summary       Metrics
	Skip          []string
	PausedBy      string
	Cancels       map[string]context.CancelFunc
}

func Terminal(state string) bool {
	return state == "complete" || state == "failed" || state == "rejected" || state == "cancelled" || state == "expired"
}

type JobView struct {
	CanAuthorize bool     `json:"can_authorize,omitempty"`
	AutoApproved bool     `json:"auto_approved,omitempty"`
	Outgoing     bool     `json:"outgoing,omitempty"`
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	State        string   `json:"state"`
	Message      string   `json:"message"`
	Kind         string   `json:"kind"`
	Direction    string   `json:"direction"`
	Requester    string   `json:"requester"`
	Created      float64  `json:"created"`
	Summary      Metrics  `json:"summary"`
	Progress     Progress `json:"progress"`
	PausedBy     string   `json:"paused_by,omitempty"`
	CanResume    bool     `json:"can_resume,omitempty"`
}
type Service struct {
	Mu             sync.Mutex
	Data           string
	Config         *Config
	Cache          *Cache
	Completed      []JobView
	Jobs           map[string]*Job
	Locks          map[string]bool
	Peers          map[string]Peer
	Closed         map[string]map[string]bool
	Nonces         map[string]time.Time
	AuthFailures   map[string]authFailure
	Key            []byte
	Fingerprint    string
	Listener       net.Listener
	Server         *http.Server
	Notify         func(string, any)
	Progress       Progress
	UDP            *net.UDPConn
	ctx            context.Context
	cancel         context.CancelFunc
	Legacy         string
	Reconfiguring  bool
	Scanning       int
	Updates        UpdateProvider
	JobSlots       chan struct{}
	BatchSlots     chan struct{}
	DataSlots      chan struct{}
	RemoteTerminal *terminal.Manager
}

type UpdateProvider interface {
	UpdateManifest() ([]byte, bool)
	ReadUpdateChunk(string, int) ([]byte, error)
}

func (s *Service) SetTerminal(manager *terminal.Manager) {
	s.Mu.Lock()
	s.RemoteTerminal = manager
	s.Mu.Unlock()
}

type authFailure struct {
	Started      time.Time
	BlockedUntil time.Time
	Count        int
}

const (
	maxActiveConnections  = 256
	maxRememberedNonces   = 250_000
	maxAuthFailureHosts   = 2_048
	maxAuthFailures       = 8
	nonceLifetime         = 130 * time.Second
	authFailureWindow     = time.Minute
	authBlockDuration     = time.Minute
	maxJSONBody           = int64(1 << 30)
	maxPendingPlanEntries = int64(6_000_000)
)

type connectionLimitListener struct {
	net.Listener
	slots chan struct{}
}

func (l *connectionLimitListener) Accept() (net.Conn, error) {
	for {
		conn, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		select {
		case l.slots <- struct{}{}:
			return &limitedConn{Conn: conn, release: func() { <-l.slots }}, nil
		default:
			_ = conn.Close()
		}
	}
}

type limitedConn struct {
	net.Conn
	once    sync.Once
	release func()
}

func (c *limitedConn) Close() error {
	err := c.Conn.Close()
	c.once.Do(c.release)
	return err
}

func NewService(data string, cfg *Config, cache *Cache, port int, discovery bool, notify func(string, any)) (*Service, error) {
	if cfg == nil || len(strings.TrimSpace(cfg.Code)) < 16 || len(strings.TrimSpace(cfg.Code)) > 128 {
		return nil, fmt.Errorf("设备配对码无效")
	}
	pair, fp, e := certificate(data)
	if e != nil {
		return nil, e
	}
	listener, e := net.Listen("tcp", fmt.Sprintf(":%d", port))
	if e != nil {
		return nil, fmt.Errorf("监听启动失败，请先关闭旧版：%w", e)
	}
	ctx, cancel := context.WithCancel(context.Background())
	s := &Service{Data: data, Config: cfg, Cache: cache, Jobs: map[string]*Job{}, Locks: map[string]bool{}, Peers: map[string]Peer{}, Closed: map[string]map[string]bool{}, Nonces: map[string]time.Time{}, Key: Key(cfg.Code), Fingerprint: fp, Notify: notify, ctx: ctx, cancel: cancel, JobSlots: make(chan struct{}, 1), BatchSlots: make(chan struct{}, 8), DataSlots: make(chan struct{}, 32)}
	if raw, err := os.ReadFile(filepath.Join(data, "incoming.json")); err == nil {
		json.Unmarshal(raw, &s.Completed)
	}
	limited := &connectionLimitListener{Listener: listener, slots: make(chan struct{}, maxActiveConnections)}
	s.Listener = tls.NewListener(limited, &tls.Config{Certificates: []tls.Certificate{pair}, MinVersion: tls.VersionTLS12})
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
	s.Mu.Lock()
	jobs := make([]*Job, 0, len(s.Jobs))
	for _, job := range s.Jobs {
		jobs = append(jobs, job)
	}
	s.Mu.Unlock()
	for _, job := range jobs {
		s.closeJobRanges(job)
	}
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
	return Info{ID: s.Config.ID, Name: s.Config.Name, Projects: ps, Parallel: s.Config.Parallel, Capabilities: map[string]bool{"compact_jobs": true, "idempotent_jobs": true, "fast_send": true, "batch_files": true, "phase_progress": true, "resume_large": true, "multipath": true, "parallel_chunks": true, "quick_sync": true, "batch_v2": true, "auto_approval": true, "remote_terminal": s.RemoteTerminal != nil && terminal.Supported()}, NetworkPaths: availableNetworkPaths()}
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
	if !makeDiscoveredPeerRoom(s.Peers, id) {
		s.Mu.Unlock()
		return
	}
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
	if int64(len(body)) > maxJSONBody {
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

func (s *Service) replyManifest(w http.ResponseWriter, r *http.Request, manifest Manifest, skipped []string) {
	raw, rawSize, err := writeManifestTemp(r.Context(), manifest, skipped)
	if err != nil {
		status := http.StatusInternalServerError
		if strings.Contains(err.Error(), "超过大小上限") {
			status = http.StatusRequestEntityTooLarge
		}
		s.reply(w, r, status, map[string]string{"error": "清单生成失败或过大"})
		return
	}
	defer func() { raw.Close(); os.Remove(raw.Name()) }()
	body := raw
	size := rawSize
	gzipSelected := false
	if strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") && rawSize > 4096 {
		compressed, compressedSize, gzipErr := gzipTemp(r.Context(), raw)
		if gzipErr != nil {
			s.reply(w, r, http.StatusInternalServerError, map[string]string{"error": "清单压缩失败"})
			return
		}
		if compressedSize < rawSize {
			body = compressed
			size = compressedSize
			gzipSelected = true
			defer func() { body.Close(); os.Remove(body.Name()) }()
		} else {
			compressed.Close()
			os.Remove(compressed.Name())
		}
	}
	digest, err := hashTempFileContext(r.Context(), body)
	if err != nil {
		s.reply(w, r, http.StatusInternalServerError, map[string]string{"error": "清单校验失败"})
		return
	}
	if _, err = body.Seek(0, io.SeekStart); err != nil {
		s.reply(w, r, http.StatusInternalServerError, map[string]string{"error": "清单读取失败"})
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if gzipSelected {
		w.Header().Set("Content-Encoding", "gzip")
	}
	w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
	w.Header().Set("X-Proof", MAC(s.Key, r.Header.Get("X-Nonce")+"|200|"+digest+"|"+s.Fingerprint))
	w.WriteHeader(http.StatusOK)
	_, _ = io.CopyBuffer(w, &contextReader{ctx: r.Context(), r: body}, make([]byte, Chunk))
}

func (s *Service) replyBytes(w http.ResponseWriter, r *http.Request, status int, body []byte) {
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.Header().Set("X-Proof", MAC(s.Key, r.Header.Get("X-Nonce")+"|"+strconv.Itoa(status)+"|"+Digest(body)+"|"+s.Fingerprint))
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

func (s *Service) rememberNonce(nonce string, now time.Time) error {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	if _, exists := s.Nonces[nonce]; exists {
		return errors.New("拒绝重复请求")
	}
	if len(s.Nonces) >= maxRememberedNonces {
		return errors.New("请求过于频繁，请稍后重试")
	}
	s.Nonces[nonce] = now
	return nil
}

func (s *Service) pruneNoncesLocked(now time.Time) {
	for nonce, created := range s.Nonces {
		if now.Sub(created) > nonceLifetime {
			delete(s.Nonces, nonce)
		}
	}
}

func (s *Service) authBlocked(host string, now time.Time) bool {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	f, ok := s.AuthFailures[host]
	if !ok {
		return false
	}
	if f.BlockedUntil.After(now) {
		return true
	}
	if now.Sub(f.Started) > authFailureWindow {
		delete(s.AuthFailures, host)
	}
	return false
}

func (s *Service) recordAuthFailure(host string, now time.Time) {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	if s.AuthFailures == nil {
		s.AuthFailures = make(map[string]authFailure)
	}
	f, ok := s.AuthFailures[host]
	if !ok || now.Sub(f.Started) > authFailureWindow {
		if len(s.AuthFailures) >= maxAuthFailureHosts {
			for address, previous := range s.AuthFailures {
				if now.Sub(previous.Started) > authFailureWindow && !previous.BlockedUntil.After(now) {
					delete(s.AuthFailures, address)
				}
			}
			if len(s.AuthFailures) >= maxAuthFailureHosts {
				return
			}
		}
		f = authFailure{Started: now}
	}
	f.Count++
	if f.Count >= maxAuthFailures {
		f.BlockedUntil = now.Add(authBlockDuration)
	}
	s.AuthFailures[host] = f
}

func (s *Service) clearAuthFailure(host string) {
	s.Mu.Lock()
	delete(s.AuthFailures, host)
	s.Mu.Unlock()
}

func (s *Service) pruneAuthFailuresLocked(now time.Time) {
	for host, failure := range s.AuthFailures {
		if now.Sub(failure.Started) > authFailureWindow && !failure.BlockedUntil.After(now) {
			delete(s.AuthFailures, host)
		}
	}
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
	if _, err := hex.DecodeString(nonce); err != nil {
		fail(fmt.Errorf("认证随机数无效"))
		return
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
		return
	}
	proof := requestMAC(s.Key, r.Method, r.URL.RequestURI(), r.Header.Get("X-Time"), nonce, sha, r.Header.Get("X-Grant"), r.Header.Get("Content-Encoding"))
	if !hmac.Equal([]byte(proof), []byte(r.Header.Get("X-Auth"))) {
		s.recordAuthFailure(host, time.Now())
		s.reply(w, r, 403, map[string]string{"error": "配对码不一致"})
		return
	}
	s.clearAuthFailure(host)
	if err := s.rememberNonce(nonce, time.Now()); err != nil {
		fail(err)
		return
	}
	route := r.URL.Path
	parts := strings.Split(strings.Trim(route, "/"), "/")
	if route == "/jobs" {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			http.Error(w, "请求方法无效", http.StatusMethodNotAllowed)
			return
		}
		select {
		case s.JobSlots <- struct{}{}:
			defer func() { <-s.JobSlots }()
		case <-r.Context().Done():
			return
		case <-s.ctx.Done():
			return
		}
	}
	if r.Method == "PUT" && len(parts) == 3 && parts[0] == "jobs" && (parts[2] == "file" || parts[2] == "batch") {
		if e := s.receive(w, r, parts[1], parts[2] == "batch", sha); e != nil {
			fail(e)
		}
		return
	}
	if route == "/jobs" && r.Method == http.MethodPost {
		encoding := strings.TrimSpace(strings.ToLower(r.Header.Get("Content-Encoding")))
		if encoding != "" && encoding != "gzip" {
			fail(fmt.Errorf("不支持的请求压缩格式"))
			return
		}
		req, decodeErr := decodeJobRequest(r.Context(), r.Body, encoding, sha)
		if decodeErr != nil {
			fail(decodeErr)
			return
		}
		id, requestErr := s.Request(req)
		if requestErr != nil {
			fail(requestErr)
			return
		}
		s.reply(w, r, 200, map[string]string{"id": id, "state": "waiting"})
		return
	}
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
	body, e := io.ReadAll(io.LimitReader(r.Body, limit+1))
	if e != nil || int64(len(body)) > limit || Digest(body) != sha {
		fail(fmt.Errorf("请求校验失败"))
		return
	}
	encoding := strings.TrimSpace(strings.ToLower(r.Header.Get("Content-Encoding")))
	if encoding != "" && (route != "/jobs" || encoding != "gzip") {
		fail(fmt.Errorf("不支持的请求压缩格式"))
		return
	}
	if encoding == "gzip" {
		gz, e := gzip.NewReader(bytes.NewReader(body))
		if e != nil {
			fail(e)
			return
		}
		body, e = io.ReadAll(io.LimitReader(gz, maxJSONBody+1))
		gz.Close()
		if e != nil || int64(len(body)) > maxJSONBody {
			fail(fmt.Errorf("清单解压失败或过大"))
			return
		}
	}
	switch {
	case route == "/terminal" && r.Method == http.MethodPost:
		s.Mu.Lock()
		manager := s.RemoteTerminal
		s.Mu.Unlock()
		if manager == nil {
			fail(fmt.Errorf("此版本不支持远程终端"))
			return
		}
		var cmd terminal.Command
		if json.Unmarshal(body, &cmd) != nil {
			fail(fmt.Errorf("终端请求格式无效"))
			return
		}
		cwd := ""
		if cmd.Op == "create" {
			if cmd.Project == "" {
				cwd, _ = os.UserHomeDir()
			} else {
				s.Mu.Lock()
				project, ok := s.Config.Projects[cmd.Project]
				s.Mu.Unlock()
				if !ok {
					fail(fmt.Errorf("项目不存在"))
					return
				}
				cwd = project.Path
				if cmd.Name == "" {
					cmd.Name = project.Name
				}
			}
		}
		result, err := manager.Remote(r.Context(), cmd, cwd)
		if err != nil {
			fail(err)
			return
		}
		s.reply(w, r, 200, result)
	case route == "/updates/manifest" && r.Method == "GET":
		if s.Updates == nil {
			fail(fmt.Errorf("此设备没有可分享的更新"))
			return
		}
		envelope, ok := s.Updates.UpdateManifest()
		if !ok || len(envelope) == 0 || len(envelope) > 256*1024 {
			fail(fmt.Errorf("此设备没有可分享的更新"))
			return
		}
		s.reply(w, r, 200, map[string]json.RawMessage{"manifest": envelope})
	case route == "/updates/chunk" && r.Method == "GET":
		if s.Updates == nil {
			fail(fmt.Errorf("此设备没有可分享的更新"))
			return
		}
		index, parseErr := strconv.Atoi(r.URL.Query().Get("index"))
		if parseErr != nil || index < 0 {
			fail(fmt.Errorf("更新分块序号无效"))
			return
		}
		data, readErr := s.Updates.ReadUpdateChunk(r.URL.Query().Get("manifest"), index)
		if readErr != nil {
			s.reply(w, r, 404, map[string]string{"error": readErr.Error()})
			return
		}
		if len(data) > Chunk {
			fail(fmt.Errorf("更新分块过大"))
			return
		}
		s.replyBytes(w, r, 200, data)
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
	case route == "/progress" && r.Method == "GET":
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
		m, skipped, e := Scan(r.Context(), project.Path, rules, r.URL.Query().Get("quick") == "1", s.Config.Parallel, s.Cache, s.Report)
		if e != nil {
			fail(e)
			return
		}
		s.Report(Progress{Phase: "plan"})
		s.replyManifest(w, r, m, skipped)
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
			if r.Method != http.MethodPost {
				w.Header().Set("Allow", http.MethodPost)
				http.Error(w, "请求方法无效", http.StatusMethodNotAllowed)
				return
			}
			s.Cancel(id, false)
			s.reply(w, r, 200, map[string]bool{"ok": true})
		case "pause", "resume":
			if r.Method != http.MethodPost {
				w.Header().Set("Allow", http.MethodPost)
				http.Error(w, "请求方法无效", http.StatusMethodNotAllowed)
				return
			}
			grant := r.Header.Get("X-Grant")
			if grant == "" {
				fail(fmt.Errorf("传输授权已失效"))
				return
			}
			if e = s.SetPaused(id, "", grant, parts[2] == "pause"); e != nil {
				fail(e)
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
				fail(fmt.Errorf("失败信息无效"))
				return
			}
			if e = s.FailAuthorized(id, r.Header.Get("X-Grant"), payload.Message); e != nil {
				fail(e)
				return
			}
			s.reply(w, r, 200, map[string]bool{"ok": true})
		case "file":
			if r.Method != http.MethodGet {
				w.Header().Set("Allow", http.MethodGet)
				http.Error(w, "请求方法无效", http.StatusMethodNotAllowed)
				return
			}
			if e = s.send(w, r, id); e != nil {
				fail(e)
			}
		case "offset":
			if r.Method != http.MethodGet {
				w.Header().Set("Allow", http.MethodGet)
				http.Error(w, "请求方法无效", http.StatusMethodNotAllowed)
				return
			}
			state, offsetErr := s.resumeOffset(id, r.Header.Get("X-Grant"), r.URL.Query().Get("path"))
			if offsetErr != nil {
				fail(offsetErr)
				return
			}
			s.reply(w, r, 200, state)
		case "chunks":
			if r.Method != http.MethodGet {
				w.Header().Set("Allow", http.MethodGet)
				http.Error(w, "请求方法无效", http.StatusMethodNotAllowed)
				return
			}
			state, stateErr := s.parallelChunkStatus(id, r.Header.Get("X-Grant"), r.URL.Query().Get("path"))
			if stateErr != nil {
				fail(stateErr)
				return
			}
			s.reply(w, r, 200, state)
		case "commit":
			if r.Method != http.MethodPost {
				w.Header().Set("Allow", http.MethodPost)
				http.Error(w, "请求方法无效", http.StatusMethodNotAllowed)
				return
			}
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
			if r.Method != http.MethodPost {
				w.Header().Set("Allow", http.MethodPost)
				http.Error(w, "请求方法无效", http.StatusMethodNotAllowed)
				return
			}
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
	return int64(len(plan.Source)) + int64(len(plan.Target)) + int64(len(plan.Actions))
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

func (s *Service) Request(req Request) (string, error) {
	if req.AutoToken != "" && !validApprovalToken(req.AutoToken) {
		return "", fmt.Errorf("自动批准凭据无效")
	}
	if len(req.Requester) > 240 || len(req.RequesterID) > 64 || len(req.RequestID) > 32 || len(req.Project) > 128 || len(req.Kind) > 32 || len(req.Filename) > 1024 || len(req.Directory) > 1024 || len(req.PlanFormat) > 32 || len(req.Excludes) > 256 {
		return "", fmt.Errorf("申请信息过长")
	}
	for _, rule := range req.Excludes {
		if len(rule) > 512 {
			return "", fmt.Errorf("排除规则过长")
		}
	}
	if req.Direction != "push" && req.Direction != "pull" {
		return "", fmt.Errorf("方向无效")
	}
	if e := normalizeWirePlan(&req.Plan); e != nil {
		return "", e
	}
	incomingWeight := planEntryWeight(req.Plan)
	if req.PlanFormat == "compact-v1" {
		incomingWeight = int64(len(req.Plan.Source)+len(req.Plan.Target)) * 2
	}
	if incomingWeight > maxPendingPlanEntries {
		return "", fmt.Errorf("待处理清单过大")
	}
	s.Mu.Lock()
	preflightWeight := s.retainedPlanEntriesLocked()
	s.Mu.Unlock()
	if preflightWeight+incomingWeight > maxPendingPlanEntries {
		return "", fmt.Errorf("待处理传输过多，请先完成或取消现有任务")
	}
	if req.PlanFormat == "compact-v1" {
		p, e := BuildPlanMode(req.Plan.Source, req.Plan.Target, req.Plan.Selections, req.Plan.Mirror, req.Plan.Quick)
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
	if req.Plan.Quick && req.Kind != "project" {
		return "", fmt.Errorf("快速检查请求无效")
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
	if s.retainedPlanEntriesLocked()+planEntryWeight(req.Plan) > maxPendingPlanEntries {
		s.Mu.Unlock()
		return "", fmt.Errorf("待处理传输过多，请先完成或取消现有任务")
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
	j := &Job{ID: ID(), Req: req, State: "waiting", Message: "等待对端批准", Root: root, Created: Now(), Touched: time.Now(), Ctx: ctx, Cancel: cancel, Active: map[string]bool{}, RangeStates: map[string]*parallelChunkState{}, RangeActive: map[string]map[int64]bool{}, Cancels: map[string]context.CancelFunc{}, Verified: map[string]string{}, Copy: map[string]*Entry{}, Summary: Summary(req.Plan)}
	for i := range j.Req.Plan.Actions {
		a := &j.Req.Plan.Actions[i]
		if a.Op == "copy" {
			j.Copy[a.Path] = a.After
		}
	}
	s.Jobs[j.ID] = j
	automatic := s.autoAuthorizedLocked(req, root)
	j.AutoApproved = automatic
	s.Mu.Unlock()
	if automatic {
		s.emit("state", nil)
		go func() {
			if err := s.approve(j.ID, "", true); err != nil {
				s.Mu.Lock()
				waiting := j.State == "waiting"
				if waiting {
					j.AutoApproved = false
				}
				s.Mu.Unlock()
				if waiting {
					s.emit("incoming", j.ID)
				}
			}
		}()
		return j.ID, nil
	}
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
	out := map[string]any{"id": id, "state": j.State, "message": j.Message, "grant": j.Grant, "direction": j.Req.Direction, "project": j.Req.Project, "created": j.Created, "apply_progress": j.Progress, "paused_by": j.PausedBy}
	if (j.State == "approved" || j.State == "paused") && j.Req.Kind == "single-directory" {
		out["skip_paths"] = j.Skip
	}
	return out, nil
}

// SetPaused enforces that the actor who paused a job is the only actor who can
// resume it. A blank grant identifies the receiving device; a valid grant
// identifies the requester on the other device.
func (s *Service) SetPaused(id, actor, grant string, pause bool) error {
	s.Mu.Lock()
	j := s.Jobs[id]
	if j == nil || (j.State != "approved" && j.State != "transferring" && j.State != "paused") {
		s.Mu.Unlock()
		return fmt.Errorf("当前阶段不能暂停或继续")
	}
	if grant != "" {
		if !hmac.Equal([]byte(grant), []byte(j.Grant)) || j.Grant == "" {
			s.Mu.Unlock()
			return fmt.Errorf("传输授权已失效")
		}
		actor = j.Req.RequesterID
	} else if actor == "" || actor != s.Config.ID {
		s.Mu.Unlock()
		return fmt.Errorf("操作方无效")
	}
	if pause {
		if j.PausedBy != "" {
			if j.PausedBy == actor {
				s.Mu.Unlock()
				return nil
			}
			s.Mu.Unlock()
			return fmt.Errorf("对方已暂停，只能由暂停方继续")
		}
		j.PausedBy = actor
		j.State = "paused"
		j.Message = "传输已暂停"
		j.Touched = time.Now()
		cancels := make([]context.CancelFunc, 0, len(j.Cancels))
		for _, cancel := range j.Cancels {
			cancels = append(cancels, cancel)
		}
		s.Mu.Unlock()
		for _, cancel := range cancels {
			cancel()
		}
	} else {
		if j.PausedBy == "" {
			s.Mu.Unlock()
			return nil
		}
		if j.PausedBy != actor {
			s.Mu.Unlock()
			return fmt.Errorf("只有暂停的一方可以继续")
		}
		j.PausedBy = ""
		if j.Busy > 0 {
			j.State = "transferring"
		} else {
			j.State = "approved"
		}
		j.Message = "继续传输"
		j.Touched = time.Now()
		s.Mu.Unlock()
	}
	s.emit("state", nil)
	return nil
}

func (s *Service) FailAuthorized(id, grant, message string) error {
	s.Mu.Lock()
	j := s.Jobs[id]
	if j == nil || Terminal(j.State) || grant == "" || !hmac.Equal([]byte(grant), []byte(j.Grant)) {
		s.Mu.Unlock()
		return fmt.Errorf("传输授权已失效")
	}
	s.Mu.Unlock()
	message = strings.TrimSpace(message)
	if message == "" {
		message = "传输失败"
	}
	if len(message) > 512 {
		message = message[:512]
	}
	s.Finish(j, "failed", message)
	return nil
}

func (s *Service) trackRequest(j *Job, r *http.Request) (*http.Request, func()) {
	ctx, cancel := context.WithCancel(r.Context())
	id := ID()
	s.Mu.Lock()
	if j.Cancels == nil {
		j.Cancels = make(map[string]context.CancelFunc)
	}
	j.Cancels[id] = cancel
	paused := j.PausedBy != "" || Terminal(j.State)
	s.Mu.Unlock()
	if paused {
		cancel()
	}
	return r.WithContext(ctx), func() {
		cancel()
		s.Mu.Lock()
		delete(j.Cancels, id)
		s.Mu.Unlock()
	}
}

func (s *Service) PathLocks(root, name string) []string {
	target, _ := filepath.Abs(filepath.Join(root, filepath.FromSlash(name)))
	keys := []string{"@path:" + strings.ToLower(filepath.Clean(target))}
	return keys
}

// Caller holds Mu. Parent and child destinations cannot be written concurrently.
func (s *Service) PathLocked(key string) bool {
	if s.Locks[key] {
		return true
	}
	if !strings.HasPrefix(key, "@path:") {
		return false
	}
	path := strings.TrimPrefix(key, "@path:")
	for held := range s.Locks {
		if !strings.HasPrefix(held, "@path:") {
			continue
		}
		other := strings.TrimPrefix(held, "@path:")
		if strings.HasPrefix(path, other+string(os.PathSeparator)) || strings.HasPrefix(other, path+string(os.PathSeparator)) {
			return true
		}
	}
	return false
}
func (s *Service) releaseLocksLocked(j *Job) {
	for _, key := range j.Locks {
		delete(s.Locks, key)
	}
	j.Locks = nil
}
func (s *Service) Approve(id, destination string) error {
	return s.approve(id, destination, false)
}
func (s *Service) approve(id, destination string, automatic bool) error {
	s.Mu.Lock()
	j := s.Jobs[id]
	if j == nil || j.State != "waiting" {
		s.Mu.Unlock()
		return fmt.Errorf("申请已失效")
	}
	if automatic && !s.autoAuthorizedLocked(j.Req, j.Root) {
		s.Mu.Unlock()
		return fmt.Errorf("自动批准授权已失效")
	}
	standalone := j.Req.Kind != "project"
	locks := append([]string{j.Req.Project}, s.PathLocks(j.Root, "")...)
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
		if s.PathLocked(key) {
			s.Mu.Unlock()
			return fmt.Errorf("目标路径正在使用，请稍后批准")
		}
	}
	for _, key := range locks {
		s.Locks[key] = true
	}
	j.Locks = locks
	j.State = "checking"
	j.BackupEnabled = s.Config.BackupEnabled
	j.Busy++ // Preparation owns the destination until all reads and staging work stop.
	s.Mu.Unlock()
	defer s.release(j, nil)
	report := func(p Progress) { p.TaskID = j.ID; s.Mu.Lock(); j.Progress = p; s.Mu.Unlock(); s.Report(p) }
	s.emit("state", nil)
	work := func() error {
		if e := s.RecoveryError(j.Root); e != nil {
			return e
		}
		if standalone {
			metadata := !j.BackupEnabled && j.Req.Fast
			current, e := ScanSelectedMode(j.Ctx, j.Root, j.Req.Plan.Selections[0], nil, s.Cache, report, metadata)
			if e != nil {
				return e
			}
			p, e := BuildPlanMode(j.Req.Plan.Source, current, j.Req.Plan.Selections, false, metadata)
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
		} else if !j.Req.Plan.Quick {
			// Quick destinations are checked once below before staging; pull
			// sources are bound to their identity on first read.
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
			if e := prepareBackup(j.Ctx, j.Root, j.Req.Plan, filepath.Join(s.Data, "backups", id), report, j.BackupEnabled); e != nil {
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
		if j.Ctx.Err() != nil || Terminal(j.State) {
			s.Mu.Unlock()
			return ErrCancelled
		}
		j.Grant = ID() + ID()
		j.State = "approved"
		j.Message = "已批准，等待传输"
		j.Touched = time.Now()
		s.Mu.Unlock()
		s.emit("state", nil)
		return nil
	}()
	if work != nil {
		if j.Ctx.Err() != nil {
			s.Finish(j, "cancelled", ErrCancelled.Error())
		} else {
			s.Finish(j, "failed", work.Error())
		}
	}
	return work
}
func (s *Service) authorized(id, grant, direction string) (*Job, error) {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	j := s.Jobs[id]
	if j != nil && j.PausedBy != "" {
		return nil, ErrPaused
	}
	if j == nil || (j.State != "approved" && j.State != "transferring" && j.State != "applying") || j.Req.Direction != direction || grant == "" || !hmac.Equal([]byte(grant), []byte(j.Grant)) || j.Ctx.Err() != nil {
		return nil, fmt.Errorf("传输尚未批准或授权已失效")
	}
	j.Touched = time.Now()
	return j, nil
}
func (s *Service) reserve(j *Job, names []string) error {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	if j.PausedBy != "" {
		return ErrPaused
	}
	if j.Applying || j.Ctx.Err() != nil {
		return ErrCancelled
	}
	for _, name := range names {
		if j.Active[name] {
			return fmt.Errorf("文件正在传输")
		}
		if len(j.RangeActive[name]) > 0 {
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

func (s *Service) reserveRange(j *Job, name string, offset int64) error {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	if j.PausedBy != "" {
		return ErrPaused
	}
	if j.Applying || j.Ctx.Err() != nil {
		return ErrCancelled
	}
	if j.Active[name] {
		return fmt.Errorf("文件正在以单路方式传输")
	}
	if j.RangeActive == nil {
		j.RangeActive = map[string]map[int64]bool{}
	}
	if j.RangeActive[name] == nil {
		j.RangeActive[name] = map[int64]bool{}
	}
	if j.RangeActive[name][offset] {
		return fmt.Errorf("文件分块正在传输")
	}
	j.RangeActive[name][offset] = true
	j.Busy++
	j.State = "transferring"
	return nil
}

func (s *Service) releaseRange(j *Job, name string, offset int64) {
	s.Mu.Lock()
	if chunks := j.RangeActive[name]; chunks != nil {
		delete(chunks, offset)
		if len(chunks) == 0 {
			delete(j.RangeActive, name)
		}
	}
	j.Busy--
	finish := j.Ctx.Err() != nil && j.Busy == 0 && !j.Applying
	s.Mu.Unlock()
	if finish {
		s.Finish(j, "cancelled", "操作已取消")
	}
}

func (s *Service) rangeState(j *Job, name string) *parallelChunkState {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	if j.RangeStates == nil {
		j.RangeStates = map[string]*parallelChunkState{}
	}
	state := j.RangeStates[name]
	if state == nil {
		state = &parallelChunkState{}
		j.RangeStates[name] = state
	}
	return state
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
	r, untrack := s.trackRequest(j, r)
	defer untrack()
	select {
	case s.DataSlots <- struct{}{}:
		defer func() { <-s.DataSlots }()
	case <-r.Context().Done():
		return ContextError(r.Context())
	}
	stage, e := StageDir(j.Root, id)
	if e != nil {
		return e
	}
	stageRoot, e := OpenSafeRoot(stage)
	if e != nil {
		return e
	}
	defer stageRoot.Close()
	if !batch && r.URL.Query().Has("offset") {
		if r.URL.Query().Get("range") == "1" {
			return s.receiveParallelChunk(w, r, j, stageRoot, sha)
		}
		return s.receiveResumeChunk(w, r, j, stageRoot, sha)
	}
	if batch {
		select {
		case s.BatchSlots <- struct{}{}:
			defer func() { <-s.BatchSlots }()
		case <-r.Context().Done():
			return ContextError(r.Context())
		}
		maxFiles, maxFileBytes := batchLimits(r.URL.Query().Get("v") == "2")
		var body []byte
		if r.ContentLength >= 4 && r.ContentLength <= 9*Chunk {
			body = make([]byte, int(r.ContentLength))
			_, e = io.ReadFull(r.Body, body)
		} else {
			return fmt.Errorf("批次长度无效")
		}
		if e != nil || len(body) < 4 || len(body) > 9*Chunk || Digest(body) != sha {
			return fmt.Errorf("批次校验失败")
		}
		header := int(binary.BigEndian.Uint32(body[:4]))
		if header < 1 || header > Chunk || header+4 > len(body) {
			return fmt.Errorf("批次清单无效")
		}
		var names []string
		if json.Unmarshal(body[4:4+header], &names) != nil || len(names) == 0 || len(names) > maxFiles {
			return fmt.Errorf("批次清单无效")
		}
		seen := map[string]bool{}
		offset := 4 + header
		contents := [][]byte{}
		hashes := []string{}
		for _, name := range names {
			s.Mu.Lock()
			expected := j.Copy[name]
			if expected != nil {
				copyOfExpected := *expected
				expected = &copyOfExpected
			}
			s.Mu.Unlock()
			if seen[name] || expected == nil || expected.Size < 0 || expected.Size > maxFileBytes {
				return fmt.Errorf("文件不在获批范围")
			}
			seen[name] = true
			end := int64(offset) + expected.Size
			if end > int64(len(body)) {
				return fmt.Errorf("批次长度无效")
			}
			content := body[offset:int(end)]
			hash := Digest(content)
			if !(j.Req.Fast || j.Req.Plan.Quick) && hash != expected.Hash() {
				return fmt.Errorf("文件校验失败")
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
		// Four batches and at most four writers each bound memory and disk work.
		// Each file still reaches stable storage before acknowledging its batch.
		workerCtx, cancel := context.WithCancel(r.Context())
		defer cancel()
		s.Mu.Lock()
		limit := max(1, s.Config.Parallel)
		workers := min(4, max(1, limit/min(4, limit)))
		s.Mu.Unlock()
		indices := make(chan int)
		var wg sync.WaitGroup
		var failureMu sync.Mutex
		var failure error
		for i := 0; i < min(workers, len(names)); i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for index := range indices {
					if ContextError(workerCtx) != nil {
						continue
					}
					if err := RootWrite(workerCtx, stageRoot, names[index], bytes.NewReader(contents[index]), 0600); err != nil {
						failureMu.Lock()
						if failure == nil {
							failure = err
							cancel()
						}
						failureMu.Unlock()
						continue
					}
					s.received(j, names[index], hashes[index], stageRoot)
				}
			}()
		}
		for i := range names {
			select {
			case indices <- i:
			case <-workerCtx.Done():
				break
			}
			if workerCtx.Err() != nil {
				break
			}
		}
		close(indices)
		wg.Wait()
		if failure != nil {
			return failure
		}
		if err := ContextError(r.Context()); err != nil {
			return err
		}
		s.reply(w, r, 200, map[string]bool{"ok": true})
		return nil
	}
	name := r.URL.Query().Get("path")
	expected := j.Copy[name]
	if expected == nil || r.ContentLength != expected.Size || (!(j.Req.Fast || j.Req.Plan.Quick) && sha != expected.Hash()) || ((j.Req.Fast || j.Req.Plan.Quick) && sha != strings.Repeat("0", 64)) {
		return fmt.Errorf("文件与获批版本不一致")
	}
	local, e := RootSafe(stageRoot, name)
	if e != nil {
		return e
	}
	if dir := filepath.Dir(local); dir != "." {
		if e = stageRoot.MkdirAll(dir, 0700); e != nil {
			return e
		}
	}
	if e = s.reserve(j, []string{name}); e != nil {
		return e
	}
	defer s.release(j, []string{name})
	tmp := rootTempName(local)
	defer stageRoot.Remove(tmp)
	out, e := stageRoot.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return e
	}
	h := sha256.New()
	remaining := expected.Size
	buffer := hashBuffers.Get().(*[]byte)
	defer hashBuffers.Put(buffer)
	buf := *buffer
	writer, releaseWriter := bufferedTransferWriter(out)
	defer releaseWriter()
	for remaining > 0 {
		if e = ContextError(r.Context()); e != nil {
			out.Close()
			return e
		}
		n, er := r.Body.Read(buf[:min(int64(len(buf)), remaining)])
		if n > 0 {
			if _, e = writer.Write(buf[:n]); e != nil {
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
	if !(j.Req.Fast || j.Req.Plan.Quick) && actual != expected.Hash() {
		out.Close()
		return fmt.Errorf("文件校验失败")
	}
	if e = writer.Flush(); e != nil {
		out.Close()
		return e
	}
	if e = out.Sync(); e != nil {
		out.Close()
		return e
	}
	if e = out.Close(); e != nil {
		return e
	}
	if e = stageRoot.Rename(tmp, local); e != nil {
		return e
	}
	s.received(j, name, actual, stageRoot)
	s.reply(w, r, 200, map[string]any{"ok": true, "sha256": actual})
	return nil
}
func (s *Service) received(j *Job, name, hash string, root *os.Root) {
	stamp, stampErr := rootEntryIdentity(root, name)
	s.Mu.Lock()
	defer s.Mu.Unlock()
	entry := j.Req.Plan.Source[name]
	entry.SHA = HashPtr(hash)
	j.Req.Plan.Source[name] = entry
	j.Copy[name].SHA = entry.SHA
	if stampErr == nil {
		j.Verified[name] = stamp
	} else {
		delete(j.Verified, name)
	}
}
func (s *Service) send(w http.ResponseWriter, r *http.Request, id string) error {
	j, e := s.authorized(id, r.Header.Get("X-Grant"), "pull")
	if e != nil {
		return e
	}
	r, untrack := s.trackRequest(j, r)
	defer untrack()
	select {
	case s.DataSlots <- struct{}{}:
		defer func() { <-s.DataSlots }()
	case <-r.Context().Done():
		return ContextError(r.Context())
	}
	name := r.URL.Query().Get("path")
	expected := j.Copy[name]
	if expected == nil {
		return fmt.Errorf("文件不在获批范围")
	}
	if r.URL.Query().Has("offset") {
		if r.URL.Query().Get("range") == "1" {
			return s.sendParallelChunk(w, r, j, name, expected)
		}
		return s.sendResumeChunk(w, r, j, name, expected)
	}
	projectRoot, e := OpenSafeRoot(j.Root)
	if e != nil {
		return e
	}
	defer projectRoot.Close()
	local, e := RootSafe(projectRoot, name)
	if e != nil {
		return e
	}
	if e = s.reserve(j, []string{name}); e != nil {
		return e
	}
	defer s.release(j, []string{name})
	f, e := projectRoot.Open(local)
	if e != nil {
		return e
	}
	defer f.Close()
	fi, e := f.Stat()
	if e != nil || !fi.Mode().IsRegular() || fi.Size() != expected.Size {
		return fmt.Errorf("发送文件已变化")
	}
	if j.Req.Plan.Quick {
		if e := s.checkQuickSource(j, projectRoot, f, name); e != nil {
			return e
		}
		w.Header().Set("X-LPS-Size", strconv.FormatInt(expected.Size, 10))
		w.Header().Set("Trailer", "X-Proof")
		w.WriteHeader(http.StatusOK)
		hash := sha256.New()
		n, err := io.CopyBuffer(w, io.TeeReader(&contextReader{ctx: r.Context(), r: io.LimitReader(f, expected.Size)}, hash), make([]byte, Chunk))
		if err != nil {
			return err
		}
		if n != expected.Size {
			return io.ErrUnexpectedEOF
		}
		if err := s.checkQuickSource(j, projectRoot, f, name); err != nil {
			return err
		}
		actual := hex.EncodeToString(hash.Sum(nil))
		w.Header().Set("X-Proof", MAC(s.Key, r.Header.Get("X-Nonce")+"|200|"+actual+"|"+s.Fingerprint))
		return nil
	}
	w.Header().Set("Content-Length", strconv.FormatInt(expected.Size, 10))
	w.Header().Set("X-Proof", MAC(s.Key, r.Header.Get("X-Nonce")+"|200|"+expected.Hash()+"|"+s.Fingerprint))
	w.WriteHeader(200)
	buf := make([]byte, Chunk)
	for {
		if e = ContextError(r.Context()); e != nil {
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

func (s *Service) sendResumeChunk(w http.ResponseWriter, r *http.Request, j *Job, name string, expected *Entry) error {
	offset, offsetErr := strconv.ParseInt(r.URL.Query().Get("offset"), 10, 64)
	total, totalErr := strconv.ParseInt(r.URL.Query().Get("total"), 10, 64)
	if expected == nil || expected.Kind != "file" || expected.Size < resumeChunkBytes || offsetErr != nil || totalErr != nil || total != expected.Size || offset < 0 || offset >= total || offset%resumeChunkBytes != 0 {
		return fmt.Errorf("续传分块位置无效")
	}
	length := min(int64(resumeChunkBytes), total-offset)
	if err := s.reserve(j, []string{name}); err != nil {
		return err
	}
	defer s.release(j, []string{name})
	projectRoot, err := OpenSafeRoot(j.Root)
	if err != nil {
		return err
	}
	defer projectRoot.Close()
	local, err := RootSafe(projectRoot, name)
	if err != nil {
		return err
	}
	file, err := projectRoot.Open(local)
	if err != nil {
		return err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() != expected.Size {
		if err != nil {
			return err
		}
		return fmt.Errorf("发送文件已变化")
	}
	if j.Req.Plan.Quick {
		if err := s.checkQuickSource(j, projectRoot, file, name); err != nil {
			return err
		}
	}
	chunk := make([]byte, int(length))
	n, err := file.ReadAt(chunk, offset)
	if err != nil && !(err == io.EOF && int64(n) == length) {
		return err
	}
	if int64(n) != length {
		return io.ErrUnexpectedEOF
	}
	if j.Req.Plan.Quick {
		if err := s.checkQuickSource(j, projectRoot, file, name); err != nil {
			return err
		}
	}
	s.replyBytes(w, r, http.StatusOK, chunk)
	return nil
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
	_, e := ApplyWithBackup(j.Ctx, j.Root, s.Data, j.ID, j.Req.Plan, j.Req.Excludes, j.Req.Kind != "project", verified, s.Cache, report, j.BackupEnabled)
	s.Mu.Lock()
	j.Applying = false
	s.Mu.Unlock()
	if e != nil {
		if j.Ctx.Err() != nil {
			s.Finish(j, "cancelled", ErrCancelled.Error())
		} else {
			s.Finish(j, "failed", e.Error())
		}
		return e
	}
	message := "同步完成"
	if j.BackupEnabled {
		message += "，旧版本已保留"
	}
	s.Finish(j, "complete", message)
	return nil
}
func (s *Service) Finish(j *Job, state, message string) {
	s.Mu.Lock()
	if j == nil {
		s.Mu.Unlock()
		return
	}
	if Terminal(j.State) {
		busy := j.Busy > 0 || j.Applying
		root, id := j.Root, j.ID
		if !busy {
			s.releaseLocksLocked(j)
			j.Req.Plan = Plan{}
			j.Copy = nil
			j.SourceStamps = nil
			j.Verified = nil
			j.Active = nil
		}
		s.Mu.Unlock()
		if !busy {
			s.closeJobRanges(j)
		}
		if !busy && root != "" {
			cleanupStage(s.Data, root, id)
			folder := filepath.Join(s.Data, "backups", id)
			if _, err := os.Stat(filepath.Join(folder, "journal.json")); os.IsNotExist(err) {
				os.RemoveAll(folder)
			}
		}
		return
	}
	j.State = state
	j.Message = message
	j.Grant = ""
	j.Cancel()
	cancels := make([]context.CancelFunc, 0, len(j.Cancels))
	for _, cancel := range j.Cancels {
		cancels = append(cancels, cancel)
	}
	busy := j.Busy > 0 || j.Applying
	if !busy {
		s.releaseLocksLocked(j)
	}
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
		j.SourceStamps = nil
		j.Verified = nil
		j.Active = nil
	}
	s.Mu.Unlock()
	for _, cancel := range cancels {
		cancel()
	}
	if !busy {
		s.closeJobRanges(j)
	}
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
	cancels := make([]context.CancelFunc, 0, len(j.Cancels))
	for _, cancel := range j.Cancels {
		cancels = append(cancels, cancel)
	}
	can := j.Busy == 0 && !j.Applying && j.State != "checking"
	s.Mu.Unlock()
	for _, cancel := range cancels {
		cancel()
	}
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
			s.pruneNoncesLocked(time.Now())
			s.pruneAuthFailuresLocked(time.Now())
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
