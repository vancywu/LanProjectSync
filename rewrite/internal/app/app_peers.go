package app

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"lanprojectsync/internal/engine"
)

type peerLink struct {
	client  *engine.Client
	session string
	info    engine.Info
	seen    time.Time
}

func (a *App) newEngineClient(address, code string) *engine.Client {
	if dial, ok := a.netbird.DialerForAddress(address); ok {
		return engine.NewClientWithDialContext(address, code, dial)
	}
	return engine.NewClient(address, code)
}

func (a *App) disconnectOverlayPeers() {
	var ids []string
	a.mu.Lock()
	for id, link := range a.links {
		if link.client.UsesOverlay() {
			ids = append(ids, id)
		}
	}
	a.mu.Unlock()
	for _, id := range ids {
		a.disconnectHost(id)
	}
}

func (a *App) identity(session string, announce, active bool) map[string]any {
	a.service.Mu.Lock()
	defer a.service.Mu.Unlock()
	return map[string]any{"id": a.cfg.ID, "name": a.cfg.Name, "port": a.service.Port(), "announce": announce, "session": session, "connected": active}
}

func (a *App) connect(ctx context.Context, address string, announce bool, session string) error {
	if session == "" {
		session = engine.ID()
	}
	// A saved row can outlive a DHCP or adapter change. Prefer the address
	// discovery currently reports for the same device id instead of dialing the
	// dead one and failing while the device is actually online.
	address = a.freshPeerAddress(address)
	a.service.Mu.Lock()
	pin := a.cfg.PeerPins[address]
	if pin == "" {
		if id := a.cfg.DeviceIDs[address]; id != "" {
			pin = a.cfg.PeerPins["id:"+id]
		}
	}
	code, self := a.cfg.Code, a.cfg.ID
	a.service.Mu.Unlock()
	client := a.newEngineClient(address, code)
	if pin != "" {
		client.Fingerprint = pin
	}
	q, cn := context.WithTimeout(ctx, 10*time.Second)
	defer cn()
	info, e := client.Connect(q, a.identity(session, announce, true))
	if e != nil && announce && errors.Is(e, engine.ErrPairingRequired) {
		a.mu.Lock()
		name := address
		a.service.Mu.Lock()
		for _, peer := range a.service.Peers {
			if peer.Address == client.Address {
				name = peer.Name
				break
			}
		}
		a.service.Mu.Unlock()
		a.pairing = &Pairing{ID: engine.ID(), Address: client.Address, Name: name}
		a.mu.Unlock()
		a.changed()
	}
	if e != nil {
		client.Close()
		return e
	}
	if info.ID == self {
		client.Close()
		return fmt.Errorf("请选择另一台设备")
	}
	a.mu.Lock()
	previous := a.links[info.ID]
	a.links[info.ID] = &peerLink{client: client, session: session, info: info, seen: time.Now()}
	a.client = client
	a.pairing = nil
	a.peer = &info
	a.address = client.Address
	a.session = session
	a.lastSeen = time.Now()
	a.generation++
	a.preview = nil
	a.scanKey = ""
	a.service.Mu.Lock()
	host, portText, _ := net.SplitHostPort(client.Address)
	port, _ := strconv.Atoi(portText)
	p := a.service.Peers[info.ID]
	p.ID = info.ID
	p.Name = info.Name
	p.Host = host
	p.Port = port
	p.Address = client.Address
	p.Seen = engine.Now()
	p.ConnectionSeen = engine.Now()
	p.Session = session
	p.Connected = true
	p.Verified = true
	a.service.Peers[info.ID] = p
	// One saved address per device: collapse the address this device used
	// before (old DHCP lease or another adapter) and carry its name, pin and
	// favorite over to the working address.
	a.cfg.SavePeer(client.Address, info.ID, info.Name, engine.Now())
	if a.cfg.PeerPins == nil {
		a.cfg.PeerPins = map[string]string{}
	}
	if pin := client.Pin(); pin != "" {
		a.cfg.PeerPins[client.Address] = pin
		a.cfg.PeerPins["id:"+info.ID] = pin
	}
	a.save()
	a.service.Mu.Unlock()
	a.message = "已连接 " + info.Name
	a.mu.Unlock()
	a.changed()
	if previous != nil {
		previous.client.Close()
	}
	return nil
}

func (a *App) closeLink(link *peerLink, notify bool) {
	if link == nil {
		return
	}
	if !notify {
		link.client.Close()
		return
	}
	identity := a.identity(link.session, false, false)
	go func() {
		ctx, cn := context.WithTimeout(context.Background(), 3*time.Second)
		defer cn()
		link.client.Call(ctx, "GET", "/info", identity, nil, "")
		link.client.Close()
	}()
}

func (a *App) disconnectHost(host string) {
	host = strings.TrimSpace(host)
	if host == "" {
		a.disconnectAll(true)
		return
	}
	var link *peerLink
	a.mu.Lock()
	for id, candidate := range a.links {
		if id == host || candidate.info.ID == host || candidate.client.Address == host || candidate.info.Name == host {
			link = candidate
			delete(a.links, id)
			break
		}
	}
	if link != nil && a.client == link.client {
		a.client = nil
		a.peer = nil
		a.session = ""
		a.address = ""
		a.preview = nil
		a.scanKey = ""
		a.generation++
	}
	a.mu.Unlock()
	a.closeLink(link, true)
	a.changed()
}

