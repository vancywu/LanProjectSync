//go:build nonetbird

package netbird

import (
	"context"
	"errors"
	"net"
)

var errDisabled = errors.New("当前构建未包含异地组网模块（nonetbird）")

// Manager provides a zero-dependency stub when built with -tags nonetbird so
// core LAN sync builds do not pull the full NetBird/WireGuard/gRPC tree.
type Manager struct {
	changed func()
}

func New(_ string, changed func()) *Manager {
	return &Manager{changed: changed}
}

func (m *Manager) View() View {
	return View{
		Status: "未包含异地组网组件（nonetbird 精简构建）",
		Peers:  []Peer{},
	}
}

func (m *Manager) Start(context.Context, string, string, string, int, ServeFunc) error {
	return errDisabled
}

func (m *Manager) Refresh() error {
	return errDisabled
}

func (m *Manager) Stop(context.Context) error {
	return nil
}

func (m *Manager) Close() {}

func (m *Manager) Rebind(int, ServeFunc) error {
	return errDisabled
}

func (m *Manager) DialerForAddress(string) (func(context.Context, string, string) (net.Conn, error), bool) {
	return nil, false
}

func (m *Manager) ClearIdentity() error {
	return nil
}

func (m *Manager) Reload() error {
	return nil
}
