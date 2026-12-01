//go:build !windows

package papilot

import "os/exec"

func hideConsole(*exec.Cmd) {}
