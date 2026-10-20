package engine

import (
	"bufio"
	"io"
	"sync"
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

var chunkBuffers = sync.Pool{New: func() any {
	buffer := make([]byte, parallelChunkBytes)
	return &buffer
}}

var transferWriters = sync.Pool{New: func() any { return bufio.NewWriterSize(io.Discard, Chunk) }}

// batchBuffers reuses one bounded packet buffer per in-flight sender worker.
// The buffer is returned only after the HTTP response, so a packet never
// becomes a leftover archive on disk.
var batchBuffers = sync.Pool{New: func() any {
	buffer := make([]byte, maxBatchPacketBytes)
	return &buffer
}}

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
