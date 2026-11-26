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
	client        *Client
	local         NetworkPath
	remote        NetworkPath
	eligible      bool
	active        bool
	inFlight      int
	inFlightBytes int64
	// bytesPerSecond is the measured deliver rate, smoothed by the sampler.
	// A zero value means "not measured yet"; capacity is then the prior.
	bytesPerSecond  float64
	capacity        float64
	latency         time.Duration
	meter           *pathMeter
	samples         int
	lastSampleAt    time.Time
	lastTTFB        time.Duration
	skippedWindows  int
	qualityKey      string
	warm            bool
	failures        int
	suspects        int
	cooldownUntil   time.Time
	exploreInFlight int
	lastProbe       time.Time
	nextProbe       time.Time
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
	// The link-type check follows the multi-homed side. For a local pull that
	// is the local endpoint; for a remote push the sender only has Wi-Fi while
	// the receiver advertises both Wi-Fi and Ethernet, so classify by the
	// receiver's interfaces. Wired routes are preferred during exploration.
	preferRemoteWireless bool
	next                 int
	closed               bool
	lastSweep            time.Time
	now                  func() time.Time
	lastPath             *transferPath
	decisions            map[string]int64
	recentFailures       []failureEvidence
}

func DiscoverTransferPaths(ctx context.Context, control *Client) (*TransferPaths, error) {
	if control == nil || !control.Info.Capabilities["multipath"] || !control.Info.Capabilities["parallel_chunks"] {
		return nil, nil
	}
	if control.UsesOverlay() {
		return overlayTransferPaths(control), nil
	}
	localIP := control.localAddress()
	localPaths := availableNetworkPaths()
	pool := &TransferPaths{control: control, remoteID: control.Info.ID, known: map[string]bool{}, slots: make(chan struct{}, min(MaxParallelFiles, max(1, control.Info.Parallel))), preferRemoteWireless: len(localPaths) < len(control.Info.NetworkPaths)}
	primaryLocal := pathForIP(localPaths, localIP)
	primaryRemote := pathForAddress(control.Info.NetworkPaths, remoteHost(control.Address))
	primary := &transferPath{client: control, local: primaryLocal, remote: primaryRemote, eligible: primaryLocal.InterfaceIndex >= 0 && primaryRemote.InterfaceIndex >= 0, active: true, lastProbe: time.Now(), capacity: pathCapacity(primaryLocal, primaryRemote)}
	pool.paths = append(pool.paths, primary)
	pool.known[pathKey(primaryLocal, primaryRemote)] = true

	if primaryLocal.InterfaceIndex > 0 {
		control.bindInterface(primaryLocal.InterfaceIndex)
	}
	primary.meter = newPathMeter()
	primary.qualityKey = pathQualityKey(pool.remoteID, primaryLocal, primaryRemote)
	control.meterTraffic(primary.meter)
	pool.mu.Lock()
	pool.seedQualityLocked(primary, time.Now())
	pool.mu.Unlock()
	pool.probeCandidates(ctx, localPaths, control.Info.NetworkPaths)
	go pool.sample(ctx)
	go pool.watch(ctx)
	return pool, nil
}

// overlayMaxConcurrency bounds concurrent HTTP streams over NetBird's single
// userspace tunnel so large transfers do not starve control heartbeats.
const overlayMaxConcurrency = 4

// overlayTransferPaths keeps every chunk on NetBird's negotiated tunnel. Its
// UDP peer path is selected by NetBird, so probing host interfaces here would
// bypass the embedded network rather than add another usable route.
func overlayTransferPaths(control *Client) *TransferPaths {
	return &TransferPaths{
		control:  control,
		remoteID: control.Info.ID,
		known:    map[string]bool{},
		slots:    make(chan struct{}, min(overlayMaxConcurrency, max(1, control.Info.Parallel))),
		paths:    []*transferPath{{client: control, active: true}},
	}
}

// sample collapses per-path byte counters into a measured rate. It runs on its
// own cadence so a stalled chunk cannot delay measurement of the others.
func (p *TransferPaths) sample(ctx context.Context) {
	ticker := time.NewTicker(pathSampleInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			p.samplePaths(now)
		}
	}
}

func (p *TransferPaths) samplePaths(now time.Time) {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}
	paths := append([]*transferPath(nil), p.paths...)
	p.mu.Unlock()
	for _, path := range paths {
		if path.meter == nil {
			continue
		}
		window := path.meter.drain(now)
		p.applySample(path, window, now)
	}
}

// applySample publishes a rate only when the window is attributable to the
// link. Rejected windows are counted for telemetry instead of lowering the
// estimate: idle time and receiver-side stalls are not evidence of a slow link.
func (p *TransferPaths) applySample(path *transferPath, window meterWindow, now time.Time) {
	if !window.validForRate() {
		p.mu.Lock()
		if !p.closed {
			path.skippedWindows++
		}
		p.mu.Unlock()
		return
	}
	instant := float64(window.bytes()) / window.elapsed.Seconds()
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return
	}
	if path.bytesPerSecond <= 0 {
		path.bytesPerSecond = instant
	} else {
		path.bytesPerSecond = .8*path.bytesPerSecond + .2*instant
	}
	path.samples++
	path.lastSampleAt = now
	path.warm = false
	if window.requests > 0 {
		path.lastTTFB = window.ttfb / time.Duration(window.requests)
	}
	transferPathQuality.save(path.qualityKey, path.bytesPerSecond, path.latency, now)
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
	maxWorkers := MaxParallelFiles
	if p.control != nil && p.control.UsesOverlay() {
		maxWorkers = overlayMaxConcurrency
	}
	workers = min(maxWorkers, max(1, workers))
	p.mu.Lock()
	defer p.mu.Unlock()
	if cap(p.slots) == workers {
		return
	}
	// Changing the semaphore while requests are in flight can temporarily
	// oversubscribe; transfer setup calls this before workers start.
	p.slots = make(chan struct{}, workers)
}
