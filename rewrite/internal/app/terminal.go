package app

import (
	"context"
	"errors"
	"net"
	"sort"
	"strconv"
	"strings"
	"time"

	"lanprojectsync/internal/engine"
	"lanprojectsync/internal/terminal"
)

// terminalPeer is an independent control connection used for terminal and
// monitor traffic. Keeping it separate from a.client means a terminal on host B
// no longer requires disconnecting the project-sync session with host A.
type terminalPeer struct {
	key      string
	address  string
	pin      string
	secret   string
	info     engine.Info
	client   *engine.Client
	lastUsed time.Time
}

func (a *App) terminalManager() *terminal.Manager {
	a.terminalMu.Lock()
	tm := a.terminals
	a.terminalMu.Unlock()
	return tm
}

func (a *App) localTerminalView() terminal.LocalView {
	tm := a.terminalManager()
	if tm == nil {
		return terminal.LocalView{
			Requests: []terminal.Permission{},
			Grants:   []terminal.Permission{},
			Sessions: []terminal.View{},
		}
	}
	return tm.Local()
}

func (a *App) initTerminals() error {
	manager, err := terminal.New(a.data, a.changed)
	if err != nil {
		return err
	}
	vault, err := terminal.OpenVault(a.data)
	if err != nil {
		// A copied or damaged DPAPI file must not prevent project sync from starting.
		// Retry and report the error only when this user requests outgoing terminal access.
		vault = nil
	}
	a.terminalMu.Lock()
	a.terminals = manager
	a.terminalVault = vault
	a.terminalPeers = map[string]*terminalPeer{}
	a.terminalMu.Unlock()
	a.mu.Lock()
	svc := a.service
	a.mu.Unlock()
	if svc != nil {
		svc.SetTerminal(manager)
		svc.SetMetrics(hostMetrics{})
	}
	return nil
}

// Terminal is a local UI binding. No LAN route exposes approval or revocation.
// host selects the target machine (peer id, address, or empty for the current
// project-sync peer).
func (a *App) Terminal(host string, cmd terminal.Command) (terminal.Reply, error) {
	manager := a.terminalManager()
	if manager == nil {
		return terminal.Reply{}, errors.New("终端服务尚未就绪")
	}
	switch cmd.Op {
	case "approve", "reject":
		return terminal.Reply{}, manager.Decide(cmd.ID, cmd.Op == "approve")
	case "revoke":
		return terminal.Reply{}, manager.Revoke(cmd.ID)
	case "end-local":
		return terminal.Reply{}, manager.EndLocal(cmd.ID)
	case "end-all":
		return terminal.Reply{State: strconv.Itoa(manager.EndAllLocal())}, nil
	case "poll-local":
		return manager.PollLocal(cmd.ID, cmd.Offset, cmd.Snapshot)
	}
	ctx, cancel := context.WithTimeout(a.task, 25*time.Second)
	defer cancel()
	peer, err := a.terminalPeerFor(ctx, host)
	if err != nil {
		return terminal.Reply{}, err
	}
	if !peer.info.Capabilities["remote_terminal"] {
		a.dropTerminalPeer(peer.key)
		return terminal.Reply{}, errors.New("对端需要支持远程终端的新版 GeneralStore")
	}
	a.service.Mu.Lock()
	name := a.cfg.Name
	device := a.cfg.ID
	a.service.Mu.Unlock()
	cmd.Secret = peer.secret
	cmd.Name = nameIfRequest(cmd, name)
	cmd.Device = device
	var reply terminal.Reply
	err = peer.client.Call(ctx, "POST", "/terminal", cmd, &reply, "")
	if err != nil && (cmd.Op == "request" || cmd.Op == "poll" || cmd.Op == "resize" || cmd.Op == "end") {
		// These operations are idempotent and safe to retry on a fresh TLS client.
		// Never replay terminal input or create after an ambiguous failure.
		a.dropTerminalPeer(peer.key)
		if again, retryErr := a.terminalPeerFor(ctx, host); retryErr == nil {
			if !again.info.Capabilities["remote_terminal"] {
				a.dropTerminalPeer(again.key)
				return terminal.Reply{}, errors.New("对端需要支持远程终端的新版 GeneralStore")
			}
			peer = again
			cmd.Secret = again.secret
			err = again.client.Call(ctx, "POST", "/terminal", cmd, &reply, "")
		}
	}
	if err != nil {
		return terminal.Reply{}, err
	}
	a.touchTerminalPeer(peer.key)
	return reply, nil
}

// hostMetrics adapts hostinfo.Snapshot to engine.MetricsProvider.
type hostMetrics struct{}

