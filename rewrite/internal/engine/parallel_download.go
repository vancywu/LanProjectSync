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

func (c *Client) downloadParallelChunks(ctx context.Context, paths *TransferPaths, id, name, stage string, expected Entry, grant string, tick func(int64)) error {
	return c.downloadParallelEntry(ctx, paths, id, name, stage, &expected, grant, tick)
}

// reuseStagedEntry 复用上一轮已经完整下载的暂存文件；done=true 表示无需再传。
func (c *Client) reuseStagedEntry(ctx context.Context, root *os.Root, local, name string, expected Entry, quick bool, output *Entry, tick func(int64)) (bool, error) {
	if existing, statErr := root.Stat(local); statErr == nil {
		if existing.Size() != expected.Size {
			return false, fmt.Errorf("暂存文件已存在且大小不一致：%s", name)
		}
		actual, hashErr := RootHash(ctx, root, name)
		if hashErr != nil || !quick && actual != expected.Hash() {
			if hashErr != nil {
				return false, hashErr
			}
			return false, fmt.Errorf("暂存文件校验失败：%s", name)
		}
		output.SHA = HashPtr(actual)
		if tick != nil {
			tick(expected.Size)
		}
		return true, nil
	} else if !os.IsNotExist(statErr) {
		return false, statErr
	}
	return false, nil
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
	if done, reuseErr := c.reuseStagedEntry(ctx, root, local, name, expected, quick, output, tick); reuseErr != nil {
		return reuseErr
	} else if done {
		return nil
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
