package app

import (
	"fmt"

	wr "github.com/wailsapp/wails/v2/pkg/runtime"
)

func (a *App) emitRemoteDesktopEvent(event map[string]any) {
	if a.ctx != nil {
		wr.EventsEmit(a.ctx, "remote-desktop", event)
	}
}

type RemoteDesktopPeer struct {
	ID          string            `json:"id"`
	Endpoint    string            `json:"endpoint"`
	Username    string            `json:"username"`
	Hostname    string            `json:"hostname"`
	Platform    string            `json:"platform"`
	Online      bool              `json:"online"`
	LastSeen    int64             `json:"last_seen"`
	Fingerprint string            `json:"fingerprint"`
	IPMAC       map[string]string `json:"ip_mac"`
}

type RemoteDesktopState struct {
	Supported   bool                `json:"supported"`
	Initialized bool                `json:"initialized"`
	Version     string              `json:"version"`
	Error       string              `json:"error"`
	Host        RemoteDesktopHost   `json:"host"`
	Peers       []RemoteDesktopPeer `json:"peers"`
}

type RemoteDesktopHost struct {
	Configured bool   `json:"configured"`
	Enabled    bool   `json:"enabled"`
	Username   string `json:"username"`
	Port       int    `json:"port"`
}

type RemoteDesktopSession struct {
	ID        string `json:"id"`
	Endpoint  string `json:"endpoint"`
	StreamURL string `json:"stream_url"`
	Token     string `json:"token"`
}

type remoteDesktopRuntime interface {
	Status() (RemoteDesktopState, error)
	Refresh() ([]RemoteDesktopPeer, error)
	ConfigureHost(username, password string, port int) error
	SetHostEnabled(enabled bool) error
	Connect(endpoint, username, password string) (RemoteDesktopSession, error)
	CloseSession(sessionID string) error
	SendMouse(sessionID string, event map[string]string) error
	SendKey(sessionID, key string, down, press, alt, ctrl, shift, command bool) error
	SendText(sessionID, value string) error
	SetFocus(sessionID string, focused bool) error
	ActiveSessions() int
	Close()
}

func (a *App) RemoteDesktopStatus() RemoteDesktopState {
	if a.remoteDesktop == nil {
		return RemoteDesktopState{Supported: false, Error: "Windows 原生桌面引擎不可用"}
	}
	state, err := a.remoteDesktop.Status()
	if err != nil {
		state.Error = err.Error()
	}
	return state
}

func (a *App) RemoteDesktopRefresh() ([]RemoteDesktopPeer, error) {
	if a.remoteDesktop == nil {
		return nil, fmt.Errorf("Windows 原生桌面引擎不可用")
	}
	return a.remoteDesktop.Refresh()
}

func (a *App) RemoteDesktopConfigureHost(username, password string, port int) error {
	if a.remoteDesktop == nil {
		return fmt.Errorf("Windows 原生桌面引擎不可用")
	}
	return a.remoteDesktop.ConfigureHost(username, password, port)
}

func (a *App) RemoteDesktopSetHostEnabled(enabled bool) error {
	if a.remoteDesktop == nil {
		return fmt.Errorf("Windows 原生桌面引擎不可用")
	}
	return a.remoteDesktop.SetHostEnabled(enabled)
}

func (a *App) RemoteDesktopConnect(endpoint, username, password string) (RemoteDesktopSession, error) {
	if a.remoteDesktop == nil {
		return RemoteDesktopSession{}, fmt.Errorf("Windows 原生桌面引擎不可用")
	}
	return a.remoteDesktop.Connect(endpoint, username, password)
}

func (a *App) RemoteDesktopCloseSession(sessionID string) error {
	if a.remoteDesktop == nil {
		return fmt.Errorf("Windows 原生桌面引擎不可用")
	}
	return a.remoteDesktop.CloseSession(sessionID)
}

func (a *App) RemoteDesktopSendMouse(sessionID string, event map[string]string) error {
	if a.remoteDesktop == nil {
		return fmt.Errorf("Windows 原生桌面引擎不可用")
	}
	return a.remoteDesktop.SendMouse(sessionID, event)
}

func (a *App) RemoteDesktopSendKey(sessionID, key string, down, press, alt, ctrl, shift, command bool) error {
	if a.remoteDesktop == nil {
		return fmt.Errorf("Windows 原生桌面引擎不可用")
	}
	return a.remoteDesktop.SendKey(sessionID, key, down, press, alt, ctrl, shift, command)
}

func (a *App) RemoteDesktopSendText(sessionID, value string) error {
	if a.remoteDesktop == nil {
		return fmt.Errorf("Windows 原生桌面引擎不可用")
	}
	return a.remoteDesktop.SendText(sessionID, value)
}

func (a *App) RemoteDesktopSetFocus(sessionID string, focused bool) error {
	if a.remoteDesktop == nil {
		return fmt.Errorf("Windows 原生桌面引擎不可用")
	}
	return a.remoteDesktop.SetFocus(sessionID, focused)
}
