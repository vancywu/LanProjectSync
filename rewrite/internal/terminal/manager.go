package terminal

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const grantTTL = 7 * 24 * time.Hour
const outputLimit = 1 << 20
const sessionRetention = 30 * time.Minute

type Command struct {
	Op       string `json:"op"`
	ID       string `json:"id,omitempty"`
	Secret   string `json:"secret,omitempty"`
	Device   string `json:"device,omitempty"`
	Name     string `json:"name,omitempty"`
	Project  string `json:"project,omitempty"`
	Dir      string `json:"dir,omitempty"`
	Shell    string `json:"shell,omitempty"`
	Data     []byte `json:"data,omitempty"`
	Offset   int64  `json:"offset"`
	Cols     int    `json:"cols,omitempty"`
	Rows     int    `json:"rows,omitempty"`
	Snapshot bool   `json:"snapshot,omitempty"`
	// Peer is filled by the authenticated handler with the caller address.
	// It is never accepted from the request body.
	Peer string `json:"-"`
}
type View struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Project    string `json:"project"`
	Dir        string `json:"dir"`
	Shell      string `json:"shell"`
	State      string `json:"state"`
	Created    int64  `json:"created"`
	Cols       int    `json:"cols"`
	Rows       int    `json:"rows"`
	Exit       uint32 `json:"exit"`
	Persistent bool   `json:"persistent,omitempty"`
}
type Permission struct {
	ID      string `json:"id"`
	Device  string `json:"device"`
	Name    string `json:"name"`
	State   string `json:"state"`
	Created int64  `json:"created"`
	Expires int64  `json:"expires,omitempty"`
	Peer    string `json:"peer,omitempty"`
	hash    string
}
type Grant struct {
	ID      string `json:"id"`
	Device  string `json:"device"`
	Name    string `json:"name"`
	Hash    string `json:"hash"`
	Peer    string `json:"peer,omitempty"`
	Created int64  `json:"created,omitempty"`
	Expires int64  `json:"expires,omitempty"`
}
type LocalView struct {
	Supported  bool         `json:"supported"`
	Persistent bool         `json:"persistent,omitempty"`
	Requests   []Permission `json:"requests"`
	Grants     []Permission `json:"grants"`
	Sessions   []View       `json:"sessions"`
}
type Reply struct {
	State    string `json:"state,omitempty"`
	ID       string `json:"id,omitempty"`
	Name     string `json:"name,omitempty"`
	Sessions []View `json:"sessions,omitempty"`
	Data     []byte `json:"data,omitempty"`
	Offset   int64  `json:"offset"`
	Reset    bool   `json:"reset,omitempty"`
	Cols     int    `json:"cols,omitempty"`
	Rows     int    `json:"rows,omitempty"`
	Exit     uint32 `json:"exit"`
}
type console interface {
	io.ReadWriteCloser
	Resize(int, int) error
	Wait(context.Context) (uint32, error)
}

type Manager struct {
	mu             sync.Mutex
	path           string
	dataDir        string
	termHostSource string
	detaching      bool
	grants         map[string]Grant
	requests       map[string]*Permission
	sessions       map[string]managedSession
	creating       map[string]map[string]string
	detached       []View
	closed         bool
	notify         func()
	start          func(string, string, int, int) (console, error)
}

// randRead 默认是 crypto/rand.Read；测试里替换成会失败的实现。
var randRead = rand.Read

