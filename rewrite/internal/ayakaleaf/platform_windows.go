//go:build windows

package ayakaleaf

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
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
