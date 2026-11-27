//go:build windows

package terminal

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/vt"
	"golang.org/x/sys/windows"
)

func RunHostFromStdin() error {
	if !Supported() {
		return errors.New("需要 Windows 10 1809 或更新版本")
	}
	boot, err := readBootstrapFromStdin(5 * time.Second)
	if err != nil {
		return err
	}
	if err := validateBootstrap(boot); err != nil {
		return err
	}
	pty, err := startConsole(boot.Shell, boot.Cwd, boot.Cols, boot.Rows)
	if err != nil {
		return err
	}
	s := &session{
		view: View{
			ID:         boot.ID,
			Name:       boot.Name,
			Project:    boot.Project,
			Dir:        boot.Dir,
			Shell:      boot.Shell,
			State:      "running",
			Created:    boot.Created,
			Cols:       boot.Cols,
			Rows:       boot.Rows,
			Persistent: true,
		},
		pty:       pty,
		screen:    vt.NewEmulator(boot.Cols, boot.Rows),
		modes:     map[ansi.Mode]bool{},
		wake:      make(chan struct{}),
		inputs:    make(chan []byte, 32),
		done:      make(chan struct{}),
		inputDone: make(chan struct{}),
		readDone:  make(chan struct{}),
		waitDone:  make(chan struct{}),
		closeDone: make(chan struct{}),
	}
	s.screen.SetScrollbackSize(0)
	s.trackScreen()

	sa, err := currentUserPipeSecurityAttributes()
	if err != nil {
		_ = pty.Close()
		return err
	}
	stopEvent, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		_ = pty.Close()
		return err
	}
	defer windows.CloseHandle(stopEvent)

	firstPipe, err := createPipeServerInstance(boot.PipeName, sa)
	if err != nil {
		_ = pty.Close()
		return fmt.Errorf("创建终端通信管道失败：%w", err)
	}

	var stopping int32
	var stopOnce sync.Once
	var retentionMu sync.Mutex
	var retentionTimer *time.Timer
	stopServer := func() {
		stopOnce.Do(func() {
			atomic.StoreInt32(&stopping, 1)
			retentionMu.Lock()
			if retentionTimer != nil {
				retentionTimer.Stop()
				retentionTimer = nil
			}
			retentionMu.Unlock()
			_ = windows.SetEvent(stopEvent)
		})
	}

	go io.Copy(io.Discard, s.screen)
	go s.read(nil)
	go s.input()
	go s.wait(func() {
		retentionMu.Lock()
		if atomic.LoadInt32(&stopping) == 0 && retentionTimer == nil {
			retentionTimer = time.AfterFunc(sessionRetention, stopServer)
		}
		retentionMu.Unlock()
	})

	var handlersWG sync.WaitGroup
	nextPipe := firstPipe
	for {
		var h windows.Handle
		if nextPipe != windows.InvalidHandle {
			h = nextPipe
			nextPipe = windows.InvalidHandle
		} else {
			if atomic.LoadInt32(&stopping) != 0 {
				break
			}
			h, err = createPipeServerInstance(boot.PipeName, sa)
			if err != nil {
				time.Sleep(20 * time.Millisecond)
				continue
			}
		}
		if atomic.LoadInt32(&stopping) != 0 {
			_ = windows.CloseHandle(h)
			break
		}
		err = connectPipeOverlapped(h, stopEvent)
		if errors.Is(err, errServerStopped) || atomic.LoadInt32(&stopping) != 0 {
			_ = windows.CloseHandle(h)
			break
		}
		if err != nil {
			_ = windows.CloseHandle(h)
			time.Sleep(20 * time.Millisecond)
			continue
		}
		handlersWG.Add(1)
		go serveHostPipeClient(h, s, boot.Token, &handlersWG, stopServer)
	}

	doneWait := make(chan struct{})
	go func() {
		handlersWG.Wait()
		close(doneWait)
	}()
	select {
	case <-doneWait:
	case <-time.After(1500 * time.Millisecond):
	}

	if s.snapshotView().State == "running" {
		s.terminate(true)
	}
	return nil
}

func readBootstrapFromStdin(timeout time.Duration) (hostBootstrap, error) {
	type readRes struct {
		raw []byte
		err error
	}
	ch := make(chan readRes, 1)
	go func() {
		raw, err := io.ReadAll(io.LimitReader(os.Stdin, (64<<10)+1))
		ch <- readRes{raw: raw, err: err}
	}()
	var res readRes
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case res = <-ch:
	case <-timer.C:
		_ = os.Stdin.Close()
		return hostBootstrap{}, errors.New("读取终端配置超时")
	}
	_ = os.Stdin.Close()
	if res.err != nil {
		return hostBootstrap{}, res.err
	}
	if len(res.raw) == 0 || len(res.raw) > 64<<10 {
		return hostBootstrap{}, errors.New("终端宿主配置大小无效")
	}
	var boot hostBootstrap
	if err := json.Unmarshal(res.raw, &boot); err != nil {
		return hostBootstrap{}, err
	}
	return boot, nil
}

