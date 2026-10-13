package engine

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"sort"
	"strconv"
	"strings"
	"sync"
)

const (
	parallelChunkBytes = 8 * Chunk
	maxParallelChunks  = 500_000
)

type parallelResumeMarker struct {
	Version   int    `json:"version"`
	JobID     string `json:"job_id"`
	Path      string `json:"path"`
	Size      int64  `json:"size"`
	MTime     int64  `json:"mtime"`
	SHA       string `json:"sha256,omitempty"`
	ChunkSize int64  `json:"chunk_size"`
}

type parallelChunkState struct {
	mu           sync.Mutex
	initialized  bool
	finalized    bool
	marker       parallelResumeMarker
	completed    []int64
	completedSet map[int64]struct{}
	part         string
	markerName   string
	journalName  string
}

type parallelChunksReply struct {
	ChunkSize int64   `json:"chunk_size"`
	Completed []int64 `json:"completed_offsets"`
	Complete  bool    `json:"complete"`
	SHA       string  `json:"sha256,omitempty"`
}

func parallelNames(name string) (string, string, string) {
	key := sha256.Sum256([]byte(name))
	base := ".lps-multipath-" + hex.EncodeToString(key[:])
	return base + ".part", base + ".json", base + ".map"
}

func parallelChunkCount(size int64) int64 {
	if size <= 0 {
		return 0
	}
	return 1 + (size-1)/parallelChunkBytes
}

func parallelOffsetValid(offset, size int64) bool {
	return offset >= 0 && offset < size && offset%parallelChunkBytes == 0
}

func parallelMarkerMatches(marker parallelResumeMarker, jobID, name string, expected Entry) bool {
	return marker.Version == 1 && marker.JobID == jobID && marker.Path == name && marker.Size == expected.Size && marker.MTime == expected.MTime && marker.SHA == expected.Hash() && marker.ChunkSize == parallelChunkBytes
}

func readParallelMarker(root *os.Root, markerName string) (parallelResumeMarker, bool, error) {
	local, err := RootSafe(root, markerName)
	if err != nil {
		return parallelResumeMarker{}, false, err
	}
	file, err := root.Open(local)
	if os.IsNotExist(err) {
		return parallelResumeMarker{}, false, nil
	}
	if err != nil {
		return parallelResumeMarker{}, false, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return parallelResumeMarker{}, true, err
	}
	if !info.Mode().IsRegular() || info.Size() > 16*1024*1024 {
		return parallelResumeMarker{}, true, fmt.Errorf("并行续传标记无效")
	}
	decoder := json.NewDecoder(io.LimitReader(file, 16*1024*1024+1))
	var marker parallelResumeMarker
	if err := decoder.Decode(&marker); err != nil {
		return parallelResumeMarker{}, true, err
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return parallelResumeMarker{}, true, fmt.Errorf("并行续传标记含多余内容")
	}
	return marker, true, nil
}

