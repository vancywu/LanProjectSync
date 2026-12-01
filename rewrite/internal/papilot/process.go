package papilot

import (
	"bufio"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

//go:embed supervisor.mjs
var supervisorFiles embed.FS

type supervisorMessage struct {
	Type   string `json:"type"`
	ID     string `json:"id"`
	URL    string `json:"url"`
	Busy   bool   `json:"busy"`
	Code   *int   `json:"code"`
	Signal string `json:"signal"`
}

type managedProcess struct {
	manager  *Manager
	cmd      *exec.Cmd
	stdin    io.WriteCloser
	done     chan struct{}
	ready    chan struct{}
	readyDo  sync.Once
	mu       sync.Mutex
	writeMu  sync.Mutex
	url      string
	readyErr error
	exitErr  error
	pending  map[string]chan bool
	request  uint64
}

func newManagedProcess(manager *Manager, version string) (*managedProcess, error) {
	versionRoot := manager.versionDir(version)
	nodeExe := filepath.Join(manager.nodeHome, "node.exe")
	supervisorPath := filepath.Join(manager.root, "supervisor.mjs")
	entry := filepath.Join(versionRoot, "node_modules", "papilot", "bin", "papilot.mjs")
	if !fileExists(nodeExe) || !fileExists(entry) {
		return nil, errors.New("Papilot 或 Node.js 运行文件不完整，请重装 Papilot。")
	}
	if err := os.MkdirAll(manager.root, 0700); err != nil {
		return nil, err
	}
	script, err := supervisorFiles.ReadFile("supervisor.mjs")
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(supervisorPath, script, 0600); err != nil {
		return nil, err
	}
	cmd := exec.Command(nodeExe, supervisorPath, entry, "--port", strconv.Itoa(listenPort), "--data", manager.dataDir)
	hideConsole(cmd)
	cmd.Dir = versionRoot
	cmd.Env = replaceEnv(os.Environ(), map[string]string{
		"PAPILOT_DATA":               manager.dataDir,
		"PAPILOT_DESKTOP":            "1",
		"PAPILOT_INSTALL_METHOD":     "managed",
		"PAPILOT_PORT":               strconv.Itoa(listenPort),
		"PAPILOT_DESKTOP_DEMO":       "0",
		"NPM_CONFIG_CACHE":           manager.cacheDir,
		"NPM_CONFIG_UPDATE_NOTIFIER": "false",
	})
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return nil, err
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("启动 Papilot 进程失败：%w", err)
	}
	p := &managedProcess{manager: manager, cmd: cmd, stdin: stdin, done: make(chan struct{}), ready: make(chan struct{}), pending: map[string]chan bool{}}
	go p.readProtocol(stdout)
	go p.readLog(stderr)
	go func() { p.finish(cmd.Wait()) }()
	return p, nil
}

func (p *managedProcess) waitReady(ctx context.Context) (string, error) {
	readyCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	select {
	case <-p.ready:
		p.mu.Lock()
		defer p.mu.Unlock()
		return p.url, p.readyErr
	case <-p.done:
		p.mu.Lock()
		defer p.mu.Unlock()
		if p.readyErr != nil {
			return "", p.readyErr
		}
		return "", errors.New("Papilot 服务在就绪前退出。")
	case <-readyCtx.Done():
		return "", fmt.Errorf("等待 Papilot 服务启动超时：%w", readyCtx.Err())
	}
}

func (p *managedProcess) canSwitch(ctx context.Context) (bool, error) {
	id := strconv.FormatUint(atomic.AddUint64(&p.request, 1), 10)
	result := make(chan bool, 1)
	p.mu.Lock()
	select {
	case <-p.done:
		p.mu.Unlock()
		return false, errors.New("Papilot 服务已停止。")
	default:
	}
	p.pending[id] = result
	p.mu.Unlock()
	if err := p.send(map[string]string{"type": "can-switch", "id": id}); err != nil {
		p.mu.Lock()
		delete(p.pending, id)
		p.mu.Unlock()
		return false, err
	}
	requestCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	select {
	case busy, ok := <-result:
		if !ok {
			return false, errors.New("Papilot 服务已停止。")
		}
		return busy, nil
	case <-p.done:
		return false, errors.New("Papilot 服务已停止。")
	case <-requestCtx.Done():
		p.mu.Lock()
		delete(p.pending, id)
		p.mu.Unlock()
		return false, requestCtx.Err()
	}
}

