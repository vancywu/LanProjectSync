package engine

import "time"

// SchedulingPath is one row of the live multipath view. Values are a snapshot:
// they describe the last sampling window, not a promise about the future.
type SchedulingPath struct {
	Local         string  `json:"local"`
	Remote        string  `json:"remote"`
	Interface     string  `json:"interface"`
	RateBPS       float64 `json:"rate_bps"`
	RTTMS         float64 `json:"rtt_ms"`
	InFlightBytes int64   `json:"in_flight_bytes"`
	Samples       int     `json:"samples"`
	AgeMS         int64   `json:"age_ms"`
	Share         float64 `json:"share"`
	Status        string  `json:"status"`
}

// SchedulingStatus explains what the scheduler is doing. Without it a slow
// transfer is indistinguishable from a scheduler that keeps choosing the wrong
// link, and users have no way to report a useful diagnosis.
type SchedulingStatus struct {
	State     string           `json:"state"`
	Decisions map[string]int64 `json:"decisions,omitempty"`
	Paths     []SchedulingPath `json:"paths"`
	Active    int              `json:"active"`
	Total     int              `json:"total"`
}

const (
	schedulingStateAggregating = "aggregating"
	schedulingStateExploring   = "exploring"
	schedulingStateCooling     = "cooling"
)

// Scheduling returns nil for a single-path transfer: there is nothing to
// schedule and the card should stay hidden.
func (p *TransferPaths) Scheduling() *SchedulingStatus {
	if p == nil {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.paths) < 2 {
		return nil
	}
	now := p.clock()
	status := &SchedulingStatus{State: schedulingStateAggregating, Paths: make([]SchedulingPath, 0, len(p.paths))}
	if len(p.decisions) > 0 {
		status.Decisions = make(map[string]int64, len(p.decisions))
		for reason, count := range p.decisions {
			status.Decisions[reason] = count
		}
	}
	totalRate := 0.0
	for _, path := range p.paths {
		status.Total++
		if path.active {
			status.Active++
		}
		if path.active && path.bytesPerSecond > 0 {
			totalRate += path.bytesPerSecond
		}
	}
	for _, path := range p.paths {
		row := SchedulingPath{
			Local:         path.local.Address,
			Remote:        path.remote.Address,
			Interface:     path.local.InterfaceName,
			RateBPS:       path.bytesPerSecond,
			RTTMS:         float64(path.latency) / float64(time.Millisecond),
			InFlightBytes: path.inFlightBytes,
			Samples:       path.samples,
			Status:        "idle",
		}
		if row.Interface == "" {
			row.Interface = path.remote.InterfaceName
		}
		if !path.lastSampleAt.IsZero() {
			row.AgeMS = now.Sub(path.lastSampleAt).Milliseconds()
		}
		if totalRate > 0 && path.bytesPerSecond > 0 {
			row.Share = path.bytesPerSecond / totalRate
		}
		switch {
		case !path.active:
			row.Status = "cooling"
		case path.exploreInFlight > 0:
			row.Status = "exploring"
		case path.samples == 0 && path.warm:
			row.Status = "warm"
		case path.bytesPerSecond > 0:
			row.Status = "active"
		}
		status.Paths = append(status.Paths, row)
	}
	// A cooling route is the most actionable signal, then an exploration lease;
	// otherwise the scheduler is simply aggregating measured rates.
	for _, row := range status.Paths {
		if row.Status == "cooling" {
			status.State = schedulingStateCooling
			break
		}
		if row.Status == "exploring" {
			status.State = schedulingStateExploring
		}
	}
	return status
}

// Percent returns the rounded share for display without exposing float
// formatting to the frontend.
func (p SchedulingPath) Percent() int {
	return int(p.Share*100 + .5)
}
