//go:build darwin

package terminal

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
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

	"github.com/creack/pty"
)

func Supported() bool { return true }

type darwinConsole struct {
	ptmx         *os.File
	cmd          *exec.Cmd
	pgid         int
	mu           sync.Mutex
	closed       bool
	waitDone     chan struct{}
	exitCode     uint32
	waitErr      error
	shutdownOnce sync.Once
	closeOnce    sync.Once
	shutdownErr  error
	closeErr     error
}

func (c *darwinConsole) Read(p []byte) (int, error) {
	return c.ptmx.Read(p)
}

func (c *darwinConsole) Write(p []byte) (int, error) {
	return c.ptmx.Write(p)
}

func (c *darwinConsole) Resize(width, height int) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return errors.New("终端已关闭")
	}
	return pty.Setsize(c.ptmx, &pty.Winsize{Cols: uint16(width), Rows: uint16(height)})
}

func (c *darwinConsole) Shutdown(terminate bool) error {
	c.shutdownOnce.Do(func() {
		c.mu.Lock()
		c.closed = true
		pgid := c.pgid
		c.mu.Unlock()
		if terminate && pgid > 0 {
			_ = syscall.Kill(-pgid, syscall.SIGTERM)
			select {
			case <-c.waitDone:
			case <-time.After(300 * time.Millisecond):
				_ = syscall.Kill(-pgid, syscall.SIGKILL)
			}
		}
	})
	return c.shutdownErr
}

func (c *darwinConsole) Close() error {
	c.closeOnce.Do(func() {
		_ = c.Shutdown(true)
		c.closeErr = c.ptmx.Close()
		select {
		case <-c.waitDone:
		case <-time.After(300 * time.Millisecond):
		}
	})
	return c.closeErr
}

func (c *darwinConsole) Wait(ctx context.Context) (uint32, error) {
	select {
	case <-c.waitDone:
		return c.exitCode, c.waitErr
	case <-ctx.Done():
		return 0, ctx.Err()
	}
}

func resolveDarwinShell(requested string) (string, []string) {
	executable := func(p string) bool {
		info, err := os.Stat(p)
		return err == nil && info.Mode().IsRegular() && info.Mode()&0111 != 0
	}
	switch strings.ToLower(strings.TrimSpace(requested)) {
	case "sh":
		return "/bin/sh", nil
	case "bash":
		if executable("/bin/bash") {
			return "/bin/bash", []string{"-l"}
		}
		return "/bin/sh", nil
	case "zsh":
		if executable("/bin/zsh") {
			return "/bin/zsh", []string{"-l"}
		}
		return "/bin/sh", nil
	default:
		if envShell := strings.TrimSpace(os.Getenv("SHELL")); envShell != "" {
			for _, prefix := range []string{"/bin/", "/usr/bin/", "/opt/homebrew/bin/", "/usr/local/bin/"} {
				if strings.HasPrefix(envShell, prefix) && executable(envShell) {
					if strings.HasSuffix(envShell, "/sh") {
						return envShell, nil
					}
					return envShell, []string{"-l"}
				}
			}
		}
		if executable("/bin/zsh") {
			return "/bin/zsh", []string{"-l"}
		}
		if executable("/bin/bash") {
			return "/bin/bash", []string{"-l"}
		}
		return "/bin/sh", nil
	}
}

func darwinTerminalEnv() []string {
	env := os.Environ()
	overrides := map[string]string{
		"TERM":      "xterm-256color",
		"COLORTERM": "truecolor",
	}
	hasLang := false
	currentPath := ""
	out := make([]string, 0, len(env)+4)
	for _, entry := range env {
		key, val, ok := strings.Cut(entry, "=")
		if !ok {
			out = append(out, entry)
			continue
		}
		switch key {
		case "TERM", "COLORTERM":
			continue
		case "LANG":
			hasLang = strings.TrimSpace(val) != ""
		case "PATH":
			currentPath = val
			continue
		}
		out = append(out, entry)
	}
	for k, v := range overrides {
		out = append(out, k+"="+v)
	}
	if !hasLang {
		out = append(out, "LANG=en_US.UTF-8")
	}
	out = append(out, "PATH="+mergeDarwinPath(currentPath))
	return out
}

