package engine

import (
	"context"
	"net"
	"testing"
)

func withSchedulerMode(t *testing.T, mode string) {
	t.Helper()
	previous := SetSchedulerMode(mode)
	t.Cleanup(func() { SetSchedulerMode(previous) })
}

func TestSchedulerKillSwitchUsesLegacyScoring(t *testing.T) {
	withSchedulerMode(t, "ecf2")
	control := newClient("127.0.0.1:31415", Key("test"), nil)
	wired := newClient("10.0.0.2:31415", Key("test"), net.ParseIP("10.0.0.1"))
	wifi := newClient("192.168.2.2:31415", Key("test"), net.ParseIP("192.168.2.1"))
	defer control.Close()
	defer wired.Close()
	defer wifi.Close()
	pool := &TransferPaths{control: control, slots: make(chan struct{}, 2)}
	pool.paths = []*transferPath{
		{client: wired, active: true, bytesPerSecond: 100 << 20, local: NetworkPath{InterfaceName: "Ethernet"}},
		{client: wifi, active: true, local: NetworkPath{InterfaceName: "Wi-Fi", Wireless: true}},
	}

	// v2 gives one lease; a second concurrent acquisition cannot explore again.
	if _, release, err := pool.AcquireBytes(context.Background(), 8<<20); err != nil {
		t.Fatal(err)
	} else {
		release(nil)
	}
	pool.mu.Lock()
	leases := pool.paths[1].exploreInFlight
	pool.mu.Unlock()
	if leases != 0 {
		t.Fatalf("lease was not released: %d", leases)
	}

	SetSchedulerMode("ecf1")
	pool.mu.Lock()
	pool.decisions = nil
	pool.mu.Unlock()
	client, release, err := pool.AcquireBytes(context.Background(), 8<<20)
	if err != nil {
		t.Fatal(err)
	}
	defer release(nil)
	if client != wifi {
		t.Fatalf("legacy mode dropped the wireless exploration preference: %v", pool.decisions)
	}
	pool.mu.Lock()
	legacy := pool.decisions["ecf1"]
	pool.mu.Unlock()
	if legacy != 1 {
		t.Fatalf("legacy decisions were not recorded: %v", pool.decisions)
	}
}

func TestLegacyModeKeepsImmediateFailoverWithoutCooldown(t *testing.T) {
	withSchedulerMode(t, "ecf1")
	control := newClient("127.0.0.1:31415", Key("test"), nil)
	broken := newClient("10.0.0.2:31415", Key("test"), net.ParseIP("10.0.0.1"))
	defer control.Close()
	defer broken.Close()
	pool := &TransferPaths{control: control, slots: make(chan struct{}, 2), next: 1}
	pool.paths = []*transferPath{
		{client: control, active: true, bytesPerSecond: 100 << 20},
		{client: broken, active: true, bytesPerSecond: 100 << 20},
	}
	client, release, err := pool.AcquireBytes(context.Background(), 1024)
	if err != nil || client != broken {
		t.Fatalf("rotation did not start on the broken path: %v", err)
	}
	release(&net.OpError{Op: "read", Net: "tcp", Err: context.DeadlineExceeded})
	pool.mu.Lock()
	active, cooldown := pool.paths[1].active, pool.paths[1].cooldownUntil
	pool.mu.Unlock()
	if active {
		t.Fatal("legacy mode kept a broken path active")
	}
	if !cooldown.IsZero() {
		t.Fatal("legacy mode introduced a cooldown window")
	}
}
