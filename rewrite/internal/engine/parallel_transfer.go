package engine

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

type parallelChunkAck struct {
	Offset        int64  `json:"offset"`
	ChunkComplete bool   `json:"chunk_complete"`
	FileComplete  bool   `json:"file_complete"`
	SHA           string `json:"sha256"`
}

func useTransferPath(ctx context.Context, fallback *Client, paths *TransferPaths, action func(*Client) error) error {
	if paths == nil {
		return action(fallback)
	}
	for attempt := 0; ; attempt++ {
		client, release, err := paths.Acquire(ctx)
		if err != nil {
			return err
		}
		if client == nil {
			client = fallback
		}
		err = action(client)
		release(err)
		if err == nil || !retryableTransferError(err) || attempt >= 5 {
			return err
		}
		delay := time.Duration(attempt+1) * 200 * time.Millisecond
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ContextError(ctx)
		case <-timer.C:
		}
	}
}

func useControlPath(ctx context.Context, fallback *Client, paths *TransferPaths, action func(*Client) error) error {
	if paths == nil {
		return action(fallback)
	}
	for attempt := 0; ; attempt++ {
		client, release, err := paths.AcquireControl(ctx)
		if err != nil {
			return err
		}
		if client == nil {
			client = fallback
		}
		err = action(client)
		release(err)
		if err == nil || !retryableTransferError(err) || attempt >= 5 {
			return err
		}
		delay := time.Duration(attempt+1) * 200 * time.Millisecond
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ContextError(ctx)
		case <-timer.C:
		}
	}
}

func validateParallelReply(reply parallelChunksReply, expected Entry) (map[int64]bool, int64, error) {
	if reply.ChunkSize != parallelChunkBytes || parallelChunkCount(expected.Size) > maxParallelChunks {
		return nil, 0, fmt.Errorf("对端并行分块信息无效")
	}
	if reply.Complete {
		return map[int64]bool{}, expected.Size, nil
	}
	done := make(map[int64]bool, len(reply.Completed))
	var completedBytes int64
	for _, offset := range reply.Completed {
		if !parallelOffsetValid(offset, expected.Size) || done[offset] {
			return nil, 0, fmt.Errorf("对端并行续传位置无效")
		}
		done[offset] = true
		completedBytes += parallelChunkLength(expected.Size, offset)
	}
	return done, completedBytes, nil
}

func parallelWorkerCount(paths *TransferPaths) int {
	if paths == nil {
		return 1
	}
	paths.mu.Lock()
	defer paths.mu.Unlock()
	return min(16, max(1, cap(paths.slots)))
}