func mergeDarwinPath(existing string) string {
	seen := map[string]bool{}
	parts := make([]string, 0, 12)
	add := func(dir string) {
		dir = strings.TrimSpace(dir)
		if dir == "" || seen[dir] {
			return
		}
		seen[dir] = true
		parts = append(parts, dir)
	}
	for _, dir := range strings.Split(existing, string(os.PathListSeparator)) {
		add(dir)
	}
	for _, extra := range []string{"/opt/homebrew/bin", "/usr/local/bin", "/usr/bin", "/bin", "/usr/sbin", "/sbin"} {
		add(extra)
	}
	return strings.Join(parts, string(os.PathListSeparator))
}

func startConsole(shell, cwd string, cols, rows int) (console, error) {
	exe, args := resolveDarwinShell(shell)
	cmd := exec.Command(exe, args...)
	cmd.Dir = cwd
	cmd.Env = darwinTerminalEnv()

	ptmx, err := pty.StartWithSize(cmd, &pty.Winsize{
		Cols: uint16(cols),
		Rows: uint16(rows),
	})
	if err != nil {
		return nil, fmt.Errorf("启动终端失败：%w", err)
	}
	dc := &darwinConsole{
		ptmx:     ptmx,
		cmd:      cmd,
		pgid:     cmd.Process.Pid,
		waitDone: make(chan struct{}),
	}
	go func() {
		defer close(dc.waitDone)
		err := cmd.Wait()
		if err != nil {
			var exitErr *exec.ExitError
			if errors.As(err, &exitErr) {
				dc.exitCode = uint32(exitErr.ExitCode())
			} else {
				dc.exitCode = 1
				dc.waitErr = err
			}
		}
	}()
	return dc, nil
}

const darwinVaultHeader = "GSV1"

var darwinVaultKeyMu sync.Mutex

func loadOrCreateDarwinVaultKey() ([]byte, error) {
	cfgDir, err := os.UserConfigDir()
	if err != nil {
		return nil, fmt.Errorf("定位用户配置目录失败：%w", err)
	}
	keyPath := filepath.Join(cfgDir, "GeneralStore", ".credential-key")
	darwinVaultKeyMu.Lock()
	defer darwinVaultKeyMu.Unlock()

	if raw, err := os.ReadFile(keyPath); err == nil && len(raw) == 32 {
		return raw, nil
	} else if err != nil && !os.IsNotExist(err) {
		return nil, err
	}

	dir := filepath.Dir(keyPath)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	key := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, key); err != nil {
		return nil, err
	}
	temp, err := os.CreateTemp(dir, ".credential-key-*")
	if err != nil {
		return nil, err
	}
	tempPath := temp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tempPath)
		}
	}()
	if err := temp.Chmod(0600); err != nil {
		_ = temp.Close()
		return nil, err
	}
	if _, err := temp.Write(key); err != nil {
		_ = temp.Close()
		return nil, err
	}
	if err := temp.Sync(); err != nil {
		_ = temp.Close()
		return nil, err
	}
	if err := temp.Close(); err != nil {
		return nil, err
	}
	if err := os.Rename(tempPath, keyPath); err != nil {
		return nil, err
	}
	cleanup = false
	return key, nil
}

func protect(raw []byte) ([]byte, error) {
	key, err := loadOrCreateDarwinVaultKey()
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, err
	}
	out := make([]byte, 0, len(darwinVaultHeader)+len(nonce)+len(raw)+gcm.Overhead())
	out = append(out, darwinVaultHeader...)
	out = append(out, nonce...)
	out = gcm.Seal(out, nonce, raw, nil)
	return out, nil
}

func unprotect(raw []byte) ([]byte, error) {
	if len(raw) < len(darwinVaultHeader) || string(raw[:len(darwinVaultHeader)]) != darwinVaultHeader {
		return nil, errors.New("终端凭据格式无效")
	}
	key, err := loadOrCreateDarwinVaultKey()
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	payload := raw[len(darwinVaultHeader):]
	if len(payload) < gcm.NonceSize() {
		return nil, errors.New("终端凭据内容不完整")
	}
	nonce := payload[:gcm.NonceSize()]
	ciphertext := payload[gcm.NonceSize():]
	return gcm.Open(nil, nonce, ciphertext, nil)
}