func (hostMetrics) Snapshot() (any, error) { return snapshotMetrics() }

// HostMetrics fetches a live snapshot from one LAN host. It is a separate
// binding instead of a state field: only the visible monitor panel polls, and
// idle hosts generate no traffic.
func (a *App) HostMetrics(host string) (any, error) {
	ctx, cancel := context.WithTimeout(a.task, 12*time.Second)
	defer cancel()
	peer, err := a.terminalPeerFor(ctx, host)
	if err != nil {
		return nil, err
	}
	if !peer.info.Capabilities["host_metrics"] {
		return nil, errors.New("对端版本不支持主机监控")
	}
	var snapshot any
	if err = peer.client.Call(ctx, "GET", "/metrics", nil, &snapshot, ""); err != nil {
		return nil, err
	}
	a.touchTerminalPeer(peer.key)
	return snapshot, nil
}

// PingHost measures the authenticated control-plane round trip to one peer.
// It deliberately does not use the metrics endpoint: collecting counters on the
// remote machine costs milliseconds, while the workspace only needs RTT.
func (a *App) PingHost(host string) (int64, error) {
	ctx, cancel := context.WithTimeout(a.task, 6*time.Second)
	defer cancel()
	peer, err := a.terminalPeerFor(ctx, host)
	if err != nil {
		return 0, err
	}
	started := time.Now()
	var reply map[string]any
	if err = peer.client.Call(ctx, "GET", "/ping", nil, &reply, ""); err != nil {
		return 0, err
	}
	elapsed := time.Since(started).Milliseconds()
	if elapsed < 1 {
		elapsed = 1
	}
	a.touchTerminalPeer(peer.key)
	return elapsed, nil
}

func (a *App) terminalPeerFor(ctx context.Context, host string) (*terminalPeer, error) {
	key, address := a.resolveHost(host)
	a.terminalMu.Lock()
	cached := a.terminalPeers[key]
	vault := a.terminalVault
	a.terminalMu.Unlock()
	if cached != nil {
		return cached, nil
	}
	if address == "" {
		return nil, errors.New("未找到该主机，请重新搜索局域网设备")
	}
	a.service.Mu.Lock()
	code, self := a.cfg.Code, a.cfg.ID
	pin := a.cfg.PeerPins[address]
	if id := a.cfg.DeviceIDs[address]; id != "" {
		pin = a.cfg.PeerPins["id:"+id]
	}
	a.service.Mu.Unlock()
	client := a.newEngineClient(address, code)
	// Terminal connections must honor the same certificate pin as the main
	// connection; otherwise a changed peer certificate would be accepted here.
	client.Fingerprint = pin
	info, err := client.Connect(ctx, a.identity("", false, true))
	if err != nil {
		client.Close()
		return nil, err
	}
	if info.ID == self {
		client.Close()
		return nil, errors.New("不能连接本机，请选择另一台设备")
	}
	pin = client.Pin()
	if pin == "" {
		client.Close()
		return nil, errors.New("设备身份尚未确认，请重新连接")
	}
	// Persist the observed certificate for the next launch. A settings write
	// failure should not abort an otherwise authenticated terminal session.
	a.service.Mu.Lock()
	a.cfg.PeerPins[client.Address] = pin
	a.cfg.PeerPins["id:"+info.ID] = pin
	_ = a.save()
	a.service.Mu.Unlock()
	if vault == nil {
		vault, err = terminal.OpenVault(a.data)
		if err != nil {
			client.Close()
			return nil, err
		}
		a.terminalMu.Lock()
		if a.terminalVault == nil {
			a.terminalVault = vault
		}
		vault = a.terminalVault
		a.terminalMu.Unlock()
	}
	secret, err := vault.Get(pin)
	if err != nil {
		client.Close()
		return nil, err
	}
	control := client.ControlClient()
	client.Close()
	peer := &terminalPeer{key: info.ID, address: client.Address, pin: pin, secret: secret, info: info, client: control, lastUsed: time.Now()}
	a.terminalMu.Lock()
	a.terminalPeers[info.ID] = peer
	a.terminalPeers[client.Address] = peer
	a.terminalPeers[address] = peer
	a.terminalMu.Unlock()
	return peer, nil
}

