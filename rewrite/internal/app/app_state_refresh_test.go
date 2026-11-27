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

func TestTrackProgressClampsBackwardUpdatesWithinSamePhase(t *testing.T) {
	a := &App{
		data:   t.TempDir(),
		notify: make(chan struct{}, 1),
		fileTransfer: FileTransfer{
			Active:    true,
			Op:        "上传",
			Current:   "big.bin",
			FileDone:  800,
			FileTotal: 1000,
		},
		fileProgressAt: time.Now(),
		fileSpeedAt:    time.Now(),
	}

	first := engine.Progress{TaskID: "job-1", Phase: "transfer", Done: 800, Total: 1000, Speed: 200}
	a.mu.Lock()
	p1 := a.trackProgress(first)
	a.progress = p1
	a.mu.Unlock()
	if p1.Done != 800 || p1.ETA < 0.9 || p1.ETA > 1.1 {
		t.Fatalf("unexpected initial tracked progress: %+v", p1)
	}

	// Out-of-order/stale lower Done value on the same phase/job must clamp at high-water mark.
	stale := engine.Progress{TaskID: "job-1", Phase: "transfer", Done: 600, Total: 1000, Speed: 0}
	a.mu.Lock()
	p2 := a.trackProgress(stale)
	a.progress = p2
	a.mu.Unlock()
	if p2.Done != 800 {
		t.Fatalf("trackProgress regressed Done from 800 to %d", p2.Done)
	}
	if p2.Speed != 200 {
		t.Fatalf("trackProgress lost previous speed on stale update: %v", p2.Speed)
	}

	// Different task ID or apply phase resets normally without clamping across tasks.
	nextPhase := engine.Progress{TaskID: "job-1", Phase: "apply", Done: 1, Total: 5}
	a.mu.Lock()
	p3 := a.trackProgress(nextPhase)
	a.progress = p3
	a.mu.Unlock()
	if p3.Done != 1 || p3.Phase != "apply" {
		t.Fatalf("expected apply phase progress 1/5, got %+v", p3)
	}

	// Direct file transfer bytes must also stay monotonic for the same file.
	a.setFileTransferBytes(500, 1000)
	ft := a.fileTransferView()
	if ft.FileDone != 800 {
		t.Fatalf("setFileTransferBytes regressed FileDone to %d, want 800", ft.FileDone)
	}
}
