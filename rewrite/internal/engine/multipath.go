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
	capacity       float64
	latency        time.Duration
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
	// Wireless preference follows the multi-homed side. For a local pull that
	// is the local endpoint; for a remote push the sender only has Wi-Fi while
	// the receiver advertises both Wi-Fi and Ethernet, so the receiver's
	// wireless route should get the preference.
	preferRemoteWireless bool
	next                 int
	closed               bool
	lastSweep            time.Time
}

func DiscoverTransferPaths(ctx context.Context, control *Client) (*TransferPaths, error) {
	if control == nil || !control.Info.Capabilities["multipath"] || !control.Info.Capabilities["parallel_chunks"] {
		return nil, nil
	}
	localIP := control.localAddress()
	localPaths := availableNetworkPaths()
	pool := &TransferPaths{control: control, remoteID: control.Info.ID, known: map[string]bool{}, slots: make(chan struct{}, min(MaxParallelFiles, max(1, control.Info.Parallel))), preferRemoteWireless: len(localPaths) < len(control.Info.NetworkPaths)}
	primaryLocal := pathForIP(localPaths, localIP)
	primaryRemote := pathForAddress(control.Info.NetworkPaths, remoteHost(control.Address))
	primary := &transferPath{client: control, local: primaryLocal, remote: primaryRemote, eligible: primaryLocal.InterfaceIndex >= 0 && primaryRemote.InterfaceIndex >= 0, active: true, lastProbe: time.Now(), capacity: pathCapacity(primaryLocal, primaryRemote)}
	pool.paths = append(pool.paths, primary)
	pool.known[pathKey(primaryLocal, primaryRemote)] = true

	pool.probeCandidates(ctx, localPaths, control.Info.NetworkPaths)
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

// pathCapacity is only a starting prior. A 100 Mbit wired path paired with a
// gigabit wireless peer must not look equal to a gigabit local wireless path;
// using the bottleneck link, then replacing it with measured throughput, fixes
// the common "wired 100 M + Wi-Fi 1 G" mis-selection.
func pathCapacity(local, remote NetworkPath) float64 {
	bits := float64(0)
	switch {
	case local.SpeedBits > 0 && remote.SpeedBits > 0:
		bits = float64(min(local.SpeedBits, remote.SpeedBits))
	case local.SpeedBits > 0:
		bits = float64(local.SpeedBits)
	case remote.SpeedBits > 0:
		bits = float64(remote.SpeedBits)
	}
	if bits <= 0 {
		return 0
	}
	return bits / 8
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
	workers = min(MaxParallelFiles, max(1, workers))
	p.mu.Lock()
	defer p.mu.Unlock()
	if cap(p.slots) == workers {
		return
	}
	// Changing the semaphore while requests are in flight can temporarily
	// oversubscribe; transfer setup calls this before workers start.
	p.slots = make(chan struct{}, workers)
}
