//go:build windows

package ayakaleaf

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"syscall"
	"time"
	"unicode/utf16"
)

func platformSupported(context.Context) error {
	if _, err := exec.LookPath("wsl.exe"); err != nil {
		return fmt.Errorf("找不到 wsl.exe：%w", err)
	}
	return nil
}

func discoverDistro(ctx context.Context) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "wsl.exe", "--list", "--verbose")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	output, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("读取 WSL2 发行版失败：%s", strings.TrimSpace(decodeWindowsOutput(output)))
	}
	text := decodeWindowsOutput(output)
	var first, preferred string
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if line == "" || strings.Contains(strings.ToLower(line), "windows subsystem") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) == 0 || strings.EqualFold(fields[0], "NAME") {
			continue
		}
		isDefault := fields[0] == "*"
		if isDefault {
			fields = fields[1:]
		}
		if len(fields) == 0 {
			continue
		}
		// `wsl --list --verbose` ends each distro row with its WSL version.
		// Skip WSL 1 so Docker Desktop integration is only attempted in WSL 2.
		if fields[len(fields)-1] != "2" {
			continue
		}
		distro := strings.TrimSpace(fields[0])
		lower := strings.ToLower(distro)
		if strings.Contains(lower, "docker-desktop") || strings.Contains(lower, "docker_desktop") {
			continue
		}
		if first == "" {
			first = distro
		}
		if isDefault {
			preferred = distro
			break
		}
	}
	if preferred != "" {
		return preferred, nil
	}
	if first != "" {
		return first, nil
	}
	return "", errors.New("未找到已安装的 WSL2 Linux 发行版")
}

func runWSL(ctx context.Context, distro, script string) (string, error) {
	if distro == "" {
		return "", errors.New("尚未选择 WSL2 发行版")
	}
	cmd := exec.CommandContext(ctx, "wsl.exe", "-d", distro, "--exec", "bash", "-lc", script)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	output, err := cmd.CombinedOutput()
	text := decodeWindowsOutput(output)
	if err != nil {
		message := strings.TrimSpace(text)
		if message == "" {
			message = err.Error()
		}
		if len(message) > 6000 {
			message = message[len(message)-6000:]
		}
		return text, fmt.Errorf("WSL 命令失败：%s", message)
	}
	return text, nil
}

func startDistroKeepAlive(ctx context.Context, distro string) (*distroKeepAlive, error) {
	if !strings.EqualFold(distro, appDistroName) {
		return nil, errors.New("保持进程仅允许用于 GeneralStore-Ayakaleaf")
	}
	cmd := exec.Command("wsl.exe", "-d", distro, "--exec", "bash", "-lc", `printf '%s\n' 'GENERALSTORE_AYAKALEAF_READY'; exec sleep infinity`)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	cmd.Stderr = io.Discard
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("启动 Ayakaleaf WSL 保持进程失败：%w", err)
	}
	ready := make(chan error, 1)
	go func() {
		line, readErr := bufio.NewReader(stdout).ReadString('\n')
		if readErr == nil && strings.TrimSpace(line) != "GENERALSTORE_AYAKALEAF_READY" {
			readErr = fmt.Errorf("WSL 返回了无法识别的保持进程响应：%s", strings.TrimSpace(line))
		}
		ready <- readErr
	}()
	stopBeforeWait := func() {
		_ = cmd.Process.Kill()
		<-ready
		_ = cmd.Wait()
	}
	timer := time.NewTimer(45 * time.Second)
	defer timer.Stop()
	select {
	case err := <-ready:
		if err != nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
			return nil, fmt.Errorf("启动 Ayakaleaf WSL 保持进程失败：%w", err)
		}
		if err := ctx.Err(); err != nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
			return nil, err
		}
		done := make(chan struct{})
		go func() {
			_ = cmd.Wait()
			close(done)
		}()
		return &distroKeepAlive{
			done: done,
			kill: func() {
				if cmd.Process != nil {
					_ = cmd.Process.Kill()
				}
			},
		}, nil
	case <-ctx.Done():
		stopBeforeWait()
		return nil, ctx.Err()
	case <-timer.C:
		stopBeforeWait()
		return nil, errors.New("等待 Ayakaleaf WSL 保持进程超时")
	}
}

func distroRunning(ctx context.Context, wanted string) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "wsl.exe", "--list", "--running", "--quiet")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	output, err := cmd.CombinedOutput()
	text := decodeWindowsOutput(output)
	if err != nil {
		lower := strings.ToLower(text)
		if strings.Contains(lower, "no running distributions") || strings.Contains(text, "没有正在运行") {
			return false, nil
		}
		return false, fmt.Errorf("读取运行中 WSL 发行版失败：%s", strings.TrimSpace(text))
	}
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		line = strings.TrimSpace(strings.TrimPrefix(line, "*"))
		if strings.EqualFold(line, wanted) {
			return true, nil
		}
	}
	return false, nil
}

func terminateDistroRuntime(ctx context.Context, distro string) error {
	if !strings.EqualFold(distro, appDistroName) {
		return errors.New("停止操作仅允许用于 GeneralStore-Ayakaleaf")
	}
	cmd := exec.CommandContext(ctx, "wsl.exe", "--terminate", distro)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	output, err := cmd.CombinedOutput()
	if err != nil {
		message := strings.TrimSpace(decodeWindowsOutput(output))
		if message == "" {
			message = err.Error()
		}
		return fmt.Errorf("停止 GeneralStore-Ayakaleaf WSL 失败：%s", message)
	}
	return nil
}

func decodeWindowsOutput(raw []byte) string {
	if len(raw) >= 2 && raw[0] == 0xff && raw[1] == 0xfe {
		return decodeUTF16LE(raw[2:])
	}
	if len(raw) >= 2 && raw[0] == 0xfe && raw[1] == 0xff {
		units := make([]uint16, 0, len(raw)/2)
		for i := 2; i+1 < len(raw); i += 2 {
			units = append(units, binary.BigEndian.Uint16(raw[i:i+2]))
		}
		return string(utf16.Decode(units))
	}
	if len(raw) > 0 && len(raw)%2 == 0 {
		oddZeros := 0
		for i := 1; i < len(raw); i += 2 {
			if raw[i] == 0 {
				oddZeros++
			}
		}
		if oddZeros > len(raw)/8 {
			return decodeUTF16LE(raw)
		}
	}
	return strings.ReplaceAll(string(raw), "\x00", "")
}

func decodeUTF16LE(raw []byte) string {
	units := make([]uint16, 0, len(raw)/2)
	for i := 0; i+1 < len(raw); i += 2 {
		units = append(units, binary.LittleEndian.Uint16(raw[i:i+2]))
	}
	return string(utf16.Decode(units))
}
