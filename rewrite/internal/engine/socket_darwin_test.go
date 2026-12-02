//go:build darwin

package engine

import (
	"net"
	"syscall"
	"testing"
)

func TestDarwinApplyUnicastInterface(t *testing.T) {
	iface, err := net.InterfaceByName("lo0")
	if err != nil {
		t.Fatalf("lookup lo0 failed: %v", err)
	}

	rawSocket := func(network, addr string) (syscall.RawConn, func()) {
		t.Helper()
		pc, err := net.ListenPacket(network, addr)
		if err != nil {
			t.Fatalf("ListenPacket(%s, %s) failed: %v", network, addr, err)
		}
		sc, ok := pc.(syscall.Conn)
		if !ok {
			_ = pc.Close()
			t.Fatalf("packet conn does not implement syscall.Conn")
		}
		raw, err := sc.SyscallConn()
		if err != nil {
			_ = pc.Close()
			t.Fatalf("SyscallConn failed: %v", err)
		}
		return raw, func() { _ = pc.Close() }
	}

	raw4, cleanup4 := rawSocket("udp4", "127.0.0.1:0")
	defer cleanup4()
	if err := applyUnicastInterface(raw4, 0, "udp4", "127.0.0.1:1"); err != nil {
		t.Fatalf("expected non-positive index to be a no-op, got: %v", err)
	}
	if err := applyUnicastInterface(raw4, iface.Index, "udp4", "127.0.0.1:1"); err != nil {
		t.Fatalf("expected IP_BOUND_IF on lo0 (index %d) to succeed, got: %v", iface.Index, err)
	}
	if err := applyUnicastInterface(raw4, 999999, "udp4", "127.0.0.1:1"); err == nil {
		t.Fatalf("expected invalid IPv4 interface index to fail")
	}

	raw6, cleanup6 := rawSocket("udp6", "[::1]:0")
	defer cleanup6()
	if err := applyUnicastInterface(raw6, iface.Index, "udp6", "[::1]:1"); err != nil {
		t.Fatalf("expected IPV6_BOUND_IF on lo0 (index %d) to succeed, got: %v", iface.Index, err)
	}
	if err := applyUnicastInterface(raw6, 999999, "udp6", "[::1]:1"); err == nil {
		t.Fatalf("expected invalid IPv6 interface index to fail")
	}
}
