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
		now := time.Now()
		due := !path.cooldownUntil.After(now) && !path.nextProbe.After(now) && (path.lastProbe.IsZero() || now.Sub(path.lastProbe) >= 9*time.Second || !path.active)
		if due && path.active && (path.inFlight > 0 || (!path.lastSampleAt.IsZero() && now.Sub(path.lastSampleAt) < 9*time.Second)) {
			// Skip cold TLS probing while the route is actively carrying traffic or
			// recently produced a live throughput sample.
			path.nextProbe = now.Add(9 * time.Second)
			due = false
		}
		address, localAddress, ifIndex := path.client.Address, path.local.Address, path.local.InterfaceIndex
		observed := path.lastProbe
		if due {
			path.nextProbe = now.Add(9 * time.Second)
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
			if ifIndex > 0 {
				probe.bindInterface(ifIndex)
			}
			probe.Fingerprint = p.control.Pin()
			started := time.Now()
			info, err := probe.Connect(probeCtx, nil)
			elapsed := time.Since(started)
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
				if path.latency == 0 {
					path.latency = elapsed
				} else {
					path.latency = time.Duration(.8*float64(path.latency) + .2*float64(elapsed))
				}
			} else if ctx.Err() == nil && len(p.paths) > 1 && path.inFlight == 0 {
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
	p.probeCandidates(ctx, localPaths, info.NetworkPaths)
}

func (p *TransferPaths) probeCandidates(ctx context.Context, localPaths, remotePaths []NetworkPath) {
	if len(localPaths) > maxMultipathInterfaces {
		localPaths = localPaths[:maxMultipathInterfaces]
	}
	if len(remotePaths) > maxMultipathInterfaces {
		remotePaths = remotePaths[:maxMultipathInterfaces]
	}
	p.refreshPathInventory(localPaths, remotePaths)
	p.mu.Lock()
	known := make(map[string]bool, len(p.known))
	for key, value := range p.known {
		known[key] = value
	}
	p.mu.Unlock()
	candidates := buildPathCandidates(localPaths, remotePaths, known)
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
			probe.bindInterface(candidate.local.InterfaceIndex)
			probe.Fingerprint = p.control.Pin()
			probeCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
			started := time.Now()
			info, err := probe.Connect(probeCtx, nil)
			elapsed := time.Since(started)
			cancel()
			if err == nil && info.ID == p.remoteID && probe.Pin() == p.control.Pin() {
				meter := newPathMeter()
				probe.meterTraffic(meter)
				path := &transferPath{client: probe, local: candidate.local, remote: candidate.remote, eligible: true, active: true, lastProbe: time.Now(), latency: elapsed, capacity: pathCapacity(candidate.local, candidate.remote), meter: meter, qualityKey: pathQualityKey(p.remoteID, candidate.local, candidate.remote)}
				key := pathKey(candidate.local, candidate.remote)
				p.mu.Lock()
				// Different local adapters may share one remote Wi-Fi adapter.
				// The remote link is then a shared bottleneck, but both local
				// links can still feed it and aggregate above the slower one.
				// Only the exact authenticated quadruple is deduplicated.
				if !p.closed && !p.known[key] {
					p.seedQualityLocked(path, time.Now())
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
				path.capacity = pathCapacity(local, remote)
				path.eligible = true
				p.refreshQualityKeyLocked(path, time.Now())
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
		path.capacity = pathCapacity(local, remote)
		path.eligible = true
		p.refreshQualityKeyLocked(path, time.Now())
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

type networkPathCandidate struct {
	local  NetworkPath
	remote NetworkPath
}

// buildPathCandidates enumerates authenticated route candidates. Different
// local adapters may target the same remote Wi-Fi adapter; only an exact
// quadruple already present in known is excluded.
func buildPathCandidates(localPaths, remotePaths []NetworkPath, known map[string]bool) []networkPathCandidate {
	candidates := make([]networkPathCandidate, 0, len(localPaths)*len(remotePaths))
	for _, local := range localPaths {
		if local.Address == "" || local.InterfaceIndex < 0 || networkNameRank(local.InterfaceName) == 0 {
			continue
		}
		for _, remote := range remotePaths {
			if remote.Address == "" || remote.InterfaceIndex < 0 || networkNameRank(remote.InterfaceName) == 0 {
				continue
			}
			if known[pathKey(local, remote)] {
				continue
			}
			candidates = append(candidates, networkPathCandidate{local: local, remote: remote})
		}
	}
	return candidates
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
	for _, virtual := range []string{"virtual", "vmware", "virtualbox", "hyper-v", "vethernet", "wsl", "vpn", "loopback", "bridge", "docker", "tailscale", "zerotier", "netbird", "wintun", "wtun", "wireguard", "clash", "mihomo", "sing-box", "singbox", "utun", "awdl", "llw", "anpi", "radmin", "hamachi", "nordlynx", "mullvad", "openvpn", "tap-windows"} {
		if strings.Contains(name, virtual) {
			return 0
		}
	}
	if wirelessInterfaceName(name) {
		return 3
	}
	for _, physical := range []string{"ethernet", "以太网"} {
		if strings.Contains(name, physical) {
			return 2
		}
	}
	return 1
}

func wirelessInterfaceName(name string) bool {
	name = strings.ToLower(name)
	for _, wireless := range []string{"wi-fi", "wifi", "wlan", "wireless", "802.11", "无线"} {
		if strings.Contains(name, wireless) {
			return true
		}
	}
	return false
}

func pathIsWireless(path NetworkPath) bool {
	return path.Wireless || wirelessInterfaceName(path.InterfaceName)
}

func (p *TransferPaths) pathHasWirelessPreference(path *transferPath) bool {
	if path == nil {
		return false
	}
	if p != nil && p.preferRemoteWireless {
		return pathIsWireless(path.remote)
	}
	return pathIsWireless(path.local)
}
