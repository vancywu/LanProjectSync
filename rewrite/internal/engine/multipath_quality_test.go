package engine

import (
	"testing"
	"time"
)

func TestQualityStoreExpiresOldMeasurements(t *testing.T) {
	store := &pathQualityStore{entries: map[string]pathQuality{}}
	now := time.Now()
	store.save("route", 10<<20, 20*time.Millisecond, now.Add(-pathQualityTTL-time.Second))
	if _, ok := store.load("route", now); ok {
		t.Fatal("entry older than the TTL was returned")
	}
	if len(store.entries) != 0 {
		t.Fatal("expired entry was not removed")
	}
	store.save("route", 10<<20, 20*time.Millisecond, now)
	quality, ok := store.load("route", now)
	if !ok || quality.Rate != 10<<20 || quality.RTTMS != 20 {
		t.Fatalf("round trip lost data: %+v ok=%v", quality, ok)
	}
}

func TestQualityStoreEvictsOldestBeyondCap(t *testing.T) {
	store := &pathQualityStore{entries: map[string]pathQuality{}}
	base := time.Now().Add(-time.Hour)
	for i := 0; i < pathQualityMax; i++ {
		store.save(string(rune('a'+i%26))+string(rune('a'+i/26)), 1<<20, 0, base.Add(time.Duration(i)*time.Second))
	}
	store.save("newest", 2<<20, 0, time.Now())
	if len(store.entries) != pathQualityMax {
		t.Fatalf("cap not enforced: %d entries", len(store.entries))
	}
	if _, ok := store.entries["aa"]; ok {
		t.Fatal("oldest entry survived eviction")
	}
	if _, ok := store.load("newest", time.Now()); !ok {
		t.Fatal("new entry was evicted")
	}
}

func TestQualityKeyIsStableAcrossInterfaceRenumbering(t *testing.T) {
	local := NetworkPath{InterfaceIndex: 3, Address: "10.0.0.1", InterfaceName: "Ethernet"}
	remote := NetworkPath{InterfaceIndex: 4, Address: "10.0.0.2", InterfaceName: "Ethernet"}
	before := pathQualityKey("peer-1", local, remote)
	local.InterfaceIndex = 13
	remote.InterfaceIndex = 14
	if after := pathQualityKey("peer-1", local, remote); after != before {
		t.Fatalf("reconnect changed the quality key: %q -> %q", before, after)
	}
	if before == pathQualityKey("peer-2", local, remote) {
		t.Fatal("quality keys are shared across peers")
	}
	if pathQualityKey("peer-1", NetworkPath{}, remote) != "" {
		t.Fatal("key without a local address was accepted")
	}
}

func TestSeedQualityWarmsARouteWithoutOverridingMeasurement(t *testing.T) {
	transferPathQuality.reset()
	defer transferPathQuality.reset()
	now := time.Now()
	local := NetworkPath{InterfaceIndex: 1, Address: "10.0.0.1"}
	remote := NetworkPath{InterfaceIndex: 2, Address: "10.0.0.2"}
	key := pathQualityKey("peer", local, remote)
	transferPathQuality.save(key, 50<<20, 12*time.Millisecond, now.Add(-time.Minute))

	pool := &TransferPaths{remoteID: "peer"}
	path := &transferPath{local: local, remote: remote, qualityKey: key}
	pool.seedQualityLocked(path, now)
	if path.bytesPerSecond != 50<<20 || !path.warm {
		t.Fatalf("route was not warmed: %+v", path)
	}
	if age := pool.sampleAge(path, now); age < 59*time.Second || age > 61*time.Second {
		t.Fatalf("warm sample lost its age: %v", age)
	}

	fresh := &transferPath{local: local, remote: remote, qualityKey: key, bytesPerSecond: 80 << 20}
	pool.seedQualityLocked(fresh, now)
	if fresh.bytesPerSecond != 80<<20 {
		t.Fatal("warm start overwrote a live measurement")
	}
}

func TestApplySamplePersistsQualityForTheNextTransfer(t *testing.T) {
	transferPathQuality.reset()
	defer transferPathQuality.reset()
	now := time.Now()
	pool := &TransferPaths{}
	path := &transferPath{meter: newPathMeter(), qualityKey: "peer|10.0.0.1|10.0.0.2"}
	pool.paths = []*transferPath{path}
	path.meter.windowAt = now.Add(-time.Second)
	path.meter.down.Add(8 << 20)
	pool.samplePaths(now)
	quality, ok := transferPathQuality.load(path.qualityKey, now)
	if !ok || quality.Rate <= 0 {
		t.Fatalf("sample was not published to the store: %+v ok=%v", quality, ok)
	}
}

func TestRefreshQualityKeyInheritsAfterRenumbering(t *testing.T) {
	transferPathQuality.reset()
	defer transferPathQuality.reset()
	now := time.Now()
	local := NetworkPath{InterfaceIndex: 1, Address: "10.0.0.1"}
	remote := NetworkPath{InterfaceIndex: 2, Address: "10.0.0.2"}
	key := pathQualityKey("peer", local, remote)
	transferPathQuality.save(key, 42<<20, 0, now)

	pool := &TransferPaths{remoteID: "peer"}
	path := &transferPath{local: local, remote: remote, qualityKey: "stale"}
	pool.refreshQualityKeyLocked(path, now)
	if path.qualityKey != key || path.bytesPerSecond != 42<<20 {
		t.Fatalf("renumbered route did not inherit quality: key=%q rate=%v", path.qualityKey, path.bytesPerSecond)
	}
}
