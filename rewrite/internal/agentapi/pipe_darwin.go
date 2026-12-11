//go:build darwin

package agentapi

import (
	"context"
	"net"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

type userListener struct {
	*net.UnixListener
}

func (l userListener) Accept() (net.Conn, error) {
	for {
		conn, err := l.AcceptUnix()
		if err != nil {
			return nil, err
		}
		raw, err := conn.SyscallConn()
		if err == nil {
			verified := false
			err = raw.Control(func(fd uintptr) {
				cred, err := unix.GetsockoptXucred(int(fd), unix.SOL_LOCAL, unix.LOCAL_PEERCRED)
				verified = err == nil && cred.Uid == uint32(os.Getuid())
			})
			if err == nil && verified {
				return conn, nil
			}
		}
		conn.Close()
	}
}

func listenLocal(_ string) (net.Listener, func(), error) {
	// Reserve space for the private directory suffix and socket in sun_path.
	base := os.TempDir()
	if len(filepath.Join(base, "gs-agent-0000000000", "ctl.sock")) >= len(unix.RawSockaddrUnix{}.Path) {
		base = "/tmp"
	}
	dir, err := os.MkdirTemp(base, "gs-agent-")
	if err != nil {
		return nil, nil, err
	}
	cleanup := func() { _ = os.Remove(dir) }
	address := filepath.Join(dir, "ctl.sock")
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: address, Net: "unix"})
	if err != nil {
		cleanup()
		return nil, nil, err
	}
	if err := os.Chmod(address, 0600); err != nil {
		listener.Close()
		cleanup()
		return nil, nil, err
	}
	return userListener{listener}, cleanup, nil
}

func dialLocal(ctx context.Context, address string) (net.Conn, error) {
	return (&net.Dialer{}).DialContext(ctx, "unix", address)
}
