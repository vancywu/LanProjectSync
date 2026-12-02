//go:build darwin

package engine

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDarwinWatchDirectoryWaitReportsTopAndNestedChanges(t *testing.T) {
	dir := t.TempDir()
	nestedDir := filepath.Join(dir, "a", "b", "c")
	if err := os.MkdirAll(nestedDir, 0700); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	events := make(chan struct{}, 8)
	done := make(chan error, 1)
	go func() {
		done <- WatchDirectoryWait(ctx, dir, func() {
			select {
			case events <- struct{}{}:
			default:
			}
		})
	}()

	time.Sleep(250 * time.Millisecond)
	if err := os.WriteFile(filepath.Join(dir, "top.txt"), []byte("one"), 0600); err != nil {
		t.Fatal(err)
	}
	select {
	case <-events:
	case err := <-done:
		t.Fatalf("watcher stopped before top-level event: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("top-level FSEvents notification was not delivered")
	}

	// Drain any coalesced follow-up before checking nested change.
	for len(events) > 0 {
		<-events
	}
	if err := os.WriteFile(filepath.Join(nestedDir, "deep.txt"), []byte("two"), 0600); err != nil {
		t.Fatal(err)
	}
	select {
	case <-events:
	case err := <-done:
		t.Fatalf("watcher stopped before nested event: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("nested FSEvents notification was not delivered")
	}

	cancel()
	select {
	case err := <-done:
		if err != nil && err != ErrCancelled {
			t.Fatalf("unexpected error on cancellation: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("watcher did not stop after cancellation")
	}
}

func TestDarwinWatchDirectoryWaitStopsWhenRootRemoved(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "watched")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- WatchDirectoryWait(ctx, root, func() {})
	}()

	time.Sleep(250 * time.Millisecond)
	if err := os.RemoveAll(root); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("expected error when watched root was removed")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("watcher did not report root removal")
	}
}