func (p *managedProcess) send(message any) error {
	data, err := json.Marshal(message)
	if err != nil {
		return err
	}
	p.writeMu.Lock()
	defer p.writeMu.Unlock()
	if p.stdin == nil {
		return errors.New("Papilot 控制通道已关闭。")
	}
	if _, err := p.stdin.Write(append(data, '\n')); err != nil {
		return fmt.Errorf("写入 Papilot 控制通道失败：%w", err)
	}
	return nil
}

func (p *managedProcess) stop(ctx context.Context, force bool) error {
	select {
	case <-p.done:
		return nil
	default:
	}
	_ = p.send(map[string]string{"type": "shutdown"})
	p.writeMu.Lock()
	if p.stdin != nil {
		_ = p.stdin.Close()
		p.stdin = nil
	}
	p.writeMu.Unlock()
	if force {
		p.killTree()
	}
	select {
	case <-p.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (p *managedProcess) killTree() {
	if p.cmd == nil || p.cmd.Process == nil {
		return
	}
	if runtimeOS() == "windows/amd64" {
		kill := exec.Command("taskkill.exe", "/PID", strconv.Itoa(p.cmd.Process.Pid), "/T", "/F")
		hideConsole(kill)
		if output, err := kill.CombinedOutput(); err == nil {
			p.manager.appendLog(string(output))
			return
		}
	}
	_ = p.cmd.Process.Kill()
}

func (p *managedProcess) readProtocol(reader io.Reader) {
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 4096), 1024*1024)
	for scanner.Scan() {
		var message supervisorMessage
		if err := json.Unmarshal(scanner.Bytes(), &message); err != nil {
			p.manager.appendLog(scanner.Text())
			continue
		}
		switch message.Type {
		case "ready":
			if err := validateLocalURL(message.URL); err != nil {
				p.setReady("", err)
			} else {
				p.setReady(message.URL, nil)
			}
		case "can-switch":
			p.mu.Lock()
			result := p.pending[message.ID]
			delete(p.pending, message.ID)
			p.mu.Unlock()
			if result != nil {
				result <- message.Busy
			}
		case "exit":
			if message.Code != nil && *message.Code != 0 {
				p.manager.appendLog(fmt.Sprintf("Papilot supervisor exited with code %d", *message.Code))
			} else if message.Signal != "" {
				p.manager.appendLog("Papilot supervisor stopped: " + message.Signal)
			}
		}
	}
	if err := scanner.Err(); err != nil {
		p.manager.appendLog(err.Error())
	}
}

func (p *managedProcess) readLog(reader io.Reader) {
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 4096), 1024*1024)
	for scanner.Scan() {
		p.manager.appendLog(scanner.Text())
	}
	if err := scanner.Err(); err != nil {
		p.manager.appendLog(err.Error())
	}
}

func (p *managedProcess) setReady(address string, err error) {
	p.readyDo.Do(func() {
		p.mu.Lock()
		p.url, p.readyErr = address, err
		p.mu.Unlock()
		close(p.ready)
	})
}

func (p *managedProcess) finish(err error) {
	p.mu.Lock()
	p.exitErr = err
	needsReadySignal := p.readyErr == nil && p.url == ""
	if needsReadySignal {
		p.readyErr = errors.New("Papilot 服务在就绪前退出。")
	}
	for id, result := range p.pending {
		delete(p.pending, id)
		close(result)
	}
	p.mu.Unlock()
	if needsReadySignal {
		p.readyDo.Do(func() { close(p.ready) })
	}
	close(p.done)
	p.manager.processExited(p, err)
}

func validateLocalURL(value string) error {
	parsed, err := url.Parse(value)
	if err != nil || parsed.Scheme != "http" || parsed.User != nil || parsed.Path != "" && parsed.Path != "/" || parsed.RawQuery != "" || parsed.Fragment != "" {
		return errors.New("Papilot 返回了无效的本地服务地址。")
	}
	if !strings.EqualFold(parsed.Hostname(), "127.0.0.1") || parsed.Port() == "" {
		return errors.New("Papilot 服务未绑定到本机回环地址。")
	}
	return nil
}
