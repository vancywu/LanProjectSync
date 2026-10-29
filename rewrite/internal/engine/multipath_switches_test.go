package engine

import (
	"testing"
	"time"
)

func TestQualitySwitchDisablesWarmStart(t *testing.T) {
	transferPathQuality.reset()
	defer transferPathQuality.reset()
	now := time.Now()
	local := NetworkPath{InterfaceIndex: 1, Address: "10.0.0.1"}
	remote := NetworkPath{InterfaceIndex: 2, Address: "10.0.0.2"}
	key := pathQualityKey("peer", local, remote)
	transferPathQuality.save(key, 50<<20, 0, now)

	qualityDisabled.Store(true)
	defer qualityDisabled.Store(false)
	pool := &TransferPaths{remoteID: "peer"}
	path := &transferPath{local: local, remote: remote, qualityKey: key}
	pool.seedQualityLocked(path, now)
	if path.bytesPerSecond != 0 || path.warm {
		t.Fatalf("quality switch off still warmed the route: %+v", path)
	}

	// Live sampling keeps working; only the cross-transfer memory is disabled.
	fresh := &transferPath{meter: newPathMeter(), qualityKey: "peer|10.0.0.9|10.0.0.10"}
	pool.applySample(fresh, meterWindow{down: 1 << 20, elapsed: time.Second}, now)
	if fresh.bytesPerSecond != 1<<20 {
		t.Fatalf("sampling stopped with the quality switch off: %v", fresh.bytesPerSecond)
	}
	if _, ok := transferPathQuality.load(fresh.qualityKey, now); ok {
		t.Fatal("quality switch off still wrote samples")
	}
}

func TestQualitySwitchCanBeReenabled(t *testing.T) {
	transferPathQuality.reset()
	defer transferPathQuality.reset()
	now := time.Now()
	transferPathQuality.save("peer|10.0.0.1|10.0.0.2", 10<<20, 0, now)
	qualityDisabled.Store(false)
	pool := &TransferPaths{}
	path := &transferPath{qualityKey: "peer|10.0.0.1|10.0.0.2"}
	pool.seedQualityLocked(path, now)
	if path.bytesPerSecond != 10<<20 {
		t.Fatalf("re-enabled quality store did not warm the route: %v", path.bytesPerSecond)
	}
}
