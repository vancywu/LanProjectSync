package app

import (
	"context"
	"net"
	"sort"
	"strconv"
	"time"

	"lanprojectsync/internal/engine"
)

const (
	savedPeerProbeInterval = 30 * time.Second
	savedPeerProbeTimeout  = 3 * time.Second
	savedPeerProbeLimit    = 8
)

type peerProbe struct {
	address string
	id      string
	pin     string
	seen    float64
}

// probeSavedPeers re-checks saved devices over TCP. Broadcast discovery can be
// blocked by a firewall, an access point that filters broadcast, or a device on
// a different subnet even though the device is reachable. Without this check
// the overview kept showing "disconnected" until the user added the same
// address by hand, which then worked.
func (a *App) probeSavedPeers(ctx context.Context) {
	ticker := time.NewTicker(savedPeerProbeInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			a.probeSavedOnce(ctx)
		}
	}
}

func (a *App) probeSavedOnce(ctx context.Context) {
	targets := a.savedProbeTargets()
	if len(targets) == 0 {
		return
	}
	a.service.Mu.Lock()
	code := a.cfg.Code
	a.service.Mu.Unlock()
	done := make(chan struct{}, len(targets))
	for _, target := range targets {
		go func(target peerProbe) {
			defer func() { done <- struct{}{} }()
			q, cancel := context.WithTimeout(ctx, savedPeerProbeTimeout)
			defer cancel()
			client := a.newEngineClient(target.address, code)
			if target.pin != "" {
				client.Fingerprint = target.pin
			}
			defer client.Close()
			info, err := client.Connect(q, a.identity("", false, false))
			if err != nil {
				return
			}
			host, portText, err := net.SplitHostPort(client.Address)
			if err != nil {
				return
			}
			port, _ := strconv.Atoi(portText)
			a.service.Mu.Lock()
			p := a.service.Peers[info.ID]
			if p.Address != client.Address || p.AddressSeen <= 0 {
				p.AddressSeen = engine.Now()
			}
			p.ID = info.ID
			p.Name = info.Name
			p.Host = host
			p.Port = port
			p.Address = client.Address
			p.Seen = engine.Now()
			p.Verified = true
			a.service.Peers[info.ID] = p
			if _, saved := a.cfg.PeerSeen[client.Address]; saved {
				a.cfg.PeerSeen[client.Address] = p.Seen
			}
			a.service.Mu.Unlock()
			a.changed()
		}(target)
	}
	for range targets {
		select {
		case <-done:
		case <-ctx.Done():
			return
		}
	}
}

// savedProbeTargets selects the saved devices that discovery has not refreshed
// recently and that no live link covers. Caller must not hold App.mu or
// Service.Mu.
func (a *App) savedProbeTargets() []peerProbe {
	now := engine.Now()
	a.mu.Lock()
	linked := make(map[string]bool, len(a.links))
	for id := range a.links {
		linked[id] = true
	}
	a.mu.Unlock()
	a.service.Mu.Lock()
	defer a.service.Mu.Unlock()
	freshAddresses := map[string]bool{}
	freshIDs := map[string]bool{}
	for _, peer := range a.service.Peers {
		if now-peer.Seen < peerSeenFreshSeconds {
			freshAddresses[peer.Address] = true
			freshIDs[peer.ID] = true
		}
	}
	bestSaved := map[string]string{}
	for _, address := range a.cfg.Peers {
		id := a.cfg.DeviceIDs[address]
		if id == "" {
			continue
		}
		if current, ok := bestSaved[id]; !ok || a.cfg.PeerSeen[address] >= a.cfg.PeerSeen[current] {
			bestSaved[id] = address
		}
	}
	targets := make([]peerProbe, 0, savedPeerProbeLimit)
	for _, address := range a.cfg.Peers {
		id := a.cfg.DeviceIDs[address]
		if id != "" && bestSaved[id] != address {
			continue
		}
		if id != "" && (linked[id] || freshIDs[id]) {
			continue
		}
		if _, _, err := net.SplitHostPort(address); err != nil {
			continue
		}
		if freshAddresses[address] {
			continue
		}
		if id != "" && id == a.cfg.ID {
			continue
		}
		pin := a.cfg.PeerPins[address]
		if id != "" {
			if byID := a.cfg.PeerPins["id:"+id]; byID != "" {
				pin = byID
			}
		}
		targets = append(targets, peerProbe{address: address, id: id, pin: pin, seen: a.cfg.PeerSeen[address]})
	}
	sort.Slice(targets, func(i, j int) bool {
		if targets[i].seen != targets[j].seen {
			return targets[i].seen > targets[j].seen
		}
		return targets[i].address < targets[j].address
	})
	// Rotate the window so a long list of saved devices is covered over
	// consecutive rounds instead of the newest eight starving the rest.
	if len(targets) > savedPeerProbeLimit {
		round := int(time.Now().Unix() / int64(savedPeerProbeInterval/time.Second))
		offset := round % len(targets)
		rotated := make([]peerProbe, 0, len(targets))
		rotated = append(rotated, targets[offset:]...)
		rotated = append(rotated, targets[:offset]...)
		targets = rotated[:savedPeerProbeLimit]
	}
	return targets
}