func (c *Client) uploadParallelChunks(ctx context.Context, paths *TransferPaths, id, name, rootPath string, expected Entry, grant string, fast bool, tick func(int64)) error {
	root, err := OpenSafeRoot(rootPath)
	if err != nil {
		return err
	}
	defer root.Close()
	local, err := RootSafe(root, name)
	if err != nil {
		return err
	}
	file, err := root.Open(local)
	if err != nil {
		return err
	}
	defer file.Close()
	initial, err := file.Stat()
	if err != nil || !initial.Mode().IsRegular() || initial.Size() != expected.Size || initial.ModTime().UnixNano() != expected.MTime {
		if err != nil {
			return err
		}
		return fmt.Errorf("文件已变化：%s", name)
	}
	initialIdentity := identityFile(file)

	var remote parallelChunksReply
	route := "/jobs/" + id + "/chunks?path=" + url.QueryEscape(name)
	if err = useTransferPath(ctx, c, paths, func(client *Client) error {
		return client.callRaw(ctx, http.MethodGet, route, nil, &remote, grant)
	}); err != nil {
		return err
	}
	done, resumed, err := validateParallelReply(remote, expected)
	if err != nil {
		return err
	}
	if remote.Complete {
		if tick != nil {
			tick(expected.Size)
		}
		return checkTransferSource(root, file, local, initial, initialIdentity, name)
	}
	if resumed > 0 && tick != nil {
		tick(resumed)
	}
	offsets := make(chan int64)
	chunkCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	var workerGroup sync.WaitGroup
	var failureMu sync.Mutex
	var failure error
	workers := min(parallelWorkerCount(paths), int((expected.Size+parallelChunkBytes-1)/parallelChunkBytes))
	for i := 0; i < workers; i++ {
		workerGroup.Add(1)
		go func() {
			defer workerGroup.Done()
			buffer, releaseBuffer, bufferErr := paths.acquireBuffer(chunkCtx)
			if bufferErr != nil {
				return
			}
			defer releaseBuffer()
			for offset := range offsets {
				if chunkCtx.Err() != nil {
					return
				}
				length := parallelChunkLength(expected.Size, offset)
				chunk := (*buffer)[:int(length)]
				n, readErr := file.ReadAt(chunk, offset)
				if readErr != nil && !(readErr == io.EOF && int64(n) == length) || int64(n) != length {
					failureMu.Lock()
					if failure == nil {
						if readErr != nil {
							failure = readErr
						} else {
							failure = io.ErrUnexpectedEOF
						}
						cancel()
					}
					failureMu.Unlock()
					return
				}
				chunkDigest := Digest(chunk)
				var chunkErr error
				for attempt := 0; attempt < 8; attempt++ {
					if chunkCtx.Err() != nil {
						return
					}
					client, release, acquireErr := paths.AcquireBytes(chunkCtx, length)
					if acquireErr != nil {
						chunkErr = acquireErr
						break
					}
					chunkRoute := "/jobs/" + id + "/file?path=" + url.QueryEscape(name) + "&offset=" + strconv.FormatInt(offset, 10) + "&total=" + strconv.FormatInt(expected.Size, 10) + "&range=1"
					// Older peers finalize the whole file before acknowledging the last
					// upload chunk, so its timeout must remain transfer-controlled.
					response, nonce, requestErr := client.request(chunkCtx, http.MethodPut, chunkRoute, bytes.NewReader(chunk), length, chunkDigest, grant, "")
					if requestErr == nil {
						var ack parallelChunkAck
						requestErr = client.response(response, nonce, &ack)
						if requestErr == nil && (ack.Offset != offset || !ack.ChunkComplete) {
							requestErr = fmt.Errorf("对端并行分块确认无效")
						}
					}
					release(requestErr)
					chunkErr = requestErr
					if requestErr == nil {
						break
					}
					if !retryableTransferError(requestErr) {
						break
					}
					timer := time.NewTimer(time.Duration(min(attempt+1, 5)) * 250 * time.Millisecond)
					select {
					case <-chunkCtx.Done():
						timer.Stop()
						return
					case <-timer.C:
					}
				}
				if chunkErr != nil {
					failureMu.Lock()
					if failure == nil {
						failure = chunkErr
						cancel()
					}
					failureMu.Unlock()
					return
				}
				if tick != nil {
					tick(length)
				}
			}
		}()
	}
	for offset := int64(0); offset < expected.Size; offset += parallelChunkBytes {
		if done[offset] {
			continue
		}
		select {
		case offsets <- offset:
		case <-chunkCtx.Done():
			break
		}
		if chunkCtx.Err() != nil {
			break
		}
	}
	close(offsets)
	workerGroup.Wait()
	failureMu.Lock()
	chunkErr := failure
	failureMu.Unlock()
	if chunkErr != nil {
		return chunkErr
	}
	if err := checkTransferSource(root, file, local, initial, initialIdentity, name); err != nil {
		return err
	}
	remote = parallelChunksReply{}
	if err := useControlPath(ctx, c, paths, func(client *Client) error {
		return client.callRaw(ctx, http.MethodGet, route, nil, &remote, grant)
	}); err != nil {
		return err
	}
	if !remote.Complete {
		return fmt.Errorf("对端尚未确认文件全部分块")
	}
	return nil
}

func checkTransferSource(root *os.Root, file *os.File, local string, initial os.FileInfo, initialIdentity, name string) error {
	after, err := file.Stat()
	currentPath, pathErr := root.Lstat(local)
	if err != nil || pathErr != nil || after.Size() != initial.Size() || after.ModTime() != initial.ModTime() || !os.SameFile(initial, currentPath) || initialIdentity != "" && identityFile(file) != initialIdentity {
		return fmt.Errorf("发送期间文件发生变化：%s", name)
	}
	return nil
}

func (c *Client) downloadParallelChunks(ctx context.Context, paths *TransferPaths, id, name, stage string, expected Entry, grant string, tick func(int64)) error {
	return c.downloadParallelEntry(ctx, paths, id, name, stage, &expected, grant, tick)
}

