package engine

import (
	"reflect"
	"testing"
)

func TestSavePeerCollapsesChangedAddress(t *testing.T) {
	cfg := Config{
		Peers:       []string{"192.0.2.10:47831", "192.0.2.30:47831"},
		DeviceIDs:   map[string]string{"192.0.2.10:47831": "id-a", "192.0.2.30:47831": "id-b"},
		DeviceNames: map[string]string{"192.0.2.10:47831": "Old"},
		PeerPins:    map[string]string{"192.0.2.10:47831": "pin-a", "id:id-a": "pin-a"},
		PeerSeen:    map[string]float64{"192.0.2.10:47831": 10, "192.0.2.30:47831": 5},
		Favorites:   []string{"192.0.2.10:47831"},
		AutoSync:    map[string]AutoSync{"p": {PeerID: "id-a", PeerAddress: "192.0.2.10:47831"}},
	}
	if !cfg.SavePeer("192.0.2.20:47831", "id-a", "New", 100) {
		t.Fatal("SavePeer reported no change")
	}
	if want := []string{"192.0.2.30:47831", "192.0.2.20:47831"}; !reflect.DeepEqual(cfg.Peers, want) {
		t.Fatalf("peers = %v, want %v", cfg.Peers, want)
	}
	if _, ok := cfg.DeviceIDs["192.0.2.10:47831"]; ok {
		t.Fatal("obsolete address kept its device id")
	}
	if cfg.DeviceIDs["192.0.2.20:47831"] != "id-a" {
		t.Fatalf("new address device id = %q", cfg.DeviceIDs["192.0.2.20:47831"])
	}
	if cfg.DeviceNames["192.0.2.20:47831"] != "New" {
		t.Fatalf("new address name = %q", cfg.DeviceNames["192.0.2.20:47831"])
	}
	if cfg.PeerPins["192.0.2.20:47831"] != "pin-a" || cfg.PeerPins["id:id-a"] != "pin-a" {
		t.Fatalf("certificate pin was not migrated: %v", cfg.PeerPins)
	}
	if want := []string{"id:id-a"}; !reflect.DeepEqual(cfg.Favorites, want) {
		t.Fatalf("favorites = %v, want %v", cfg.Favorites, want)
	}
	if cfg.AutoSync["p"].PeerAddress != "192.0.2.20:47831" {
		t.Fatalf("auto-sync kept the obsolete address: %q", cfg.AutoSync["p"].PeerAddress)
	}
	if cfg.PeerSeen["192.0.2.20:47831"] != 100 {
		t.Fatalf("new address contact time = %v", cfg.PeerSeen["192.0.2.20:47831"])
	}
}

func TestNormalizeSavedPeersRemovesGhostRows(t *testing.T) {
	cfg := Config{
		Peers: []string{
			"192.0.2.10:47831",
			"192.0.2.11:47831",
			"192.0.2.12:47831",
			"192.0.2.10:47831",
			"",
			"192.0.2.40:47831",
		},
		DeviceIDs:   map[string]string{"192.0.2.10:47831": "id-a", "192.0.2.11:47831": "id-a"},
		DeviceNames: map[string]string{"192.0.2.10:47831": "A", "192.0.2.11:47831": "A"},
		PeerPins:    map[string]string{"192.0.2.10:47831": "pin-a"},
		PeerSeen:    map[string]float64{"192.0.2.10:47831": 100, "192.0.2.11:47831": 200},
		Favorites:   []string{"192.0.2.10:47831", "id:id-a", ""},
	}
	if !NormalizeSavedPeers(&cfg) {
		t.Fatal("NormalizeSavedPeers reported no change")
	}
	if want := []string{"192.0.2.11:47831"}; !reflect.DeepEqual(cfg.Peers, want) {
		t.Fatalf("peers = %v, want %v", cfg.Peers, want)
	}
	if cfg.DeviceNames["192.0.2.11:47831"] != "A" || cfg.PeerPins["192.0.2.11:47831"] != "pin-a" {
		t.Fatalf("metadata did not follow the newest address: %+v %+v", cfg.DeviceNames, cfg.PeerPins)
	}
	if cfg.PeerSeen["192.0.2.11:47831"] != 200 {
		t.Fatalf("newest contact time = %v", cfg.PeerSeen["192.0.2.11:47831"])
	}
	if want := []string{"id:id-a"}; !reflect.DeepEqual(cfg.Favorites, want) {
		t.Fatalf("favorites = %v, want %v", cfg.Favorites, want)
	}
	if _, ok := cfg.DeviceIDs["192.0.2.10:47831"]; ok {
		t.Fatal("dropped address kept its device id")
	}
}

