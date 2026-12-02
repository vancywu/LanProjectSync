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
	"sync"
	"sync/atomic"
	"time"
)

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
	if err != nil || !initial.Mode().IsRegular() || initial.Size() != expected.Size || !matchesManifestMTime(initial.ModTime(), expected.MTime) {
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
	var fileCompleted atomic.Bool
	workers := min(parallelWorkerCount(paths), maxChunkBuffers, int((expected.Size+parallelChunkBytes-1)/parallelChunkBytes))
	for i := 0; i < workers; i++ {
		workerGroup.Add(1)
		go func() {
			defer workerGroup.Done()
			for offset := range offsets {
				if chunkCtx.Err() != nil {
					return
				}
				length := parallelChunkLength(expected.Size, offset)
				complete, chunkErr := c.uploadParallelOffset(chunkCtx, paths, file, id, name, expected.Size, offset, length, grant, tick)
				if chunkErr != nil {
					if chunkCtx.Err() == nil {
						failureMu.Lock()
						if failure == nil {
							failure = chunkErr
							cancel()
						}
						failureMu.Unlock()
					}
					return
				}
				if complete {
					fileCompleted.Store(true)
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
	if fileCompleted.Load() {
		return nil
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

func parallelUploadTimeout(totalSize int64) time.Duration {
	// Any parallel chunk can arrive last and trigger whole-file hashing on older
	// peers; scale the bound with file size while still recovering hung sockets.
	return max(120*time.Second, 90*time.Second+time.Duration(totalSize/(16<<20))*time.Second)
}

func (c *Client) uploadParallelOffset(ctx context.Context, paths *TransferPaths, file *os.File, id, name string, totalSize, offset, length int64, grant string, tick func(int64)) (bool, error) {
	chunkRoute := "/jobs/" + id + "/file?path=" + url.QueryEscape(name) + "&offset=" + strconv.FormatInt(offset, 10) + "&total=" + strconv.FormatInt(totalSize, 10) + "&range=1"
	var lastErr error
	for attempt := 0; attempt < 8; attempt++ {
		if ctx.Err() != nil {
			return false, ContextError(ctx)
		}
		client, release, acquireErr := paths.AcquireBytes(ctx, length)
		if acquireErr != nil {
			return false, acquireErr
		}
		if client == nil {
			client = c
		}
		buffer, releaseBuffer, bufferErr := paths.acquireBuffer(ctx)
		if bufferErr != nil {
			release(nil)
			return false, bufferErr
		}
		chunk := (*buffer)[:int(length)]
		n, readErr := file.ReadAt(chunk, offset)
		if readErr != nil && !(readErr == io.EOF && int64(n) == length) || int64(n) != length {
			releaseBuffer()
			release(nil)
			if readErr != nil {
				return false, readErr
			}
			return false, io.ErrUnexpectedEOF
		}
		chunkDigest := Digest(chunk)
		attemptTimeout := parallelUploadTimeout(totalSize)
		attemptCtx, cancelAttempt := context.WithTimeout(ctx, attemptTimeout)
		watchdog := newActivityWatchdog(attemptCtx, 25*time.Second)
		var sent atomic.Int64
		var extended atomic.Bool
		bodyReader := &countedReader{
			r:   bytes.NewReader(chunk),
			ctx: watchdog.ctx,
			tick: func(n int64) {
				total := sent.Add(n)
				if tick != nil {
					tick(n)
				}
				if total >= length {
					if extended.CompareAndSwap(false, true) {
						watchdog.extend(attemptTimeout)
					}
					return
				}
				watchdog.touch()
			},
		}
		response, nonce, requestErr := client.request(watchdog.ctx, http.MethodPut, chunkRoute, bodyReader, length, chunkDigest, grant, "")
		releaseBuffer()
		fileComplete := false
		if requestErr == nil {
			var ack parallelChunkAck
			requestErr = client.response(response, nonce, &ack)
			if requestErr == nil {
				if ack.Offset != offset || !ack.ChunkComplete {
					requestErr = fmt.Errorf("对端并行分块确认无效")
				} else {
					fileComplete = ack.FileComplete
				}
			}
		}
		requestErr = watchdog.err(requestErr)
		watchdog.stop()
		cancelAttempt()
		release(requestErr)
		lastErr = requestErr
		if requestErr == nil {
			if rem := length - sent.Load(); rem > 0 && tick != nil {
				tick(rem)
			}
			return fileComplete, nil
		}
		if s := sent.Load(); s > 0 && tick != nil {
			tick(-s)
		}
		if !retryableTransferError(requestErr) {
			return false, requestErr
		}
		if err := waitParallelRetry(ctx, attempt); err != nil {
			return false, err
		}
	}
	return false, lastErr
}

func waitParallelRetry(ctx context.Context, attempt int) error {
	timer := time.NewTimer(time.Duration(min(attempt+1, 5)) * 250 * time.Millisecond)
	select {
	case <-ctx.Done():
		timer.Stop()
		return ContextError(ctx)
	case <-timer.C:
		return nil
	}
}

func checkTransferSource(root *os.Root, file *os.File, local string, initial os.FileInfo, initialIdentity, name string) error {
	after, err := file.Stat()
	currentPath, pathErr := root.Lstat(local)
	if err != nil || pathErr != nil || after.Size() != initial.Size() || after.ModTime() != initial.ModTime() || !os.SameFile(initial, currentPath) || initialIdentity != "" && identityFile(file) != initialIdentity {
		return fmt.Errorf("发送期间文件发生变化：%s", name)
	}
	return nil
}
