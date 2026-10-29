//go:build windows

package engine

import (
	"math/bits"
	"net"
	"syscall"

	"golang.org/x/sys/windows"
)

// Windows accepts IP_UNICAST_IF for IPv4 with the interface index in network
// byte order, while IPV6_UNICAST_IF takes host byte order. Getting that wrong
// silently binds to a random adapter, so both paths are explicit here.
const (
	ipUnicastIF   = 31
	ipv6UnicastIF = 31
)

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
		handle := windows.Handle(fd)
		if ip != nil && ip.To4() == nil {
			optionErr = windows.SetsockoptInt(handle, windows.IPPROTO_IPV6, ipv6UnicastIF, index)
			return
		}
		optionErr = windows.SetsockoptInt(handle, windows.IPPROTO_IP, ipUnicastIF, int(bits.ReverseBytes32(uint32(index))))
	}); err != nil {
		return err
	}
	return optionErr
}
