//go:build darwin

package terminal

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

var termHostStageMu sync.Mutex

func regularNonSymlink(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode().IsRegular() && info.Mode()&os.ModeSymlink == 0
}

func discoverTermHostBinary() string {
	if env := strings.TrimSpace(os.Getenv("GENERALSTORE_TERMHOST_EXE")); env != "" {
		if abs, err := filepath.Abs(env); err == nil && regularNonSymlink(abs) {
			return abs
		}
	}
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	candidate := filepath.Join(filepath.Dir(exe), darwinTermHostBinaryName)
	if regularNonSymlink(candidate) {
		return candidate
	}
	return ""
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func copySyncedFile(source, target string) error {
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(target+".tmp", os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0700)
	if err != nil {
		return err
	}
	temp := out.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(temp)
		}
	}()
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	if err := out.Sync(); err != nil {
		_ = out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	if err := os.Chmod(temp, 0700); err != nil {
		return err
	}
	if err := os.Rename(temp, target); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func stageDirForBinary(dataDir, sourceExe string) (string, string, error) {
	if dataDir == "" || !regularNonSymlink(sourceExe) {
		return "", "", errors.New("终端宿主路径无效")
	}
	digest, err := fileSHA256(sourceExe)
	if err != nil {
		return "", "", err
	}
	hostDir := filepath.Join(dataDir, "termhost", digest[:12])
	return filepath.Join(hostDir, darwinTermHostBinaryName), hostDir, nil
}

func stageTermHostBinary(dataDir, sourceExe string) (stagedExe, hostDir string, err error) {
	if !regularNonSymlink(sourceExe) {
		return "", "", fmt.Errorf("未找到终端宿主程序：%s", sourceExe)
	}
	digest, err := fileSHA256(sourceExe)
	if err != nil {
		return "", "", err
	}
	tag := digest[:12]
	hostDir = filepath.Join(dataDir, "termhost", tag)
	stagedExe = filepath.Join(hostDir, darwinTermHostBinaryName)

	termHostStageMu.Lock()
	defer termHostStageMu.Unlock()
	if err := os.MkdirAll(hostDir, 0700); err != nil {
		return "", "", err
	}
	if regularNonSymlink(stagedExe) {
		if got, shaErr := fileSHA256(stagedExe); shaErr == nil && strings.EqualFold(got, digest) {
			_ = os.Chmod(stagedExe, 0700)
			return stagedExe, hostDir, nil
		}
	}
	if err := copySyncedFile(sourceExe, stagedExe); err != nil {
		return "", "", err
	}
	return stagedExe, hostDir, nil
}

func cleanupStaleTermHostDirs(dataDir string, keepDirs map[string]bool) {
	if dataDir == "" {
		return
	}
	root := filepath.Join(dataDir, "termhost")
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	normalizedKeep := map[string]bool{}
	for k := range keepDirs {
		if k != "" {
			normalizedKeep[resolveLexicalClean(k)] = true
		}
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		dir := filepath.Join(root, entry.Name())
		if normalizedKeep[resolveLexicalClean(dir)] {
			continue
		}
		_ = os.RemoveAll(dir)
	}
}

type hostedSession struct {
	mu         sync.Mutex
	meta       persistedSession
	finishedAt time.Time
	disposed   bool
	onChange   func()
	stopWatch  context.CancelFunc
	watchDone  chan struct{}
	startWatch sync.Once
}

func spawnHostedSession(dataDir, sourceExe, owner string, view View, cwd string, onChange func()) (managedSession, error) {
	view.Persistent = true
	stagedExe, hostDir, err := stageTermHostBinary(dataDir, sourceExe)
	if err != nil {
		return nil, err
	}
	token := Secret()
	if !validSecret(token) {
		return nil, errors.New("无法生成终端宿主密钥")
	}
	sockPath, err := termHostSocketPath(view.ID)
	if err != nil {
		return nil, err
	}
	boot := hostBootstrap{
		Protocol: hostProtocolVersion,
		ID:       view.ID,
		Name:     view.Name,
		Project:  view.Project,
		Dir:      view.Dir,
		Shell:    view.Shell,
		Cwd:      cwd,
		Cols:     view.Cols,
		Rows:     view.Rows,
		Created:  view.Created,
		PipeName: sockPath,
		Token:    token,
	}
	bootRaw, err := json.Marshal(boot)
	if err != nil {
		return nil, err
	}

	cmd, err := startDetachedTermHost(stagedExe, bootRaw)
	if err != nil {
		return nil, err
	}
	released := false
	defer func() {
		if !released && cmd.Process != nil {
			_ = cmd.Process.Kill()
			_, _ = cmd.Process.Wait()
		}
	}()
	pid := uint32(cmd.Process.Pid)
	procTime, _, _ := queryProcessMeta(pid)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	resp, err := waitTermHostReady(ctx, sockPath, token, pid, procTime)
	if err != nil {
		return nil, err
	}
	released = true
	_ = cmd.Process.Release()
	if resp.View != nil {
		view = *resp.View
		view.Persistent = true
	}
	if resp.PID != 0 {
		pid = resp.PID
		if pt, _, ptErr := queryProcessMeta(pid); ptErr == nil {
			procTime = pt
		}
	}
	hs := &hostedSession{
		meta: persistedSession{
			Version:     hostProtocolVersion,
			ID:          view.ID,
			Owner:       owner,
			PipeName:    sockPath,
			Token:       token,
			PID:         pid,
			ProcessTime: procTime,
			HostDir:     hostDir,
			View:        view,
		},
		onChange: onChange,
	}
	hs.ensureWatcher()
	return hs, nil
}

func startDetachedTermHost(exe string, bootRaw []byte) (*exec.Cmd, error) {
	cmd := exec.Command(exe, "--serve-stdin")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		return nil, fmt.Errorf("启动终端宿主失败：%w", err)
	}
	_, writeErr := stdin.Write(bootRaw)
	closeErr := stdin.Close()
	if writeErr != nil || closeErr != nil {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
		if writeErr != nil {
			return nil, fmt.Errorf("写入终端宿主配置失败：%w", writeErr)
		}
		return nil, fmt.Errorf("关闭终端宿主配置管道失败：%w", closeErr)
	}
	return cmd, nil
}

