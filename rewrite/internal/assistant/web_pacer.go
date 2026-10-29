package assistant

import (
	"errors"
	"fmt"
	"math/rand"
	"sync"
	"time"
)

var errWebQuota = errors.New("网页版发送频率已达上限")

type webQuotaError struct {
	RetryAfter time.Time
	Limit      int
	Window     string
}

func (e *webQuotaError) Error() string {
	return fmt.Sprintf("网页版%s发送次数已达上限（%d 次），请在 %s 后重试", e.Window, e.Limit, e.RetryAfter.Format("15:04"))
}

func (e *webQuotaError) Unwrap() error { return errWebQuota }

type webPacingConfig struct {
	MinDelaySeconds int
	MaxDelaySeconds int
	HourlyLimit     int
	DailyLimit      int
}

func webPacingFromConfig(cfg Config) webPacingConfig {
	return webPacingConfig{
		MinDelaySeconds: cfg.WebMinDelaySeconds,
		MaxDelaySeconds: cfg.WebMaxDelaySeconds,
		HourlyLimit:     cfg.WebHourlyLimit,
		DailyLimit:      cfg.WebDailyLimit,
	}
}

// webPacer makes automated page turns look less like a machine and enforces a
// hard budget. It waits before a send, then places the next allowed send after
// the previous one finishes, so a long reply does not earn a free instant send.
type webPacer struct {
	mu        sync.Mutex
	cfg       webPacingConfig
	nextAt    time.Time
	hourStart time.Time
	dayStart  time.Time
	hourCount int
	dayCount  int
	backoff   time.Duration
	rnd       *rand.Rand
	interrupt chan struct{}
}

func newWebPacer(cfg webPacingConfig) *webPacer {
	p := &webPacer{
		cfg:       cfg,
		rnd:       rand.New(rand.NewSource(time.Now().UnixNano())),
		interrupt: make(chan struct{}, 1),
	}
	p.hourStart = time.Now()
	p.dayStart = time.Now()
	return p
}

func (p *webPacer) Configure(cfg webPacingConfig) {
	if cfg.MinDelaySeconds < 1 {
		cfg.MinDelaySeconds = 3
	}
	if cfg.MaxDelaySeconds < cfg.MinDelaySeconds {
		cfg.MaxDelaySeconds = cfg.MinDelaySeconds
	}
	p.mu.Lock()
	p.cfg = cfg
	p.mu.Unlock()
}

func (p *webPacer) resetWindowsLocked(now time.Time) {
	if now.Sub(p.hourStart) >= time.Hour {
		p.hourStart = now
		p.hourCount = 0
	}
	if now.Sub(p.dayStart) >= 24*time.Hour {
		p.dayStart = now
		p.dayCount = 0
	}
}

// Delay reports how long the caller must wait and rejects over-budget sends.
func (p *webPacer) Delay(priority int) (time.Duration, error) {
	now := time.Now()
	p.mu.Lock()
	defer p.mu.Unlock()
	p.resetWindowsLocked(now)
	if p.cfg.HourlyLimit > 0 && p.hourCount >= p.cfg.HourlyLimit {
		return 0, &webQuotaError{RetryAfter: p.hourStart.Add(time.Hour), Limit: p.cfg.HourlyLimit, Window: "每小时"}
	}
	if p.cfg.DailyLimit > 0 && p.dayCount >= p.cfg.DailyLimit {
		return 0, &webQuotaError{RetryAfter: p.dayStart.Add(24 * time.Hour), Limit: p.cfg.DailyLimit, Window: "每天"}
	}
	wait := time.Until(p.nextAt)
	if wait < 0 {
		wait = 0
	}
	return wait, nil
}

// Consume records the send that just passed the pacing gate.
func (p *webPacer) Consume() {
	now := time.Now()
	p.mu.Lock()
	defer p.mu.Unlock()
	p.resetWindowsLocked(now)
	p.hourCount++
	p.dayCount++
}

// Done places the next allowed send after this reply. The delay is randomized
// so tool loops do not produce a perfectly regular request cadence.
func (p *webPacer) Done(priority int) {
	now := time.Now()
	p.mu.Lock()
	defer p.mu.Unlock()
	p.backoff = 0
	p.nextAt = now.Add(p.randomDelayLocked(priority))
}

// Fail adds exponential backoff and also moves the next send out.
func (p *webPacer) Fail() {
	now := time.Now()
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.backoff == 0 {
		p.backoff = 30 * time.Second
	} else if p.backoff < 15*time.Minute {
		p.backoff *= 2
		if p.backoff > 15*time.Minute {
			p.backoff = 15 * time.Minute
		}
	}
	if next := now.Add(p.backoff); next.After(p.nextAt) {
		p.nextAt = next
	}
}

func (p *webPacer) randomDelayLocked(priority int) time.Duration {
	low := p.cfg.MinDelaySeconds
	high := p.cfg.MaxDelaySeconds
	if low < 1 {
		low = 1
	}
	if high < low {
		high = low
	}
	if priority > 0 && high > low {
		// Tool continuations are the high-frequency case; bias to the upper
		// half of the configured window.
		low += (high - low) / 2
	}
	seconds := low
	if high > low {
		seconds = low + p.rnd.Intn(high-low+1)
	}
	jitter := 1.0 + (p.rnd.Float64()*0.2 + 0.1)
	return time.Duration(float64(seconds) * jitter * float64(time.Second))
}

func (p *webPacer) Interrupt() {
	select {
	case p.interrupt <- struct{}{}:
	default:
	}
}

func (p *webPacer) InterruptCh() <-chan struct{} { return p.interrupt }

func (p *webPacer) Counts() (hour, day int, next time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.hourCount, p.dayCount, p.nextAt
}
