package engine

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestRunFallbackActionsUsesBoundedConcurrency(t *testing.T) {
	actions := make([]Action, 8)
	for i := range actions {
		actions[i] = Action{Path: "file", Op: "copy"}
	}
	gate := make(chan struct{})
	var open sync.Once
	var active atomic.Int32
	var maxActive atomic.Int32
	transfer := func(Action) error {
		current := active.Add(1)
		for {
			old := maxActive.Load()
			if current <= old || maxActive.CompareAndSwap(old, current) {
				break
			}
		}
		if current >= 2 {
			open.Do(func() { close(gate) })
		}
		select {
		case <-gate:
		case <-time.After(250 * time.Millisecond):
		}
		active.Add(-1)
		return nil
	}
	slots := make(chan struct{}, 4)
	errs := runFallbackActions(context.Background(), actions, 4, slots, transfer)
	for index, err := range errs {
		if err != nil {
			t.Fatalf("fallback action %d failed: %v", index, err)
		}
	}
	if maxActive.Load() < 2 {
		t.Fatalf("fallback actions ran serially: max active = %d", maxActive.Load())
	}
	if maxActive.Load() > 4 {
		t.Fatalf("fallback concurrency exceeded local bound: max active = %d", maxActive.Load())
	}
}