func (a *App) disconnectAll(notify bool) {
	a.mu.Lock()
	links := make([]*peerLink, 0, len(a.links))
	for _, link := range a.links {
		links = append(links, link)
	}
	a.links = map[string]*peerLink{}
	a.client = nil
	a.peer = nil
	a.session = ""
	a.address = ""
	a.preview = nil
	a.scanKey = ""
	a.generation++
	a.mu.Unlock()
	for _, link := range links {
		a.closeLink(link, notify)
	}
	a.changed()
}

func (a *App) disconnectCurrent(notify bool) {
	a.mu.Lock()
	var link *peerLink
	if a.peer != nil {
		link = a.links[a.peer.ID]
		delete(a.links, a.peer.ID)
	}
	a.client = nil
	a.peer = nil
	a.session = ""
	a.address = ""
	a.preview = nil
	a.scanKey = ""
	a.generation++
	a.mu.Unlock()
	a.closeLink(link, notify)
	a.changed()
}

func (a *App) heartbeat(ctx context.Context) {
	ticker := time.NewTicker(4 * time.Second)
	defer ticker.Stop()
	type snapshot struct {
		id   string
		link *peerLink
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			a.mu.Lock()
			links := make([]snapshot, 0, len(a.links))
			for id, link := range a.links {
				links = append(links, snapshot{id: id, link: link})
			}
			a.mu.Unlock()
			if len(links) == 0 {
				continue
			}
			changed := false
			for _, item := range links {
				// Reuse the authenticated keep-alive connection instead of opening
				// a fresh TLS handshake every four seconds.
				q, cn := context.WithTimeout(ctx, 3*time.Second)
				var info engine.Info
				e := item.link.client.Call(q, "GET", "/info", a.identity(item.link.session, false, true), &info, "")
				cn()
				a.mu.Lock()
				current := a.links[item.id]
				if current != item.link {
					a.mu.Unlock()
					continue
				}
				if e == nil {
					current.info = info
					current.seen = time.Now()
					if a.client == current.client {
						a.peer = &info
						a.lastSeen = time.Now()
					}
					a.service.Mu.Lock()
					p := a.service.Peers[info.ID]
					// Keep the working address authoritative. Multi-homed
					// peers can be announced from several interfaces and the
					// last announcement is not always the reachable one.
					if host, portText, splitErr := net.SplitHostPort(current.client.Address); splitErr == nil && host != "" {
						if p.Address != current.client.Address || p.AddressSeen <= 0 {
							p.AddressSeen = engine.Now()
						}
						p.Host = host
						p.Port, _ = strconv.Atoi(portText)
						p.Address = current.client.Address
					}
					p.Name = info.Name
					p.Seen = engine.Now()
					p.ConnectionSeen = engine.Now()
					p.Connected = true
					p.Verified = true
					a.service.Peers[info.ID] = p
					a.service.Mu.Unlock()
					changed = true
				} else if time.Since(current.seen) > 12*time.Second {
					delete(a.links, item.id)
					if a.client == current.client {
						a.client = nil
						a.peer = nil
						a.session = ""
						a.address = ""
						a.preview = nil
						a.scanKey = ""
						a.generation++
					}
					changed = true
					go current.client.Close()
				}
				a.mu.Unlock()
			}
			if changed {
				a.changed()
			}
		}
	}
}

func (a *App) relay(ctx context.Context, client *engine.Client, phase string, share bool, taskIDs ...string) (engine.Reporter, func()) {
	task := engine.ID()
	if len(taskIDs) > 0 {
		task = taskIDs[0]
	}
	mu := sync.Mutex{}
	latest := engine.Progress{TaskID: task, Phase: phase}
	relayCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	started := time.Now()
	a.service.Mu.Lock()
	pairingCode := a.cfg.Code
	a.service.Mu.Unlock()
	go func() {
		defer close(done)
		peer := a.newEngineClient(client.Address, pairingCode)
		peer.Fingerprint = client.Pin()
		defer peer.Close()
		lastRemote := float64(0)
		ticker := time.NewTicker(500 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-relayCtx.Done():
				if share {
					q, cn := context.WithTimeout(context.Background(), 2*time.Second)
					peer.Call(q, "POST", "/progress", engine.Progress{TaskID: task, Phase: "idle"}, nil, "")
					cn()
				}
				return
			case <-ticker.C:
				peer.BindTransferPaths(client.CurrentTransferPaths())
				if !client.Info.Capabilities["phase_progress"] {
					continue
				}
				mu.Lock()
				value := latest
				mu.Unlock()
				q, cn := context.WithTimeout(relayCtx, 2*time.Second)
				if share && engine.ShareableProgress(value.Phase) {
					peer.Call(q, "POST", "/progress", value, nil, "")
				}
				var remote engine.Progress
				if peer.Call(q, "GET", "/progress?task="+url.QueryEscape(task), nil, &remote, "") == nil && engine.ShareableProgress(remote.Phase) && remote.Updated > lastRemote && remote.Age <= time.Since(started).Seconds()+2 {
					accept := true
					if share {
						switch value.Phase {
						case "transfer", "apply-wait", "verify", "apply":
							accept = remote.Phase == "verify" || remote.Phase == "apply"
						}
					}
					if accept {
						lastRemote = remote.Updated
						a.report(remote)
					}
				}
				cn()
			}
		}
	}()
	report := func(p engine.Progress) { p.TaskID = task; mu.Lock(); latest = p; mu.Unlock(); a.report(p) }
	return report, func() {
		cancel()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
		}
	}
}

