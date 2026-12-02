//go:build darwin

package engine

import (
	"net"
	"syscall"

	"golang.org/x/sys/unix"
)

// applyUnicastInterface pins outbound sockets to a physical Darwin interface
// index using IP_BOUND_IF / IPV6_BOUND_IF so multipath traffic stays on the
// chosen adapter instead of falling back to the default route.
func applyUnicastInterface(raw syscall.RawConn, index int, network, address string) error {
	if raw == nil || index <= 0 {
		return nil
	}
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		host = address
	}
	ip := net.ParseIP(host)
	var optionErr error
	if err := raw.Control(func(fd uintptr) {
		if ip != nil && ip.To4() == nil {
			optionErr = unix.SetsockoptInt(int(fd), unix.IPPROTO_IPV6, unix.IPV6_BOUND_IF, index)
			return
		}
		optionErr = unix.SetsockoptInt(int(fd), unix.IPPROTO_IP, unix.IP_BOUND_IF, index)
	}); err != nil {
		return err
	}
	return optionErr
}