// resolveHost maps any UI identifier (peer id, address, host:port, hostname) to
// the stable peer id and a dialable address.
func (a *App) resolveHost(host string) (key, address string) {
	host = strings.TrimSpace(host)
	if host == "" {
		a.mu.Lock()
		peer, current := a.peer, a.address
		a.mu.Unlock()
		if peer != nil {
			return peer.ID, current
		}
		return "", ""
	}
	a.service.Mu.Lock()
	if peer, ok := a.service.Peers[host]; ok && peer.Address != "" {
		a.service.Mu.Unlock()
		return host, peer.Address
	}
	for id, peer := range a.service.Peers {
		if peer.Address == host || peer.Host == host {
			a.service.Mu.Unlock()
			return id, peer.Address
		}
	}
	// A saved address can be stale after a DHCP change. Resolve its device id
	// to the address discovery currently reports, if any.
	id := a.cfg.DeviceIDs[host]
	if id == "" {
		id = host
	}
	if peer, ok := a.service.Peers[id]; ok && peer.Address != "" && engine.Now()-peer.Seen < peerSeenFreshSeconds {
		a.service.Mu.Unlock()
		return id, peer.Address
	}
	for addr, candidate := range a.cfg.DeviceIDs {
		if candidate == id && addr != "" {
			a.service.Mu.Unlock()
			return id, addr
		}
	}
	port := a.cfg.Port
	a.service.Mu.Unlock()
	if _, _, err := net.SplitHostPort(host); err == nil {
		return host, host
	}
	if port == 0 {
		port = engine.Port
	}
	return host, net.JoinHostPort(host, strconv.Itoa(port))
}

func (a *App) touchTerminalPeer(key string) {
	a.terminalMu.Lock()
	if peer := a.terminalPeers[key]; peer != nil {
		peer.lastUsed = time.Now()
	}
	a.terminalMu.Unlock()
}

// dropTerminalPeers closes cached terminal connections matching an address or
// device id. It is used when the user removes a peer's trust.
func (a *App) dropTerminalPeers(values ...string) {
	want := map[string]bool{}
	for _, value := range values {
		if value != "" {
			want[value] = true
		}
	}
	a.terminalMu.Lock()
	var peers []*terminalPeer
	seen := map[*terminalPeer]bool{}
	for key, peer := range a.terminalPeers {
		if peer == nil {
			continue
		}
		if want[key] || want[peer.address] || want[peer.info.ID] {
			if !seen[peer] {
				seen[peer] = true
				peers = append(peers, peer)
			}
			delete(a.terminalPeers, key)
		}
	}
	a.terminalMu.Unlock()
	for _, peer := range peers {
		peer.client.Close()
	}
}

func (a *App) dropTerminalPeer(key string) {
	a.terminalMu.Lock()
	peer := a.terminalPeers[key]
	if peer != nil {
		for id, other := range a.terminalPeers {
			if other == peer {
				delete(a.terminalPeers, id)
			}
		}
	}
	a.terminalMu.Unlock()
	if peer != nil {
		peer.client.Close()
	}
}

// terminalPeerJanitor bounds idle socket and TLS memory. Active terminal panes
// poll at least every 12 seconds, so a peer untouched for 20 minutes is safe to
// close; the next terminal or monitor action transparently reconnects.
func (a *App) terminalPeerJanitor(ctx context.Context) {
	ticker := time.NewTicker(2 * time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			a.terminalMu.Lock()
			seen := map[*terminalPeer]bool{}
			peers := []*terminalPeer{}
			for _, peer := range a.terminalPeers {
				if peer == nil || seen[peer] {
					continue
				}
				seen[peer] = true
				peers = append(peers, peer)
			}
			stale := []*terminalPeer{}
			for _, peer := range peers {
				if time.Since(peer.lastUsed) > 20*time.Minute {
					stale = append(stale, peer)
				}
			}
			if len(peers) > 16 {
				sort.Slice(peers, func(i, j int) bool { return peers[i].lastUsed.Before(peers[j].lastUsed) })
				stale = append(stale, peers[:len(peers)-16]...)
			}
			for _, peer := range stale {
				for key, other := range a.terminalPeers {
					if other == peer {
						delete(a.terminalPeers, key)
					}
				}
			}
			a.terminalMu.Unlock()
			closed := map[*terminalPeer]bool{}
			for _, peer := range stale {
				if peer == nil || closed[peer] {
					continue
				}
				closed[peer] = true
				peer.client.Close()
			}
		}
	}
}

func (a *App) closeTerminalConnection() {
	a.terminalMu.Lock()
	peers := a.terminalPeers
	a.terminalPeers = map[string]*terminalPeer{}
	a.terminalMu.Unlock()
	seen := map[*terminalPeer]bool{}
	for _, peer := range peers {
		if seen[peer] {
			continue
		}
		seen[peer] = true
		peer.client.Close()
	}
}

func nameIfRequest(cmd terminal.Command, name string) string {
	if cmd.Op == "request" {
		return name
	}
	return cmd.Name
}
