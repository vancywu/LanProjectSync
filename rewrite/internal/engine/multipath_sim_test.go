package engine

import (
	"context"
	"fmt"
	"math"
	"net"
	"testing"
	"time"
)

// The simulator drives the real scheduler (AcquireBytes) against a fluid link
// model. It is not a benchmark: it exists to catch policy regressions that unit
// tests miss, such as a route that never receives work or a scheduler that
// flaps between two equal links.
type simLink struct {
	rate      float64 // bytes per second
	backlog   float64
	delivered float64
	assigned  int
}

type simResult struct {
	delivered      float64
	ideal          float64
	dominantChange int
	maxExplore     int
	assignments    []int
}

type simPolicy int

const (
	simRoundRobin simPolicy = iota
	simECF
)

const simChunk = 8 << 20

func runMultipathSim(t *testing.T, policy simPolicy, mbps []float64, duration time.Duration) simResult {
	t.Helper()
	const tick = 10 * time.Millisecond
	const maxBacklog = 32 * simChunk
	links := make([]*simLink, len(mbps))
	idealRate := 0.0
	for i, speed := range mbps {
		links[i] = &simLink{rate: speed * 1e6 / 8}
		idealRate += links[i].rate
	}
	control := newClient("127.0.0.1:1", Key("test"), net.ParseIP("127.0.0.1"))
	defer control.Close()
	pool := &TransferPaths{control: control, slots: make(chan struct{}, 64)}
	start := time.Now()
	clock := start
	pool.now = func() time.Time { return clock }
	for i := range links {
		client := newClient(fmt.Sprintf("127.0.0.1:%d", 10000+i), Key("test"), net.ParseIP(fmt.Sprintf("10.0.0.%d", i+1)))
		defer client.Close()
		path := &transferPath{client: client, active: true, eligible: true, capacity: links[i].rate, local: NetworkPath{InterfaceIndex: i + 1, Address: fmt.Sprintf("10.0.0.%d", i+1), InterfaceName: "Ethernet"}, remote: NetworkPath{InterfaceIndex: 10 + i, Address: fmt.Sprintf("10.0.1.%d", i+1), InterfaceName: "Ethernet"}}
		pool.paths = append(pool.paths, path)
	}

	result := simResult{assignments: make([]int, len(links))}
	rotation := 0
	sampleAt := start
	deliveredSince := make([]float64, len(links))
	dominant := -1
	windowStart := start
	windowAssigned := make([]int, len(links))
	var maxExplore int

	for clock.Sub(start) < duration {
		// Deliver one tick of traffic on every link with queued work.
		dt := tick.Seconds()
		for i, link := range links {
			if link.backlog <= 0 {
				continue
			}
			moved := link.rate * dt
			if moved > link.backlog {
				moved = link.backlog
			}
			link.backlog -= moved
			link.delivered += moved
			deliveredSince[i] += moved
			result.delivered += moved
		}
		// Publish measured rates once per sampling window.
		if clock.Sub(sampleAt) >= pathSampleInterval {
			pool.mu.Lock()
			for i, path := range pool.paths {
				if deliveredSince[i] <= 0 {
					continue
				}
				instant := deliveredSince[i] / clock.Sub(sampleAt).Seconds()
				if path.bytesPerSecond <= 0 {
					path.bytesPerSecond = instant
				} else {
					path.bytesPerSecond = .8*path.bytesPerSecond + .2*instant
				}
				path.lastSampleAt = clock
				path.samples++
				path.warm = false
				deliveredSince[i] = 0
			}
			pool.mu.Unlock()
			sampleAt = clock
		}
		// Keep the pipeline full, exactly like worker goroutines.
		totalBacklog := 0.0
		for _, link := range links {
			totalBacklog += link.backlog
		}
		for totalBacklog+simChunk <= maxBacklog {
			var index int
			if policy == simRoundRobin {
				index = rotation % len(links)
				rotation++
			} else {
				pool.mu.Lock()
				for i, path := range pool.paths {
					path.inFlightBytes = int64(links[i].backlog)
				}
				pool.mu.Unlock()
				client, release, err := pool.AcquireBytes(context.Background(), simChunk)
				if err != nil {
					t.Fatalf("scheduler rejected a chunk: %v", err)
				}
				index = -1
				for i, path := range pool.paths {
					if path.client == client {
						index = i
					}
				}
				if index < 0 {
					t.Fatal("scheduler returned an unknown path")
				}
				release(nil)
				exploring := 0
				pool.mu.Lock()
				for _, path := range pool.paths {
					exploring += path.exploreInFlight
				}
				pool.mu.Unlock()
				if exploring > maxExplore {
					maxExplore = exploring
				}
			}
			links[index].backlog += simChunk
			links[index].assigned++
			result.assignments[index]++
			windowAssigned[index]++
			totalBacklog += simChunk
		}
		clock = clock.Add(tick)
		// A dominant-route change is the user-visible "link switch": the share
		// leader for the last second moved to another adapter. Per-chunk
		// rotation is normal work distribution, not flapping.
		if clock.Sub(windowStart) >= time.Second {
			leader, best := -1, 0
			for i, count := range windowAssigned {
				if count > best {
					leader, best = i, count
				}
			}
			if leader >= 0 && dominant >= 0 && leader != dominant {
				result.dominantChange++
			}
			if leader >= 0 {
				dominant = leader
			}
			windowAssigned = make([]int, len(links))
			windowStart = clock
		}
	}
	result.ideal = idealRate * duration.Seconds()
	result.maxExplore = maxExplore
	return result
}

