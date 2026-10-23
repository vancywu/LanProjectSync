package main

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

func (a *App) identity(session string, announce, active bool) map[string]any {
	a.service.Mu.Lock()
	defer a.service.Mu.Unlock()
	return map[string]any{"id": a.cfg.ID, "name": a.cfg.Name, "port": a.service.Port(), "announce": announce, "session": session, "connected": active}
}

func (a *App) connect(ctx context.Context, address string, announce bool, session string) error {
	if session == "" {
		session = engine.ID()
	}
	client := engine.NewClient(address, a.cfg.Code)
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
	if info.ID == a.cfg.ID {
		client.Close()
		return fmt.Errorf("请选择另一台设备")
	}
	a.disconnect(true)
	a.mu.Lock()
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
	a.cfg.DeviceNames[client.Address] = info.Name
	a.cfg.DeviceIDs[client.Address] = info.ID
	for i, value := range a.cfg.Favorites {
		if value == client.Address {
			a.cfg.Favorites[i] = "id:" + info.ID
		}
	}
	found := false
	for _, p := range a.cfg.Peers {
		if p == client.Address {
			found = true
		}
	}
	if !found {
		a.cfg.Peers = append(a.cfg.Peers, client.Address)
	}
	a.save()
	a.service.Mu.Unlock()
	a.message = "已连接 " + info.Name
	a.mu.Unlock()
	a.changed()
	return nil
}

func (a *App) disconnect(notify bool) {
	a.mu.Lock()
	client, session := a.client, a.session
	a.client = nil
	a.peer = nil
	a.session = ""
	a.preview = nil
	a.scanKey = ""
	a.generation++
	a.mu.Unlock()
	if client != nil && notify {
		identity := a.identity(session, false, false)
		go func() {
			ctx, cn := context.WithTimeout(context.Background(), 3*time.Second)
			defer cn()
			client.Call(ctx, "GET", "/info", identity, nil, "")
			client.Close()
		}()
	}
	a.changed()
}

func (a *App) heartbeat(ctx context.Context) {
	ticker := time.NewTicker(4 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			a.mu.Lock()
			client, session, generation := a.client, a.session, a.generation
			a.mu.Unlock()
			if client == nil {
				continue
			}
			// Reuse the authenticated keep-alive connection instead of opening a
			// fresh TLS handshake every four seconds. This removes a continuous
			// stream of certificate and crypto allocations on both machines.
			q, cn := context.WithTimeout(ctx, 3*time.Second)
			var info engine.Info
			e := client.Call(q, "GET", "/info", a.identity(session, false, true), &info, "")
			cn()
			a.mu.Lock()
			disconnect := false
			if a.generation == generation {
				if e == nil {
					a.lastSeen = time.Now()
					a.peer = &info
					a.service.Mu.Lock()
					p := a.service.Peers[info.ID]
					p.Seen = engine.Now()
					p.ConnectionSeen = engine.Now()
					p.Connected = true
					a.service.Peers[info.ID] = p
					a.service.Mu.Unlock()
					a.changed()
				} else {
					disconnect = time.Since(a.lastSeen) > 12*time.Second
				}
			}
			a.mu.Unlock()
			if disconnect {
				a.disconnect(false)
				a.Log("连接已断开")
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
	go func() {
		defer close(done)
		peer := engine.NewClient(client.Address, a.cfg.Code)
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
					lastRemote = remote.Updated
					a.report(remote)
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
	a.mu.Lock()
	if a.generation == generation {
		a.client = nil
		a.peer = nil
		a.session = ""
		a.preview = nil
		a.scanKey = ""
		a.generation++
	}
	a.mu.Unlock()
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
	// Verify possession of the entered key before changing anything on this machine.
	probe := engine.NewClient(pending.Address, code)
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
	if info.ID == a.cfg.ID {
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
	a.service.Mu.Unlock()
	if err = a.manage(ctx, Command{Action: "settings", Name: name, Code: code, Parallel: parallel, Port: port, FullCheck: fullCheck, BackupEnabled: backup}); err != nil {
		return err
	}
	return a.connect(ctx, pending.Address, true, "")
}
