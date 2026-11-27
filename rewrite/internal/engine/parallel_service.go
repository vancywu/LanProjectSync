package engine

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
)

func (s *Service) parallelChunkStatus(id, grant, name string) (parallelChunksReply, error) {
	j, err := s.authorized(id, grant, "push")
	if err != nil {
		return parallelChunksReply{}, err
	}
	if _, err := RootName(name); err != nil {
		return parallelChunksReply{}, err
	}
	if err := s.reserve(j, []string{name}); err != nil {
		return parallelChunksReply{}, err
	}
	defer s.release(j, []string{name})
	s.Mu.Lock()
	entry := j.Copy[name]
	if entry != nil {
		copyOfEntry := *entry
		entry = &copyOfEntry
	}
	verified := j.Verified[name]
	s.Mu.Unlock()
	if entry == nil || entry.Kind != "file" || entry.Size < resumeLargeThreshold || parallelChunkCount(entry.Size) > maxParallelChunks {
		return parallelChunksReply{}, fmt.Errorf("文件不在并行续传范围")
	}
	stagePath, err := StageDir(j.Root, id)
	if err != nil {
		return parallelChunksReply{}, err
	}
	root, err := OpenSafeRoot(stagePath)
	if err != nil {
		return parallelChunksReply{}, err
	}
	defer root.Close()
	if _, err := RootSafe(root, name); err != nil {
		return parallelChunksReply{}, err
	}
	state := s.rangeState(j, name)
	state.flushMu.Lock()
	defer state.flushMu.Unlock()
	state.mu.Lock()
	defer state.mu.Unlock()
	if verified != "" {
		stamp, stampErr := rootEntryIdentity(root, name)
		if stampErr == nil && stamp == verified {
			state.finalized = true
			state.finalHash = entry.Hash()
			state.closeFiles()
			return parallelChunksReply{ChunkSize: parallelChunkBytes, Complete: true, SHA: entry.Hash()}, nil
		}
	}
	if err := initializeParallelState(root, state, id, name, *entry); err != nil {
		return parallelChunksReply{}, err
	}
	if parallelComplete(state) && !state.finalized {
		actual, finalizeErr := finalizeParallelState(j.Ctx, root, state, name, *entry, (j.Req.Fast || j.Req.Plan.Quick))
		if finalizeErr != nil {
			return parallelChunksReply{}, finalizeErr
		}
		s.received(j, name, actual, root)
		return parallelChunksReply{ChunkSize: parallelChunkBytes, Completed: state.sortedOffsets(), Complete: true, SHA: actual}, nil
	}
	return parallelStateReply(state), nil
}

