package engine

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"sync"
	"sync/atomic"
	"time"
)

const (
	maxChunkBuffers = 16
	bufferPoolIdle  = 2 * time.Minute
)

// sizedBufferPool bounds both active and retained packet memory. sync.Pool
// may retain a separate buffer on every P, so a burst across several devices
// can otherwise leave a large number of 8 MiB chunks resident after transfer.
// The idle timer drops cached buffers after a quiet period; active transfers
// hold at most capacity buffers globally.
type sizedBufferPool struct {
	size      int
	slots     chan struct{}
	idle      chan *[]byte
	mu        sync.Mutex
	trimTimer *time.Timer
}

func newSizedBufferPool(size, capacity int) *sizedBufferPool {
	return &sizedBufferPool{
		size:  size,
		slots: make(chan struct{}, capacity),
		idle:  make(chan *[]byte, capacity),
	}
}

func (p *sizedBufferPool) acquire(ctx context.Context) (*[]byte, func(), error) {
	select {
	case p.slots <- struct{}{}:
	case <-ctx.Done():
		return nil, nil, ContextError(ctx)
	}
	buffer, release := p.take()
	return buffer, release, nil
}

// tryAcquire is the non-blocking variant used when a caller can fall back to a
// streaming path instead of waiting for a bounded buffer. It never blocks and
// never returns a partial reservation.
func (p *sizedBufferPool) tryAcquire() (*[]byte, func(), bool) {
	select {
	case p.slots <- struct{}{}:
	default:
		return nil, nil, false
	}
	buffer, release := p.take()
	return buffer, release, true
}

func (p *sizedBufferPool) take() (*[]byte, func()) {
	var buffer *[]byte
	select {
	case buffer = <-p.idle:
	default:
		data := make([]byte, p.size)
		buffer = &data
	}
	var once sync.Once
	release := func() {
		once.Do(func() {
			select {
			case p.idle <- buffer:
			default:
			}
			p.mu.Lock()
			if p.trimTimer == nil {
				p.trimTimer = time.AfterFunc(bufferPoolIdle, p.trim)
			} else {
				p.trimTimer.Reset(bufferPoolIdle)
			}
			p.mu.Unlock()
			<-p.slots
		})
	}
	return buffer, release
}

func (p *sizedBufferPool) trim() {
	for {
		select {
		case <-p.idle:
		default:
			return
		}
	}
}

var chunkBuffers = newSizedBufferPool(parallelChunkBytes, maxChunkBuffers)
var batchBuffersV1 = newSizedBufferPool(int(batchProfileV1.PacketBytes), batchProfileV1.BufferSlots)
var batchBuffersV2 = newSizedBufferPool(int(batchProfileV2.PacketBytes), batchProfileV2.BufferSlots)
var batchBuffersV3 = newSizedBufferPool(int(batchProfileV3.PacketBytes), batchProfileV3.BufferSlots)
var batchResponseBuffers = newSizedBufferPool(int(batchProfileV3.PacketBytes), maxBufferedBatchResponses)
var transferWriters = sync.Pool{New: func() any { return bufio.NewWriterSize(io.Discard, 512*1024) }}

func batchBufferPool(version int) *sizedBufferPool {
	switch {
	case version >= batchVersionV3:
		return batchBuffersV3
	case version == batchVersionV2:
		return batchBuffersV2
	default:
		return batchBuffersV1
	}
}

// TLS reads often arrive a record at a time. Coalesce those records into MiB
// writes; the caller explicitly flushes and validates before checkpoint/ack.
func bufferedTransferWriter(target io.Writer) (*bufio.Writer, func()) {
	writer := transferWriters.Get().(*bufio.Writer)
	writer.Reset(target)
	return writer, func() { writer.Reset(io.Discard); transferWriters.Put(writer) }
}

// A transport may close/read request bodies asynchronously after Do returns.
// Close explicitly fences reads before a caller reuses a pooled byte buffer.
type safeRequestBody struct {
	mu     sync.Mutex
	reader io.ReadCloser
	closed bool
}

