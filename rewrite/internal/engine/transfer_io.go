package engine

import (
	"bufio"
	"context"
	"io"
	"sync"
	"time"
)

const (
	// Smaller packets keep 32-way small-file transfer bounded in RAM while
	// still carrying thousands of tiny files per packet.
	batchPayloadBytes   = 2 * Chunk
	maxBatchPacketBytes = batchPayloadBytes + Chunk
	// Older peers can still send the previous 8 MiB payload + 1 MiB header.
	legacyMaxBatchPacketBytes = 9 * Chunk
	legacyBatchFiles          = 256
	legacyBatchFileBytes      = 256 * 1024
	largeBatchFiles           = 1024
	largeBatchFileBytes       = Chunk
)

func batchLimits(large bool) (int, int64) {
	if large {
		return largeBatchFiles, largeBatchFileBytes
	}
	return legacyBatchFiles, legacyBatchFileBytes
}

const (
	maxChunkBuffers = 16
	maxBatchBuffers = 16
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
	return buffer, release, nil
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
var batchBuffers = newSizedBufferPool(maxBatchPacketBytes, maxBatchBuffers)
var transferWriters = sync.Pool{New: func() any { return bufio.NewWriterSize(io.Discard, 512*1024) }}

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
