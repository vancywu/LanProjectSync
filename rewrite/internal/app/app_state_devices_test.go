package app

import (
	"context"
	"fmt"
	"testing"

	"lanprojectsync/internal/engine"
)

func deviceRows(a *App) []engine.Peer {
	rows, _ := a.State()["devices"].([]engine.Peer)
	return rows
}

func TestDeviceOverviewKeepsOneRowPerDevice(t *testing.T) {
	a := newTestApp(t)
	now := engine.Now()
	a.service.Mu.Lock()
	a.cfg.Peers = []string{"192.0.2.10:47831", "192.0.2.11:47831"}
	a.cfg.DeviceIDs = map[string]string{"192.0.2.10:47831": "peer-a", "192.0.2.11:47831": "peer-a"}
	a.cfg.DeviceNames = map[string]string{"192.0.2.10:47831": "Studio", "192.0.2.11:47831": "Studio"}
	a.cfg.PeerSeen = map[string]float64{"192.0.2.10:47831": now - 900, "192.0.2.11:47831": now - 60}
	a.service.Mu.Unlock()

	rows := deviceRows(a)
	if len(rows) != 1 {
		t.Fatalf("offline device produced %d rows: %+v", len(rows), rows)
	}
	if rows[0].ID != "peer-a" || rows[0].Address != "192.0.2.11:47831" {
		t.Fatalf("newest saved address was not chosen: %+v", rows[0])
	}
	if !rows[0].Verified || rows[0].Seen != now-60 {
		t.Fatalf("saved row lost its paired/last-seen state: %+v", rows[0])
	}

	// Once discovery reports the device again, the live row replaces the saved
	// one instead of sitting next to it.
	a.service.Mu.Lock()
	a.service.Peers["peer-a"] = engine.Peer{ID: "peer-a", Name: "Studio", Host: "192.0.2.11", Port: 47831, Address: "192.0.2.11:47831", Seen: now, Verified: true}
	a.service.Mu.Unlock()
	rows = deviceRows(a)
	if len(rows) != 1 || rows[0].Address != "192.0.2.11:47831" || rows[0].Seen != now {
		t.Fatalf("live device did not replace the saved row: %+v", rows)
	}
}

func TestDeviceOverviewKeepsSameNamedOnlinePeer(t *testing.T) {
	a := newTestApp(t)
	now := engine.Now()
	a.service.Mu.Lock()
	ownPort := a.service.Port()
	a.service.Peers["peer-same"] = engine.Peer{
		ID: "peer-same", Name: a.cfg.Name, Host: "192.0.2.50", Port: ownPort,
		Address: "192.0.2.50:47831", Seen: now, Verified: true,
	}
	a.service.Mu.Unlock()
	rows := deviceRows(a)
	if len(rows) != 1 || rows[0].ID != "peer-same" {
		// A different machine that chose the same display name and port used
		// to be filtered out as "self" and then reappeared as an offline saved
		// row, which is exactly the "online but shown disconnected" symptom.
		t.Fatalf("same-named online peer was hidden: %+v", rows)
	}
}

func TestDeviceOverviewHidesStaleUnverifiedStrangers(t *testing.T) {
	a := newTestApp(t)
	now := engine.Now()
	a.service.Mu.Lock()
	a.service.Peers["stranger"] = engine.Peer{ID: "stranger", Name: "x", Host: "192.0.2.60", Port: 47831, Address: "192.0.2.60:47831", Seen: now - 120}
	a.service.Peers["listening"] = engine.Peer{ID: "listening", Name: "y", Host: "192.0.2.61", Port: 47831, Address: "192.0.2.61:47831", Seen: now}
	a.service.Mu.Unlock()
	rows := deviceRows(a)
	if len(rows) != 1 || rows[0].ID != "listening" {
		t.Fatalf("stale stranger rows = %+v", rows)
	}
}

func TestSavedProbeTargetsSkipLiveDevices(t *testing.T) {
	a := newTestApp(t)
	now := engine.Now()
	a.service.Mu.Lock()
	a.cfg.Peers = []string{"192.0.2.10:47831", "192.0.2.11:47831", "192.0.2.12:47831"}
	a.cfg.DeviceIDs = map[string]string{
		"192.0.2.10:47831": "peer-linked",
		"192.0.2.11:47831": "peer-fresh",
		"192.0.2.12:47831": "peer-offline",
	}
	a.cfg.PeerSeen = map[string]float64{
		"192.0.2.10:47831": now - 10,
		"192.0.2.11:47831": now - 20,
		"192.0.2.12:47831": now - 30,
	}
	a.service.Peers["peer-fresh"] = engine.Peer{ID: "peer-fresh", Address: "192.0.2.11:47831", Seen: now, Verified: true}
	code := a.cfg.Code
	a.service.Mu.Unlock()
	a.mu.Lock()
	a.links["peer-linked"] = &peerLink{client: engine.NewClient("192.0.2.10:47831", code), info: engine.Info{ID: "peer-linked"}}
	a.mu.Unlock()

	targets := a.savedProbeTargets()
	if len(targets) != 1 || targets[0].address != "192.0.2.12:47831" {
		t.Fatalf("probe targets = %+v, want only the offline saved device", targets)
	}

	a.mu.Lock()
	link := a.links["peer-linked"]
	delete(a.links, "peer-linked")
	a.mu.Unlock()
	if link != nil {
		link.client.Close()
	}
}