func (s *Service) receiveParallelChunk(w http.ResponseWriter, r *http.Request, j *Job, root *os.Root, requestDigest string) error {
	name := r.URL.Query().Get("path")
	s.Mu.Lock()
	expected := j.Copy[name]
	if expected != nil {
		copyOfExpected := *expected
		expected = &copyOfExpected
	}
	s.Mu.Unlock()
	if expected == nil || expected.Kind != "file" || expected.Size < resumeLargeThreshold || parallelChunkCount(expected.Size) > maxParallelChunks {
		return fmt.Errorf("文件不在并行续传范围")
	}
	offset, offsetErr := strconv.ParseInt(r.URL.Query().Get("offset"), 10, 64)
	if !parallelOffsetValid(offset, expected.Size) || offsetErr != nil {
		return fmt.Errorf("并行续传分块位置无效")
	}
	length := parallelChunkLength(expected.Size, offset)
	if r.ContentLength != length || len(requestDigest) != 64 {
		return fmt.Errorf("并行续传分块长度无效")
	}
	if !(j.Req.Fast || j.Req.Plan.Quick) && requestDigest == strings.Repeat("0", 64) {
		return fmt.Errorf("并行续传分块校验无效")
	}
	if _, err := RootSafe(root, name); err != nil {
		return err
	}
	if err := s.reserveRange(j, name, offset); err != nil {
		return err
	}
	released := false
	defer func() {
		if !released {
			s.releaseRange(j, name, offset)
		}
	}()
	state := s.rangeState(j, name)
	state.mu.Lock()
	if !state.initialized {
		state.mu.Unlock()
		state.flushMu.Lock()
		state.mu.Lock()
		if err := initializeParallelState(root, state, j.ID, name, *expected); err != nil {
			state.mu.Unlock()
			state.flushMu.Unlock()
			return err
		}
		state.flushMu.Unlock()
	}
	if state.checkpointErr != nil {
		err := state.checkpointErr
		state.mu.Unlock()
		return err
	}
	if state.finalized || state.hasOffset(offset) {
		actual := state.finalHash
		fileComplete := state.finalized
		needsFinalize := !fileComplete && parallelComplete(state)
		state.mu.Unlock()
		if needsFinalize {
			state.flushMu.Lock()
			var finalizeErr error
			fileComplete, actual, finalizeErr = flushOrFinalizeParallelLocked(j.Ctx, root, state, name, *expected, (j.Req.Fast || j.Req.Plan.Quick))
			state.flushMu.Unlock()
			if finalizeErr != nil {
				return finalizeErr
			}
		}
		hasher := sha256.New()
		read, readErr := io.CopyN(hasher, r.Body, length)
		if readErr != nil || read != length {
			if readErr != nil {
				return fmt.Errorf("并行续传重复分块中断：%w", readErr)
			}
			return io.ErrUnexpectedEOF
		}
		if hex.EncodeToString(hasher.Sum(nil)) != requestDigest {
			return fmt.Errorf("并行续传重复分块校验失败")
		}
		if fileComplete && actual != "" {
			s.received(j, name, actual, root)
		}
		s.releaseRange(j, name, offset)
		released = true
		s.reply(w, r, http.StatusOK, map[string]any{"offset": offset, "chunk_complete": true, "file_complete": fileComplete, "sha256": actual})
		return nil
	}
	part := state.part
	out := state.data
	state.mu.Unlock()

	_, err := RootSafe(root, part)
	if err != nil {
		return err
	}
	if out == nil {
		return fmt.Errorf("续传数据文件已关闭")
	}
	hasher := sha256.New()
	writer, releaseWriter := bufferedTransferWriter(io.NewOffsetWriter(out, offset))
	defer releaseWriter()
	written, copyErr := io.CopyN(writer, io.TeeReader(&contextReader{ctx: r.Context(), r: r.Body}, hasher), length)
	if copyErr != nil || written != length {
		if copyErr != nil {
			return fmt.Errorf("并行续传分块中断：%w", copyErr)
		}
		return io.ErrUnexpectedEOF
	}
	if hex.EncodeToString(hasher.Sum(nil)) != requestDigest {
		return fmt.Errorf("并行续传分块校验失败")
	}
	if err := writer.Flush(); err != nil {
		return err
	}

	fileComplete, actual, err := recordParallelOffset(j.Ctx, root, state, name, *expected, offset, (j.Req.Fast || j.Req.Plan.Quick))
	if err != nil {
		return err
	}
	if fileComplete {
		s.received(j, name, actual, root)
	}
	s.releaseRange(j, name, offset)
	released = true
	s.reply(w, r, http.StatusOK, map[string]any{"offset": offset, "chunk_complete": true, "file_complete": fileComplete, "sha256": actual})
	return nil
}

func (s *Service) sendParallelChunk(w http.ResponseWriter, r *http.Request, j *Job, name string, expected *Entry) error {
	offset, offsetErr := strconv.ParseInt(r.URL.Query().Get("offset"), 10, 64)
	if expected == nil || expected.Kind != "file" || expected.Size < resumeLargeThreshold || offsetErr != nil || !parallelOffsetValid(offset, expected.Size) {
		return fmt.Errorf("并行续传分块位置无效")
	}
	length := parallelChunkLength(expected.Size, offset)
	if err := s.reserveRange(j, name, offset); err != nil {
		return err
	}
	released := false
	defer func() {
		if !released {
			s.releaseRange(j, name, offset)
		}
	}()
	buffer, releaseBuffer, err := chunkBuffers.acquire(r.Context())
	if err != nil {
		return err
	}
	defer releaseBuffer()
	projectRoot, err := OpenSafeRoot(j.Root)
	if err != nil {
		return err
	}
	defer projectRoot.Close()
	local, err := RootSafe(projectRoot, name)
	if err != nil {
		return err
	}
	file, err := projectRoot.Open(local)
	if err != nil {
		return err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() != expected.Size {
		if err != nil {
			return err
		}
		return fmt.Errorf("发送文件已变化")
	}
	if j.Req.Plan.Quick {
		if err := s.checkQuickSource(j, projectRoot, file, name); err != nil {
			return err
		}
	}
	chunk := (*buffer)[:int(length)]
	n, err := file.ReadAt(chunk, offset)
	if err != nil && !(err == io.EOF && int64(n) == length) {
		return err
	}
	if int64(n) != length {
		return io.ErrUnexpectedEOF
	}
	if j.Req.Plan.Quick {
		if err := s.checkQuickSource(j, projectRoot, file, name); err != nil {
			return err
		}
	}
	s.releaseRange(j, name, offset)
	released = true
	s.replyBytes(w, r, http.StatusOK, chunk)
	return nil
}