func validateBootstrap(boot hostBootstrap) error {
	if boot.Protocol != hostProtocolVersion {
		return errors.New("终端宿主协议版本不支持")
	}
	if strings.TrimSpace(boot.ID) == "" || len(boot.ID) > 128 || !validSecret(boot.Token) {
		return errors.New("终端宿主身份配置无效")
	}
	if !strings.HasPrefix(strings.ToLower(boot.PipeName), strings.ToLower(`\\.\pipe\GeneralStore-TermHost-`)) {
		return errors.New("终端宿主管道名称无效")
	}
	if (boot.Shell != "powershell" && boot.Shell != "cmd") || !dimensions(boot.Cols, boot.Rows) {
		return errors.New("终端启动参数无效")
	}
	info, err := os.Stat(boot.Cwd)
	if err != nil || !info.IsDir() {
		return errors.New("终端工作目录不存在")
	}
	return nil
}

func serveHostPipeClient(h windows.Handle, s *session, expectedToken string, wg *sync.WaitGroup, stopServer func()) {
	defer wg.Done()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	rw, cleanup, err := newOverlappedPipeIO(ctx, h)
	if err != nil {
		_ = windows.DisconnectNamedPipe(h)
		_ = windows.CloseHandle(h)
		return
	}
	shouldStop := false
	wroteResp := false
	defer func() {
		if wroteResp {
			_ = windows.FlushFileBuffers(h)
		}
		_ = windows.DisconnectNamedPipe(h)
		_ = windows.CloseHandle(h)
		cleanup()
		if shouldStop {
			stopServer()
		}
	}()

	var req hostRequest
	if err := readHostFrame(rw, &req, maxHostRequestBytes); err != nil {
		return
	}
	if req.Protocol != hostProtocolVersion || subtle.ConstantTimeCompare([]byte(req.Token), []byte(expectedToken)) != 1 {
		if writeHostFrame(rw, hostResponse{Error: "终端宿主授权无效"}, maxHostResponseBytes) == nil {
			wroteResp = true
		}
		return
	}

	var resp hostResponse
	switch req.Op {
	case "info":
		view := s.snapshotView()
		resp = hostResponse{OK: true, View: &view, PID: uint32(os.Getpid())}
	case "poll":
		if req.Command == nil {
			resp = hostResponse{Error: "缺少终端拉取参数"}
			break
		}
		waitDur := 12 * time.Second
		if req.TimeoutMs > 0 {
			d := time.Duration(req.TimeoutMs) * time.Millisecond
			if d < 100*time.Millisecond {
				d = 100 * time.Millisecond
			} else if d > 12*time.Second {
				d = 12 * time.Second
			}
			waitDur = d
		}
		reply, err := s.pollWithTimeout(ctx, *req.Command, waitDur)
		view := s.snapshotView()
		if err != nil {
			resp = hostResponse{Error: err.Error(), View: &view}
		} else {
			resp = hostResponse{OK: true, Reply: &reply, View: &view}
		}
	case "input":
		if req.Command == nil {
			resp = hostResponse{Error: "缺少终端输入参数"}
			break
		}
		if err := s.sendInput(req.Command.Data); err != nil {
			resp = hostResponse{Error: err.Error()}
		} else {
			resp = hostResponse{OK: true, Reply: &Reply{State: "running"}}
		}
	case "resize":
		if req.Command == nil {
			resp = hostResponse{Error: "缺少终端尺寸参数"}
			break
		}
		if err := s.resize(req.Command.Cols, req.Command.Rows); err != nil {
			resp = hostResponse{Error: err.Error()}
		} else {
			view := s.snapshotView()
			resp = hostResponse{OK: true, Reply: &Reply{State: "running"}, View: &view}
		}
	case "end":
		s.terminate(true)
		view := s.snapshotView()
		reply := Reply{State: view.State, ID: view.ID, Exit: view.Exit}
		resp = hostResponse{OK: true, Reply: &reply, View: &view}
		shouldStop = true
	case "dispose":
		view := s.snapshotView()
		if view.State == "running" {
			resp = hostResponse{Error: "终端仍在运行", View: &view}
		} else {
			resp = hostResponse{OK: true, View: &view}
			shouldStop = true
		}
	default:
		resp = hostResponse{Error: "终端宿主操作无效"}
	}

	if writeHostFrame(rw, resp, maxHostResponseBytes) == nil {
		wroteResp = true
	}
}
