package engine

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"lanprojectsync/internal/terminal"
)

// testBinary 报告当前进程是不是 go test 生成的测试二进制。
func testBinary() bool {
	name := filepath.Base(os.Args[0])
	return strings.HasSuffix(name, ".test.exe") || strings.HasSuffix(name, ".test")
}

// listenHost 决定服务绑定的地址。测试二进制默认只绑回环：Windows 防火墙会为
// 每个监听公网网卡的新程序弹一次放行框，而 go test 每次都会重新生成
// *.test.exe，导致跑一次测试要手工点几十次"允许访问"。
// 需要在测试里联调局域网时用 LPS_BIND_HOST 覆盖。
func listenHost() string {
	if host := strings.TrimSpace(os.Getenv("LPS_BIND_HOST")); host != "" {
		return host
	}
	if testBinary() {
		return "127.0.0.1"
	}
	return ""
}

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
	listener, e := net.Listen("tcp", net.JoinHostPort(listenHost(), strconv.Itoa(port)))
	if e != nil {
		return nil, fmt.Errorf("监听启动失败，请先关闭旧版：%w", e)
	}
	ctx, cancel := context.WithCancel(context.Background())
	s := &Service{Data: data, Config: cfg, Cache: cache, Jobs: map[string]*Job{}, Locks: map[string]bool{}, Peers: map[string]Peer{}, Closed: map[string]map[string]bool{}, Nonces: map[string]time.Time{}, Key: Key(cfg.Code), Fingerprint: fp, Notify: notify, ctx: ctx, cancel: cancel, JobSlots: make(chan struct{}, 1), BatchSlots: make(chan struct{}, 32), DataSlots: make(chan struct{}, 32), MetricsSlots: make(chan struct{}, 1)}
	if raw, err := os.ReadFile(filepath.Join(data, "incoming.json")); err == nil {
		if json.Unmarshal(raw, &s.Completed) != nil {
			s.Completed = nil
			quarantineStore(filepath.Join(data, "incoming.json"))
		}
	}
	if len(s.Completed) > 100 {
		s.Completed = s.Completed[:100]
	}
	s.loadInterrupted()
	limited := &connectionLimitListener{Listener: listener, slots: make(chan struct{}, maxActiveConnections)}
	s.TLSConfig = &tls.Config{Certificates: []tls.Certificate{pair}, MinVersion: tls.VersionTLS12}
	s.Listener = tls.NewListener(limited, s.TLSConfig.Clone())
	s.Server = &http.Server{Handler: http.HandlerFunc(s.handle), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 120 * time.Second, MaxHeaderBytes: 64 * 1024}
	go s.Server.Serve(s.Listener)
	go s.maintain()
	if discovery && !testBinary() {
		go s.discovery()
	}
	return s, nil
}
func (s *Service) Port() int { return s.Listener.Addr().(*net.TCPAddr).Port }

// ServeOverlay exposes the same encrypted sync service on a listener owned by
// an embedded userspace network. Closing that listener stops only the overlay
// accept loop; the LAN listener and HTTP server remain available.
func (s *Service) ServeOverlay(listener net.Listener) error {
	if listener == nil {
		return fmt.Errorf("异地组网监听器无效")
	}
	if s == nil || s.Server == nil || s.TLSConfig == nil {
		_ = listener.Close()
		return fmt.Errorf("同步服务尚未就绪")
	}
	limited := &connectionLimitListener{Listener: listener, slots: make(chan struct{}, maxActiveConnections)}
	go func() {
		_ = s.Server.Serve(tls.NewListener(limited, s.TLSConfig.Clone()))
	}()
	return nil
}

func (s *Service) Close() {
	s.Mu.Lock()
	udp := s.UDP
	type closingJob struct {
		job       *Job
		resumable bool
	}
	jobs := make([]closingJob, 0, len(s.Jobs))
	for _, j := range s.Jobs {
		preserve := j.Resumable && j.State != "waiting" && j.State != "checking"
		jobs = append(jobs, closingJob{job: j, resumable: preserve})
	}
	s.Mu.Unlock()
	for _, item := range jobs {
		if item.resumable {
			s.Interrupt(item.job, "程序已关闭，可从历史继续")
		} else {
			s.Cancel(item.job.ID, false)
		}
	}
	s.cancel()
	if udp != nil {
		udp.Close()
	}
	s.Server.Close()
	for _, item := range jobs {
		s.closeJobRanges(item.job)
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
		ps = append(ps, RemoteProject{ID: id, Name: p.Name, Excludes: p.Excludes, FileWrite: p.FileWrite})
	}
	sort.Slice(ps, func(i, j int) bool {
		if ps[i].Name == ps[j].Name {
			return ps[i].ID < ps[j].ID
		}
		return ps[i].Name < ps[j].Name
	})
	return Info{ID: s.Config.ID, Name: s.Config.Name, Projects: ps, Parallel: s.Config.Parallel, Capabilities: map[string]bool{"compact_jobs": true, "idempotent_jobs": true, "fast_send": true, "batch_files": true, "batch_length": true, "phase_progress": true, "resume_large": s.Config.ResumeEnabled, "multipath": true, "parallel_chunks": true, "quick_sync": true, "batch_v2": true, "batch_v3": true, "batch_gzip": true, "files_batch": true, "batch_download": true, "auto_approval": true, "skip_links": true, "skip_invalid_names": true, "delta_cdc": true, "delta_pull": true, "text_gzip": true, "files_v1": true, "files_write": true, "files_safe_move": true, "files_checked_delete": true, "commit_skip_bitmap": true, "remote_terminal": s.RemoteTerminal != nil && terminal.Supported(), "agent_sync_origin": true, "agent_transfer": true, "host_metrics": s.HostMetrics != nil}, NetworkPaths: availableNetworkPaths()}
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
	address := net.JoinHostPort(host, strconv.Itoa(int(port)))
	if address != p.Address || p.AddressSeen <= 0 {
		p.AddressSeen = Now()
	}
	p.ID = id
	p.Name = name
	p.Host = host
	p.Port = int(port)
	p.Address = address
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
			w.Header().Set(headerEncoding, "gzip")
		}
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.Header().Set(headerProof, responseProof(s.Key, r.Header.Get(headerNonce), status, Digest(body), s.Fingerprint))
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
		w.Header().Set(headerEncoding, "gzip")
	}
	w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
	w.Header().Set(headerProof, responseProof(s.Key, r.Header.Get(headerNonce), 200, digest, s.Fingerprint))
	w.WriteHeader(http.StatusOK)
	_, _ = copyWithBuffer(w, &contextReader{ctx: r.Context(), r: body})
}

func (s *Service) replyBytes(w http.ResponseWriter, r *http.Request, status int, body []byte) {
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.Header().Set(headerProof, responseProof(s.Key, r.Header.Get(headerNonce), status, Digest(body), s.Fingerprint))
	w.WriteHeader(status)
	_, _ = w.Write(body)
}
