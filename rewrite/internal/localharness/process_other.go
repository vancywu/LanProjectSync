//go:build !windows

package localharness

import "os/exec"

func hideProcessWindow(*exec.Cmd) {}
