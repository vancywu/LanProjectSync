package app

import (
	"fmt"
	"net"
	"strings"

	"github.com/google/uuid"
	wr "github.com/wailsapp/wails/v2/pkg/runtime"

	"lanprojectsync/internal/engine"
)

func (a *App) emitRemoteDesktopEvent(event map[string]any) {
	if a.ctx != nil {
		wr.EventsEmit(a.ctx, "remote-desktop", event)
	}
	if event["type"] == "authorization_request" {
		id, _ := event["request_id"].(string)
		peerID, _ := event["peer_id"].(string)
		peerName, _ := event["peer_name"].(string)
		address, _ := event["address"].(string)
		expires, _ := event["expires_in_secs"].(float64)
		a.setRemoteDesktopAuth(RemoteDesktopAuthorizationRequest{ID: id, PeerID: peerID, PeerName: peerName, Address: address, ExpiresInSec: uint64(expires)})
	}
}

func (a *App) setRemoteDesktopAuth(req RemoteDesktopAuthorizationRequest) {
	a.remoteDesktopAuthMu.Lock()
	for _, existing := range a.remoteDesktopAuth {
		if existing.ID == req.ID {
			a.remoteDesktopAuthMu.Unlock()
			return
		}
	}
	a.remoteDesktopAuth = append(a.remoteDesktopAuth, req)
	a.remoteDesktopAuthMu.Unlock()
	a.changed()
}

func (a *App) clearRemoteDesktopAuth(id string) {
	a.remoteDesktopAuthMu.Lock()
	kept := a.remoteDesktopAuth[:0]
	for _, existing := range a.remoteDesktopAuth {
		if existing.ID != id {
			kept = append(kept, existing)
		}
	}
	a.remoteDesktopAuth = kept
	a.remoteDesktopAuthMu.Unlock()
	a.changed()
}

func (a *App) remoteDesktopAuthView() []RemoteDesktopAuthorizationRequest {
	a.remoteDesktopAuthMu.Lock()
	defer a.remoteDesktopAuthMu.Unlock()
	out := make([]RemoteDesktopAuthorizationRequest, len(a.remoteDesktopAuth))
	copy(out, a.remoteDesktopAuth)
	return out
}

type RemoteDesktopState struct {
	Supported   bool                `json:"supported"`
	Initialized bool                `json:"initialized"`
	Version     string              `json:"version"`
	Error       string              `json:"error"`
	Host        RemoteDesktopHost   `json:"host"`
}

type RemoteDesktopAuthorizationRequest struct {
	ID           string `json:"id"`
	PeerID       string `json:"peer_id"`
	PeerName     string `json:"peer_name"`
	Address      string `json:"address"`
	ExpiresInSec uint64 `json:"expires_in_secs"`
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
	SetHostEnabled(enabled bool) error
	ConnectApproved(endpoint, requestID string) (RemoteDesktopSession, error)
	DecideAuthorization(requestID string, approved bool) error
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

func (a *App) RemoteDesktopSetHostEnabled(enabled bool) error {
	if a.remoteDesktop == nil {
		return fmt.Errorf("Windows 原生桌面引擎不可用")
	}
	return a.remoteDesktop.SetHostEnabled(enabled)
}

func (a *App) RemoteDesktopConnectPeer(peerID string) (RemoteDesktopSession, error) {
	if a.remoteDesktop == nil {
		return RemoteDesktopSession{}, fmt.Errorf("Windows 原生桌面引擎不可用")
	}
	peerID = strings.TrimSpace(peerID)
	if peerID == "" || a.service == nil {
		return RemoteDesktopSession{}, fmt.Errorf("请从设备总览选择一台在线设备")
	}
	a.mu.Lock()
	selfID := a.cfg.ID
	a.mu.Unlock()
	a.service.Mu.Lock()
	peer, ok := a.service.Peers[peerID]
	a.service.Mu.Unlock()
	if !ok || peer.ID != peerID || peer.ID == selfID {
		return RemoteDesktopSession{}, fmt.Errorf("设备已不在局域网设备列表中，请刷新后重试")
	}
	if peer.Seen <= 0 || engine.Now()-peer.Seen > 20 {
		return RemoteDesktopSession{}, fmt.Errorf("设备发现信息已过期，请刷新设备总览后重试")
	}
	host := net.ParseIP(strings.TrimSpace(peer.Host))
	if host == nil {
		return RemoteDesktopSession{}, fmt.Errorf("设备没有有效的局域网地址")
	}
	endpoint := net.JoinHostPort(host.String(), "21118")
	return a.remoteDesktop.ConnectApproved(endpoint, uuid.NewString())
}

func (a *App) RemoteDesktopDecideAuthorization(requestID string, approved bool) error {
	if a.remoteDesktop == nil {
		return fmt.Errorf("Windows 原生桌面引擎不可用")
	}
	if strings.TrimSpace(requestID) == "" || len(requestID) > 64 {
		return fmt.Errorf("授权请求无效或已过期")
	}
	err := a.remoteDesktop.DecideAuthorization(requestID, approved)
	a.clearRemoteDesktopAuth(requestID)
	return err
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