func waitTermHostReady(ctx context.Context, sockPath, token string, pid uint32, procTime int64) (hostResponse, error) {
	req := hostRequest{Token: token, Op: "info"}
	var lastErr error
	for {
		if err := ctx.Err(); err != nil {
			if metaErr := verifyTermHostProcess(pid, procTime); metaErr != nil {
				return hostResponse{}, fmt.Errorf("终端宿主启动后异常退出：%w", metaErr)
			}
			if lastErr != nil {
				return hostResponse{}, fmt.Errorf("连接终端宿主失败：%w", lastErr)
			}
			return hostResponse{}, err
		}
		attemptCtx, cancel := context.WithTimeout(ctx, 250*time.Millisecond)
		resp, err := pipeRPC(attemptCtx, sockPath, req, true)
		cancel()
		if err == nil {
			if !resp.OK {
				if resp.Error != "" {
					return hostResponse{}, errors.New(resp.Error)
				}
				return hostResponse{}, errors.New("终端宿主初始化失败")
			}
			return resp, nil
		}
		lastErr = err
		if metaErr := verifyTermHostProcess(pid, procTime); metaErr != nil {
			return hostResponse{}, fmt.Errorf("终端宿主启动后异常退出：%w", metaErr)
		}
	}
}

func attachHostedSession(meta persistedSession, onChange func()) (managedSession, error) {
	if !validDarwinSocketPath(meta.PipeName) {
		return nil, errors.New("终端宿主套接字路径无效")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	resp, err := pipeRPC(ctx, meta.PipeName, hostRequest{Token: meta.Token, Op: "info"}, false)
	if err != nil {
		return nil, err
	}
	if !resp.OK || resp.View == nil {
		if resp.Error != "" {
			return nil, errors.New(resp.Error)
		}
		return nil, errors.New("无法接管终端宿主会话")
	}
	view := *resp.View
	if view.ID != meta.ID {
		return nil, errors.New("终端宿主会话标识不匹配")
	}
	view.Persistent = true
	meta.View = view
	if resp.PID != 0 && meta.PID != resp.PID {
		meta.PID = resp.PID
		if ct, _, err := queryProcessMeta(meta.PID); err == nil {
			meta.ProcessTime = ct
		}
	}
	hs := &hostedSession{
		meta:     meta,
		onChange: onChange,
	}
	if view.State != "running" {
		hs.finishedAt = time.Now()
	} else {
		hs.ensureWatcher()
	}
	return hs, nil
}

func (s *hostedSession) ensureWatcher() {
	s.startWatch.Do(func() {
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		s.mu.Lock()
		s.stopWatch = cancel
		s.watchDone = done
		s.mu.Unlock()
		go s.watchLoop(ctx, done)
	})
}

func (s *hostedSession) stopWatcher() {
	s.mu.Lock()
	cancel := s.stopWatch
	done := s.watchDone
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if done != nil {
		<-done
	}
}

func (s *hostedSession) watchLoop(ctx context.Context, done chan struct{}) {
	defer close(done)
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.mu.Lock()
			if s.meta.View.State != "running" {
				s.mu.Unlock()
				return
			}
			sockPath := s.meta.PipeName
			token := s.meta.Token
			pid := s.meta.PID
			procTime := s.meta.ProcessTime
			s.mu.Unlock()

			rpcCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
			resp, err := pipeRPC(rpcCtx, sockPath, hostRequest{Token: token, Op: "info"}, false)
			cancel()
			if err != nil {
				if ctx.Err() != nil {
					return
				}
				if verifyTermHostProcess(pid, procTime) == nil {
					continue
				}
				changed := s.markExited(1)
				if changed && s.onChange != nil {
					s.onChange()
				}
				return
			}
			if resp.OK && resp.View != nil {
				changed := s.applyView(*resp.View)
				if changed && s.onChange != nil {
					s.onChange()
				}
				if resp.View.State != "running" {
					return
				}
			}
		}
	}
}