func validDataRoot(data string) error {
	abs, e := filepath.Abs(data)
	if e != nil {
		return e
	}
	home, _ := os.UserHomeDir()
	cwd, _ := os.Getwd()
	protected := []string{filepath.VolumeName(abs) + string(os.PathSeparator), home, cwd, os.Getenv("WINDIR"), os.Getenv("LOCALAPPDATA")}
	for _, p := range protected {
		if p == "" {
			continue
		}
		rel, e := filepath.Rel(abs, p)
		if e == nil && (rel == "." || rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator))) {
			return fmt.Errorf("软件数据目录与系统或工作目录重叠")
		}
	}
	return nil
}

func (a *App) disconnectGeneration(generation int) {
	var link *peerLink
	a.mu.Lock()
	if a.generation == generation {
		if a.peer != nil {
			link = a.links[a.peer.ID]
			delete(a.links, a.peer.ID)
		}
		a.client = nil
		a.peer = nil
		a.session = ""
		a.address = ""
		a.preview = nil
		a.scanKey = ""
		a.generation++
	}
	a.mu.Unlock()
	if link != nil {
		link.client.Close()
	}
	a.changed()
}

func (a *App) overlapsData(root string) bool {
	for _, data := range []string{a.data, a.legacy} {
		if data == "" {
			continue
		}
		left, _ := filepath.Abs(root)
		right, _ := filepath.Abs(data)
		left = strings.ToLower(filepath.Clean(left))
		right = strings.ToLower(filepath.Clean(right))
		if left == right || strings.HasPrefix(left, right+string(os.PathSeparator)) || strings.HasPrefix(right, left+string(os.PathSeparator)) {
			return true
		}
	}
	return false
}

func (a *App) pairConnect(ctx context.Context, cmd Command) error {
	a.mu.Lock()
	pending := a.pairing
	a.mu.Unlock()
	if pending == nil || pending.ID != cmd.ID || pending.Address != cmd.Address {
		return fmt.Errorf("请重新选择设备")
	}
	code := strings.TrimSpace(cmd.Code)
	if len(code) < 16 || len(code) > 128 {
		return fmt.Errorf("请输入完整的配对码")
	}
	a.service.Mu.Lock()
	self := a.cfg.ID
	a.service.Mu.Unlock()
	// Verify possession of the entered key before changing anything on this machine.
	probe := a.newEngineClient(pending.Address, code)
	defer probe.Close()
	q, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	info, err := probe.Connect(q, nil)
	if errors.Is(err, engine.ErrPairingRequired) {
		return fmt.Errorf("配对码不正确")
	}
	if err != nil {
		return err
	}
	if info.ID == self {
		return fmt.Errorf("请选择另一台设备")
	}
	if err = engine.ContextError(ctx); err != nil {
		return err
	}
	oldService := a.service
	if err = oldService.BeginReconfigure(); err != nil {
		return err
	}
	defer oldService.EndReconfigure()
	a.service.Mu.Lock()
	name, parallel, port, fullCheck, backup := a.cfg.Name, a.cfg.Parallel, a.cfg.Port, a.cfg.FullCheck, a.cfg.BackupEnabled
	resumeEnabled := a.cfg.ResumeEnabled
	a.service.Mu.Unlock()
	if err = a.manage(ctx, Command{Action: "settings", Name: name, Code: code, Parallel: parallel, Port: port, FullCheck: fullCheck, BackupEnabled: backup, ResumeEnabled: resumeEnabled}); err != nil {
		return err
	}
	return a.connect(ctx, pending.Address, true, "")
}

// freshPeerAddress prefers the address discovery currently reports for the
// device that owns this address. A saved row can point at a DHCP lease that has
// already moved, which made connecting fail while adding the current address
// manually worked.
func (a *App) freshPeerAddress(address string) string {
	address = strings.TrimSpace(address)
	if address == "" {
		return address
	}
	a.service.Mu.Lock()
	defer a.service.Mu.Unlock()
	if id := a.cfg.DeviceIDs[address]; id != "" {
		if peer, ok := a.service.Peers[id]; ok && peer.Address != "" && peer.ID != a.cfg.ID && engine.Now()-peer.Seen < peerSeenFreshSeconds {
			return peer.Address
		}
	}
	return address
}
