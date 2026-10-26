package engine

import (
	"bufio"
	"context"
	"io"
	"sync"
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
	if ctx == nil {
		ctx = context.Background()
	}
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
		state.mu.Lock()
		state.closeFiles()
		state.mu.Unlock()
	}
}
