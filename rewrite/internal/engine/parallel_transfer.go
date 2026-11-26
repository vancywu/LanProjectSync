package engine

import (
	"context"
	"fmt"
	"time"
)

type parallelChunkAck struct {
	Offset        int64  `json:"offset"`
	ChunkComplete bool   `json:"chunk_complete"`
	FileComplete  bool   `json:"file_complete"`
	SHA           string `json:"sha256"`
}

func usePathLoop(ctx context.Context, fallback *Client, acquire func(context.Context) (*Client, func(error), error), poisonOnDeadline bool, action func(*Client) error) error {
	for attempt := 0; ; attempt++ {
		client, release, err := acquire(ctx)
		if err != nil {
			return err
		}
		if client == nil {
			client = fallback
		}
		err = action(client)
		if ctx.Err() != nil {
			// Short control poll deadlines or user cancellations must not
			// penalize an active route, nor spin retries on an expired ctx.
			if poisonOnDeadline && ctx.Err() == context.DeadlineExceeded {
				release(err)
			} else {
				release(nil)
			}
			return err
		}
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

func useTransferPath(ctx context.Context, fallback *Client, paths *TransferPaths, action func(*Client) error) error {
	if paths == nil {
		return action(fallback)
	}
	return usePathLoop(ctx, fallback, paths.Acquire, true, action)
}

func useControlPath(ctx context.Context, fallback *Client, paths *TransferPaths, action func(*Client) error) error {
	if paths == nil {
		return action(fallback)
	}
	return usePathLoop(ctx, fallback, paths.AcquireControl, false, action)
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
	return min(MaxParallelFiles, max(1, cap(paths.slots)))
}