// Secret 生成终端授权用的 256 位密钥。
//
// 随机源不可用时返回空串：调用方的 validSecret 会拒绝空值，表现成"授权无效"，
// 而不是整个进程 panic 退出。
func Secret() string {
	var b [32]byte
	if _, err := randRead(b[:]); err != nil {
		return ""
	}
	return hex.EncodeToString(b[:])
}
func hash(secret string) string { h := sha256.Sum256([]byte(secret)); return hex.EncodeToString(h[:]) }
func validSecret(s string) bool { b, e := hex.DecodeString(s); return e == nil && len(b) == 32 }
func New(data string, notify func()) (*Manager, error) {
	m := &Manager{
		path:           filepath.Join(data, "terminal-permissions.json"),
		dataDir:        data,
		termHostSource: discoverTermHostBinary(),
		grants:         map[string]Grant{},
		requests:       map[string]*Permission{},
		sessions:       map[string]managedSession{},
		creating:       map[string]map[string]string{},
		notify:         notify,
	}
	raw, err := os.ReadFile(m.path)
	if err == nil {
		plain, protectErr := unprotect(raw)
		protected := protectErr == nil
		if !protected {
			// Older builds wrote this file as plain JSON. Keep reading it once
			// and re-save in the protected format below.
			plain = raw
		}
		if err = json.Unmarshal(plain, &m.grants); err != nil {
			// Grants are re-approvable; refuse to start the whole application just
			// because this small cache was truncated. Preserve it for diagnosis.
			_ = os.Rename(m.path, fmt.Sprintf("%s.corrupt-%d", m.path, time.Now().Unix()))
			m.grants = map[string]Grant{}
			_ = m.saveLocked()
			return m, nil
		}
		if m.grants == nil {
			m.grants = map[string]Grant{}
		}
		if !protected && len(m.grants) > 0 {
			_ = m.saveLocked()
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	if m.grants == nil {
		m.grants = map[string]Grant{}
	}
	if raw, err := os.ReadFile(filepath.Join(data, "terminal-sessions.json")); err == nil {
		plain := raw
		if unwrapped, decErr := unprotect(raw); decErr == nil {
			plain = unwrapped
		}
		var entries []persistedSession
		if json.Unmarshal(plain, &entries) == nil && (len(entries) == 0 || entries[0].Version >= 1) {
			m.restorePersistedSessions(entries)
		} else {
			var views []View
			if json.Unmarshal(plain, &views) == nil {
				for _, v := range views {
					if v.State == "running" {
						m.detached = append(m.detached, v)
					}
				}
			}
		}
	}
	m.persistSessionsLocked()
	keepDirs := m.activeHostDirsLocked()
	go cleanupStaleTermHostDirs(m.dataDir, keepDirs)
	return m, nil
}

func (m *Manager) restorePersistedSessions(entries []persistedSession) {
	if len(entries) == 0 {
		return
	}
	attached := make([]managedSession, len(entries))
	var wg sync.WaitGroup
	for i, entry := range entries {
		if entry.PipeName == "" || entry.Token == "" {
			continue
		}
		i, entry := i, entry
		wg.Add(1)
		go func() {
			defer wg.Done()
			if ms, err := attachHostedSession(entry, m.onHostedSessionChanged); err == nil {
				attached[i] = ms
			}
		}()
	}
	wg.Wait()

	cutoff := time.Now().Add(-sessionRetention)
	for i, entry := range entries {
		if ms := attached[i]; ms != nil {
			if ms.expired(cutoff) {
				if hs, ok := ms.(*hostedSession); ok {
					go hs.dispose()
				}
				continue
			}
			m.sessions[entry.ID] = ms
			continue
		}
		if entry.View.State == "running" {
			m.detached = append(m.detached, entry.View)
		}
	}
}

func (m *Manager) onHostedSessionChanged() {
	m.mu.Lock()
	closed := m.closed
	if !closed {
		m.persistSessionsLocked()
	}
	m.mu.Unlock()
	if !closed {
		m.changed()
	}
}

func (m *Manager) activeHostDirsLocked() map[string]bool {
	keep := map[string]bool{}
	if m.termHostSource != "" {
		if _, dir, err := stageDirForBinary(m.dataDir, m.termHostSource); err == nil && dir != "" {
			keep[dir] = true
		}
	}
	for _, s := range m.sessions {
		if meta, ok := s.persistedMeta(); ok && meta.HostDir != "" {
			keep[meta.HostDir] = true
		}
	}
	return keep
}

// SetTermHostBinary overrides the external TermHost executable path (mainly for tests).
func (m *Manager) SetTermHostBinary(path string) {
	m.mu.Lock()
	m.termHostSource = strings.TrimSpace(path)
	m.mu.Unlock()
}

// PersistentHosting reports whether newly created sessions will be hosted by
// external TermHost processes that survive GeneralStore restarts.
func (m *Manager) PersistentHosting() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return Supported() && m.start == nil && m.termHostSource != ""
}

// HasInProcessRunning reports whether any live session is hosted directly
// inside the current GeneralStore process and therefore cannot survive restart.
func (m *Manager) HasInProcessRunning() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, s := range m.sessions {
		if s.isInProcess() && s.snapshotView().State == "running" {
			return true
		}
	}
	return false
}
func (m *Manager) changed() {
	if m.notify != nil {
		m.notify()
	}
}
func (m *Manager) saveLocked() error {
	raw, err := json.Marshal(m.grants)
	if err != nil {
		return err
	}
	if raw, err = protect(raw); err != nil {
		return fmt.Errorf("无法保护终端授权数据：%w", err)
	}
	f, err := os.CreateTemp(filepath.Dir(m.path), ".terminal-permissions-*")
	if err != nil {
		return err
	}
	temp := f.Name()
	defer os.Remove(temp)
	if err = f.Chmod(0600); err == nil {
		_, err = f.Write(raw)
	}
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(temp, m.path)
	}
	return err
}