func (body *safeRequestBody) Read(buffer []byte) (int, error) {
	body.mu.Lock()
	defer body.mu.Unlock()
	if body.closed {
		return 0, io.EOF
	}
	return body.reader.Read(buffer)
}

func (body *safeRequestBody) Close() error {
	body.mu.Lock()
	defer body.mu.Unlock()
	if body.closed {
		return nil
	}
	body.closed = true
	return body.reader.Close()
}

func (s *Service) closeJobRanges(job *Job) {
	s.Mu.Lock()
	if job.Busy > 0 || job.Applying {
		s.Mu.Unlock()
		return
	}
	states := job.RangeStates
	job.RangeStates = nil
	s.Mu.Unlock()
	for _, state := range states {
		state.flushMu.Lock()
		state.mu.Lock()
		state.closeFiles()
		state.mu.Unlock()
		state.flushMu.Unlock()
	}
}

type stallTimeoutError struct {
	idle time.Duration
}

func (e stallTimeoutError) Error() string {
	return fmt.Sprintf("传输连接在 %v 内无进展，已超时重试", e.idle.Round(time.Second))
}

func (e stallTimeoutError) Timeout() bool   { return true }
func (e stallTimeoutError) Temporary() bool { return true }
func (e stallTimeoutError) Unwrap() error   { return context.DeadlineExceeded }

// activityWatchdog cancels an in-flight transfer attempt when no byte progress
// occurs within the active idle window, preventing multi-minute socket stalls
// while still allowing post-EOF server finalization via extend.
type activityWatchdog struct {
	parent   context.Context
	ctx      context.Context
	cancel   context.CancelFunc
	idle     time.Duration
	lastNano atomic.Int64
	lastPoke atomic.Int64
	timedOut atomic.Bool

	mu      sync.Mutex
	stopped bool
	timer   *time.Timer
	window  time.Duration
}

func newActivityWatchdog(parent context.Context, idle time.Duration) *activityWatchdog {
	ctx, cancel := context.WithCancel(parent)
	now := time.Now().UnixNano()
	w := &activityWatchdog{
		parent: parent,
		ctx:    ctx,
		cancel: cancel,
		idle:   idle,
		window: idle,
	}
	w.lastNano.Store(now)
	w.lastPoke.Store(now)
	w.timer = time.AfterFunc(idle, w.fire)
	return w
}

func (w *activityWatchdog) fire() {
	if w == nil {
		return
	}
	w.mu.Lock()
	if w.stopped {
		w.mu.Unlock()
		return
	}
	elapsed := time.Duration(time.Now().UnixNano() - w.lastNano.Load())
	remaining := w.window - elapsed
	if remaining > 50*time.Millisecond {
		w.timer.Reset(remaining)
		w.mu.Unlock()
		return
	}
	w.stopped = true
	w.timedOut.Store(true)
	w.mu.Unlock()
	w.cancel()
}

func (w *activityWatchdog) touch() {
	if w == nil {
		return
	}
	now := time.Now().UnixNano()
	w.lastNano.Store(now)
	prev := w.lastPoke.Load()
	if now-prev < int64(250*time.Millisecond) {
		return
	}
	if !w.lastPoke.CompareAndSwap(prev, now) {
		return
	}
	w.mu.Lock()
	if !w.stopped && w.timer != nil {
		w.timer.Reset(w.window)
	}
	w.mu.Unlock()
}

func (w *activityWatchdog) extend(d time.Duration) {
	if w == nil || d <= 0 {
		return
	}
	now := time.Now().UnixNano()
	w.lastNano.Store(now)
	w.lastPoke.Store(now)
	w.mu.Lock()
	if !w.stopped {
		w.window = d
		if w.timer != nil {
			w.timer.Reset(d)
		}
	}
	w.mu.Unlock()
}

func (w *activityWatchdog) stop() {
	if w == nil {
		return
	}
	w.mu.Lock()
	w.stopped = true
	if w.timer != nil {
		w.timer.Stop()
	}
	w.mu.Unlock()
	w.cancel()
}

func (w *activityWatchdog) err(base error) error {
	if base != nil && w != nil && w.timedOut.Load() && w.parent.Err() == nil {
		return stallTimeoutError{idle: w.window}
	}
	return base
}
