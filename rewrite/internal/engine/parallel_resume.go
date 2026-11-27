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
	"os"
	"path"
	"sort"
	"sync"
	"time"
)

const (
	parallelChunkBytes         = 8 * Chunk
	maxParallelChunks          = 500_000
	parallelCheckpointChunks   = 64
	parallelCheckpointInterval = 15 * time.Second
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
	flushMu       sync.Mutex
	mu            sync.Mutex
	initialized   bool
	finalized     bool
	marker        parallelResumeMarker
	completed     []int64
	completedSet  map[int64]struct{}
	part          string
	markerName    string
	journalName   string
	data          *os.File
	pending       []int64
	checkpointAt  time.Time
	checkpointErr error
	finalHash     string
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
	state.pending = nil
	state.completedSet = make(map[int64]struct{})
	if err := root.Remove(state.journalName); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func appendParallelOffset(root *os.Root, state *parallelChunkState, offset int64) error {
	if state.checkpointErr != nil {
		return state.checkpointErr
	}
	if state.hasOffset(offset) {
		return nil
	}
	state.addOffset(offset)
	state.pending = append(state.pending, offset)
	return state.checkpoint(root, false)
}

// Only checkpoints are advertised after reopening a transfer. RAM-completed
// chunks remain usable on a live connection, but never become recovery records
// before their file data is synced. Bound the volatile window to 64 MiB.
func (state *parallelChunkState) checkpoint(root *os.Root, force bool) error {
	if state.checkpointErr != nil {
		return state.checkpointErr
	}
	if len(state.pending) == 0 {
		return nil
	}
	if !force && len(state.pending) < parallelCheckpointChunks && time.Since(state.checkpointAt) < parallelCheckpointInterval && !parallelComplete(state) {
		return nil
	}
	err := state.flushCheckpoint(root)
	if err != nil {
		state.checkpointErr = err
	}
	return err
}

func (state *parallelChunkState) flushCheckpoint(root *os.Root) error {
	if state.data == nil {
		return fmt.Errorf("续传数据文件已关闭")
	}
	if err := flushParallelPendingToDisk(root, state.data, state.part, state.journalName, state.marker.Size, state.pending); err != nil {
		return err
	}
	state.pending = state.pending[:0]
	state.checkpointAt = time.Now()
	return nil
}

func flushParallelPendingToDisk(root *os.Root, data *os.File, part, journalName string, expectedSize int64, pending []int64) error {
	if len(pending) == 0 {
		return nil
	}
	if err := checkParallelDataFile(root, data, part, expectedSize); err != nil {
		return err
	}
	if err := data.Sync(); err != nil {
		return err
	}
	local, err := RootSafe(root, journalName)
	if err != nil {
		return err
	}
	file, err := root.OpenFile(local, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return err
	}
	records := make([]byte, 8*len(pending))
	for i, offset := range pending {
		binary.BigEndian.PutUint64(records[i*8:], uint64(offset))
	}
	written, writeErr := file.Write(records)
	if writeErr == nil && written != len(records) {
		writeErr = io.ErrShortWrite
	}
	if writeErr == nil {
		writeErr = file.Sync()
	}
	closeErr := file.Close()
	if writeErr != nil {
		return writeErr
	}
	return closeErr
}

// recordParallelOffset records one completed chunk offset and performs disk
// sync or final whole-file verification outside state.mu so sibling chunk
// workers never queue behind FlushFileBuffers or SHA-256 hashing.
func recordParallelOffset(ctx context.Context, root *os.Root, state *parallelChunkState, name string, expected Entry, offset int64, fast bool) (bool, string, error) {
	state.mu.Lock()
	if state.checkpointErr != nil {
		err := state.checkpointErr
		state.mu.Unlock()
		return false, "", err
	}
	if state.finalized {
		hash := state.finalHash
		state.mu.Unlock()
		return true, hash, nil
	}
	if !state.hasOffset(offset) {
		state.addOffset(offset)
		state.pending = append(state.pending, offset)
	}
	complete := parallelComplete(state)
	shouldFlush := len(state.pending) > 0 && (len(state.pending) >= parallelCheckpointChunks || time.Since(state.checkpointAt) >= parallelCheckpointInterval)
	state.mu.Unlock()
	if !complete {
		if !shouldFlush || !state.flushMu.TryLock() {
			return false, "", nil
		}
	} else {
		state.flushMu.Lock()
	}
	defer state.flushMu.Unlock()
	return flushOrFinalizeParallelLocked(ctx, root, state, name, expected, fast)
}

func flushOrFinalizeParallelLocked(ctx context.Context, root *os.Root, state *parallelChunkState, name string, expected Entry, fast bool) (bool, string, error) {
	for {
		state.mu.Lock()
		if state.checkpointErr != nil {
			err := state.checkpointErr
			state.mu.Unlock()
			return false, "", err
		}
		if state.finalized {
			hash := state.finalHash
			state.mu.Unlock()
			return true, hash, nil
		}
		completeNow := parallelComplete(state)
		if completeNow {
			// Skip writing the transient .map journal once every chunk is in
			// memory; finalize verifies the whole file, syncs it, and deletes
			// the journal right after rename.
			state.pending = state.pending[:0]
			state.mu.Unlock()
			return finalizeParallelUnlocked(ctx, root, state, name, expected, fast)
		}
		pending := append([]int64(nil), state.pending...)
		state.pending = state.pending[:0]
		data, part, journalName, markerSize := state.data, state.part, state.journalName, state.marker.Size
		state.mu.Unlock()

		if len(pending) > 0 {
			if err := flushParallelPendingToDisk(root, data, part, journalName, markerSize, pending); err != nil {
				state.mu.Lock()
				state.checkpointErr = err
				state.mu.Unlock()
				return false, "", err
			}
			state.mu.Lock()
			state.checkpointAt = time.Now()
			completeNow = parallelComplete(state)
			state.mu.Unlock()
			if completeNow {
				continue
			}
		}
		return false, "", nil
	}
}

func finalizeParallelUnlocked(ctx context.Context, root *os.Root, state *parallelChunkState, name string, expected Entry, fast bool) (bool, string, error) {
	state.mu.Lock()
	if state.finalized {
		hash := state.finalHash
		state.mu.Unlock()
		return true, hash, nil
	}
	data, part, markerSize := state.data, state.part, state.marker.Size
	state.mu.Unlock()

	if err := checkParallelDataFile(root, data, part, markerSize); err != nil {
		return false, "", err
	}
	partPath, err := RootSafe(root, part)
	if err != nil {
		return false, "", err
	}
	// Hash while chunks are still hot in the OS page cache before flushing to disk.
	digest, err := hashReaderArray(ctx, io.NewSectionReader(data, 0, expected.Size))
	if err != nil {
		return false, "", err
	}
	actual := hex.EncodeToString(digest[:])
	if !fast && actual != expected.Hash() {
		state.mu.Lock()
		resetErr := state.resetOffsets(root)
		state.mu.Unlock()
		if resetErr != nil {
			return false, "", resetErr
		}
		return false, "", fmt.Errorf("并行续传文件校验失败")
	}
	if err := data.Sync(); err != nil {
		return false, "", err
	}
	if dir := path.Dir(name); dir != "." {
		localDir, safeErr := RootSafe(root, dir)
		if safeErr != nil {
			return false, "", safeErr
		}
		if err := root.MkdirAll(localDir, 0700); err != nil {
			return false, "", err
		}
	}
	local, err := RootSafe(root, name)
	if err != nil {
		return false, "", err
	}
	if err := checkParallelDataFile(root, data, part, markerSize); err != nil {
		return false, "", err
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.finalized {
		return true, state.finalHash, nil
	}
	state.closeFiles()
	if err := renameRoot(root, partPath, local); err != nil {
		return false, "", err
	}
	state.finalized = true
	state.finalHash = actual
	_ = root.Remove(state.markerName)
	_ = root.Remove(state.journalName)
	return true, actual, nil
}

func (state *parallelChunkState) closeFiles() {
	if state.data != nil {
		_ = state.data.Close()
		state.data = nil
	}
}

func (state *parallelChunkState) checkData(root *os.Root) error {
	return checkParallelDataFile(root, state.data, state.part, state.marker.Size)
}

func checkParallelDataFile(root *os.Root, data *os.File, part string, expectedSize int64) error {
	if data == nil {
		return fmt.Errorf("续传数据文件已关闭")
	}
	local, err := RootSafe(root, part)
	if err != nil {
		return err
	}
	current, err := root.Lstat(local)
	if err != nil {
		return err
	}
	held, err := data.Stat()
	if err != nil || !os.SameFile(held, current) || held.Size() != expectedSize || !held.Mode().IsRegular() {
		return fmt.Errorf("续传数据文件已变化")
	}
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
		return state.checkpointErr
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
	keepFile := false
	defer func() {
		if !keepFile {
			_ = file.Close()
		}
	}()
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
	state.data = file
	keepFile = true
	state.checkpointAt = time.Now()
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
		return state.finalHash, nil
	}
	if !parallelComplete(state) {
		return "", fmt.Errorf("并行续传尚未收齐全部分块")
	}
	if err := state.checkpoint(root, true); err != nil {
		return "", err
	}
	if err := state.checkData(root); err != nil {
		return "", err
	}
	partPath, err := RootSafe(root, state.part)
	if err != nil {
		return "", err
	}
	digest, err := hashReaderArray(ctx, io.NewSectionReader(state.data, 0, expected.Size))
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
	if err := state.checkData(root); err != nil {
		return "", err
	}
	state.closeFiles()
	if err := renameRoot(root, partPath, local); err != nil {
		return "", err
	}
	state.finalized = true
	state.finalHash = actual
	_ = root.Remove(state.markerName)
	_ = root.Remove(state.journalName)
	return actual, nil
}

func parallelChunkLength(total, offset int64) int64 {
	return min(int64(parallelChunkBytes), total-offset)
}
