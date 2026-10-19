package engine

import (
	"context"
	"net"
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
