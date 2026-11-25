//go:build windows

package terminal

import (
	"sync"
	"testing"
)

func TestWindowsConsoleResizeRejectsClosedState(t *testing.T) {
	c := &windowsConsole{closed: true}
	if err := c.Resize(80, 24); err == nil {
		t.Fatal("expected Resize on closed windowsConsole to fail")
	}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = c.Resize(100, 30)
		}()
	}
	wg.Wait()
}