func removeParallelFiles(root *os.Root, part, marker, journal string) error {
	for _, name := range []string{part, marker, journal} {
		if err := root.Remove(name); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

func readParallelJournal(root *os.Root, name string, size int64) ([]int64, error) {
	local, err := RootSafe(root, name)
	if err != nil {
		return nil, err
	}
	file, err := root.Open(local)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	maxBytes := int64(maxParallelChunks) * 8
	if !info.Mode().IsRegular() || info.Size() > maxBytes {
		return nil, fmt.Errorf("并行续传记录无效")
	}
	completed := make([]int64, 0, min(int64(maxParallelChunks), info.Size()/8))
	seen := make(map[int64]struct{}, cap(completed))
	var record [8]byte
	for {
		_, err := io.ReadFull(file, record[:])
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			// A torn final record was never acknowledged; retransmit that chunk.
			break
		}
		if err != nil {
			return nil, err
		}
		offset := int64(binary.BigEndian.Uint64(record[:]))
		if !parallelOffsetValid(offset, size) {
			return nil, fmt.Errorf("并行续传记录含无效位置")
		}
		if _, exists := seen[offset]; !exists {
			seen[offset] = struct{}{}
			completed = append(completed, offset)
		}
	}
	return completed, nil
}

func (state *parallelChunkState) hasOffset(offset int64) bool {
	_, exists := state.completedSet[offset]
	return exists
}

func (state *parallelChunkState) addOffset(offset int64) bool {
	if state.completedSet == nil {
		state.completedSet = make(map[int64]struct{})
	}
	if _, exists := state.completedSet[offset]; exists {
		return false
	}
	state.completedSet[offset] = struct{}{}
	state.completed = append(state.completed, offset)
	return true
}

func (state *parallelChunkState) sortedOffsets() []int64 {
	offsets := append([]int64(nil), state.completed...)
	sort.Slice(offsets, func(i, j int) bool { return offsets[i] < offsets[j] })
	return offsets
}

func (state *parallelChunkState) resetOffsets(root *os.Root) error {
	state.completed = nil
	state.completedSet = make(map[int64]struct{})
	if err := root.Remove(state.journalName); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func appendParallelOffset(root *os.Root, state *parallelChunkState, offset int64) error {
	if state.hasOffset(offset) {
		return nil
	}
	local, err := RootSafe(root, state.journalName)
	if err != nil {
		return err
	}
	file, err := root.OpenFile(local, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return err
	}
	var record [8]byte
	binary.BigEndian.PutUint64(record[:], uint64(offset))
	written, writeErr := file.Write(record[:])
	if writeErr == nil && written != len(record) {
		writeErr = io.ErrShortWrite
	}
	if writeErr == nil {
		writeErr = file.Sync()
	}
	closeErr := file.Close()
	if writeErr != nil {
		return writeErr
	}
	if closeErr != nil {
		return closeErr
	}
	state.addOffset(offset)
	return nil
}

func writeParallelMarker(root *os.Root, markerName string, marker parallelResumeMarker) error {
	body, err := json.Marshal(marker)
	if err != nil {
		return err
	}
	return RootWrite(context.Background(), root, markerName, bytes.NewReader(body), 0600)
}

func initializeParallelState(root *os.Root, state *parallelChunkState, jobID, name string, expected Entry) error {
	if state.initialized {
		return nil
	}
	if parallelChunkCount(expected.Size) > maxParallelChunks {
		return fmt.Errorf("文件分块数量超出并行续传限制")
	}
	part, markerName, journalName := parallelNames(name)
	marker, exists, err := readParallelMarker(root, markerName)
	if err != nil && !os.IsNotExist(err) {
		// A damaged or untrusted marker is discarded; the data is retransmitted.
		exists = true
	}
	valid := exists && err == nil && parallelMarkerMatches(marker, jobID, name, expected) && parallelChunkCount(expected.Size) <= maxParallelChunks
	completed := []int64(nil)
	if valid {
		completed, err = readParallelJournal(root, journalName, expected.Size)
		if err != nil {
			valid = false
		}
	}
	if !valid {
		if err := removeParallelFiles(root, part, markerName, journalName); err != nil {
			return err
		}
		marker = parallelResumeMarker{Version: 1, JobID: jobID, Path: name, Size: expected.Size, MTime: expected.MTime, SHA: expected.Hash(), ChunkSize: parallelChunkBytes}
	}
	partPath, err := RootSafe(root, part)
	if err != nil {
		return err
	}
	file, err := root.OpenFile(partPath, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	info, statErr := file.Stat()
	if statErr != nil || !info.Mode().IsRegular() || info.Size() != expected.Size {
		if statErr == nil {
			if truncateErr := file.Truncate(expected.Size); truncateErr != nil {
				file.Close()
				return truncateErr
			}
			if syncErr := file.Sync(); syncErr != nil {
				file.Close()
				return syncErr
			}
		}
		if statErr != nil {
			file.Close()
			return statErr
		}
		if valid {
			completed = nil
			if err := root.Remove(journalName); err != nil && !os.IsNotExist(err) {
				file.Close()
				return err
			}
			if err := writeParallelMarker(root, markerName, marker); err != nil {
				file.Close()
				return err
			}
		}
	}
	if err := file.Close(); err != nil {
		return err
	}
	if !exists || !valid {
		if err := writeParallelMarker(root, markerName, marker); err != nil {
			return err
		}
	}
	state.marker = marker
	state.completed = completed
	state.completedSet = make(map[int64]struct{}, len(completed))
	for _, offset := range completed {
		state.completedSet[offset] = struct{}{}
	}
	state.part, state.markerName = part, markerName
	state.journalName = journalName
	state.initialized = true
	return nil
}

func parallelComplete(state *parallelChunkState) bool {
	return int64(len(state.completed)) == parallelChunkCount(state.marker.Size)
}

func parallelStateReply(state *parallelChunkState) parallelChunksReply {
	return parallelChunksReply{ChunkSize: parallelChunkBytes, Completed: state.sortedOffsets(), Complete: state.finalized || parallelComplete(state)}
}

func finalizeParallelState(ctx context.Context, root *os.Root, state *parallelChunkState, name string, expected Entry, fast bool) (string, error) {
	if state.finalized {
		return expected.Hash(), nil
	}
	if !parallelComplete(state) {
		return "", fmt.Errorf("并行续传尚未收齐全部分块")
	}
	partPath, err := RootSafe(root, state.part)
	if err != nil {
		return "", err
	}
	digest, err := hashResumeFile(ctx, root, partPath)
	if err != nil {
		return "", err
	}
	actual := hex.EncodeToString(digest[:])
	if !fast && actual != expected.Hash() {
		if err := state.resetOffsets(root); err != nil {
			return "", err
		}
		return "", fmt.Errorf("并行续传文件校验失败")
	}
	if dir := path.Dir(name); dir != "." {
		localDir, safeErr := RootSafe(root, dir)
		if safeErr != nil {
			return "", safeErr
		}
		if err := root.MkdirAll(localDir, 0700); err != nil {
			return "", err
		}
	}
	local, err := RootSafe(root, name)
	if err != nil {
		return "", err
	}
	if err := root.Rename(partPath, local); err != nil {
		return "", err
	}
	state.finalized = true
	_ = root.Remove(state.markerName)
	_ = root.Remove(state.journalName)
	return actual, nil
}

func parallelChunkLength(total, offset int64) int64 {
	return min(int64(parallelChunkBytes), total-offset)
}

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
	state.mu.Lock()
	defer state.mu.Unlock()
	if verified != "" {
		stamp, stampErr := rootEntryIdentity(root, name)
		if stampErr == nil && stamp == verified {
			state.finalized = true
			return parallelChunksReply{ChunkSize: parallelChunkBytes, Complete: true, SHA: entry.Hash()}, nil
		}
	}
	if err := initializeParallelState(root, state, id, name, *entry); err != nil {
		return parallelChunksReply{}, err
	}
	if parallelComplete(state) && !state.finalized {
		actual, finalizeErr := finalizeParallelState(j.Ctx, root, state, name, *entry, j.Req.Fast)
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
	if !j.Req.Fast && requestDigest == strings.Repeat("0", 64) {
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
	if err := initializeParallelState(root, state, j.ID, name, *expected); err != nil {
		state.mu.Unlock()
		return err
	}
	if state.finalized || state.hasOffset(offset) {
		var actual string
		fileComplete := state.finalized
		if !fileComplete && parallelComplete(state) {
			var finalizeErr error
			actual, finalizeErr = finalizeParallelState(j.Ctx, root, state, name, *expected, j.Req.Fast)
			if finalizeErr != nil {
				state.mu.Unlock()
				return finalizeErr
			}
			fileComplete = true
		}
		state.mu.Unlock()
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
	state.mu.Unlock()

	partPath, err := RootSafe(root, part)
	if err != nil {
		return err
	}
	out, err := root.OpenFile(partPath, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	hasher := sha256.New()
	written, copyErr := io.CopyN(io.NewOffsetWriter(out, offset), io.TeeReader(r.Body, hasher), length)
	if copyErr != nil || written != length {
		out.Close()
		if copyErr != nil {
			return fmt.Errorf("并行续传分块中断：%w", copyErr)
		}
		return io.ErrUnexpectedEOF
	}
	if hex.EncodeToString(hasher.Sum(nil)) != requestDigest {
		out.Close()
		return fmt.Errorf("并行续传分块校验失败")
	}
	if err := out.Sync(); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}

	state.mu.Lock()
	if err := appendParallelOffset(root, state, offset); err != nil {
		state.mu.Unlock()
		return err
	}
	fileComplete := parallelComplete(state)
	actual := ""
	if fileComplete {
		actual, err = finalizeParallelState(j.Ctx, root, state, name, *expected, j.Req.Fast)
	}
	state.mu.Unlock()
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
	chunk := make([]byte, int(length))
	n, err := file.ReadAt(chunk, offset)
	if err != nil && !(err == io.EOF && int64(n) == length) {
		return err
	}
	if int64(n) != length {
		return io.ErrUnexpectedEOF
	}
	s.releaseRange(j, name, offset)
	released = true
	s.replyBytes(w, r, http.StatusOK, chunk)
	return nil
}
