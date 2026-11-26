package engine

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// The v1 scheduler remains available as a kill switch so a suspected
// regression can be isolated without a rebuild: LPS_MULTIPATH_SCHEDULER=ecf1.
var multipathSchedulerMode atomic.Value

func init() {
	mode := "ecf2"
	if strings.EqualFold(strings.TrimSpace(os.Getenv("LPS_MULTIPATH_SCHEDULER")), "ecf1") {
		mode = "ecf1"
	}
	multipathSchedulerMode.Store(mode)
}

// SetSchedulerMode switches schedulers at runtime and returns the previous
// value. It exists for tests and for the kill switch above.
func SetSchedulerMode(mode string) string {
	normalized := "ecf2"
	if strings.EqualFold(strings.TrimSpace(mode), "ecf1") {
		normalized = "ecf1"
	}
	if previous, ok := multipathSchedulerMode.Load().(string); ok {
		multipathSchedulerMode.Store(normalized)
		return previous
	}
	multipathSchedulerMode.Store(normalized)
	return ""
}

func legacyScheduler() bool {
	mode, _ := multipathSchedulerMode.Load().(string)
	return mode == "ecf1"
}

// A common buffer budget bounds RAM even when many large files fan out into
// parallel chunks. Control requests never wait on these data buffers.
// A wired path gets one bounded exploration lease only until it has a measured
// throughput, and is preferred over a wireless one while both are unmeasured:
// wired links are more stable than Wi-Fi, which may share an AP or have two
// wireless hops. Once measured, every route competes on completion time alone.
const (
	wiredPathWeight      = 0.5
	explorationDiscount  = 0.85
	ecfDeadband          = 0.9
	sampleFreshFor       = 10 * time.Second
	sampleDecayEvery     = 10 * time.Second
	sampleDecayFloor     = 0.5
	failureEvidenceTTL   = 60 * time.Second
	failureEscalateAfter = 2
	maxFailureEvidence   = 16
)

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
	buffer, releaseBuffer, err := chunkBuffers.acquire(ctx)
	if err != nil {
		if slots != nil {
			<-slots
		}
		return nil, nil, err
	}
	return buffer, func() {
		releaseBuffer()
		if slots != nil {
			<-slots
		}
	}, nil
}

func (p *TransferPaths) Acquire(ctx context.Context) (*Client, func(error), error) {
	return p.AcquireBytes(ctx, 0)
}

func (p *TransferPaths) clock() time.Time {
	if p != nil && p.now != nil {
		return p.now()
	}
	return time.Now()
}

// deadline adapters: tests and the simulator inject a clock so scheduling
// decisions are deterministic.
func (p *TransferPaths) sampleAge(path *transferPath, now time.Time) time.Duration {
	if path.lastSampleAt.IsZero() {
		return 0
	}
	return now.Sub(path.lastSampleAt)
}

func rateStaleness(age time.Duration) float64 {
	if age <= sampleFreshFor {
		return 1
	}
	steps := float64(age-sampleFreshFor) / float64(sampleDecayEvery)
	decay := math.Pow(0.8, steps)
	return math.Max(sampleDecayFloor, decay)
}