func (s *hostedSession) applyView(view View) bool {
	view.Persistent = true
	s.mu.Lock()
	defer s.mu.Unlock()
	prev := s.meta.View
	s.meta.View = view
	if view.State != "running" && s.finishedAt.IsZero() {
		s.finishedAt = time.Now()
	}
	return prev.State != view.State || prev.Cols != view.Cols || prev.Rows != view.Rows || prev.Exit != view.Exit
}

func (s *hostedSession) markExited(exit uint32) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.meta.View.State != "running" {
		return false
	}
	s.meta.View.State = "exited"
	s.meta.View.Exit = exit
	if s.finishedAt.IsZero() {
		s.finishedAt = time.Now()
	}
	return true
}

func (s *hostedSession) ownerHash() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.meta.Owner
}

func (s *hostedSession) snapshotView() View {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.meta.View
}

func (s *hostedSession) isInProcess() bool { return false }

func (s *hostedSession) expired(cutoff time.Time) bool {
	s.mu.Lock()
	finished := s.finishedAt
	s.mu.Unlock()
	return !finished.IsZero() && finished.Before(cutoff)
}

func (s *hostedSession) persistedMeta() (persistedSession, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	meta := s.meta
	keep := meta.View.State == "running" || (!s.finishedAt.IsZero() && time.Since(s.finishedAt) < sessionRetention)
	return meta, keep
}

