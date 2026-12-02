//go:build darwin

package terminal

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/vt"
)

func RunHostFromStdin() error {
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

	_ = os.Remove(boot.PipeName)
	ln, err := net.Listen("unix", boot.PipeName)
	if err != nil {
		_ = pty.Close()
		return fmt.Errorf("创建终端通信套接字失败：%w", err)
	}
	_ = os.Chmod(boot.PipeName, 0600)
	defer func() {
		_ = ln.Close()
		_ = os.Remove(boot.PipeName)
	}()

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
			_ = ln.Close()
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
	for {
		if atomic.LoadInt32(&stopping) != 0 {
			break
		}
		conn, err := ln.Accept()
		if err != nil {
			if atomic.LoadInt32(&stopping) != 0 || errors.Is(err, net.ErrClosed) {
				break
			}
			time.Sleep(20 * time.Millisecond)
			continue
		}
		if atomic.LoadInt32(&stopping) != 0 {
			_ = conn.Close()
			break
		}
		handlersWG.Add(1)
		go serveHostUnixClient(conn, s, boot.Token, &handlersWG, stopServer)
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
	if boot.ID == "" || len(boot.ID) > 128 || !validSecret(boot.Token) {
		return errors.New("终端宿主身份配置无效")
	}
	if !validDarwinSocketPath(boot.PipeName) {
		return errors.New("终端宿主套接字路径无效")
	}
	switch boot.Shell {
	case "powershell", "cmd", "zsh", "bash", "sh":
	default:
		return errors.New("终端启动参数无效")
	}
	if !dimensions(boot.Cols, boot.Rows) {
		return errors.New("终端启动参数无效")
	}
	info, err := os.Stat(boot.Cwd)
	if err != nil || !info.IsDir() {
		return errors.New("终端工作目录不存在")
	}
	return nil
}

func serveHostUnixClient(conn net.Conn, s *session, expectedToken string, wg *sync.WaitGroup, stopServer func()) {
	defer wg.Done()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	_ = conn.SetDeadline(time.Now().Add(20 * time.Second))

	shouldStop := false
	defer func() {
		_ = conn.Close()
		if shouldStop {
			stopServer()
		}
	}()

	var req hostRequest
	if err := readHostFrame(conn, &req, maxHostRequestBytes); err != nil {
		return
	}
	if req.Protocol != hostProtocolVersion || subtle.ConstantTimeCompare([]byte(req.Token), []byte(expectedToken)) != 1 {
		_ = writeHostFrame(conn, hostResponse{Error: "终端宿主授权无效"}, maxHostResponseBytes)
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

	_ = writeHostFrame(conn, resp, maxHostResponseBytes)
}
