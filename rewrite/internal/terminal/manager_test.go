package terminal

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/vt"
)

// newShadowScreen 建一个测试用的影子终端并后台排空它的应答，凭 t.Cleanup 收拾。
// 清理只能关输入管道，不能调 Emulator.Close()：drain goroutine 正阻塞在 Read 上，
// 而 Close 会无锁地写 closed 标志（vt 库不做同步），-race 必然报竞争。
// 生产侧 session.close 出于同样原因也只关 InputPipe。
func newShadowScreen(t *testing.T, cols, rows int) *vt.Emulator {
	t.Helper()
	screen := vt.NewEmulator(cols, rows)
	go io.Copy(io.Discard, screen)
	t.Cleanup(func() {
		if closer, ok := screen.InputPipe().(io.Closer); ok {
			_ = closer.Close()
		}
	})
	return screen
}

type fakeConsole struct {
	reader *io.PipeReader
	writer *io.PipeWriter
	done   chan struct{}
	once   sync.Once
	input  chan []byte
}

func newFake() *fakeConsole {
	r, w := io.Pipe()
	return &fakeConsole{reader: r, writer: w, done: make(chan struct{}), input: make(chan []byte, 64)}
}
func (f *fakeConsole) Read(b []byte) (int, error) { return f.reader.Read(b) }
func (f *fakeConsole) Write(b []byte) (int, error) {
	f.input <- append([]byte(nil), b...)
	return len(b), nil
}
func (f *fakeConsole) Resize(int, int) error                { return nil }
func (f *fakeConsole) Wait(context.Context) (uint32, error) { <-f.done; return 0, nil }
func (f *fakeConsole) Close() error {
	f.once.Do(func() { close(f.done); f.writer.Close(); f.reader.Close() })
	return nil
}
func TestGrantExpiryAndPeerBinding(t *testing.T) {
	m, e := New(t.TempDir(), nil)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(m.Close)
	secret := Secret()
	r, e := m.Request(Command{Secret: secret, Name: "Client", Device: "client", Peer: "192.0.2.1"})
	if e != nil {
		t.Fatal(e)
	}
	if e = m.Decide(r.ID, true); e != nil {
		t.Fatal(e)
	}
	ctx := context.Background()
	if _, e = m.Remote(ctx, Command{Op: "permission", Secret: secret, Peer: "192.0.2.2"}, ""); e == nil {
		t.Fatal("grant accepted from another peer")
	}
	if _, e = m.Remote(ctx, Command{Op: "permission", Secret: secret, Peer: "192.0.2.1"}, ""); e != nil {
		t.Fatal(e)
	}
	m.mu.Lock()
	g := m.grants[hash(secret)]
	g.Expires = time.Now().Add(-time.Second).Unix()
	m.grants[hash(secret)] = g
	m.mu.Unlock()
	if reply, err := m.Remote(ctx, Command{Op: "permission", Secret: secret, Peer: "192.0.2.1"}, ""); err == nil && reply.State == "approved" {
		t.Fatal("expired grant accepted")
	}
}