// persistSessionsLocked writes active session metadata to disk so restarts
// can re-attach out-of-process TermHosts or surface legacy detached entries.
// Callers must hold m.mu.
func (m *Manager) persistSessionsLocked() {
	entries := make([]persistedSession, 0, len(m.sessions))
	for _, s := range m.sessions {
		if meta, ok := s.persistedMeta(); ok {
			entries = append(entries, meta)
		}
	}
	raw, err := json.Marshal(entries)
	if err != nil {
		return
	}
	if protected, encErr := protect(raw); encErr == nil {
		raw = protected
	} else {
		// Never store unencrypted IPC credentials if DPAPI protection fails.
		for i := range entries {
			entries[i].PipeName = ""
			entries[i].Token = ""
		}
		if raw, err = json.Marshal(entries); err != nil {
			return
		}
	}
	path := filepath.Join(filepath.Dir(m.path), "terminal-sessions.json")
	f, err := os.CreateTemp(filepath.Dir(path), ".terminal-sessions-*")
	if err != nil {
		return
	}
	temp := f.Name()
	defer os.Remove(temp)
	if f.Chmod(0600) == nil {
		_, _ = f.Write(raw)
	}
	_ = f.Sync()
	_ = f.Close()
	_ = os.Rename(temp, path)
}

func grantExpired(g Grant, now time.Time) bool {
	return g.Expires > 0 && now.Unix() >= g.Expires
}

func grantPeerMatches(g Grant, peer string) bool {
	// Empty peer means a legacy grant or a test invocation. Production always
	// fills Command.Peer from the authenticated request address, so a bound
	// grant cannot be replayed from another paired device with the same secret.
	return g.Peer == "" || peer == "" || g.Peer == peer
}

func (m *Manager) pruneLocked() {
	now := time.Now()
	for id, p := range m.requests {
		if now.Unix()-p.Created > 300 {
			delete(m.requests, id)
		}
	}
	for hash, g := range m.grants {
		if grantExpired(g, now) {
			delete(m.grants, hash)
		}
	}
}

// pruneSessionsLocked keeps ended sessions available long enough for peers to
// receive the final output and exit state, then releases their terminal buffers.
// Callers must hold m.mu.
func (m *Manager) pruneSessionsLocked() {
	cutoff := time.Now().Add(-sessionRetention)
	for id, s := range m.sessions {
		if s.expired(cutoff) {
			delete(m.sessions, id)
			if hs, ok := s.(*hostedSession); ok {
				go hs.dispose()
			}
		}
	}
}

