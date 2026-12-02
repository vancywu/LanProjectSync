package terminal

import (
	"context"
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

type managedSession interface {
	ownerHash() string
	snapshotView() View
	poll(ctx context.Context, c Command) (Reply, error)
	sendInput(data []byte) error
	resize(cols, rows int) error
	terminate(wait bool)
	detach()
	expired(cutoff time.Time) bool
	isInProcess() bool
	persistedMeta() (persistedSession, bool)
}

type session struct {
	mu           sync.Mutex
	inputMu      sync.Mutex
	view         View
	owner        string
	pty          console
	screen       *vt.Emulator
	modes        map[ansi.Mode]bool
	pen          uv.Style
	mainPen      uv.Style
	mainScreen   []byte
	top          int
	bottom       int
	mainTop      int
	mainBottom   int
	output       []byte
	base         int64
	end          int64
	wake         chan struct{}
	inputs       chan []byte
	done         chan struct{}
	inputDone    chan struct{}
	readDone     chan struct{}
	waitDone     chan struct{}
	stopOnce     sync.Once
	finalizeOnce sync.Once
	closeOnce    sync.Once
	closeDone    chan struct{}
	endRequested bool
	finishedAt   time.Time
}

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
		detaching := m.detaching
		m.mu.Unlock()
		if detaching {
			return Reply{}, errors.New("对端程序正在重启，请稍候自动重连")
		}
		return Reply{}, errors.New("终端服务已关闭")
	}
	m.pruneLocked()
	m.pruneSessionsLocked()
	if c.Op == "permission" {
		m.pruneLocked()
		if g, ok := m.grants[owner]; ok {
			if grantExpired(g, time.Now()) {
				delete(m.grants, owner)
				m.mu.Unlock()
				return Reply{State: "expired"}, nil
			}
			if !grantPeerMatches(g, c.Peer) {
				m.mu.Unlock()
				return Reply{}, errors.New("该终端授权已绑定其他设备，请先在本机撤销")
			}
			m.mu.Unlock()
			return Reply{State: "approved"}, nil
		}
		p := m.requests[c.ID]
		if p == nil || p.hash != owner {
			m.mu.Unlock()
			return Reply{State: "expired"}, nil
		}
		state := p.State
		if state == "approved" {
			// The grant may have expired or been revoked; an old approval record
			// must not keep authorizing the caller.
			state = "expired"
		}
		m.mu.Unlock()
		return Reply{State: state, ID: c.ID}, nil
	}
	grant, ok := m.grants[owner]
	if !ok || grantExpired(grant, time.Now()) || !grantPeerMatches(grant, c.Peer) {
		m.mu.Unlock()
		return Reply{}, errors.New("终端权限未批准、已过期或设备不匹配")
	}
	if c.Op == "list" {
		views := []View{}
		for _, s := range m.sessions {
			if s.ownerHash() == owner {
				views = append(views, s.snapshotView())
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
		if !dimensions(c.Cols, c.Rows) || (c.Shell != "powershell" && c.Shell != "cmd" && c.Shell != "zsh" && c.Shell != "bash" && c.Shell != "sh") {
			m.mu.Unlock()
			return Reply{}, errors.New("终端参数无效")
		}
		info, err := os.Stat(cwd)
		if err != nil || !info.IsDir() {
			m.mu.Unlock()
			return Reply{}, errors.New("项目目录不存在")
		}
		id := Secret()
		if id == "" {
			m.mu.Unlock()
			return Reply{}, errors.New("无法生成终端会话标识")
		}
		name := c.Name
		if strings.TrimSpace(name) == "" {
			name = filepath.Base(cwd)
		}
		if len(name) > 256 {
			name = "终端"
		}
		used := map[string]bool{}
		for _, existing := range m.sessions {
			if existing.ownerHash() != owner {
				continue
			}
			used[existing.snapshotView().Name] = true
		}
		for _, reserved := range m.creating[owner] {
			used[reserved] = true
		}
		name = uniqueSessionName(name, used)
		view := View{ID: id, Name: name, Project: c.Project, Dir: c.Dir, Shell: c.Shell, State: "running", Created: time.Now().Unix(), Cols: c.Cols, Rows: c.Rows}

		if m.start == nil && m.termHostSource != "" {
			if m.creating[owner] == nil {
				m.creating[owner] = map[string]string{}
			}
			m.creating[owner][id] = name
			sourceExe := m.termHostSource
			dataDir := m.dataDir
			m.mu.Unlock()

			ms, err := spawnHostedSession(dataDir, sourceExe, owner, view, cwd, m.onHostedSessionChanged)
			m.mu.Lock()
			if owners := m.creating[owner]; owners != nil {
				delete(owners, id)
				if len(owners) == 0 {
					delete(m.creating, owner)
				}
			}
			if err != nil {
				m.mu.Unlock()
				return Reply{}, err
			}
			if m.closed {
				m.mu.Unlock()
				ms.terminate(true)
				return Reply{}, errors.New("终端服务已关闭")
			}
			m.sessions[id] = ms
			m.persistSessionsLocked()
			m.mu.Unlock()
			m.changed()
			return Reply{ID: id, Name: name, State: "running"}, nil
		}

		startFn := m.start
		if startFn == nil {
			startFn = startConsole
		}
		pty, err := startFn(c.Shell, cwd, c.Cols, c.Rows)
		if err != nil {
			m.mu.Unlock()
			return Reply{}, err
		}
		s := &session{view: view, owner: owner, pty: pty, screen: vt.NewEmulator(c.Cols, c.Rows), modes: map[ansi.Mode]bool{}, wake: make(chan struct{}), inputs: make(chan []byte, 32), done: make(chan struct{}), inputDone: make(chan struct{}), readDone: make(chan struct{}), waitDone: make(chan struct{}), closeDone: make(chan struct{})}
		s.screen.SetScrollbackSize(0)
		s.trackScreen()
		m.sessions[id] = s
		m.persistSessionsLocked()
		m.mu.Unlock()
		go io.Copy(io.Discard, s.screen) // Drain replies from the shadow emulator; xterm answers live queries.
		go s.read(m.changed)
		go s.input()
		go s.wait(func() {
			m.mu.Lock()
			if m.sessions[id] == s {
				m.persistSessionsLocked()
			}
			m.mu.Unlock()
			m.changed()
		})
		m.changed()
		return Reply{ID: id, Name: name, State: "running"}, nil
	}
	s := m.sessions[c.ID]
	if s == nil || s.ownerHash() != owner {
		m.mu.Unlock()
		if c.Op == "poll" || c.Op == "end" {
			return Reply{State: "ended", ID: c.ID, Offset: c.Offset}, nil
		}
		return Reply{}, errors.New("终端会话不存在或无权访问")
	}
	if c.Op == "end" {
		m.mu.Unlock()
		s.terminate(true)
		m.mu.Lock()
		m.persistSessionsLocked()
		m.mu.Unlock()
		m.changed()
		return Reply{State: "ended", ID: c.ID}, nil
	}
	m.mu.Unlock()
	switch c.Op {
	case "poll":
		return s.poll(ctx, c)
	case "input":
		if err := s.sendInput(c.Data); err != nil {
			return Reply{}, err
		}
		return Reply{State: "running"}, nil
	case "resize":
		if err := s.resize(c.Cols, c.Rows); err != nil {
			return Reply{}, err
		}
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
	if s.inputDone != nil {
		defer close(s.inputDone)
	}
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
	close(s.waitDone)
	// Keep the reader alive until the process output has drained.
	s.finish()
	notify()
}

func (s *session) ownerHash() string { return s.owner }

func (s *session) snapshotView() View {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.view
}

func (s *session) isInProcess() bool { return true }

func (s *session) expired(cutoff time.Time) bool {
	s.mu.Lock()
	finished := s.finishedAt
	s.mu.Unlock()
	return !finished.IsZero() && finished.Before(cutoff)
}

func (s *session) persistedMeta() (persistedSession, bool) {
	v := s.snapshotView()
	return persistedSession{Version: hostProtocolVersion, ID: v.ID, Owner: s.owner, View: v}, v.State == "running"
}

func (s *session) sendInput(data []byte) error {
	if len(data) == 0 || len(data) > 16<<10 {
		return errors.New("终端输入过大")
	}
	s.mu.Lock()
	running := s.view.State == "running" && !s.endRequested
	s.mu.Unlock()
	if !running {
		return errors.New("终端已结束")
	}
	select {
	case s.inputs <- append([]byte(nil), data...):
		return nil
	case <-s.done:
		return errors.New("终端已结束")
	default:
		return errors.New("终端输入繁忙，请稍后重试")
	}
}

func (s *session) resize(cols, rows int) error {
	if !dimensions(cols, rows) {
		return errors.New("终端尺寸无效")
	}
	s.mu.Lock()
	running := s.view.State == "running" && !s.endRequested
	s.mu.Unlock()
	if !running {
		return errors.New("终端已结束")
	}
	s.inputMu.Lock()
	err := s.pty.Resize(cols, rows)
	s.inputMu.Unlock()
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.screen.Resize(cols, rows)
	s.top = 0
	s.bottom = 0
	s.view.Cols = cols
	s.view.Rows = rows
	s.mu.Unlock()
	return nil
}

func (s *session) terminate(wait bool) {
	s.closeWithReason(true, wait)
}

func (s *session) detach() {
	s.requestClose()
}

func (s *session) close() {
	s.closeWithReason(true, true)
}

func (s *session) finish() {
	s.closeWithReason(false, true)
}

func (s *session) requestClose() {
	s.closeWithReason(true, false)
}

func (s *session) closeWithReason(requested, wait bool) {
	if requested {
		s.mu.Lock()
		if s.view.State == "running" {
			s.endRequested = true
		}
		s.mu.Unlock()
	}
	s.stopOnce.Do(func() {
		close(s.done)
		if shutdown, ok := s.pty.(interface{ Shutdown(bool) error }); ok {
			_ = shutdown.Shutdown(requested)
		} else if requested {
			// Non-Windows consoles have a Close method that unblocks reads.
			s.inputMu.Lock()
			_ = s.pty.Close()
			s.inputMu.Unlock()
		}
	})
	s.finalizeOnce.Do(func() { go s.finalizeClose() })
	if wait && s.closeDone != nil {
		select {
		case <-s.closeDone:
		case <-time.After(2 * time.Second):
		}
	}
}

func (s *session) finalizeClose() {
	<-s.readDone
	if s.waitDone != nil {
		<-s.waitDone
	}
	if s.inputDone != nil {
		<-s.inputDone
	}
	s.closeOnce.Do(func() {
		// On Windows, do not close the ConPTY pipe handle while ReadFile is
		// blocked on it. Stop kills the child first; both reader and waiter have
		// exited before Close releases the native handles.
		if _, ok := s.pty.(interface{ Shutdown(bool) error }); ok {
			s.inputMu.Lock()
			_ = s.pty.Close()
			s.inputMu.Unlock()
		}
		s.mu.Lock()
		if s.view.State == "running" {
			if s.endRequested {
				s.view.State = "ended"
			} else {
				s.view.State = "exited"
			}
		}
		if s.finishedAt.IsZero() {
			s.finishedAt = time.Now()
		}
		s.signalLocked()
		// Closing only the reply pipe avoids racing the emulator's unsynchronized
		// closed flag against its blocking Read. All screen writes remain under mu.
		if closer, ok := s.screen.InputPipe().(io.Closer); ok {
			closer.Close()
		}
		s.mu.Unlock()
	})
	if s.closeDone != nil {
		close(s.closeDone)
	}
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
	return s.pollWithTimeout(ctx, c, 12*time.Second)
}

func (s *session) pollWithTimeout(ctx context.Context, c Command, waitTimeout time.Duration) (Reply, error) {
	if c.Offset < 0 {
		return Reply{}, errors.New("终端输出位置无效")
	}
	if waitTimeout <= 0 {
		waitTimeout = 12 * time.Second
	}
	timer := time.NewTimer(waitTimeout)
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
