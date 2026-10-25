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

const maxSessions = 8
const outputLimit = 1 << 20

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
}
type View struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Project string `json:"project"`
	Dir     string `json:"dir"`
	Shell   string `json:"shell"`
	State   string `json:"state"`
	Created int64  `json:"created"`
	Cols    int    `json:"cols"`
	Rows    int    `json:"rows"`
	Exit    uint32 `json:"exit"`
}
type Permission struct {
	ID      string `json:"id"`
	Device  string `json:"device"`
	Name    string `json:"name"`
	State   string `json:"state"`
	Created int64  `json:"created"`
	hash    string
}
type Grant struct {
	ID     string `json:"id"`
	Device string `json:"device"`
	Name   string `json:"name"`
	Hash   string `json:"hash"`
}
type LocalView struct {
	Supported bool         `json:"supported"`
	Requests  []Permission `json:"requests"`
	Grants    []Permission `json:"grants"`
	Sessions  []View       `json:"sessions"`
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
	mu       sync.Mutex
	path     string
	grants   map[string]Grant
	requests map[string]*Permission
	sessions map[string]*session
	closed   bool
	notify   func()
	start    func(string, string, int, int) (console, error)
}

func Secret() string {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b[:])
}
func hash(secret string) string { h := sha256.Sum256([]byte(secret)); return hex.EncodeToString(h[:]) }
func validSecret(s string) bool { b, e := hex.DecodeString(s); return e == nil && len(b) == 32 }
func New(data string, notify func()) (*Manager, error) {
	m := &Manager{path: filepath.Join(data, "terminal-permissions.json"), grants: map[string]Grant{}, requests: map[string]*Permission{}, sessions: map[string]*session{}, notify: notify, start: startConsole}
	raw, err := os.ReadFile(m.path)
	if err == nil {
		if err = json.Unmarshal(raw, &m.grants); err != nil {
			return nil, fmt.Errorf("终端授权数据损坏：%w", err)
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	if m.grants == nil {
		m.grants = map[string]Grant{}
	}
	return m, nil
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
func (m *Manager) pruneLocked() {
	for id, p := range m.requests {
		if time.Now().Unix()-p.Created > 300 {
			delete(m.requests, id)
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
	if _, ok := m.grants[h]; ok {
		return Reply{State: "approved"}, nil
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
	m.requests[id] = &Permission{ID: id, Device: c.Device, Name: c.Name, State: "waiting", Created: time.Now().Unix(), hash: h}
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
		g := Grant{ID: p.ID, Device: p.Device, Name: p.Name, Hash: p.hash}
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
	v := LocalView{Supported: Supported(), Requests: []Permission{}, Grants: []Permission{}, Sessions: []View{}}
	for _, p := range m.requests {
		if p.State == "waiting" {
			v.Requests = append(v.Requests, *p)
		}
	}
	for _, g := range m.grants {
		v.Grants = append(v.Grants, Permission{ID: g.ID, Name: g.Name, Device: g.Device, State: "approved"})
	}
	for _, s := range m.sessions {
		s.mu.Lock()
		v.Sessions = append(v.Sessions, s.view)
		s.mu.Unlock()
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
	var sessions []*session
	for sid, s := range m.sessions {
		if s.owner == owner {
			sessions = append(sessions, s)
			delete(m.sessions, sid)
		}
	}
	for id, p := range m.requests {
		if p.hash == owner {
			delete(m.requests, id)
		}
	}
	m.mu.Unlock()
	for _, s := range sessions {
		s.close()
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
	delete(m.sessions, id)
	m.mu.Unlock()
	if s == nil {
		return errors.New("会话不存在")
	}
	s.close()
	m.changed()
	return nil
}

// EndAllLocal closes every session hosted on this machine and reports how many
// were removed. The quit path must never wait for a remote client to disconnect
// first, otherwise closing the window can block forever.
func (m *Manager) EndAllLocal() int {
	m.mu.Lock()
	sessions := make([]*session, 0, len(m.sessions))
	for id, s := range m.sessions {
		sessions = append(sessions, s)
		delete(m.sessions, id)
	}
	m.mu.Unlock()
	for _, s := range sessions {
		s.close()
	}
	if len(sessions) > 0 {
		m.changed()
	}
	return len(sessions)
}
func (m *Manager) Close() {
	m.mu.Lock()
	m.closed = true
	sessions := m.sessions
	m.sessions = map[string]*session{}
	m.mu.Unlock()
	for _, s := range sessions {
		s.close()
	}
}