func (m *Manager) Request(c Command) (Reply, error) {
	if !Supported() {
		return Reply{}, errors.New("此设备不支持 Windows 远程终端")
	}
	if !validSecret(c.Secret) || len(c.Device) > 128 || strings.TrimSpace(c.Name) == "" || len(c.Name) > 256 {
		return Reply{}, errors.New("终端授权申请无效")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return Reply{}, errors.New("终端服务已关闭")
	}
	h := hash(c.Secret)
	if g, ok := m.grants[h]; ok {
		if grantExpired(g, time.Now()) {
			delete(m.grants, h)
		} else if !grantPeerMatches(g, c.Peer) {
			return Reply{}, errors.New("该终端授权已绑定其他设备，请先在本机撤销")
		} else {
			return Reply{State: "approved"}, nil
		}
	}
	m.pruneLocked()
	for _, p := range m.requests {
		if p.hash == h {
			if p.State == "rejected" {
				delete(m.requests, p.ID)
				continue
			}
			return Reply{ID: p.ID, State: p.State}, nil
		}
	}
	if len(m.requests) >= 32 {
		return Reply{}, errors.New("终端申请过多，请稍后重试")
	}
	id := Secret()
	m.requests[id] = &Permission{ID: id, Device: c.Device, Name: c.Name, State: "waiting", Created: time.Now().Unix(), Peer: c.Peer, hash: h}
	m.changed()
	return Reply{ID: id, State: "waiting"}, nil
}
func (m *Manager) Decide(id string, approve bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return errors.New("终端服务已关闭")
	}
	m.pruneLocked()
	p := m.requests[id]
	if p == nil || p.State != "waiting" {
		return errors.New("申请已失效")
	}
	if approve {
		now := time.Now()
		g := Grant{ID: p.ID, Device: p.Device, Name: p.Name, Hash: p.hash, Peer: p.Peer, Created: now.Unix(), Expires: now.Add(grantTTL).Unix()}
		m.grants[p.hash] = g
		if err := m.saveLocked(); err != nil {
			delete(m.grants, p.hash)
			return err
		}
		p.State = "approved"
	} else {
		p.State = "rejected"
	}
	m.changed()
	return nil
}
func (m *Manager) Local() LocalView {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.pruneLocked()
	m.pruneSessionsLocked()
	v := LocalView{
		Supported:  Supported(),
		Persistent: Supported() && m.start == nil && m.termHostSource != "",
		Requests:   []Permission{},
		Grants:     []Permission{},
		Sessions:   []View{},
	}
	for _, p := range m.requests {
		if p.State == "waiting" {
			v.Requests = append(v.Requests, *p)
		}
	}
	for _, g := range m.grants {
		v.Grants = append(v.Grants, Permission{ID: g.ID, Name: g.Name, Device: g.Device, State: "approved", Created: g.Created, Expires: g.Expires, Peer: g.Peer})
	}
	for _, s := range m.sessions {
		v.Sessions = append(v.Sessions, s.snapshotView())
	}
	for _, d := range m.detached {
		d.State = "detached"
		v.Sessions = append(v.Sessions, d)
	}
	sort.Slice(v.Requests, func(i, j int) bool { return v.Requests[i].Created < v.Requests[j].Created })
	sort.Slice(v.Sessions, func(i, j int) bool { return v.Sessions[i].Created < v.Sessions[j].Created })
	sort.Slice(v.Grants, func(i, j int) bool {
		if v.Grants[i].Name == v.Grants[j].Name {
			return v.Grants[i].ID < v.Grants[j].ID
		}
		return v.Grants[i].Name < v.Grants[j].Name
	})
	return v
}

// PollLocal reads output from a locally hosted session without the owner
// check, so this machine can view terminals that remote peers are running on it.
func (m *Manager) PollLocal(id string, offset int64, snapshot bool) (Reply, error) {
	m.mu.Lock()
	s := m.sessions[id]
	if s == nil {
		m.mu.Unlock()
		return Reply{}, errors.New("终端会话不存在")
	}
	m.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return s.poll(ctx, Command{Op: "poll", ID: id, Offset: offset, Snapshot: snapshot})
}

