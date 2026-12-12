package taijiweb

import (
	"context"
	"fmt"
	"math/rand/v2"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	minCompletionGap = 1200 * time.Millisecond
	completionJitter = 800 * time.Millisecond
)

type completionPacing struct {
	mu          sync.Mutex
	active      bool
	next        time.Time
	cooldown    time.Time
	status      int
	consecutive int
}

type relayWait struct {
	status int
	until  time.Time
}

func (e *relayWait) seconds() int64 {
	wait := time.Until(e.until)
	seconds := int64(wait / time.Second)
	if wait%time.Second > 0 {
		seconds++
	}
	return max(1, seconds)
}

func (e *relayWait) Error() string {
	if e.status == 0 {
		return "已有网页模型请求正在执行，请等待该请求结束"
	}
	return fmt.Sprintf("太极AI 暂缓接收请求（HTTP %d），请至少等待 %d 秒后继续", e.status, e.seconds())
}

func (p *completionPacing) begin(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	p.mu.Lock()
	if err := p.cooldownLocked(); err != nil {
		p.mu.Unlock()
		return err
	}
	if p.active {
		p.mu.Unlock()
		return &relayWait{until: time.Now().Add(minCompletionGap)}
	}
	p.active = true
	next := p.next
	p.mu.Unlock()
	if wait := time.Until(next); wait > 0 {
		timer := time.NewTimer(wait)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-ctx.Done():
			p.mu.Lock()
			p.active = false
			p.mu.Unlock()
			return ctx.Err()
		}
	}
	return nil
}

func (p *completionPacing) finish(success bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.active = false
	p.next = time.Now().Add(minCompletionGap + time.Duration(rand.Int64N(int64(completionJitter))))
	if success {
		p.consecutive = 0
	}
}

func (p *completionPacing) checkCooldown() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.cooldownLocked()
}

func (p *completionPacing) cooldownLocked() error {
	if time.Now().Before(p.cooldown) {
		return &relayWait{status: p.status, until: p.cooldown}
	}
	return nil
}

func (p *completionPacing) pause(status int, header string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := time.Now()
	delay, ok := retryAfter(header, now)
	if !ok {
		delay = (5*time.Second)<<p.consecutive + time.Duration(rand.Int64N(int64(time.Second)))
	}
	p.consecutive = min(p.consecutive+1, 3)
	until := now.Add(max(delay, minCompletionGap))
	if until.After(p.cooldown) {
		p.cooldown = until
		p.status = status
	}
	return &relayWait{status: p.status, until: p.cooldown}
}

func retryAfter(value string, now time.Time) (time.Duration, bool) {
	value = strings.TrimSpace(value)
	if seconds, err := strconv.ParseUint(value, 10, 32); err == nil {
		return time.Duration(seconds) * time.Second, true
	}
	if until, err := http.ParseTime(value); err == nil {
		return max(0, until.Sub(now)), true
	}
	return 0, false
}
