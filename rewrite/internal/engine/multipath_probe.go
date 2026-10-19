package engine

import (
	"context"
	"net"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

func (p *TransferPaths) probeKnown(ctx context.Context) {
	p.mu.Lock()
	paths := append([]*transferPath(nil), p.paths...)
	p.mu.Unlock()
	var wait sync.WaitGroup
	for _, path := range paths {
		p.mu.Lock()
		due := !path.nextProbe.After(time.Now()) && (path.lastProbe.IsZero() || time.Since(path.lastProbe) >= 9*time.Second || !path.active)
		address, localAddress := path.client.Address, path.local.Address
		observed := path.lastProbe
		if due {
			path.nextProbe = time.Now().Add(9 * time.Second)
		}
		p.mu.Unlock()
		if !due {
			continue
		}
		wait.Add(1)
		go func(path *transferPath) {
			defer wait.Done()
			probeCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
			defer cancel()
			probe := newClient(address, p.control.Key, net.ParseIP(localAddress))
			probe.Fingerprint = p.control.Pin()
			info, err := probe.Connect(probeCtx, nil)
			probe.Close()
			p.mu.Lock()
			defer p.mu.Unlock()
			if path.lastProbe.After(observed) {
				return
			}
			path.lastProbe = time.Now()
			if err == nil && info.ID == p.remoteID {
				path.active = true
				path.failures = 0
			} else {
				path.active = false
				path.failures++
			}
		}(path)
	}
	wait.Wait()
}

func (p *TransferPaths) refresh(ctx context.Context) {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}
	p.lastSweep = time.Now()
	var base *transferPath
	for _, path := range p.paths {
		if path.active {
			base = path
			break
		}
	}
	if base == nil && len(p.paths) > 0 {
		base = p.paths[0]
	}
	p.mu.Unlock()
	if base == nil {
		return
	}
	probeCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	localIP := net.ParseIP(base.local.Address)
	probe := newClient(base.client.Address, p.control.Key, localIP)
	probe.Fingerprint = p.control.Pin()
	info, err := probe.Connect(probeCtx, nil)
	probe.Close()
	if err != nil || info.ID != p.remoteID {
		return
	}
	localPaths := availableNetworkPaths()
	p.probeCandidates(ctx, localPaths, info.NetworkPaths, -2, -2)
}

func (p *TransferPaths) probeCandidates(ctx context.Context, localPaths, remotePaths []NetworkPath, skipLocal, skipRemote int) {
	if len(localPaths) > maxMultipathInterfaces {
		localPaths = localPaths[:maxMultipathInterfaces]
	}
	if len(remotePaths) > maxMultipathInterfaces {
		remotePaths = remotePaths[:maxMultipathInterfaces]
	}
	p.refreshPathInventory(localPaths, remotePaths)
	type candidate struct {
		local  NetworkPath
		remote NetworkPath
	}
	candidates := make([]candidate, 0, len(localPaths)*len(remotePaths))
	for _, local := range localPaths {
		if local.InterfaceIndex == skipLocal || local.Address == "" {
			continue
		}
		for _, remote := range remotePaths {
			if remote.InterfaceIndex == skipRemote || remote.Address == "" {
				continue
			}
			if local.InterfaceIndex < 0 || remote.InterfaceIndex < 0 || local.InterfaceIndex == skipLocal || remote.InterfaceIndex == skipRemote {
				continue
			}
			key := pathKey(local, remote)
			p.mu.Lock()
			known := p.known[key]
			p.mu.Unlock()
			if !known {
				candidates = append(candidates, candidate{local, remote})
			}
		}
	}
	if len(candidates) == 0 {
		return
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		a, b := candidates[i], candidates[j]
		aSame, bSame := sameNetworkSegment(a.local, a.remote), sameNetworkSegment(b.local, b.remote)
		if aSame != bSame {
			return aSame
		}
		aPhysical := networkNameRank(a.local.InterfaceName) + networkNameRank(a.remote.InterfaceName)
		bPhysical := networkNameRank(b.local.InterfaceName) + networkNameRank(b.remote.InterfaceName)
		if aPhysical != bPhysical {
			return aPhysical > bPhysical
		}
		if a.local.InterfaceIndex != b.local.InterfaceIndex {
			return a.local.InterfaceIndex < b.local.InterfaceIndex
		}
		return a.remote.InterfaceIndex < b.remote.InterfaceIndex
	})
	if len(candidates) > maxMultipathCandidates {
		candidates = candidates[:maxMultipathCandidates]
	}
	port := Port
	if _, portText, err := net.SplitHostPort(p.control.Address); err == nil {
		if parsed, parseErr := strconv.Atoi(portText); parseErr == nil && parsed > 0 && parsed <= 65535 {
			port = parsed
		}
	}
	sem := make(chan struct{}, maxMultipathProbes)
	var wait sync.WaitGroup
	for _, candidate := range candidates {
		if ctx.Err() != nil {
			break
		}
		candidate := candidate
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
			break
		}
		if ctx.Err() != nil {
			break
		}
		wait.Add(1)
		go func() {
			defer wait.Done()
			defer func() { <-sem }()
			address := net.JoinHostPort(candidate.remote.Address, strconv.Itoa(port))
			probe := newClient(address, p.control.Key, net.ParseIP(candidate.local.Address))
			probe.Fingerprint = p.control.Pin()
			probeCtx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
			info, err := probe.Connect(probeCtx, nil)
			cancel()
			if err == nil && info.ID == p.remoteID && probe.Pin() == p.control.Pin() {
				path := &transferPath{client: probe, local: candidate.local, remote: candidate.remote, eligible: true, active: true, lastProbe: time.Now()}
				key := pathKey(candidate.local, candidate.remote)
				p.mu.Lock()
				distinct := true
				for _, existing := range p.paths {
					if existing.eligible && (existing.local.InterfaceIndex == candidate.local.InterfaceIndex || existing.remote.InterfaceIndex == candidate.remote.InterfaceIndex) {
						distinct = false
						break
					}
				}
				if !p.closed && !p.known[key] && distinct {
					p.paths = append(p.paths, path)
					p.known[key] = true
					probe = nil
				}
				p.mu.Unlock()
			}
			if probe != nil {
				probe.Close()
			}
		}()
	}
	wait.Wait()
}

