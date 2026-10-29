package engine

import (
	"testing"
	"time"
)

func TestSchedulingIsAbsentForSinglePath(t *testing.T) {
	pool := &TransferPaths{paths: []*transferPath{{active: true, bytesPerSecond: 10 << 20}}}
	if status := pool.Scheduling(); status != nil {
		t.Fatalf("single path produced telemetry: %+v", status)
	}
	var nilPool *TransferPaths
	if status := nilPool.Scheduling(); status != nil {
		t.Fatal("nil pool produced telemetry")
	}
}

func TestSchedulingReportsSharesAndStates(t *testing.T) {
	now := time.Now()
	pool := &TransferPaths{now: func() time.Time { return now }}
	fast := &transferPath{active: true, bytesPerSecond: 90 << 20, samples: 4, lastSampleAt: now.Add(-2 * time.Second), local: NetworkPath{Address: "10.0.0.1", InterfaceName: "Ethernet"}, remote: NetworkPath{Address: "10.0.0.2"}}
	slow := &transferPath{active: true, bytesPerSecond: 10 << 20, samples: 2, lastSampleAt: now.Add(-5 * time.Second), local: NetworkPath{Address: "192.168.2.1", InterfaceName: "Wi-Fi"}, remote: NetworkPath{Address: "192.168.2.2"}}
	pool.paths = []*transferPath{fast, slow}
	pool.decisions = map[string]int64{"ecf": 12, "deadband": 3}

	status := pool.Scheduling()
	if status == nil || status.Total != 2 || status.Active != 2 {
		t.Fatalf("counts are wrong: %+v", status)
	}
	if status.State != schedulingStateAggregating {
		t.Fatalf("unexpected state: %s", status.State)
	}
	if len(status.Paths) != 2 {
		t.Fatalf("path rows missing: %+v", status.Paths)
	}
	if first := status.Paths[0]; first.Share < .899 || first.Share > .901 || first.Interface != "Ethernet" {
		t.Fatalf("share or label is wrong: %+v", first)
	}
	if status.Paths[0].AgeMS < 1900 || status.Paths[0].AgeMS > 2100 {
		t.Fatalf("sample age is wrong: %d", status.Paths[0].AgeMS)
	}
	if status.Decisions["deadband"] != 3 {
		t.Fatalf("decisions were not copied: %+v", status.Decisions)
	}
}

func TestSchedulingMarksCoolingExploringAndWarmRoutes(t *testing.T) {
	now := time.Now()
	pool := &TransferPaths{now: func() time.Time { return now }}
	cooling := &transferPath{active: false, failures: 2}
	exploring := &transferPath{active: true, exploreInFlight: 1}
	warm := &transferPath{active: true, warm: true, bytesPerSecond: 20 << 20}
	pool.paths = []*transferPath{cooling, exploring, warm}

	status := pool.Scheduling()
	byStatus := map[string]bool{}
	for _, row := range status.Paths {
		byStatus[row.Status] = true
	}
	if !byStatus["cooling"] || !byStatus["exploring"] || !byStatus["warm"] {
		t.Fatalf("route states were not distinguished: %+v", status.Paths)
	}
	if status.State != schedulingStateCooling {
		t.Fatalf("cooling route did not dominate the state: %s", status.State)
	}
}

func TestSchedulingPercentRounds(t *testing.T) {
	for _, tc := range []struct {
		share float64
		want  int
	}{{0, 0}, {.5, 50}, {.666, 67}, {1, 100}} {
		row := SchedulingPath{Share: tc.share}
		if got := row.Percent(); got != tc.want {
			t.Fatalf("Percent(%v)=%d want %d", tc.share, got, tc.want)
		}
	}
}
