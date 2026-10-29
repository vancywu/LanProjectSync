package engine

import (
	"context"
	"fmt"
	"net"
	"testing"
	"time"
)

func scheduleFixture(t *testing.T) (*TransferPaths, *Client, *Client, *Client) {
	t.Helper()
	control := newClient("127.0.0.1:31415", Key("test"), nil)
	first := newClient("10.0.0.2:31415", Key("test"), net.ParseIP("10.0.0.1"))
	second := newClient("192.168.2.2:31415", Key("test"), net.ParseIP("192.168.2.1"))
	t.Cleanup(func() {
		control.Close()
		first.Close()
		second.Close()
	})
	pool := &TransferPaths{control: control, slots: make(chan struct{}, 4)}
	return pool, control, first, second
}

func addPath(pool *TransferPaths, client *Client, rate float64) *transferPath {
	path := &transferPath{client: client, active: true, eligible: true, bytesPerSecond: rate}
	pool.paths = append(pool.paths, path)
	return path
}

func TestDeadbandKeepsIncumbentWithinTenPercent(t *testing.T) {
	pool, control, first, second := scheduleFixture(t)
	incumbent := addPath(pool, first, 100*1024*1024)
	challenger := addPath(pool, second, 104*1024*1024)
	incumbent.inFlight = 1
	pool.control = control
	pool.lastPath = incumbent

	client, release, err := pool.AcquireBytes(context.Background(), 8*1024*1024)
	if err != nil {
		t.Fatal(err)
	}
	defer release(nil)
	if client != first {
		t.Fatalf("near-equal challenger displaced the incumbent: %v", pool.decisions)
	}
	if pool.decisions["deadband"] != 1 {
		t.Fatalf("deadband decision was not recorded: %v", pool.decisions)
	}
	_ = challenger
}

func TestDeadbandYieldsToAClearlyFasterRoute(t *testing.T) {
	pool, control, first, second := scheduleFixture(t)
	incumbent := addPath(pool, first, 100*1024*1024)
	addPath(pool, second, 400*1024*1024)
	incumbent.inFlight = 1
	pool.control = control
	pool.lastPath = incumbent

	client, release, err := pool.AcquireBytes(context.Background(), 8*1024*1024)
	if err != nil {
		t.Fatal(err)
	}
	defer release(nil)
	if client != second {
		t.Fatal("a four times faster route was blocked by the deadband")
	}
}

func TestStaleRateLosesToAFreshMeasurement(t *testing.T) {
	pool, control, first, second := scheduleFixture(t)
	now := time.Now()
	pool.now = func() time.Time { return now }
	stale := addPath(pool, first, 100*1024*1024)
	stale.lastSampleAt = now.Add(-90 * time.Second)
	fresh := addPath(pool, second, 60*1024*1024)
	fresh.lastSampleAt = now
	pool.control = control

	client, release, err := pool.AcquireBytes(context.Background(), 8*1024*1024)
	if err != nil {
		t.Fatal(err)
	}
	defer release(nil)
	if client != second {
		t.Fatal("stale throughput kept winning after the measurement aged out")
	}
}

func TestExplorationLeaseIsBoundedToOne(t *testing.T) {
	pool, control, first, second := scheduleFixture(t)
	unknown := addPath(pool, first, 0)
	unknown.capacity = 0
	measured := addPath(pool, second, 100*1024*1024)
	measured.lastSampleAt = time.Now()
	pool.control = control

	if _, release, err := pool.AcquireBytes(context.Background(), 8*1024*1024); err != nil {
		t.Fatal(err)
	} else if pool.decisions["explore"] != 1 || unknown.exploreInFlight != 1 {
		t.Fatalf("first exploration was not leased: decisions=%v path=%+v", pool.decisions, unknown)
	} else {
		release(nil)
	}
	if unknown.exploreInFlight != 0 {
		t.Fatal("exploration lease was not released")
	}

	// Hold a lease, then verify a second acquisition cannot start another.
	unknown.exploreInFlight = 1
	if _, release, err := pool.AcquireBytes(context.Background(), 8*1024*1024); err != nil {
		t.Fatal(err)
	} else {
		release(nil)
	}
	if unknown.exploreInFlight != 1 || pool.decisions["explore"] != 1 {
		t.Fatalf("second exploration bypassed the lease: decisions=%v lease=%d", pool.decisions, unknown.exploreInFlight)
	}
}

func TestLinkFailureCoolsDownAndPeerFailureDoesNot(t *testing.T) {
	pool, control, first, second := scheduleFixture(t)
	pool.next = 1
	good := addPath(pool, control, 100*1024*1024)
	bad := addPath(pool, first, 100*1024*1024)
	_ = second
	now := time.Now()
	pool.now = func() time.Time { return now }

	client, release, err := pool.AcquireBytes(context.Background(), 1024)
	if err != nil || client != first {
		t.Fatalf("rotation did not start on the second path: %v", err)
	}
	release(&net.OpError{Op: "read", Net: "tcp", Err: fmt.Errorf("simulated broken link")})
	if bad.active || bad.cooldownUntil.IsZero() {
		t.Fatalf("link failure did not cool the path down: %+v", bad)
	}
	if pool.recentFailures == nil {
		t.Fatal("link failure was not recorded as evidence")
	}

	// A peer-side state error must not disable a healthy route.
	client, release, err = pool.AcquireBytes(context.Background(), 1024)
	if err != nil || client != control {
		t.Fatalf("cooldown did not fall back to the healthy path: %v", err)
	}
	release(fmt.Errorf("文件正在传输"))
	if !good.active || good.failures != 0 {
		t.Fatalf("peer error was charged to the route: %+v", good)
	}
}

func TestComparativeEvidenceEscalatesCooldown(t *testing.T) {
	pool, control, first, _ := scheduleFixture(t)
	good := addPath(pool, control, 100*1024*1024)
	bad := addPath(pool, first, 100*1024*1024)
	now := time.Now()
	pool.now = func() time.Time { return now }

	bad.failures = 1
	pool.rememberFailureLocked(bad, now.Add(-time.Second))
	pool.rememberFailureLocked(bad, now.Add(-2*time.Second))
	pool.redeemFailureEvidenceLocked(good, now)
	if bad.failures != 2 {
		t.Fatalf("comparative evidence did not escalate the failure count: %+v", bad)
	}
	if bad.suspects != 0 {
		t.Fatalf("suspects were not reset after escalation: %+v", bad)
	}
}

func TestScoreUsesGroupShareForUnmeasuredPaths(t *testing.T) {
	pool, control, first, second := scheduleFixture(t)
	pool.control = control
	now := time.Now()
	pool.now = func() time.Time { return now }
	wifiA := addPath(pool, first, 0)
	wifiA.capacity = 100 * 1024 * 1024
	wifiA.remote = NetworkPath{InterfaceIndex: 7}
	wifiB := addPath(pool, control, 0)
	wifiB.capacity = 100 * 1024 * 1024
	wifiB.remote = NetworkPath{InterfaceIndex: 7}
	_ = second

	prior, measured := pool.priorRateLocked()
	shares := pool.groupSharesLocked()
	score, unmeasured, _ := pool.scoreLocked(wifiB, 8*1024*1024, prior, measured, shares, 1, now)
	if !unmeasured {
		t.Fatal("path without samples was treated as measured")
	}
	want := float64(8*1024*1024) / (100 * 1024 * 1024 / 2)
	if score != want {
		t.Fatalf("group share not applied: got %v want %v", score, want)
	}
}