// AcquireBytes chooses the route with the lowest estimated completion time.
// Until a route has enough samples, it falls back to a link-capacity prior and
// a single bounded exploration lease.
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
	now := p.clock()
	prior, measured := p.priorRateLocked()
	shares := p.groupSharesLocked()
	exploring := 0
	for _, path := range p.paths {
		if path.exploreInFlight > 0 {
			exploring++
		}
	}
	var selected *transferPath
	bestScore := 0.0
	bestExplore := false
	for i := 0; i < len(p.paths); i++ {
		index := (p.next + i) % len(p.paths)
		candidate := p.paths[index]
		if !candidate.active {
			continue
		}
		score, unmeasured, explore := p.scoreLocked(candidate, bytes, prior, measured, shares, exploring, now)
		if selected == nil || score < bestScore {
			selected, bestScore, bestExplore = candidate, score, unmeasured && explore
		}
	}
	if selected == nil {
		// Every route is cooling down. Use the control connection rather than
		// failing the chunk; the retry loop will probe the others.
		p.decideLocked("fallback-control")
		selected = p.controlPathLocked()
	} else if !legacyScheduler() && !bestExplore && p.lastPath != nil && p.lastPath != selected && p.lastPath.active && p.lastPath.inFlight > 0 {
		// Keep the incumbent when the challenger is not clearly faster. This is
		// what stops two near-equal links from trading every chunk.
		if incumbent, ok := p.scoreOfLocked(p.lastPath, bytes, prior, measured, shares, exploring, now); ok && bestScore >= ecfDeadband*incumbent {
			selected = p.lastPath
			p.decideLocked("deadband")
		}
	}
	switch {
	case legacyScheduler():
		p.decideLocked("ecf1")
	case bestExplore:
		p.decideLocked("explore")
	default:
		p.decideLocked("ecf")
	}
	for index, path := range p.paths {
		if path == selected {
			p.next = (index + 1) % len(p.paths)
			break
		}
	}
	selected.inFlight++
	selected.inFlightBytes += bytes
	client := selected.client
	exploreLease := false
	if bestExplore && selected.exploreInFlight == 0 {
		selected.exploreInFlight++
		exploreLease = true
	}
	p.mu.Unlock()
	var once sync.Once
	return client, func(err error) {
		once.Do(func() {
			p.mu.Lock()
			selected.inFlight = max(0, selected.inFlight-1)
			selected.inFlightBytes = max(int64(0), selected.inFlightBytes-bytes)
			if exploreLease {
				selected.exploreInFlight = max(0, selected.exploreInFlight-1)
			}
			now := p.clock()
			if err == nil {
				selected.active = true
				selected.failures = 0
				selected.cooldownUntil = time.Time{}
				selected.suspects = 0
				selected.lastProbe = now
				p.lastPath = selected
				p.redeemFailureEvidenceLocked(selected, now)
			} else {
				switch classifyPathError(err) {
				case pathErrorPeer:
					// The peer refused or changed job state: the route is fine,
					// so nothing is charged to it.
				case pathErrorLink:
					selected.failures++
					if len(p.paths) > 1 {
						selected.active = false
						if legacyScheduler() {
							// v1 relied on the 3 s probe loop to retry immediately.
							selected.cooldownUntil = time.Time{}
						} else {
							selected.cooldownUntil = now.Add(pathCooldown(selected.failures))
							p.rememberFailureLocked(selected, now)
						}
					}
				}
			}
			p.mu.Unlock()
			<-slots
		})
	}, nil
}

func pathCooldown(failures int) time.Duration {
	if failures < 1 {
		failures = 1
	}
	steps := []time.Duration{5 * time.Second, 10 * time.Second, 30 * time.Second}
	if failures > len(steps) {
		failures = len(steps)
	}
	return steps[failures-1]
}

// scoreLocked returns the earliest-completion estimate in seconds. Scores are
// only compared inside one call, so mixing a prior for an unmeasured route with
// a measured rate for another stays dimensionally consistent.
func (p *TransferPaths) scoreLocked(path *transferPath, request int64, prior float64, measured int, shares map[int]float64, exploring int, now time.Time) (float64, bool, bool) {
	rate := path.bytesPerSecond
	unmeasured := rate <= 0
	if unmeasured {
		rate = prior
		if path.capacity > 0 {
			rate = path.capacity
		}
		if share := shares[path.remote.InterfaceIndex]; share > 0 {
			// Two local links feeding one remote Wi-Fi share that bottleneck;
			// without this, each prior would claim the full remote capacity.
			rate *= share
		}
		if rate <= 0 {
			rate = 32 * 1024 * 1024
		}
	} else {
		rate *= rateStaleness(p.sampleAge(path, now))
	}
	if legacyScheduler() {
		// ECF v1: static 0.85/0.5 exploration multipliers, no staleness decay,
		// no shared-bottleneck prior and no lease. Kept only as a fallback.
		score := float64(path.inFlightBytes+max(request, 64*1024))/rate + path.latency.Seconds()
		if unmeasured {
			score *= explorationDiscount
			if !p.pathHasWirelessPreference(path) {
				score *= wiredPathWeight
			}
		}
		return score, unmeasured, false
	}
	score := float64(path.inFlightBytes+max(request, 64*1024))/rate + path.latency.Seconds()
	explore := unmeasured && path.exploreInFlight == 0 && exploring == 0
	if explore {
		// One bounded exploration lease: without it a slightly better RTT can
		// starve a newly discovered high-capacity path forever, so it never
		// gets sampled.
		score *= explorationDiscount
		if !p.pathHasWirelessPreference(path) {
			score *= wiredPathWeight
		}
	}
	return score, unmeasured, explore
}

