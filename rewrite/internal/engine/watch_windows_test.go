package engine

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestWatchDirectoryWaitReportsChange(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	events := make(chan struct{}, 1)
	done := make(chan error, 1)
	go func() {
		done <- WatchDirectoryWait(ctx, dir, func() {
			select {
			case events <- struct{}{}:
			default:
			}
		})
	}()
	time.Sleep(150 * time.Millisecond)
	if err := os.WriteFile(filepath.Join(dir, "watch.txt"), []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	select {
	case <-events:
	case err := <-done:
		t.Fatalf("watcher stopped before event: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("directory change notification was not delivered")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("watcher did not stop after cancellation")
	}
}
