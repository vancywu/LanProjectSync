package engine

import (
	"context"
	"fmt"
	"sync"
)

// TransferControl is a local gate for a transfer. Pausing cancels only active
// HTTP attempts; the transfer context stays alive so the owner can resume it.
type TransferControl struct {
	mu          sync.Mutex
	pausedBy    string
	localIntent bool
	changed     chan struct{}
	next        uint64
	attempts    map[uint64]context.CancelFunc
}

func NewTransferControl() *TransferControl {
	return &TransferControl{changed: make(chan struct{}), attempts: make(map[uint64]context.CancelFunc)}
}

func (c *TransferControl) PausedBy() string {
	if c == nil {
		return ""
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.pausedBy
}

func (c *TransferControl) signalLocked() {
	close(c.changed)
	c.changed = make(chan struct{})
}

func (c *TransferControl) Pause(owner string) error {
	if owner == "" {
		return fmt.Errorf("暂停方无效")
	}
	if c == nil {
		return fmt.Errorf("传输控制不可用")
	}
	c.mu.Lock()
	if c.pausedBy != "" && c.pausedBy != owner {
		c.mu.Unlock()
		return fmt.Errorf("对方已暂停，只能由暂停方继续")
	}
	if c.pausedBy == owner {
		c.localIntent = true
		c.mu.Unlock()
		return nil
	}
	c.pausedBy = owner
	c.localIntent = true
	cancels := make([]context.CancelFunc, 0, len(c.attempts))
	for _, cancel := range c.attempts {
		cancels = append(cancels, cancel)
	}
	c.signalLocked()
	c.mu.Unlock()
	for _, cancel := range cancels {
		cancel()
	}
	return nil
}

func (c *TransferControl) Resume(owner string) error {
	if c == nil {
		return fmt.Errorf("传输控制不可用")
	}
	c.mu.Lock()
	if c.pausedBy != "" && c.pausedBy != owner {
		c.mu.Unlock()
		return fmt.Errorf("只有暂停的一方可以继续")
	}
	if c.pausedBy == "" {
		c.localIntent = false
		c.mu.Unlock()
		return nil
	}
	c.pausedBy = ""
	c.localIntent = false
	c.signalLocked()
	c.mu.Unlock()
	return nil
}

// Observe applies the authoritative pause state reported by the remote peer.
func (c *TransferControl) Observe(owner string) {
	if c == nil {
		return
	}
	c.mu.Lock()
	if owner == "" && c.localIntent {
		c.mu.Unlock()
		return
	}
	if owner == c.pausedBy {
		c.mu.Unlock()
		return
	}
	if owner != "" {
		c.localIntent = false
	}
	c.pausedBy = owner
	cancels := make([]context.CancelFunc, 0, len(c.attempts))
	if owner != "" {
		for _, cancel := range c.attempts {
			cancels = append(cancels, cancel)
		}
	}
	c.signalLocked()
	c.mu.Unlock()
	for _, cancel := range cancels {
		cancel()
	}
}

func (c *TransferControl) Wait(ctx context.Context) error {
	if c == nil {
		return nil
	}
	for {
		c.mu.Lock()
		owner, changed := c.pausedBy, c.changed
		c.mu.Unlock()
		if owner == "" {
			return nil
		}
		select {
		case <-ctx.Done():
			return ContextError(ctx)
		case <-changed:
		}
	}
}

func (c *TransferControl) attemptContext(ctx context.Context) (context.Context, func()) {
	attempt, cancel := context.WithCancel(ctx)
	if c == nil {
		return attempt, cancel
	}
	c.mu.Lock()
	c.next++
	id := c.next
	c.attempts[id] = cancel
	paused := c.pausedBy != ""
	c.mu.Unlock()
	if paused {
		cancel()
	}
	return attempt, func() {
		cancel()
		c.mu.Lock()
		delete(c.attempts, id)
		c.mu.Unlock()
	}
}