func (c *Client) downloadParallelEntry(ctx context.Context, paths *TransferPaths, id, name, stage string, output *Entry, grant string, tick func(int64)) error {
	expected := *output
	quick := expected.SHA == nil
	if quick && !c.Info.Capabilities["quick_sync"] {
		return fmt.Errorf("对端不支持快速下载")
	}
	root, err := OpenSafeRoot(stage)
	if err != nil {
		return err
	}
	defer root.Close()
	local, err := RootSafe(root, name)
	if err != nil {
		return err
	}
	if existing, statErr := root.Stat(local); statErr == nil {
		if existing.Size() != expected.Size {
			return fmt.Errorf("暂存文件已存在且大小不一致：%s", name)
		}
		actual, hashErr := RootHash(ctx, root, name)
		if hashErr != nil || !quick && actual != expected.Hash() {
			if hashErr != nil {
				return hashErr
			}
			return fmt.Errorf("暂存文件校验失败：%s", name)
		}
		output.SHA = HashPtr(actual)
		if tick != nil {
			tick(expected.Size)
		}
		return nil
	} else if !os.IsNotExist(statErr) {
		return statErr
	}
	if dir := pathDirSlash(name); dir != "." {
		localDir, safeErr := RootSafe(root, dir)
		if safeErr != nil {
			return safeErr
		}
		if err := root.MkdirAll(localDir, 0700); err != nil {
			return err
		}
	}
	state := &parallelChunkState{}
	defer func() { state.mu.Lock(); _ = state.checkpoint(root, true); state.closeFiles(); state.mu.Unlock() }()
	state.mu.Lock()
	if err := initializeParallelState(root, state, id, name, expected); err != nil {
		state.mu.Unlock()
		return err
	}
	if parallelComplete(state) {
		actual, err := finalizeParallelState(ctx, root, state, name, expected, quick)
		resumed := expected.Size
		if err == nil {
			output.SHA = HashPtr(actual)
		}
		state.mu.Unlock()
		if err != nil {
			return err
		}
		if tick != nil {
			tick(resumed)
		}
		return nil
	}
	dataFile := state.data
	done := make(map[int64]bool, len(state.completed))
	var resumed int64
	for _, offset := range state.completed {
		done[offset] = true
		resumed += parallelChunkLength(expected.Size, offset)
	}
	state.mu.Unlock()
	if resumed > 0 && tick != nil {
		tick(resumed)
	}
	offsets := make(chan int64)
	chunkCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	var workerGroup sync.WaitGroup
	var failureMu sync.Mutex
	var failure error
	var finalHash string
	workers := min(parallelWorkerCount(paths), int((expected.Size+parallelChunkBytes-1)/parallelChunkBytes))
	for i := 0; i < workers; i++ {
		workerGroup.Add(1)
		go func() {
			defer workerGroup.Done()
			buffer, releaseBuffer, bufferErr := paths.acquireBuffer(chunkCtx)
			if bufferErr != nil {
				return
			}
			defer releaseBuffer()
			for offset := range offsets {
				if chunkCtx.Err() != nil {
					return
				}
				length := parallelChunkLength(expected.Size, offset)
				var chunk []byte
				var chunkErr error
				for attempt := 0; attempt < 8; attempt++ {
					if chunkCtx.Err() != nil {
						return
					}
					client, release, acquireErr := paths.AcquireBytes(chunkCtx, length)
					if acquireErr != nil {
						chunkErr = acquireErr
						break
					}
					route := "/jobs/" + id + "/file?path=" + url.QueryEscape(name) + "&offset=" + strconv.FormatInt(offset, 10) + "&total=" + strconv.FormatInt(expected.Size, 10) + "&range=1"
					body := []byte(`{}`)
					attemptCtx, cancelAttempt := context.WithTimeout(chunkCtx, 90*time.Second)
					response, nonce, requestErr := client.request(attemptCtx, http.MethodGet, route, bytes.NewReader(body), int64(len(body)), Digest(body), grant, "")
					if requestErr == nil {
						chunk, requestErr = client.responseBytesInto(response, nonce, length, (*buffer)[:int(length)])
					}
					cancelAttempt()
					release(requestErr)
					chunkErr = requestErr
					if requestErr == nil {
						break
					}
					if !retryableTransferError(requestErr) {
						break
					}
					timer := time.NewTimer(time.Duration(min(attempt+1, 5)) * 250 * time.Millisecond)
					select {
					case <-chunkCtx.Done():
						timer.Stop()
						return
					case <-timer.C:
					}
				}
				if chunkErr != nil {
					failureMu.Lock()
					if failure == nil {
						failure = chunkErr
						cancel()
					}
					failureMu.Unlock()
					return
				}
				written, openErr := dataFile.WriteAt(chunk, offset)
				if openErr == nil && int64(written) != length {
					openErr = io.ErrShortWrite
				}
				if openErr != nil {
					failureMu.Lock()
					if failure == nil {
						failure = openErr
						cancel()
					}
					failureMu.Unlock()
					return
				}
				state.mu.Lock()
				markerErr := appendParallelOffset(root, state, offset)
				if markerErr == nil && parallelComplete(state) {
					finalHash, markerErr = finalizeParallelState(chunkCtx, root, state, name, expected, quick)
				}
				state.mu.Unlock()
				if markerErr != nil {
					failureMu.Lock()
					if failure == nil {
						failure = markerErr
						cancel()
					}
					failureMu.Unlock()
					return
				}
				if tick != nil {
					tick(length)
				}
			}
		}()
	}
	for offset := int64(0); offset < expected.Size; offset += parallelChunkBytes {
		if done[offset] {
			continue
		}
		select {
		case offsets <- offset:
		case <-chunkCtx.Done():
			break
		}
		if chunkCtx.Err() != nil {
			break
		}
	}
	close(offsets)
	workerGroup.Wait()
	failureMu.Lock()
	chunkErr := failure
	failureMu.Unlock()
	if chunkErr == nil {
		if finalHash == "" {
			return fmt.Errorf("并行下载未完成校验")
		}
		output.SHA = HashPtr(finalHash)
	}
	return chunkErr
}

func pathDirSlash(name string) string {
	i := strings.LastIndex(name, "/")
	if i < 0 {
		return "."
	}
	return name[:i]
}
