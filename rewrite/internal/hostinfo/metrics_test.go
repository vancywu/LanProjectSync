package hostinfo

import "testing"

func TestRatePerSecondGuardsCounterResetsAndZeroElapsed(t *testing.T) {
	if got := ratePerSecond(500, 100, 2); got != 200 {
		t.Fatalf("expected 200 B/s, got %v", got)
	}
	// Counter reset (after < before) must return 0 rather than underflowing uint64.
	if got := ratePerSecond(10, 1000, 2); got != 0 {
		t.Fatalf("expected 0 on counter reset, got %v", got)
	}
	if got := ratePerSecond(500, 100, 0); got != 0 {
		t.Fatalf("expected 0 on zero elapsed, got %v", got)
	}
	if got := ratePerSecond(500, 100, -1); got != 0 {
		t.Fatalf("expected 0 on negative elapsed, got %v", got)
	}
}
