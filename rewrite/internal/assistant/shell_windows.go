//go:build windows

package assistant

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"syscall"
)

const createNoWindow = 0x08000000

type cappedBuffer struct {
	mu      sync.Mutex
	buf     strings.Builder
	limit   int
	dropped int
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := len(p)
	if b.limit <= 0 {
		b.limit = 24000
	}
	remain := b.limit - b.buf.Len()
	if remain > 0 {
		if len(p) > remain {
			b.buf.Write(p[:remain])
			b.dropped += len(p) - remain
		} else {
			b.buf.Write(p)
		}
	} else {
		b.dropped += n
	}
	return n, nil
}

func (b *cappedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := b.buf.String()
	if b.dropped > 0 {
		out += fmt.Sprintf("\n…（输出超过 %d 字节，已截断）", b.limit)
	}
	return out
}

func runPowerShell(ctx context.Context, root, script string, maxOutput int) (string, error) {
	if strings.TrimSpace(root) == "" {
		return "", errors.New("尚未设置工作区")
	}
	cmd := exec.CommandContext(ctx, "powershell.exe", "-NoLogo", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", "-")
	cmd.Dir = root
	cmd.Env = safeEnv()
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
	// Force UTF-8 on both PowerShell's console output and native command
	// output. Without this, Chinese paths and tool output arrive as GBK/UTF-16
	// bytes on some Windows installations and look corrupted in the transcript.
	prelude := "[Console]::OutputEncoding = [Text.UTF8Encoding]::new($false)\n$OutputEncoding = [Text.UTF8Encoding]::new($false)\n"
	cmd.Stdin = strings.NewReader(prelude + script)
	out := &cappedBuffer{limit: maxOutput}
	cmd.Stdout = out
	cmd.Stderr = out
	err := cmd.Run()
	text := out.String()
	if ctx.Err() == context.DeadlineExceeded {
		if cmd.Process != nil {
			_ = exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(cmd.Process.Pid)).Run()
		}
		return text, fmt.Errorf("命令执行超时（%s）", timeoutText(ctx))
	}
	if ctx.Err() == context.Canceled {
		return text, errors.New("命令已取消")
	}
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return text, fmt.Errorf("命令退出码 %d", exitErr.ExitCode())
		}
		return text, fmt.Errorf("启动 PowerShell 失败：%w", err)
	}
	return text, nil
}

func timeoutText(ctx context.Context) string {
	if deadline, ok := ctx.Deadline(); ok {
		return deadline.Format("15:04:05")
	}
	return "未知"
}

func safeEnv() []string {
	var out []string
	for _, item := range os.Environ() {
		name := item
		if i := strings.IndexByte(item, '='); i >= 0 {
			name = item[:i]
		}
		upper := strings.ToUpper(name)
		if strings.Contains(upper, "KEY") || strings.Contains(upper, "TOKEN") || strings.Contains(upper, "SECRET") || strings.Contains(upper, "PASSWORD") || strings.Contains(upper, "CREDENTIAL") {
			continue
		}
		out = append(out, item)
	}
	out = append(out, "LPS_ASSISTANT=1")
	return out
}