func (p *TransferPaths) scoreOfLocked(path *transferPath, request int64, prior float64, measured int, shares map[int]float64, exploring int, now time.Time) (float64, bool) {
	if path == nil || !path.active {
		return 0, false
	}
	score, _, _ := p.scoreLocked(path, request, prior, measured, shares, exploring, now)
	return score, true
}

func (p *TransferPaths) priorRateLocked() (float64, int) {
	prior, measured := 0.0, 0
	for _, path := range p.paths {
		if path.active && path.bytesPerSecond > 0 {
			prior += path.bytesPerSecond
			measured++
		}
	}
	if measured == 0 {
		return 32 * 1024 * 1024, 0
	}
	return prior / float64(measured), measured
}

// groupSharesLocked maps a remote interface index to the share of its capacity a
// single local path should assume. Interfaces reported as 0 are unknown and are
// left independent.
func (p *TransferPaths) groupSharesLocked() map[int]float64 {
	counts := map[int]int{}
	for _, path := range p.paths {
		if path.active && path.remote.InterfaceIndex > 0 {
			counts[path.remote.InterfaceIndex]++
		}
	}
	shares := make(map[int]float64, len(counts))
	for index, count := range counts {
		if count > 1 {
			shares[index] = 1 / float64(count)
		}
	}
	return shares
}

func (p *TransferPaths) controlPathLocked() *transferPath {
	if len(p.paths) == 0 {
		return nil
	}
	for _, path := range p.paths {
		if path.client == p.control {
			return path
		}
	}
	return p.paths[0]
}

type pathErrorClass int

const (
	pathErrorNone pathErrorClass = iota
	pathErrorPeer
	pathErrorLink
)

// classifyPathError separates "this link is broken" from "the peer refused this
// operation". Only the first kind is evidence about a route.
func classifyPathError(err error) pathErrorClass {
	if err == nil || errors.Is(err, context.Canceled) {
		return pathErrorNone
	}
	if transferStateRetry(err) {
		return pathErrorPeer
	}
	if retryableTransferError(err) {
		return pathErrorLink
	}
	return pathErrorNone
}

type failureEvidence struct {
	path     *transferPath
	at       time.Time
	redeemed bool
}

func (p *TransferPaths) rememberFailureLocked(path *transferPath, now time.Time) {
	p.recentFailures = append(p.recentFailures, failureEvidence{path: path, at: now})
	if len(p.recentFailures) > maxFailureEvidence {
		p.recentFailures = p.recentFailures[len(p.recentFailures)-maxFailureEvidence:]
	}
}

// redeemFailureEvidenceLocked is the comparative part: a failure only counts as
// strong evidence once another route carried the same work successfully soon
// afterwards. Repeated evidence escalates the next cooldown.
func (p *TransferPaths) redeemFailureEvidenceLocked(success *transferPath, now time.Time) {
	kept := p.recentFailures[:0]
	for _, evidence := range p.recentFailures {
		if evidence.redeemed || evidence.path == success || now.Sub(evidence.at) > failureEvidenceTTL {
			kept = append(kept, evidence)
			continue
		}
		evidence.redeemed = true
		kept = append(kept, evidence)
		evidence.path.suspects++
		if evidence.path.suspects >= failureEscalateAfter {
			evidence.path.failures++
			next := now.Add(pathCooldown(evidence.path.failures))
			if evidence.path.cooldownUntil.Before(next) {
				evidence.path.cooldownUntil = next
			}
			evidence.path.suspects = 0
		}
	}
	p.recentFailures = kept
}

func (p *TransferPaths) decideLocked(reason string) {
	if p.decisions == nil {
		p.decisions = map[string]int64{}
	}
	p.decisions[reason]++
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
		selected = p.controlPathLocked()
	} else {
		p.next = (selectedIndex + 1) % len(p.paths)
	}
	selected.inFlight++
	client := selected.client
	started := time.Now()
	return client, func(err error) {
		p.mu.Lock()
		if selected == nil {
			p.mu.Unlock()
			return
		}
		selected.inFlight = max(0, selected.inFlight-1)
		if err == nil {
			selected.active = true
			selected.failures = 0
			selected.lastProbe = time.Now()
			observed := time.Since(started)
			if selected.latency == 0 {
				selected.latency = observed
			} else {
				selected.latency = time.Duration(.8*float64(selected.latency) + .2*float64(observed))
			}
		} else if classifyPathError(err) == pathErrorLink {
			selected.failures++
			if len(p.paths) > 1 {
				selected.active = false
				selected.cooldownUntil = time.Now().Add(pathCooldown(selected.failures))
			}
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