func TestAdoptDiscoveredAddressMovesSavedDevice(t *testing.T) {
	a := newTestApp(t)
	now := engine.Now()
	a.service.Mu.Lock()
	a.cfg.Peers = []string{"192.0.2.10:47831"}
	a.cfg.DeviceIDs["192.0.2.10:47831"] = "peer-a"
	a.cfg.DeviceNames["192.0.2.10:47831"] = "Studio"
	a.service.Peers["peer-a"] = engine.Peer{ID: "peer-a", Name: "Studio", Host: "192.0.2.20", Port: 47831, Address: "192.0.2.20:47831", AddressSeen: now - 60, Seen: now, Verified: true}
	a.service.Mu.Unlock()

	a.adoptDiscoveredAddresses()

	a.service.Mu.Lock()
	peers := append([]string{}, a.cfg.Peers...)
	name := a.cfg.DeviceNames["192.0.2.20:47831"]
	a.service.Mu.Unlock()
	if len(peers) != 1 || peers[0] != "192.0.2.20:47831" {
		t.Fatalf("saved peers = %v, want the discovered address only", peers)
	}
	if name != "Studio" {
		t.Fatalf("device name was not carried over: %q", name)
	}

	// A just-changed address (multi-homed flap) must not be adopted.
	a.service.Mu.Lock()
	a.cfg.DeviceIDs["192.0.2.20:47831"] = "peer-a"
	a.service.Peers["peer-a"] = engine.Peer{ID: "peer-a", Name: "Studio", Host: "192.0.2.30", Port: 47831, Address: "192.0.2.30:47831", AddressSeen: engine.Now() - 1, Seen: engine.Now(), Verified: true}
	a.service.Mu.Unlock()
	a.adoptDiscoveredAddresses()
	a.service.Mu.Lock()
	stable := append([]string{}, a.cfg.Peers...)
	a.service.Mu.Unlock()
	if len(stable) != 1 || stable[0] != "192.0.2.20:47831" {
		t.Fatalf("unstable address was adopted: %v", stable)
	}
}

func TestSavedPeerProbeMarksOfflineDeviceOnline(t *testing.T) {
	a := newTestApp(t)
	cfg := &engine.Config{ID: engine.ID(), Name: "Probe Peer", Code: a.cfg.Code, Parallel: 8, Projects: map[string]engine.Project{}}
	s, err := engine.NewService(t.TempDir(), cfg, nil, 0, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	address := fmt.Sprintf("127.0.0.1:%d", s.Port())
	a.service.Mu.Lock()
	a.cfg.Peers = []string{address}
	a.cfg.DeviceIDs[address] = cfg.ID
	a.cfg.PeerSeen[address] = engine.Now() - 3600
	a.service.Mu.Unlock()

	a.probeSavedOnce(context.Background())

	a.service.Mu.Lock()
	peer, ok := a.service.Peers[cfg.ID]
	a.service.Mu.Unlock()
	if !ok || !peer.Verified || peer.Address != address || engine.Now()-peer.Seen > 5 {
		t.Fatalf("saved device was not refreshed over TCP: %+v (ok=%v)", peer, ok)
	}
}

func TestFreshPeerAddressFollowsDiscovery(t *testing.T) {
	a := newTestApp(t)
	now := engine.Now()
	a.service.Mu.Lock()
	a.cfg.DeviceIDs["192.0.2.10:47831"] = "peer-a"
	a.service.Peers["peer-a"] = engine.Peer{ID: "peer-a", Host: "192.0.2.20", Port: 47831, Address: "192.0.2.20:47831", Seen: now, Verified: true}
	a.service.Mu.Unlock()

	if got := a.freshPeerAddress("192.0.2.10:47831"); got != "192.0.2.20:47831" {
		t.Fatalf("fresh address = %q, want discovered address", got)
	}

	a.service.Mu.Lock()
	peer := a.service.Peers["peer-a"]
	peer.Seen = now - 60
	a.service.Peers["peer-a"] = peer
	a.service.Mu.Unlock()
	if got := a.freshPeerAddress("192.0.2.10:47831"); got != "192.0.2.10:47831" {
		t.Fatalf("stale discovery replaced a saved address: %q", got)
	}
}
