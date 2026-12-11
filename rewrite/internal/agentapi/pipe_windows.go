//go:build windows

package agentapi

import (
	"context"
	"fmt"
	"net"
	"strings"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
)

const pipePrefix = `\\.\pipe\GeneralStore-Agent-`

func listenLocal(instance string) (net.Listener, func(), error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, nil, err
	}
	// ListenPipe rejects remote clients. The protected DACL admits the desktop account.
	listener, err := winio.ListenPipe(pipePrefix+instance, &winio.PipeConfig{
		SecurityDescriptor: "D:P(A;;GA;;;" + user.User.Sid.String() + ")",
		InputBufferSize:    64 << 10,
		OutputBufferSize:   64 << 10,
	})
	return listener, func() {}, err
}

func dialLocal(ctx context.Context, address string) (net.Conn, error) {
	if !strings.HasPrefix(address, pipePrefix) {
		return nil, fmt.Errorf("invalid GeneralStore pipe")
	}
	return winio.DialPipeContext(ctx, address)
}
