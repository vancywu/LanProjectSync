//go:build windows

package engine

import (
	"syscall"

	"golang.org/x/sys/windows"
)

func configureDiscoverySocket(raw syscall.RawConn) error {
	var sockErr error
	if err := raw.Control(func(fd uintptr) {
		sockErr = windows.SetsockoptInt(windows.Handle(fd), windows.SOL_SOCKET, windows.SO_REUSEADDR, 1)
		if sockErr == nil {
			sockErr = windows.SetsockoptInt(windows.Handle(fd), windows.SOL_SOCKET, windows.SO_BROADCAST, 1)
		}
	}); err != nil {
		return err
	}
	return sockErr
}