func (m *Manager) Revoke(id string) error {
	m.mu.Lock()
	var owner string
	var saved Grant
	for h, g := range m.grants {
		if g.ID == id {
			owner = h
			saved = g
			delete(m.grants, h)
			break
		}
	}
	if owner == "" {
		m.mu.Unlock()
		return errors.New("授权不存在")
	}
	if err := m.saveLocked(); err != nil {
		m.grants[owner] = saved
		m.mu.Unlock()
		return err
	}
	var sessions []managedSession
	for sid, s := range m.sessions {
		if s.ownerHash() == owner {
			sessions = append(sessions, s)
			delete(m.sessions, sid)
		}
	}
	for id, p := range m.requests {
		if p.hash == owner {
			delete(m.requests, id)
		}
	}
	m.persistSessionsLocked()
	m.mu.Unlock()
	for _, s := range sessions {
		s.terminate(true)
	}
	m.changed()
	return nil
}

// uniqueSessionName keeps terminal labels distinguishable when the same
// project or host is opened more than once. The " · N" suffix matches the
// naming used by the terminal UI and is stable across reconnects.
func uniqueSessionName(base string, used map[string]bool) string {
	base = strings.TrimSpace(base)
	if base == "" {
		base = "终端"
	}
	if !used[base] {
		return base
	}
	stem := base
	start := 2
	if index := strings.LastIndex(base, " · "); index > 0 {
		if number, err := strconv.Atoi(strings.TrimSpace(base[index+len(" · "):])); err == nil && number >= 1 {
			stem = strings.TrimSpace(base[:index])
			start = number + 1
		}
	}
	if stem == "" {
		stem = base
	}
	for number := start; ; number++ {
		candidate := fmt.Sprintf("%s · %d", stem, number)
		if !used[candidate] {
			return candidate
		}
	}
}

func dimensions(cols, rows int) bool { return cols >= 20 && cols <= 300 && rows >= 5 && rows <= 120 }

func (m *Manager) EndLocal(id string) error {
	m.mu.Lock()
	s := m.sessions[id]
	m.mu.Unlock()
	if s == nil {
		return errors.New("会话不存在")
	}
	s.terminate(true)
	m.mu.Lock()
	m.persistSessionsLocked()
	m.mu.Unlock()
	m.changed()
	return nil
}

// EndAllLocal closes every session hosted on this machine and reports how many
// were removed. The quit path must never wait for a remote client to disconnect
// first, otherwise closing the window can block forever.
func (m *Manager) EndAllLocal() int {
	m.mu.Lock()
	sessions := make([]managedSession, 0, len(m.sessions))
	for id, s := range m.sessions {
		sessions = append(sessions, s)
		delete(m.sessions, id)
	}
	m.persistSessionsLocked()
	m.mu.Unlock()
	for _, s := range sessions {
		s.terminate(true)
	}
	if len(sessions) > 0 {
		m.changed()
	}
	return len(sessions)
}

// Detach stops local session watchers while leaving out-of-process TermHosts
// alive and persisted on disk so the restarted application can re-attach them.
func (m *Manager) Detach() {
	m.mu.Lock()
	m.detaching = true
	m.closed = true
	m.persistSessionsLocked()
	sessions := make([]managedSession, 0, len(m.sessions))
	for _, s := range m.sessions {
		sessions = append(sessions, s)
	}
	m.mu.Unlock()
	for _, s := range sessions {
		s.detach()
	}
}

func (m *Manager) Close() {
	m.mu.Lock()
	m.closed = true
	sessions := m.sessions
	m.sessions = map[string]managedSession{}
	m.persistSessionsLocked()
	m.mu.Unlock()
	for _, s := range sessions {
		s.terminate(!s.isInProcess())
	}
}