func (s *hostedSession) poll(ctx context.Context, c Command) (Reply, error) {
	s.mu.Lock()
	sockPath := s.meta.PipeName
	token := s.meta.Token
	cached := s.meta.View
	s.mu.Unlock()

	timeoutMs := 12_000
	if deadline, ok := ctx.Deadline(); ok {
		rem := int(time.Until(deadline).Milliseconds())
		if rem <= 0 {
			return Reply{}, context.DeadlineExceeded
		}
		if rem < timeoutMs {
			timeoutMs = rem
		}
		if timeoutMs < 100 {
			timeoutMs = 100
		}
	}

	resp, err := pipeRPC(ctx, sockPath, hostRequest{
		Token:     token,
		Op:        "poll",
		Command:   &c,
		TimeoutMs: timeoutMs,
	}, false)
	if err != nil {
		if ctx.Err() != nil {
			return Reply{}, ctx.Err()
		}
		if cached.State != "running" {
			return Reply{State: cached.State, ID: cached.ID, Offset: c.Offset, Cols: cached.Cols, Rows: cached.Rows, Exit: cached.Exit}, nil
		}
		return Reply{}, errors.New("终端会话已结束")
	}
	if resp.View != nil {
		if s.applyView(*resp.View) && s.onChange != nil {
			s.onChange()
		}
	}
	if !resp.OK || resp.Reply == nil {
		if resp.Error != "" {
			return Reply{}, errors.New(resp.Error)
		}
		return Reply{}, errors.New("终端读取失败")
	}
	return *resp.Reply, nil
}

func (s *hostedSession) sendInput(data []byte) error {
	if len(data) == 0 || len(data) > 16<<10 {
		return errors.New("终端输入过大")
	}
	s.mu.Lock()
	if s.meta.View.State != "running" {
		s.mu.Unlock()
		return errors.New("终端已结束")
	}
	sockPath := s.meta.PipeName
	token := s.meta.Token
	id := s.meta.ID
	s.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := Command{Op: "input", ID: id, Data: append([]byte(nil), data...)}
	resp, err := pipeRPC(ctx, sockPath, hostRequest{Token: token, Op: "input", Command: &cmd}, false)
	if err != nil {
		return errors.New("终端已结束")
	}
	if !resp.OK {
		if resp.Error != "" {
			return errors.New(resp.Error)
		}
		return errors.New("终端输入失败")
	}
	return nil
}

func (s *hostedSession) resize(cols, rows int) error {
	if !dimensions(cols, rows) {
		return errors.New("终端尺寸无效")
	}
	s.mu.Lock()
	if s.meta.View.State != "running" {
		s.mu.Unlock()
		return errors.New("终端已结束")
	}
	sockPath := s.meta.PipeName
	token := s.meta.Token
	id := s.meta.ID
	s.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := Command{Op: "resize", ID: id, Cols: cols, Rows: rows}
	resp, err := pipeRPC(ctx, sockPath, hostRequest{Token: token, Op: "resize", Command: &cmd}, false)
	if err != nil {
		return err
	}
	if resp.View != nil {
		s.applyView(*resp.View)
	}
	if !resp.OK {
		if resp.Error != "" {
			return errors.New(resp.Error)
		}
		return errors.New("调整终端尺寸失败")
	}
	return nil
}

func (s *hostedSession) terminate(wait bool) {
	s.stopWatcher()
	s.mu.Lock()
	sockPath := s.meta.PipeName
	token := s.meta.Token
	pid := s.meta.PID
	procTime := s.meta.ProcessTime
	s.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 2500*time.Millisecond)
	resp, err := pipeRPC(ctx, sockPath, hostRequest{Token: token, Op: "end"}, false)
	cancel()
	if err != nil {
		_ = terminateTermHostPID(pid, procTime)
	} else if wait {
		waitTermHostExit(pid, procTime, 2*time.Second)
	}

	s.mu.Lock()
	if resp.OK && resp.View != nil {
		view := *resp.View
		view.Persistent = true
		s.meta.View = view
	} else if s.meta.View.State == "running" {
		s.meta.View.State = "ended"
	}
	if s.finishedAt.IsZero() {
		s.finishedAt = time.Now()
	}
	s.disposed = true
	s.mu.Unlock()
}

func (s *hostedSession) detach() {
	s.stopWatcher()
}

func (s *hostedSession) dispose() {
	s.mu.Lock()
	if s.disposed || s.meta.View.State == "running" {
		s.mu.Unlock()
		return
	}
	s.disposed = true
	sockPath := s.meta.PipeName
	token := s.meta.Token
	s.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_, _ = pipeRPC(ctx, sockPath, hostRequest{Token: token, Op: "dispose"}, false)
}
