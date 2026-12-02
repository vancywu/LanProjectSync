//go:build !windows && !darwin

package engine

import "syscall"

// applyUnicastInterface is a no-op outside Windows. The local address binding in
// net.Dialer still selects the adapter, so multipath works without the option.
func applyUnicastInterface(raw syscall.RawConn, index int, network, address string) error {
	return nil
}
