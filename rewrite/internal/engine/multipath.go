package engine

import (
	"context"
	"fmt"
	"net"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	maxMultipathInterfaces = 64
	maxMultipathCandidates = 64
	maxMultipathProbes     = 8
)

type transferPath struct {
	client         *Client
	local          NetworkPath
	remote         NetworkPath
	eligible       bool
	active         bool
	inFlight       int
	inFlightBytes  int64
	bytesPerSecond float64
	sampleStarted  time.Time
	sampleBytes    int64
	failures       int
	lastProbe      time.Time
	nextProbe      time.Time
}

// TransferPaths owns the authenticated data connections for one transfer.
// The original connection remains the control and single-path fallback.
type TransferPaths struct {
	mu          sync.Mutex
	control     *Client
	remoteID    string
	paths       []*transferPath
	known       map[string]bool
	slots       chan struct{}
	bufferSlots chan struct{}
	next        int
	closed      bool
	lastSweep   time.Time
}

func DiscoverTransferPaths(ctx context.Context, control *Client) (*TransferPaths, error) {
	if control == nil || !control.Info.Capabilities["multipath"] || !control.Info.Capabilities["parallel_chunks"] {
		return nil, nil
	}
	pool := &TransferPaths{control: control, remoteID: control.Info.ID, known: map[string]bool{}, slots: make(chan struct{}, min(16, max(1, control.Info.Parallel)))}
	localIP := control.localAddress()
	localPaths := availableNetworkPaths()
	primaryLocal := pathForIP(localPaths, localIP)
	primaryRemote := pathForAddress(control.Info.NetworkPaths, remoteHost(control.Address))
	primary := &transferPath{client: control, local: primaryLocal, remote: primaryRemote, eligible: primaryLocal.InterfaceIndex >= 0 && primaryRemote.InterfaceIndex >= 0, active: true, lastProbe: time.Now()}
	pool.paths = append(pool.paths, primary)
	pool.known[pathKey(primaryLocal, primaryRemote)] = true

	pool.probeCandidates(ctx, localPaths, control.Info.NetworkPaths, primaryLocal.InterfaceIndex, primaryRemote.InterfaceIndex)
	go pool.watch(ctx)
	return pool, nil
}

func (c *Client) localAddress() net.IP {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append(net.IP(nil), c.localIP...)
}

func remoteHost(address string) string {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return ""
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	if ip == nil {
		return ""
	}
	return ip.String()
}

func pathForIP(paths []NetworkPath, ip net.IP) NetworkPath {
	if len(ip) == 0 {
		return NetworkPath{InterfaceIndex: -1}
	}
	for _, candidate := range paths {
		if candidate.Address == ip.String() {
			return candidate
		}
	}
	return NetworkPath{InterfaceIndex: -1, Address: ip.String()}
}

func pathForAddress(paths []NetworkPath, address string) NetworkPath {
	for _, candidate := range paths {
		if candidate.Address == address {
			return candidate
		}
	}
	return NetworkPath{InterfaceIndex: -1, Address: address}
}

func pathKey(local, remote NetworkPath) string {
	return strconv.Itoa(local.InterfaceIndex) + "/" + local.Address + "->" + strconv.Itoa(remote.InterfaceIndex) + "/" + remote.Address
}