func managerFixture(t *testing.T) (*Manager, string, *fakeConsole) {
	t.Helper()
	if !Supported() {
		t.Skip("Windows ConPTY required")
	}
	m, e := New(t.TempDir(), nil)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(m.Close)
	secret := Secret()
	r, e := m.Request(Command{Secret: secret, Name: "Client", Device: "client"})
	if e != nil {
		t.Fatal(e)
	}
	if e = m.Decide(r.ID, true); e != nil {
		t.Fatal(e)
	}
	f := newFake()
	m.start = func(string, string, int, int) (console, error) { return f, nil }
	return m, secret, f
}
func createSession(t *testing.T, m *Manager, secret string) string {
	t.Helper()
	r, e := m.Remote(context.Background(), Command{Op: "create", Secret: secret, Shell: "cmd", Cols: 80, Rows: 24}, t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	return r.ID
}
func TestUniqueSessionName(t *testing.T) {
	used := map[string]bool{"项目": true, "项目 · 2": true}
	for _, base := range []string{"项目", "项目 · 2"} {
		if got := uniqueSessionName(base, used); got != "项目 · 3" {
			t.Fatalf("uniqueSessionName(%q) = %q, want 项目 · 3", base, got)
		}
	}
	if got := uniqueSessionName("  ", used); got != "终端" {
		t.Fatalf("empty name = %q, want 终端", got)
	}
	if got := uniqueSessionName("新项目", used); got != "新项目" {
		t.Fatalf("unused name = %q, want 新项目", got)
	}
}

func TestListReturnsWorkingDirectory(t *testing.T) {
	m, secret, _ := managerFixture(t)
	if _, err := m.Remote(context.Background(), Command{Op: "create", Secret: secret, Shell: "cmd", Cols: 80, Rows: 24, Dir: "src/ui"}, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	reply, err := m.Remote(context.Background(), Command{Op: "list", Secret: secret}, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(reply.Sessions) != 1 || reply.Sessions[0].Dir != "src/ui" {
		t.Fatalf("list dir = %+v", reply.Sessions)
	}
}

func TestCreateReplyCarriesUniqueName(t *testing.T) {
	m, secret, _ := managerFixture(t)
	dir := t.TempDir()
	want := []string{"项目", "项目 · 2", "项目 · 3"}
	for index, expected := range want {
		reply, err := m.Remote(context.Background(), Command{Op: "create", Secret: secret, Shell: "cmd", Cols: 80, Rows: 24, Name: "项目"}, dir)
		if err != nil {
			t.Fatal(err)
		}
		if reply.Name != expected {
			t.Fatalf("create %d name = %q, want %q", index, reply.Name, expected)
		}
	}
}

func TestPermissionIsolationPersistenceAndRevocation(t *testing.T) {
	m, secret, _ := managerFixture(t)
	ctx := context.Background()
	if _, e := m.Remote(ctx, Command{Op: "list", Secret: Secret()}, ""); e == nil {
		t.Fatal("unapproved capability accepted")
	}
	id := createSession(t, m, secret)
	if _, e := m.Remote(ctx, Command{Op: "input", ID: id, Secret: Secret(), Data: []byte("evil")}, ""); e == nil {
		t.Fatal("foreign capability accepted")
	}
	other, _ := New(m.path[:strings.LastIndex(m.path, string(os.PathSeparator))], nil)
	t.Cleanup(other.Close)
	if r, e := other.Remote(ctx, Command{Op: "permission", Secret: secret}, ""); e != nil || r.State != "approved" {
		t.Fatalf("grant not persisted: %+v %v", r, e)
	}
	g := m.Local().Grants[0]
	if e := m.Revoke(g.ID); e != nil {
		t.Fatal(e)
	}
	if len(m.Local().Sessions) != 0 {
		t.Fatal("revoke retained sessions")
	}
	if _, e := m.Remote(ctx, Command{Op: "poll", ID: id, Secret: secret}, ""); e == nil {
		t.Fatal("revoked access accepted")
	}
	again, _ := New(m.path[:strings.LastIndex(m.path, string(os.PathSeparator))], nil)
	t.Cleanup(again.Close)
	r, e := again.Remote(ctx, Command{Op: "permission", Secret: secret}, "")
	if e != nil || r.State != "expired" {
		t.Fatal("revocation not persisted")
	}
}
func TestPermissionRequestSecretAndExpiry(t *testing.T) {
	if !Supported() {
		t.Skip("Windows ConPTY required")
	}
	m, e := New(t.TempDir(), nil)
	if e != nil {
		t.Fatal(e)
	}
	defer m.Close()
	secret := Secret()
	r, e := m.Request(Command{Secret: secret, Name: "Client"})
	if e != nil {
		t.Fatal(e)
	}
	foreign, e := m.Remote(context.Background(), Command{Op: "permission", ID: r.ID, Secret: Secret()}, "")
	if e != nil || foreign.State != "expired" {
		t.Fatal("request status leaked")
	}
	if e = m.Decide(r.ID, false); e != nil {
		t.Fatal(e)
	}
	next, e := m.Request(Command{Secret: secret, Name: "Client"})
	if e != nil || next.State != "waiting" || next.ID == r.ID {
		t.Fatal("cannot request after rejection")
	}
	m.mu.Lock()
	m.requests[next.ID].Created = time.Now().Add(-6 * time.Minute).Unix()
	m.mu.Unlock()
	if e = m.Decide(next.ID, true); e == nil {
		t.Fatal("expired request approved")
	}
}
func TestOutputCursorReplayAndBoundedSnapshot(t *testing.T) {
	m, secret, f := managerFixture(t)
	id := createSession(t, m, secret)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	payload := []byte("\x1b[?1049h\x1b[?2004h\x1b[?1006h\x1b[?25l\x1b[2J\x1b[H训练界面\x1b[3;4H进度")
	if _, e := f.writer.Write(payload); e != nil {
		t.Fatal(e)
	}
	r, e := m.Remote(ctx, Command{Op: "poll", Secret: secret, ID: id, Offset: 0}, "")
	if e != nil || !bytes.Equal(r.Data, payload) {
		t.Fatalf("stream mismatch: %+v %v", r, e)
	}
	r, e = m.Remote(ctx, Command{Op: "poll", Secret: secret, ID: id, Snapshot: true}, "")
	if e != nil || !r.Reset {
		t.Fatal(e)
	}
	restored := newShadowScreen(t, 80, 24)
	restored.Write(r.Data)
	if !restored.IsAltScreen() || !restored.CursorHidden() || !strings.Contains(restored.String(), "训练界面") {
		t.Fatalf("TUI snapshot lost: %q", restored.String())
	}
	p := restored.CursorPosition()
	m.mu.Lock()
	s := m.sessions[id].(*session)
	m.mu.Unlock()
	s.mu.Lock()
	actual := s.screen.CursorPosition()
	s.mu.Unlock()
	if p != actual {
		t.Fatalf("cursor: %v != %v", p, actual)
	}
	huge := bytes.Repeat([]byte("x\r\n"), outputLimit/3+30000)
	if _, e = f.writer.Write(huge); e != nil {
		t.Fatal(e)
	}
	// A successful pipe write is not a guarantee that its final frame has been parsed.
	deadline := time.Now().Add(5 * time.Second)
	for {
		s.mu.Lock()
		end := s.end
		s.mu.Unlock()
		if end == int64(len(huge)+len(payload)) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("reader stuck")
		}
		time.Sleep(time.Millisecond)
	}
	r, e = m.Remote(ctx, Command{Op: "poll", Secret: secret, ID: id, Offset: 0}, "")
	if e != nil || !r.Reset {
		t.Fatalf("overflow needs snapshot: %+v %v", r, e)
	}
	s.mu.Lock()
	if len(s.output) != outputLimit || s.base <= 0 {
		t.Fatal("output buffer not bounded")
	}
	s.mu.Unlock()
	position := int64(len(huge)+len(payload)) - 90_000
	replay, err := m.Remote(ctx, Command{Op: "poll", Secret: secret, ID: id, Offset: position}, "")
	combined := append(append([]byte(nil), payload...), huge...)
	if err != nil || !bytes.Equal(replay.Data, combined[position:position+int64(len(replay.Data))]) {
		t.Fatal("wrapped ring replay changed bytes")
	}
	if _, e = m.Remote(ctx, Command{Op: "resize", Secret: secret, ID: id, Cols: 4000, Rows: 2000}, ""); e == nil {
		t.Fatal("oversized terminal accepted")
	}
	if _, e = m.Remote(ctx, Command{Op: "input", Secret: secret, ID: id, Data: make([]byte, 17<<10)}, ""); e == nil {
		t.Fatal("oversized input accepted")
	}
}
func TestPollCancellationAndSessionLifetime(t *testing.T) {
	m, secret, f := managerFixture(t)
	id := createSession(t, m, secret)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, e := m.Remote(ctx, Command{Op: "poll", Secret: secret, ID: id}, ""); e == nil {
		t.Fatal("poll ignored cancellation")
	}
	if r, e := m.Remote(context.Background(), Command{Op: "list", Secret: secret}, ""); e != nil || len(r.Sessions) != 1 || r.Sessions[0].State != "running" {
		t.Fatal("disconnect killed session")
	}
	if _, e := m.Remote(context.Background(), Command{Op: "input", Secret: secret, ID: id, Data: []byte("hello")}, ""); e != nil {
		t.Fatal(e)
	}
	select {
	case b := <-f.input:
		if string(b) != "hello" {
			t.Fatal("input changed")
		}
	case <-time.After(time.Second):
		t.Fatal("input blocked")
	}
	if _, e := m.Remote(context.Background(), Command{Op: "end", Secret: secret, ID: id}, ""); e != nil {
		t.Fatal(e)
	}
	select {
	case <-f.done:
	case <-time.After(time.Second):
		t.Fatal("end did not close console")
	}
	if got := m.Local().Sessions[0].State; got != "ended" {
		t.Fatalf("manually ended session state = %q, want ended", got)
	}
}
func TestSnapshotNoBottomLineScroll(t *testing.T) {
	s := &session{screen: newShadowScreen(t, 20, 5), modes: map[ansi.Mode]bool{}}
	s.trackScreen()
	for i := 1; i <= 5; i++ {
		s.screen.WriteString(fmt.Sprintf("\x1b[%d;1H%s", i, strings.Repeat(fmt.Sprint(i), 20)))
	}
	out := s.snapshotLocked()
	target := newShadowScreen(t, 20, 5)
	target.Write(out)
	if target.String() != s.screen.String() {
		t.Fatalf("snapshot scroll: %q vs %q", target.String(), s.screen.String())
	}
}

func TestSnapshotRestoresTUIExitAndSubsequentScrolling(t *testing.T) {
	s := &session{screen: newShadowScreen(t, 30, 10), modes: map[ansi.Mode]bool{}}
	s.trackScreen()
	s.screen.WriteString("shell before TUI\x1b[?1049h\x1b[2;8r\x1b[?6h\x1b[1;1H\x1b[31mTUI")
	target := newShadowScreen(t, 30, 10)
	target.Write(s.snapshotLocked())
	for _, next := range []string{" CONTINUED\x1b[7;1Hbottom\nSCROLLED", "\x1b[?6l\x1b[r\x1b[?1049l"} {
		s.screen.WriteString(next)
		target.WriteString(next)
		if target.String() != s.screen.String() {
			t.Fatalf("reconnect divergence: %q vs %q", target.String(), s.screen.String())
		}
	}
	if !strings.Contains(target.String(), "shell before TUI") {
		t.Fatal("main screen lost when TUI exits")
	}
}

func TestFinalOutputDrainsBeforeExit(t *testing.T) {
	m, secret, f := managerFixture(t)
	id := createSession(t, m, secret)
	data := bytes.Repeat([]byte("final output\r\n"), 12_000)
	if _, err := f.writer.Write(data); err != nil {
		t.Fatal(err)
	}
	f.Close()
	var received []byte
	var offset int64
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for {
		r, err := m.Remote(ctx, Command{Op: "poll", Secret: secret, ID: id, Offset: offset}, "")
		if err != nil {
			t.Fatal(err)
		}
		received = append(received, r.Data...)
		offset = r.Offset
		if r.State != "running" {
			break
		}
	}
	if got := m.Local().Sessions[0].State; got != "exited" {
		t.Fatalf("naturally exited session state = %q, want exited", got)
	}
	if !bytes.Equal(received, data) {
		t.Fatalf("lost final output: received %d expected %d", len(received), len(data))
	}
}

func TestEndAllLocalStopsHostedSessions(t *testing.T) {
	m, secret, _ := managerFixture(t)
	first := createSession(t, m, secret)
	second := createSession(t, m, secret)
	if got := len(m.Local().Sessions); got != 2 {
		t.Fatalf("sessions before end-all = %d, want 2", got)
	}
	if n := m.EndAllLocal(); n != 2 {
		t.Fatalf("EndAllLocal = %d, want 2", n)
	}
	if got := len(m.Local().Sessions); got != 0 {
		t.Fatalf("sessions after end-all = %d, want 0", got)
	}
	if got := len(m.Local().Grants); got != 1 {
		t.Fatalf("end-all revoked grants: %d", got)
	}
	if n := m.EndAllLocal(); n != 0 {
		t.Fatalf("second EndAllLocal = %d, want 0", n)
	}
	for _, id := range []string{first, second} {
		if err := m.EndLocal(id); err == nil {
			t.Fatalf("session %s still present after end-all", id)
		}
	}
}
