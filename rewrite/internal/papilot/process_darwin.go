//go:build darwin

package papilot

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

func hideConsole(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

func killProcessTree(cmd *exec.Cmd, _ func(string)) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	if pid := cmd.Process.Pid; pid > 0 {
		if err := syscall.Kill(-pid, syscall.SIGKILL); err == nil {
			return
		}
	}
	_ = cmd.Process.Kill()
}

func augmentProcessEnv(env []string) []string {
	extra := []string{"/opt/homebrew/bin", "/usr/local/bin", "/opt/local/bin", "/Library/TeX/texbin", "/usr/bin", "/bin", "/usr/sbin", "/sbin"}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		extra = append(extra,
			filepath.Join(home, "Library", "TinyTeX", "bin", "universal-darwin"),
			filepath.Join(home, ".TinyTeX", "bin", "universal-darwin"),
		)
	}
	mergePath := func(existing string) string {
		seen := map[string]bool{}
		parts := make([]string, 0, len(extra)+8)
		add := func(p string) {
			p = strings.TrimSpace(p)
			if p == "" || seen[p] {
				return
			}
			seen[p] = true
			parts = append(parts, p)
		}
		for _, p := range strings.Split(existing, string(os.PathListSeparator)) {
			add(p)
		}
		for _, p := range extra {
			add(p)
		}
		return strings.Join(parts, string(os.PathListSeparator))
	}

	out := make([]string, 0, len(env)+1)
	foundPath := false
	for _, entry := range env {
		key, val, ok := strings.Cut(entry, "=")
		if ok && key == "PATH" {
			if !foundPath {
				out = append(out, "PATH="+mergePath(val))
				foundPath = true
			}
			continue
		}
		out = append(out, entry)
	}
	if !foundPath {
		out = append(out, "PATH="+mergePath(""))
	}
	return out
}