func (p *TransferPaths) Aggregated() bool {
	if p == nil {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	count := 0
	for _, path := range p.paths {
		if path.eligible && path.active {
			count++
		}
	}
	return count > 1
}

func (p *TransferPaths) Count() int {
	if p == nil {
		return 0
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	count := 0
	for _, path := range p.paths {
		if path.active && path.eligible {
			count++
		}
	}
	return count
}

func (p *TransferPaths) SetConcurrency(workers int) {
	if p == nil {
		return
	}
	workers = min(16, max(1, workers))
	p.mu.Lock()
	defer p.mu.Unlock()
	if cap(p.slots) == workers {
		return
	}
	// Changing the semaphore while requests are in flight can temporarily
	// oversubscribe; transfer setup calls this before workers start.
	p.slots = make(chan struct{}, workers)
}

// A common buffer budget bounds RAM even when many large files fan out into
// parallel chunks. Control requests never wait on these data buffers.
func (p *TransferPaths) acquireBuffer(ctx context.Context) (*[]byte, func(), error) {
	var slots chan struct{}
	if p != nil {
		p.mu.Lock()
		if p.bufferSlots == nil {
			p.bufferSlots = make(chan struct{}, max(1, cap(p.slots)))
		}
		slots = p.bufferSlots
		p.mu.Unlock()
		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
			return nil, nil, ContextError(ctx)
		}
	}
	buffer := chunkBuffers.Get().(*[]byte)
	return buffer, func() {
		chunkBuffers.Put(buffer)
		if slots != nil {
			<-slots
		}
	}, nil
}

func (p *TransferPaths) Acquire(ctx context.Context) (*Client, func(error), error) {
	return p.AcquireBytes(ctx, 0)
}

// AcquireBytes chooses the route with the lowest estimated completion time.
// Until a route has enough samples, it falls back to balancing request counts.
func (p *TransferPaths) AcquireBytes(ctx context.Context, bytes int64) (*Client, func(error), error) {
	if p == nil {
		return nil, func(error) {}, nil
	}
	p.mu.Lock()
	if len(p.paths) == 0 {
		p.mu.Unlock()
		return p.control, func(error) {}, nil
	}
	slots := p.slots
	p.mu.Unlock()
	select {
	case slots <- struct{}{}:
	case <-ctx.Done():
		return nil, nil, ContextError(ctx)
	}
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		<-slots
		return nil, nil, fmt.Errorf("传输路径已关闭")
	}
	prior := float64(0)
	measured := 0
	for _, path := range p.paths {
		if path.active && path.bytesPerSecond > 0 {
			prior += path.bytesPerSecond
			measured++
		}
	}
	if measured > 0 {
		prior /= float64(measured)
	} else {
		prior = 32 * 1024 * 1024
	}
	var selected *transferPath
	bestScore := 0.0
	for i := 0; i < len(p.paths); i++ {
		index := (p.next + i) % len(p.paths)
		candidate := p.paths[index]
		if !candidate.active {
			continue
		}
		rate := candidate.bytesPerSecond
		if rate <= 0 {
			rate = prior
		}
		// Every score is in seconds, including routes still being measured.
		score := float64(candidate.inFlightBytes+max(bytes, 64*1024)) / rate
		if selected == nil || score < bestScore {
			selected = candidate
			bestScore = score
		}
	}
	if selected == nil {
		selected = p.paths[0]
	}
	for index, path := range p.paths {
		if path == selected {
			p.next = (index + 1) % len(p.paths)
			break
		}
	}
	if bytes > 0 && selected.sampleStarted.IsZero() {
		selected.sampleStarted = time.Now()
	}
	selected.inFlight++
	selected.inFlightBytes += bytes
	client := selected.client
	p.mu.Unlock()
	var once sync.Once
	return client, func(err error) {
		once.Do(func() {
			p.mu.Lock()
			selected.inFlight = max(0, selected.inFlight-1)
			selected.inFlightBytes = max(int64(0), selected.inFlightBytes-bytes)
			if err == nil {
				selected.active = true
				selected.failures = 0
				selected.lastProbe = time.Now()
				// Sample all completed streams together to estimate aggregate link capacity.
				selected.sampleBytes += bytes
				elapsed := time.Since(selected.sampleStarted).Seconds()
				if !selected.sampleStarted.IsZero() && (elapsed >= .2 || selected.inFlightBytes == 0) {
					if selected.sampleBytes >= 256*1024 && elapsed > 0 && (elapsed >= .2 || selected.bytesPerSecond == 0) {
						sample := float64(selected.sampleBytes) / elapsed
						if selected.bytesPerSecond == 0 {
							selected.bytesPerSecond = sample
						} else {
							selected.bytesPerSecond = .75*selected.bytesPerSecond + .25*sample
						}
					}
					selected.sampleBytes = 0
					selected.sampleStarted = time.Time{}
					if selected.inFlightBytes > 0 {
						selected.sampleStarted = time.Now()
					}
				}
			} else if retryableTransferError(err) && !transferStateRetry(err) {
				selected.failures++
				selected.active = false
				backoff := time.Second << min(selected.failures-1, 5)
				selected.nextProbe = time.Now().Add(min(backoff, 30*time.Second))
			}
			p.mu.Unlock()
			<-slots
		})
	}, nil
}

// AcquireControl leaves the bounded data-stream semaphore available for file
// chunks so status, pause, commit, and cancellation remain responsive.
func (p *TransferPaths) AcquireControl(ctx context.Context) (*Client, func(error), error) {
	if err := ContextError(ctx); err != nil {
		return nil, nil, err
	}
	if p == nil {
		return nil, func(error) {}, nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed || len(p.paths) == 0 {
		return p.control, func(error) {}, nil
	}
	var selected *transferPath
	selectedIndex := -1
	start := p.next
	for i := 0; i < len(p.paths); i++ {
		index := (start + i) % len(p.paths)
		candidate := p.paths[index]
		if !candidate.active {
			continue
		}
		if selected == nil || candidate.inFlight < selected.inFlight {
			selected = candidate
			selectedIndex = index
		}
	}
	if selected == nil {
		selected = p.paths[0]
	} else {
		p.next = (selectedIndex + 1) % len(p.paths)
	}
	selected.inFlight++
	client := selected.client
	return client, func(err error) {
		p.mu.Lock()
		selected.inFlight = max(0, selected.inFlight-1)
		if err == nil {
			selected.active = true
			selected.failures = 0
			selected.lastProbe = time.Now()
		} else if retryableTransferError(err) && !transferStateRetry(err) {
			selected.failures++
			selected.active = false
			backoff := time.Second << min(selected.failures-1, 5)
			selected.nextProbe = time.Now().Add(min(backoff, 30*time.Second))
		}
		p.mu.Unlock()
	}, nil
}

func (p *TransferPaths) Close() {
	if p == nil {
		return
	}
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}
	p.closed = true
	clients := make([]*Client, 0, len(p.paths))
	for _, path := range p.paths {
		if path.client != p.control {
			clients = append(clients, path.client)
		}
	}
	p.mu.Unlock()
	for _, client := range clients {
		client.Close()
	}
}

func (p *TransferPaths) watch(ctx context.Context) {
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			p.Close()
			return
		case <-ticker.C:
			p.probeKnown(ctx)
			if time.Since(p.lastSweep) >= 15*time.Second {
				p.refresh(ctx)
			}
		}
	}
}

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