func TestForgetPeerRemovesEveryAddressOfTheDevice(t *testing.T) {
	cfg := Config{
		Peers:       []string{"192.0.2.10:47831", "192.0.2.20:47831", "192.0.2.30:47831"},
		DeviceIDs:   map[string]string{"192.0.2.10:47831": "id-a", "192.0.2.20:47831": "id-a", "192.0.2.30:47831": "id-b"},
		DeviceNames: map[string]string{"192.0.2.10:47831": "A"},
		PeerPins:    map[string]string{"192.0.2.10:47831": "pin-a", "id:id-a": "pin-a", "192.0.2.30:47831": "pin-b"},
		PeerSeen:    map[string]float64{"192.0.2.10:47831": 1, "192.0.2.20:47831": 2},
		Favorites:   []string{"192.0.2.20:47831", "id:id-a", "192.0.2.30:47831"},
	}
	if !cfg.ForgetPeer("192.0.2.10:47831", "") {
		t.Fatal("ForgetPeer reported no change")
	}
	if want := []string{"192.0.2.30:47831"}; !reflect.DeepEqual(cfg.Peers, want) {
		t.Fatalf("peers = %v, want %v", cfg.Peers, want)
	}
	if _, ok := cfg.DeviceIDs["192.0.2.20:47831"]; ok {
		t.Fatal("second address of the forgotten device survived")
	}
	if _, ok := cfg.PeerPins["id:id-a"]; ok {
		t.Fatal("device pin survived")
	}
	if want := []string{"192.0.2.30:47831"}; !reflect.DeepEqual(cfg.Favorites, want) {
		t.Fatalf("favorites = %v, want %v", cfg.Favorites, want)
	}
}

func TestNormalizeSavedPeersKeepsPinnedLegacyAddress(t *testing.T) {
	cfg := Config{
		Peers:    []string{"192.0.2.50:47831"},
		PeerPins: map[string]string{"192.0.2.50:47831": "pin"},
	}
	NormalizeSavedPeers(&cfg)
	if want := []string{"192.0.2.50:47831"}; !reflect.DeepEqual(cfg.Peers, want) {
		t.Fatalf("pinned address was dropped: %v", cfg.Peers)
	}
}

func TestDiscoveryTimestampToleranceMatchesAPI(t *testing.T) {
	now := 1_700_000_000.0
	for _, tc := range []struct {
		stamp float64
		fresh bool
	}{
		{now, true},
		{now + 60, true},
		{now - 119, true},
		{now + 121, false},
		{now - 121, false},
	} {
		if got := discoveryStampFresh(tc.stamp, now); got != tc.fresh {
			t.Fatalf("stamp %v fresh = %v, want %v", tc.stamp-now, got, tc.fresh)
		}
	}
}

func TestDiscoveredPeersExpire(t *testing.T) {
	now := 1000.0
	cases := []struct {
		name    string
		peer    Peer
		expired bool
	}{
		{"unverified recent", Peer{Seen: now - 30}, false},
		{"unverified stale", Peer{Seen: now - 61}, true},
		{"verified recent", Peer{Seen: now - 120, Verified: true}, false},
		{"verified stale", Peer{Seen: now - 301, Verified: true}, true},
		{"connected stale", Peer{Seen: now - 3600, Verified: true, Connected: true}, false},
		{"never seen", Peer{}, false},
	}
	for _, tc := range cases {
		if got := peerExpired(tc.peer, now); got != tc.expired {
			t.Fatalf("%s: expired = %v, want %v", tc.name, got, tc.expired)
		}
	}
}

func TestIsLocalHostRecognizesSelf(t *testing.T) {
	// Loopback must always be recognized without depending on interface state.
	if !IsLocalHost("127.0.0.1") {
		t.Fatal("loopback was not recognized as local")
	}
	if IsLocalHost("192.0.2.250") {
		t.Fatal("documentation address was treated as local")
	}
}
