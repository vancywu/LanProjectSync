package engine

import (
	"sync"
	"time"
)

// A link's throughput outlives one transfer. Remembering it avoids paying the
// exploration cost again for every file batch, while the TTL keeps a stale
// measurement from outliving a network change or a move to another room.
const (
	pathQualityTTL = 10 * time.Minute
	pathQualityMax = 256
)

type pathQuality struct {
	Rate    float64   `json:"rate"`
	RTTMS   float64   `json:"rtt_ms"`
	Updated time.Time `json:"updated"`
}

type pathQualityStore struct {
	mu      sync.Mutex
	entries map[string]pathQuality
}

var transferPathQuality = &pathQualityStore{entries: map[string]pathQuality{}}

func (s *pathQualityStore) load(key string, now time.Time) (pathQuality, bool) {
	if s == nil || key == "" {
		return pathQuality{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	quality, ok := s.entries[key]
	if !ok {
		return pathQuality{}, false
	}
	if now.Sub(quality.Updated) > pathQualityTTL {
		delete(s.entries, key)
		return pathQuality{}, false
	}
	return quality, true
}

func (s *pathQualityStore) save(key string, rate float64, rtt time.Duration, now time.Time) {
	if s == nil || key == "" || rate <= 0 || !pathQualityEnabled() {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.entries == nil {
		s.entries = map[string]pathQuality{}
	}
	if _, exists := s.entries[key]; !exists && len(s.entries) >= pathQualityMax {
		s.evictOldestLocked()
	}
	s.entries[key] = pathQuality{Rate: rate, RTTMS: float64(rtt) / float64(time.Millisecond), Updated: now}
}

func (s *pathQualityStore) evictOldestLocked() {
	var oldestKey string
	var oldest time.Time
	for key, quality := range s.entries {
		if oldestKey == "" || quality.Updated.Before(oldest) {
			oldestKey, oldest = key, quality.Updated
		}
	}
	if oldestKey != "" {
		delete(s.entries, oldestKey)
	}
}

func (s *pathQualityStore) reset() {
	s.mu.Lock()
	s.entries = map[string]pathQuality{}
	s.mu.Unlock()
}

// pathQualityKey is address based on purpose: Windows assigns new interface
// indices when an adapter reconnects, while the addresses (and therefore the
// meaning of the route) usually survive.
func pathQualityKey(remoteID string, local, remote NetworkPath) string {
	if remoteID == "" || local.Address == "" || remote.Address == "" {
		return ""
	}
	return remoteID + "|" + local.Address + "|" + remote.Address
}

// seedQualityLocked gives a route a warm start from an earlier transfer. The
// remembered timestamp is preserved so staleness still discounts old samples.
func (p *TransferPaths) seedQualityLocked(path *transferPath, now time.Time) {
	if path == nil || path.bytesPerSecond > 0 || !pathQualityEnabled() {
		return
	}
	quality, ok := transferPathQuality.load(path.qualityKey, now)
	if !ok {
		return
	}
	path.bytesPerSecond = quality.Rate
	path.lastSampleAt = quality.Updated
	path.warm = true
	if path.latency == 0 && quality.RTTMS > 0 {
		path.latency = time.Duration(quality.RTTMS * float64(time.Millisecond))
	}
}

// refreshQualityKeyLocked re-keys a route after an interface refresh and, when
// nothing has been measured in this transfer yet, inherits the remembered value.
func (p *TransferPaths) refreshQualityKeyLocked(path *transferPath, now time.Time) {
	key := pathQualityKey(p.remoteID, path.local, path.remote)
	if key == path.qualityKey {
		return
	}
	path.qualityKey = key
	if path.bytesPerSecond <= 0 {
		p.seedQualityLocked(path, now)
	}
}
