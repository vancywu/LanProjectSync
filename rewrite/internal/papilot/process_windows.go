//go:build windows

package papilot

import (
	"os/exec"
	"strconv"
	"syscall"

	"golang.org/x/sys/windows"
)

func hideConsole(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
}

func killProcessTree(cmd *exec.Cmd, logFn func(string)) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	kill := exec.Command("taskkill.exe", "/PID", strconv.Itoa(cmd.Process.Pid), "/T", "/F")
	hideConsole(kill)
	if output, err := kill.CombinedOutput(); err == nil {
		if logFn != nil {
			logFn(string(output))
		}
		return
	}
	_ = cmd.Process.Kill()
}

func augmentProcessEnv(env []string) []string { return env }