func TestMultipathSimulatorAsymmetricLinks(t *testing.T) {
	result := runMultipathSim(t, simECF, []float64{100, 20}, 60*time.Second)
	utilization := result.delivered / result.ideal
	bestSingle := 100e6 / 8 * 60
	t.Logf("asymmetric: delivered=%.1f MiB ideal=%.1f MiB util=%.3f assignments=%v dominantChanges=%d", result.delivered/(1<<20), result.ideal/(1<<20), utilization, result.assignments, result.dominantChange)
	if utilization < 0.90 {
		t.Fatalf("aggregate utilization too low: %.3f", utilization)
	}
	if ratio := result.delivered / bestSingle; ratio < 1.15 {
		t.Fatalf("aggregation did not beat the best single link: %.2fx", ratio)
	}
	if result.assignments[1] == 0 {
		t.Fatal("slow link never received work")
	}
	if perSecond := float64(result.dominantChange) / 60; perSecond > 0.2 {
		t.Fatalf("dominant route flapped at %.2f switches/s", perSecond)
	}
	if result.maxExplore > 1 {
		t.Fatalf("exploration exceeded one lease: %d", result.maxExplore)
	}
}

func TestMultipathSimulatorSymmetricLinks(t *testing.T) {
	result := runMultipathSim(t, simECF, []float64{100, 100}, 60*time.Second)
	utilization := result.delivered / result.ideal
	t.Logf("symmetric: delivered=%.1f MiB ideal=%.1f MiB util=%.3f assignments=%v", result.delivered/(1<<20), result.ideal/(1<<20), utilization, result.assignments)
	if utilization < 0.97 {
		t.Fatalf("symmetric links were underused: %.3f", utilization)
	}
	// Neither link may be starved when both have the same capacity.
	spread := math.Abs(float64(result.assignments[0]-result.assignments[1])) / float64(result.assignments[0]+result.assignments[1])
	if spread > .05 {
		t.Fatalf("equal links were treated unequally: %v", result.assignments)
	}
}

func TestMultipathSimulatorIsNotWorseThanRoundRobin(t *testing.T) {
	rr := runMultipathSim(t, simRoundRobin, []float64{100, 20}, 60*time.Second)
	ecf := runMultipathSim(t, simECF, []float64{100, 20}, 60*time.Second)
	t.Logf("rr=%.2f MiB ecf=%.2f MiB", rr.delivered/(1<<20), ecf.delivered/(1<<20))
	if ecf.delivered < .98*rr.delivered {
		t.Fatalf("ECF delivered less than round-robin: %.1f vs %.1f", ecf.delivered, rr.delivered)
	}
}