// refreshPathInventory retires routes whose interface or address disappeared
// and updates indices when Windows recreates an adapter. Keep the original
// control connection as a single-path fallback even if its advertised route
// is no longer present.
func (p *TransferPaths) refreshPathInventory(localPaths, remotePaths []NetworkPath) {
	localByAddress := make(map[string]NetworkPath, len(localPaths))
	for _, path := range localPaths {
		localByAddress[path.Address] = path
	}
	remoteByAddress := make(map[string]NetworkPath, len(remotePaths))
	for _, path := range remotePaths {
		remoteByAddress[path.Address] = path
	}
	p.mu.Lock()
	kept := p.paths[:0]
	known := make(map[string]bool, len(p.paths))
	retired := make([]*Client, 0)
	for _, path := range p.paths {
		local, hasLocal := localByAddress[path.local.Address]
		remote, hasRemote := remoteByAddress[path.remote.Address]
		if path.client == p.control {
			wasEligible := path.eligible
			if hasLocal && hasRemote {
				path.local, path.remote = local, remote
				path.eligible = true
			} else {
				path.eligible = false
				if wasEligible {
					path.active = false
				}
			}
			kept = append(kept, path)
			if path.eligible {
				known[pathKey(path.local, path.remote)] = true
			}
			continue
		}
		if !hasLocal || !hasRemote {
			retired = append(retired, path.client)
			continue
		}
		path.local, path.remote = local, remote
		path.eligible = true
		kept = append(kept, path)
		known[pathKey(path.local, path.remote)] = true
	}
	p.paths = kept
	p.known = known
	p.mu.Unlock()
	for _, client := range retired {
		client.Close()
	}
}

func sameNetworkSegment(local, remote NetworkPath) bool {
	localIP := net.ParseIP(local.Address)
	remoteIP := net.ParseIP(remote.Address)
	_, localNetwork, localErr := net.ParseCIDR(local.Prefix)
	_, remoteNetwork, remoteErr := net.ParseCIDR(remote.Prefix)
	return localErr == nil && remoteErr == nil && localIP != nil && remoteIP != nil && localNetwork.Contains(remoteIP) && remoteNetwork.Contains(localIP)
}

func networkNameRank(name string) int {
	name = strings.ToLower(name)
	for _, virtual := range []string{"virtual", "vmware", "virtualbox", "hyper-v", "wsl", "vpn", "loopback", "bridge"} {
		if strings.Contains(name, virtual) {
			return 0
		}
	}
	for _, physical := range []string{"ethernet", "wi-fi", "wifi", "wlan", "wireless", "以太网", "无线"} {
		if strings.Contains(name, physical) {
			return 2
		}
	}
	return 1
}
