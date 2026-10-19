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
