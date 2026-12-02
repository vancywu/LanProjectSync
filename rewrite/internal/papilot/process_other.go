//go:build !windows && !darwin

package papilot

import "os/exec"

func hideConsole(*exec.Cmd) {}

func killProcessTree(cmd *exec.Cmd, _ func(string)) {
	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
}

func augmentProcessEnv(env []string) []string { return env }
