package engine

import (
	"context"
	"fmt"
	"sync"
	"time"
)

// A common buffer budget bounds RAM even when many large files fan out into
// parallel chunks. Control requests never wait on these data buffers.
// A wireless path gets a strong ECF preference only while it is unmeasured or
// at least this competitive with the best measured wired path.
const wirelessPathWeight = 0.5
const wirelessCompetitiveFraction = 0.75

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
	bestWiredRate := float64(0)
	for _, path := range p.paths {
		if path.active && path.bytesPerSecond > 0 {
			prior += path.bytesPerSecond
			measured++
			if !p.pathHasWirelessPreference(path) && path.bytesPerSecond > bestWiredRate {
				bestWiredRate = path.bytesPerSecond
			}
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
		unmeasured := rate <= 0
		if unmeasured {
			rate = prior
			// A link-speed prior prevents a 100 Mbit wired path from being
			// preferred over a 1 Gbit Wi-Fi path merely because it was sampled
			// first. It never overrides measured throughput.
			if candidate.capacity > 0 {
				rate = candidate.capacity
			}
		}
		// Every score is in seconds, including routes still being measured.
		// The latency term follows the earliest-completion-first idea used by
		// multipath schedulers: a slightly slower link with much lower RTT can
		// finish a short request sooner than a high-throughput, high-RTT link.
		score := float64(candidate.inFlightBytes+max(bytes, 64*1024))/rate + candidate.latency.Seconds()
		if unmeasured {
			// Short exploration bonus; otherwise a slightly better RTT can
			// starve a newly discovered high-capacity path forever, so it
			// never gets a throughput sample.
			score *= .85
		}
		// Prefer wireless while it is unmeasured or competitive with the best
		// measured wired path. Once a Wi-Fi link is demonstrably slower than
		// that threshold, do not keep paying a 2x ECF penalty for it: the user
		// asked for wireless preference, not for sending data over a degraded
		// link just because it is wireless.
		if p.pathHasWirelessPreference(candidate) && (unmeasured || bestWiredRate <= 0 || rate >= wirelessCompetitiveFraction*bestWiredRate) {
			score *= wirelessPathWeight
		}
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
	started := time.Now()
	return client, func(err error) {
		p.mu.Lock()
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
