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
	"strings"
	"sync"
	"time"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/vt"
)

const maxSessions = 8
const outputLimit = 2 << 20

type Command struct {
	Op       string `json:"op"`
	ID       string `json:"id,omitempty"`
	Secret   string `json:"secret,omitempty"`
	Device   string `json:"device,omitempty"`
	Name     string `json:"name,omitempty"`
	Project  string `json:"project,omitempty"`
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
type session struct {
	mu         sync.Mutex
	inputMu    sync.Mutex
	view       View
	owner      string
	pty        console
	screen     *vt.Emulator
	modes      map[ansi.Mode]bool
	pen        uv.Style
	mainPen    uv.Style
	mainScreen []byte
	top        int
	bottom     int
	mainTop    int
	mainBottom int
	output     []byte
	base       int64
	end        int64
	wake       chan struct{}
	inputs     chan []byte
	done       chan struct{}
	readDone   chan struct{}
	closeOnce  sync.Once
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
func dimensions(cols, rows int) bool { return cols >= 20 && cols <= 300 && rows >= 5 && rows <= 120 }

// Remote is reachable only through the engine's authenticated TLS handler.
// Each operation also requires the independently approved, random capability.
func (m *Manager) Remote(ctx context.Context, c Command, cwd string) (Reply, error) {
	if c.Op == "request" {
		return m.Request(c)
	}
	if !validSecret(c.Secret) {
		return Reply{}, errors.New("请先申请终端授权")
	}
	owner := hash(c.Secret)
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return Reply{}, errors.New("终端服务已关闭")
	}
	if c.Op == "permission" {
		m.pruneLocked()
		if _, ok := m.grants[owner]; ok {
			m.mu.Unlock()
			return Reply{State: "approved"}, nil
		}
		p := m.requests[c.ID]
		if p == nil || p.hash != owner {
			m.mu.Unlock()
			return Reply{State: "expired"}, nil
		}
		state := p.State
		m.mu.Unlock()
		return Reply{State: state, ID: c.ID}, nil
	}
	if _, ok := m.grants[owner]; !ok {
		m.mu.Unlock()
		return Reply{}, errors.New("终端权限未批准或已撤销")
	}
	if c.Op == "list" {
		views := []View{}
		for _, s := range m.sessions {
			if s.owner == owner {
				s.mu.Lock()
				views = append(views, s.view)
				s.mu.Unlock()
			}
		}
		m.mu.Unlock()
		sort.Slice(views, func(i, j int) bool {
			if views[i].Created == views[j].Created {
				return views[i].ID < views[j].ID
			}
			return views[i].Created < views[j].Created
		})
		return Reply{Sessions: views}, nil
	}
	if c.Op == "create" {
		if len(m.sessions) >= maxSessions {
			m.mu.Unlock()
			return Reply{}, errors.New("终端会话已达上限，请结束不用的会话")
		}
		if !dimensions(c.Cols, c.Rows) || (c.Shell != "powershell" && c.Shell != "cmd") {
			m.mu.Unlock()
			return Reply{}, errors.New("终端参数无效")
		}
		info, err := os.Stat(cwd)
		if err != nil || !info.IsDir() {
			m.mu.Unlock()
			return Reply{}, errors.New("项目目录不存在")
		}
		pty, err := m.start(c.Shell, cwd, c.Cols, c.Rows)
		if err != nil {
			m.mu.Unlock()
			return Reply{}, err
		}
		id := Secret()
		name := c.Name
		if strings.TrimSpace(name) == "" {
			name = filepath.Base(cwd)
		}
		if len(name) > 256 {
			name = "终端"
		}
		baseName := name
		for number := 2; ; number++ {
			duplicate := false
			for _, existing := range m.sessions {
				if existing.owner == owner && existing.view.Name == name {
					duplicate = true
					break
				}
			}
			if !duplicate {
				break
			}
			name = fmt.Sprintf("%s · %d", baseName, number)
		}
		s := &session{view: View{ID: id, Name: name, Project: c.Project, Shell: c.Shell, State: "running", Created: time.Now().Unix(), Cols: c.Cols, Rows: c.Rows}, owner: owner, pty: pty, screen: vt.NewEmulator(c.Cols, c.Rows), modes: map[ansi.Mode]bool{}, wake: make(chan struct{}), inputs: make(chan []byte, 32), done: make(chan struct{}), readDone: make(chan struct{})}
		s.screen.SetScrollbackSize(0)
		s.trackScreen()
		m.sessions[id] = s
		m.mu.Unlock()
		go io.Copy(io.Discard, s.screen) // Drain replies from the shadow emulator; xterm answers live queries.
		go s.read(m.changed)
		go s.input()
		go s.wait(m.changed)
		m.changed()
		return Reply{ID: id, State: "running"}, nil
	}
	s := m.sessions[c.ID]
	if s == nil || s.owner != owner {
		m.mu.Unlock()
		return Reply{}, errors.New("终端会话不存在或无权访问")
	}
	if c.Op == "end" {
		delete(m.sessions, c.ID)
		m.mu.Unlock()
		s.close()
		m.changed()
		return Reply{State: "ended"}, nil
	}
	m.mu.Unlock()
	switch c.Op {
	case "poll":
		return s.poll(ctx, c)
	case "input":
		if len(c.Data) == 0 || len(c.Data) > 16<<10 {
			return Reply{}, errors.New("终端输入过大")
		}
		s.mu.Lock()
		running := s.view.State == "running"
		s.mu.Unlock()
		if !running {
			return Reply{}, errors.New("终端已结束")
		}
		select {
		case s.inputs <- append([]byte(nil), c.Data...):
			return Reply{State: "running"}, nil
		case <-s.done:
			return Reply{}, errors.New("终端已结束")
		default:
			return Reply{}, errors.New("终端输入繁忙，请稍后重试")
		}
	case "resize":
		if !dimensions(c.Cols, c.Rows) {
			return Reply{}, errors.New("终端尺寸无效")
		}
		s.inputMu.Lock()
		err := s.pty.Resize(c.Cols, c.Rows)
		s.inputMu.Unlock()
		if err != nil {
			return Reply{}, err
		}
		s.mu.Lock()
		s.screen.Resize(c.Cols, c.Rows)
		s.top = 0
		s.bottom = 0
		s.view.Cols = c.Cols
		s.view.Rows = c.Rows
		s.mu.Unlock()
		return Reply{State: "running"}, nil
	default:
		return Reply{}, errors.New("终端操作无效")
	}
}
func (s *session) signalLocked() { close(s.wake); s.wake = make(chan struct{}) }
func (s *session) read(notify func()) {
	defer close(s.readDone)
	b := make([]byte, 32<<10)
	for {
		n, err := s.pty.Read(b)
		if n > 0 {
			s.mu.Lock()
			s.screen.Write(b[:n])
			if s.output == nil {
				s.output = make([]byte, outputLimit)
			}
			pos := int(s.end % outputLimit)
			first := min(n, outputLimit-pos)
			copy(s.output[pos:], b[:first])
			copy(s.output, b[first:n])
			s.end += int64(n)
			s.base = max(int64(0), s.end-outputLimit)
			s.signalLocked()
			s.mu.Unlock()
		}
		if err != nil {
			break
		}
	}
}
func (s *session) input() {
	for {
		select {
		case <-s.done:
			return
		case b := <-s.inputs:
			s.inputMu.Lock()
			_, err := s.pty.Write(b)
			s.inputMu.Unlock()
			if err != nil {
				return
			}
		}
	}
}
func (s *session) wait(notify func()) {
	code, _ := s.pty.Wait(context.Background())
	s.mu.Lock()
	s.view.Exit = code
	s.mu.Unlock()
	// ClosePseudoConsole may wait for output to drain. Keep the reader alive until it returns.
	s.close()
	s.mu.Lock()
	s.view.State = "exited"
	s.signalLocked()
	s.mu.Unlock()
	notify()
}
func (s *session) close() {
	s.closeOnce.Do(func() {
		close(s.done)
		s.pty.Close()
		<-s.readDone
		s.mu.Lock()
		if s.view.State == "running" {
			s.view.State = "ended"
		}
		s.signalLocked()
		// Closing only the reply pipe avoids racing the emulator's unsynchronized
		// closed flag against its blocking Read. All screen writes remain under mu.
		if closer, ok := s.screen.InputPipe().(io.Closer); ok {
			closer.Close()
		}
		s.mu.Unlock()
	})
}
func (s *session) trackScreen() {
	s.modes[ansi.DECMode(7)] = true
	s.screen.SetCallbacks(vt.Callbacks{EnableMode: func(mode ansi.Mode) { s.modes[mode] = true }, DisableMode: func(mode ansi.Mode) { delete(s.modes, mode) }})
	s.screen.RegisterCsiHandler('m', func(params ansi.Params) bool { uv.ReadStyle(params, &s.pen); return false })
	s.screen.RegisterCsiHandler(ansi.Command('?', 0, 'h'), func(params ansi.Params) bool {
		for _, p := range params {
			n := p.Param(-1)
			if (n == 47 || n == 1047 || n == 1049) && !s.screen.IsAltScreen() {
				s.mainScreen = s.paintLocked()
				s.mainPen = s.pen
				s.mainTop = s.top
				s.mainBottom = s.bottom
				s.top = 0
				s.bottom = 0
				break
			}
		}
		return false
	})
	s.screen.RegisterCsiHandler(ansi.Command('?', 0, 'l'), func(params ansi.Params) bool {
		for _, p := range params {
			n := p.Param(-1)
			if (n == 47 || n == 1047 || n == 1049) && s.screen.IsAltScreen() {
				s.pen = s.mainPen
				s.top = s.mainTop
				s.bottom = s.mainBottom
				break
			}
		}
		return false
	})
	s.screen.RegisterCsiHandler('r', func(params ansi.Params) bool {
		top, _, _ := params.Param(0, 1)
		bottom, _, _ := params.Param(1, s.screen.Height())
		if top >= 1 && bottom <= s.screen.Height() && top < bottom {
			s.top = top
			s.bottom = bottom
		}
		return false
	})
	s.screen.RegisterEscHandler('c', func() bool {
		s.pen = uv.Style{}
		s.mainScreen = nil
		s.top = 0
		s.bottom = 0
		s.modes = map[ansi.Mode]bool{ansi.DECMode(7): true}
		return false
	})
}
func (s *session) snapshotLocked() []byte {
	var b strings.Builder
	b.WriteString("\x1bc")
	if s.screen.IsAltScreen() {
		b.Write(s.mainScreen)
		b.WriteString("\x1b[?1049h")
	}
	b.Write(s.paintLocked())
	return []byte(b.String())
}
func (s *session) paintLocked() []byte {
	var b strings.Builder
	b.WriteString("\x1b[?6l\x1b[r")
	b.WriteString("\x1b[H")
	b.WriteString("\x1b[?7l")
	b.WriteString(strings.ReplaceAll(s.screen.Render(), "\n", "\r\n"))
	b.WriteString("\x1b[0m")
	b.WriteString(s.pen.String())
	if s.modes[ansi.DECMode(7)] {
		b.WriteString("\x1b[?7h")
	}
	// Restore keyboard, mouse and paste modes after painting cells. Rendering modes are intentionally omitted.
	for _, n := range []int{1, 1000, 1002, 1003, 1004, 1006, 2004} {
		if s.modes[ansi.DECMode(n)] {
			fmt.Fprintf(&b, "\x1b[?%dh", n)
		} else {
			fmt.Fprintf(&b, "\x1b[?%dl", n)
		}
	}
	if s.screen.CursorHidden() {
		b.WriteString("\x1b[?25l")
	} else {
		b.WriteString("\x1b[?25h")
	}
	p := s.screen.CursorPosition()
	if s.top > 0 && s.bottom > s.top {
		fmt.Fprintf(&b, "\x1b[%d;%dr", s.top, s.bottom)
	}
	row := p.Y + 1
	if s.modes[ansi.DECMode(6)] {
		b.WriteString("\x1b[?6h")
		row -= max(s.top-1, 0)
	}
	fmt.Fprintf(&b, "\x1b[%d;%dH", row, p.X+1)
	return []byte(b.String())
}
func (s *session) poll(ctx context.Context, c Command) (Reply, error) {
	if c.Offset < 0 {
		return Reply{}, errors.New("终端输出位置无效")
	}
	timer := time.NewTimer(12 * time.Second)
	defer timer.Stop()
	for {
		s.mu.Lock()
		r := Reply{State: s.view.State, Offset: c.Offset, Cols: s.view.Cols, Rows: s.view.Rows, Exit: s.view.Exit}
		if c.Snapshot || c.Offset < s.base || c.Offset > s.end {
			r.Reset = true
			r.Data = s.snapshotLocked()
			r.Offset = s.end
			s.mu.Unlock()
			return r, nil
		}
		if c.Offset < s.end {
			// Drain every final frame before announcing exit to the frontend.
			r.State = "running"
			n := int(min(s.end-c.Offset, 64<<10))
			pos := int(c.Offset % outputLimit)
			first := min(n, outputLimit-pos)
			r.Data = make([]byte, n)
			copy(r.Data, s.output[pos:pos+first])
			copy(r.Data[first:], s.output[:n-first])
			r.Offset = c.Offset + int64(len(r.Data))
			s.mu.Unlock()
			return r, nil
		}
		wake := s.wake
		s.mu.Unlock()
		if r.State != "running" {
			return r, nil
		}
		select {
		case <-ctx.Done():
			return Reply{}, ctx.Err()
		case <-timer.C:
			return r, nil
		case <-wake:
		}
	}
}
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
