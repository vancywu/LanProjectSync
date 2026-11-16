package app

import (
	"testing"
	"time"

	"lanprojectsync/internal/engine"
)

func TestRetryViewRefreshDoesNotHoldAppLockDuringLoad(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	a := &App{data: t.TempDir(), notify: make(chan struct{}, 1)}
	a.refreshRetryViewsAsyncWith(func(string) []engine.RetryView {
		close(started)
		<-release
		return []engine.RetryView{{ID: "retry-1"}}
	})

	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("retry view loader did not start")
	}
	if !a.mu.TryLock() {
		close(release)
		t.Fatal("retry view load is holding the app state lock")
	}
	a.mu.Unlock()
	close(release)

	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		a.mu.Lock()
		loaded := a.retriesAt.After(time.Time{}) && len(a.retries) == 1 && a.retries[0].ID == "retry-1"
		a.mu.Unlock()
		if loaded {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("retry views were not published after loading")
}
