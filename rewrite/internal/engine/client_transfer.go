package engine

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// A busy range may belong to a timed-out attempt still unwinding on the peer.
// Retry it without treating a healthy NIC as failed.
func transferStateRetry(err error) bool {
	if err == nil {
		return false
	}
	message := err.Error()
	for _, text := range []string{"文件正在传输", "文件正在以单路方式传输", "分块正在传输", "文件仍在传输", "续传位置已变化", "本地续传位置已变化"} {
		if strings.Contains(message, text) {
			return true
		}
	}
	return false
}

func retryableTransferError(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) {
		return false
	}
	if transferStateRetry(err) {
		return true
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}
	var networkErr net.Error
	if errors.As(err, &networkErr) {
		return true
	}
	message := strings.ToLower(err.Error())
	return strings.Contains(message, "连接或传输中断") || strings.Contains(message, "续传分块中断") || strings.Contains(message, "续传位置已变化") || strings.Contains(message, "本地续传位置已变化")
}

type Status struct {
	ID        string   `json:"id"`
	State     string   `json:"state"`
	Message   string   `json:"message"`
	Grant     string   `json:"grant"`
	PausedBy  string   `json:"paused_by"`
	Skip      []string `json:"skip_paths"`
	CopyPaths []string `json:"copy_paths"`
	Progress  Progress `json:"apply_progress"`
}

func Transfer(ctx context.Context, c *Client, id, root, data string, p Plan, direction, grant string, rules []string, workers int, cache *Cache, report Reporter) (Status, error) {
	return TransferControlled(ctx, c, id, root, data, p, direction, grant, rules, workers, cache, NewTransferControl(), report)
}

// runFallbackActions runs isolated packet-failure retries with a bounded worker
// set. The errors are indexed by the original action order so callers can keep
// deterministic failure reporting even when files complete concurrently.
func runFallbackActions(ctx context.Context, actions []Action, workers int, slots chan struct{}, transfer func(Action) error) []error {
	errs := make([]error, len(actions))
	if len(actions) == 0 {
		return errs
	}
	workers = min(max(1, workers), len(actions))
	jobs := make(chan int, workers)
	dispatched := 0
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for index := range jobs {
				if err := ContextError(ctx); err != nil {
					errs[index] = err
					continue
				}
				if slots != nil {
					select {
					case slots <- struct{}{}:
					case <-ctx.Done():
						errs[index] = ContextError(ctx)
						continue
					}
				}
				errs[index] = transfer(actions[index])
				if slots != nil {
					<-slots
				}
			}
		}()
	}
dispatch:
	for index := range actions {
		select {
		case jobs <- index:
			dispatched++
		case <-ctx.Done():
			break dispatch
		}
	}
	close(jobs)
	wg.Wait()
	if dispatched < len(actions) {
		for index := dispatched; index < len(actions); index++ {
			if errs[index] == nil {
				errs[index] = ContextError(ctx)
			}
		}
	}
	return errs
}

type TransferOptions struct {
	BackupEnabled bool
	// KeepStage preserves the pull staging tree on failure (and success; the
	// caller cleans it explicitly). Snapshot pull resume needs the completed
	// files to survive until a later apply.
	KeepStage bool
	// ApplyPlan lets a pull resume download only missing actions while still
	// applying the complete plan from the preserved stage.
	ApplyPlan *Plan
}

func TransferControlled(ctx context.Context, c *Client, id, root, data string, p Plan, direction, grant string, rules []string, workers int, cache *Cache, control *TransferControl, report Reporter, options ...TransferOptions) (Status, error) {
	backup := true
	keepStage := false
	var applyPlan *Plan
	if len(options) > 0 {
		backup = options[0].BackupEnabled
		keepStage = options[0].KeepStage
		applyPlan = options[0].ApplyPlan
	}
	if control == nil {
		control = NewTransferControl()
	}
	parentCtx := ctx
	if direction == "pull" {
		defer func() {
			if RetryExists(data, id) || keepStage {
				return
			}
			cleanupStage(data, root, id)
			folder := filepath.Join(data, "backups", id)
			if _, e := os.Stat(filepath.Join(folder, "journal.json")); os.IsNotExist(e) {
				os.RemoveAll(folder)
			}
		}()
	}
	cancelRemote := func() {
		q, cn := context.WithTimeout(context.Background(), 5*time.Second)
		defer cn()
		c.Call(q, "POST", "/jobs/"+id+"/cancel", nil, nil, "")
	}
	failRemote := func(e error) {
		message := strings.TrimSpace(e.Error())
		if len(message) > 512 {
			message = message[:512]
		}
		q, cn := context.WithTimeout(context.Background(), 5*time.Second)
		defer cn()
		_ = c.Call(q, "POST", "/jobs/"+id+"/fail", map[string]string{"message": message}, nil, grant)
	}
	fail := func(e error) (Status, error) {
		if parentCtx.Err() != nil {
			cancelRemote()
			return Status{}, ErrCancelled
		}
		failRemote(e)
		return Status{}, e
	}
	transferCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	paths, _ := DiscoverTransferPaths(transferCtx, c)
	if paths != nil {
		limit := workers
		if limit < 1 {
			limit = DefaultParallelFiles
		}
		// A shared budget covers chunks across all files and all interfaces.
		// Otherwise four large files could each create their own full worker set.
		paths.mu.Lock()
		paths.slots = make(chan struct{}, min(MaxParallelFiles, limit, max(1, c.Info.Parallel)))
		paths.mu.Unlock()
		c.BindTransferPaths(paths)
		defer func() {
			c.BindTransferPaths(nil)
			paths.Close()
		}()
	}
	var remoteMu sync.Mutex
	var remoteFailure error
	statusDone := make(chan struct{})
	go func() {
		defer close(statusDone)
		poll := func() bool {
			q, cn := context.WithTimeout(transferCtx, 3*time.Second)
			var state Status
			err := c.Call(q, "GET", "/jobs/"+id, nil, &state, "")
			cn()
			if err != nil {
				return false
			}
			control.Observe(state.PausedBy)
			if report != nil && state.Progress.Phase != "" {
				report(state.Progress)
			}
			if state.State == "failed" || state.State == "cancelled" || state.State == "rejected" || state.State == "expired" {
				if state.State == "cancelled" {
					remoteMu.Lock()
					remoteFailure = ErrCancelled
					remoteMu.Unlock()
					cancel()
					return true
				}
				message := state.Message
				if message == "" {
					message = "对端已结束传输"
				}
				remoteMu.Lock()
				remoteFailure = fmt.Errorf("%s", message)
				remoteMu.Unlock()
				cancel()
				return true
			}
			return false
		}
		_ = poll()
		ticker := time.NewTicker(500 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-transferCtx.Done():
				return
			case <-ticker.C:
				if poll() {
					return
				}
			}
		}
	}()
	remoteErr := func() error { remoteMu.Lock(); defer remoteMu.Unlock(); return remoteFailure }
	stopStatus := func() { cancel(); <-statusDone }
	defer stopStatus()
	if direction == "pull" {
		if e := control.Wait(transferCtx); e != nil {
			return fail(e)
		}
		if e := prepareBackup(transferCtx, root, p, filepath.Join(data, "backups", id), report, backup); e != nil {
			return fail(e)
		}
		if e := VerifyTarget(transferCtx, root, p, rules, false, cache, report); e != nil {
			return fail(e)
		}
		if e := createStage(data, root, id, p); e != nil {
			return fail(e)
		}
	}
	total := Summary(p).Bytes
	done := int64(0)
	started := time.Now()
	mu := sync.Mutex{}
	verified := map[string]string{}
	limit := throttle{}
	tick := func(n int64, name string) {
		mu.Lock()
		done = max(int64(0), min(total, done+n))
		value := Progress{Phase: "transfer", Done: done, Total: total, Path: name, Speed: float64(done) / max(.01, time.Since(started).Seconds())}
		mu.Unlock()
		if report != nil && limit.allow(value.Done == total) {
			report(value)
		}
	}
	type unit struct {
		actions []Action
		release func()
	}
	units := make(chan unit)
	ctx = transferCtx
	if workers < 1 {
		workers = DefaultParallelFiles
	}
	workers = min(MaxParallelFiles, workers, max(1, c.Info.Parallel))
	if paths != nil {
		paths.SetConcurrency(workers)
	}

	// transferOne is the isolated fallback used when a batch packet fails.
	// Re-sending the whole packet would repeat every already-good file and can
	// loop forever when one source/target entry is locked. File-level retries
	// bound the damage to the failing entry while the rest of the packet
	// completes.
	transferOne := func(action Action) error {
		if action.After == nil {
			return fmt.Errorf("批次文件无效：%s", action.Path)
		}
		attemptLimit := 3
		var last error
		for attempt := 0; attempt < attemptLimit; {
			if err := control.Wait(ctx); err != nil {
				return err
			}
			attemptCtx, releaseAttempt := control.attemptContext(ctx)
			var attemptMu sync.Mutex
			attemptBytes := int64(0)
			progress := func(n int64) {
				attemptMu.Lock()
				attemptBytes += n
				attemptMu.Unlock()
				tick(n, action.Path)
			}
			var err error
			if direction == "push" {
				err = c.Upload(attemptCtx, id, action.Path, root, *action.After, grant, action.After.SHA == nil, progress, paths)
			} else {
				stage, stageErr := StageDir(root, id)
				if stageErr != nil {
					err = stageErr
				} else {
					err = c.DownloadEntry(attemptCtx, id, action.Path, stage, action.After, grant, progress, paths)
					if err == nil {
						stageRoot, openErr := OpenSafeRoot(stage)
						if openErr != nil {
							err = openErr
						} else {
							stamp, stampErr := rootEntryIdentity(stageRoot, action.Path)
							stageRoot.Close()
							mu.Lock()
							p.Source[action.Path] = *action.After
							if stampErr == nil {
								verified[action.Path] = stamp
							}
							mu.Unlock()
						}
					}
				}
			}
			releaseAttempt()
			attemptMu.Lock()
			attempted := attemptBytes
			attemptMu.Unlock()
			if err == nil {
				return nil
			}
			if attempted > 0 {
				tick(-attempted, action.Path)
			}
			last = err
			if ctx.Err() != nil {
				return ContextError(ctx)
			}
			if control.PausedBy() != "" {
				continue
			}
			if !retryableTransferError(err) {
				return err
			}
			delay := time.Duration(attempt+1) * 250 * time.Millisecond
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return ContextError(ctx)
			case <-timer.C:
			}
			attempt++
		}
		return last
	}
	// A failed packet can contain thousands of files. Retrying that fallback
	// serially makes one bad entry hold up every other file in the packet, so
	// run the isolated file transfers through a small bounded worker set. The
	// shared fallback budget keeps a burst of failed packets from multiplying
	// the normal worker count, while each packet still makes progress in
	// parallel with its siblings.
	fallbackBudget := min(workers, max(2, workers/2))
	fallbackSlots := make(chan struct{}, max(1, fallbackBudget))
	transferIndividually := func(actions []Action) error {
		fallbackWorkers := min(len(actions), min(8, max(1, workers)))
		errs := runFallbackActions(ctx, actions, fallbackWorkers, fallbackSlots, transferOne)
		for _, err := range errs {
			if err != nil {
				return err
			}
		}
		return nil
	}

	wg := sync.WaitGroup{}
	var failure error
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for unit := range units {
				if ctx.Err() != nil {
					if unit.release != nil {
						unit.release()
					}
					continue
				}
				var e error
				largeTransfer := len(unit.actions) == 1 && unit.actions[0].Op == "copy" && unit.actions[0].After != nil && unit.actions[0].After.Size >= resumeLargeThreshold && c.Info.Capabilities["resume_large"]
				attemptLimit := 3
				if len(unit.actions) > 1 {
					// Do not replay a whole packet just because one entry in it
					// failed. The file-level fallback below isolates the failed
					// entry after the first packet error.
					attemptLimit = 1
				}
				if largeTransfer {
					attemptLimit = 20
				}
				deltaTried := false
			retry:
				for attempt := 0; attempt < attemptLimit; {
					if e = control.Wait(ctx); e != nil {
						break retry
					}
					attemptCtx, releaseAttempt := control.attemptContext(ctx)
					var attemptMu sync.Mutex
					attemptBytes := int64(0)
					progress := func(n int64) {
						attemptMu.Lock()
						attemptBytes += n
						attemptMu.Unlock()
						tick(n, unit.actions[len(unit.actions)-1].Path)
					}
					if len(unit.actions) > 1 {
						if direction == "pull" {
							e = c.BatchDownload(attemptCtx, id, root, unit.actions, grant, progress, paths)
							if e == nil {
								e = recordStagedActions(root, id, unit.actions, p, verified, &mu)
							}
						} else {
							e = c.Batch(attemptCtx, id, root, unit.actions, grant, c.Info.Capabilities["fast_send"] && unit.actions[0].After.SHA == nil, progress, paths)
						}
					} else {
						a := unit.actions[0]
						if direction == "push" {
							if !deltaTried && deltaEligible(c, a) {
								deltaTried = true
								signature, signatureErr := c.deltaSignature(attemptCtx, id, a.Path, grant)
								if signatureErr == nil {
									if deltaErr := c.uploadDelta(attemptCtx, data, id, a.Path, root, *a.After, *a.Before, signature, grant, progress, paths); deltaErr == nil {
										e = nil
									} else {
										e = c.Upload(attemptCtx, id, a.Path, root, *a.After, grant, a.After.SHA == nil, progress, paths)
									}
								} else {
									e = c.Upload(attemptCtx, id, a.Path, root, *a.After, grant, a.After.SHA == nil, progress, paths)
								}
							} else {
								e = c.Upload(attemptCtx, id, a.Path, root, *a.After, grant, a.After.SHA == nil, progress, paths)
							}
						} else {
							stage, _ := StageDir(root, id)
							if !deltaTried && deltaPullEligible(c, a) {
								deltaTried = true
								if deltaErr := c.downloadDelta(attemptCtx, id, a.Path, root, stage, a.After, *a.Before, grant, progress); deltaErr == nil {
									e = nil
								} else {
									e = c.DownloadEntry(attemptCtx, id, a.Path, stage, a.After, grant, progress, paths)
								}
							} else {
								e = c.DownloadEntry(attemptCtx, id, a.Path, stage, a.After, grant, progress, paths)
							}
							if e == nil {
								stageRoot, openErr := OpenSafeRoot(stage)
								if openErr != nil {
									e = openErr
								} else {
									stamp, stampErr := rootEntryIdentity(stageRoot, a.Path)
									stageRoot.Close()
									mu.Lock()
									p.Source[a.Path] = *a.After
									if stampErr == nil {
										verified[a.Path] = stamp
									}
									mu.Unlock()
								}
							}
						}
					}
					releaseAttempt()
					attemptMu.Lock()
					attemptedBytes := attemptBytes
					attemptMu.Unlock()
					if e == nil {
						break
					}
					if attemptedBytes > 0 {
						tick(-attemptedBytes, unit.actions[0].Path)
					}
					if ctx.Err() != nil {
						break
					}
					if control.PausedBy() != "" {
						if waitErr := control.Wait(ctx); waitErr != nil {
							e = waitErr
							break retry
						}
						continue
					}
					if errors.Is(e, ErrPaused) || strings.Contains(e.Error(), ErrPaused.Error()) {
						select {
						case <-ctx.Done():
							e = ContextError(ctx)
							break retry
						case <-time.After(250 * time.Millisecond):
						}
						continue
					}
					if !retryableTransferError(e) {
						break
					}
					delay := time.Duration(attempt+1) * 250 * time.Millisecond
					if largeTransfer {
						shift := min(attempt, 5)
						delay = min(30*time.Second, time.Second<<shift)
					}
					timer := time.NewTimer(delay)
					select {
					case <-ctx.Done():
						timer.Stop()
						break retry
					case <-timer.C:
					}
					attempt++
				}
				if e != nil && len(unit.actions) > 1 && ctx.Err() == nil && control.PausedBy() == "" {
					e = transferIndividually(unit.actions)
				}
				if e != nil {
					mu.Lock()
					if failure == nil {
						failure = e
						cancel()
					}
					mu.Unlock()
				}
				if unit.release != nil {
					unit.release()
				}
			}
		}()
	}
	batchVersion := batchVersionFor(c.Info.Capabilities)
	maxBatchFiles, maxBatchFileBytes := batchProfileFor(batchVersion).MaxFiles, batchProfileFor(batchVersion).MaxFileBytes
	canPack := direction == "push" && c.Info.Capabilities["batch_files"] ||
		direction == "pull" && c.Info.Capabilities["batch_download"]
	profile := batchProfileFor(batchVersion)
	var packs [][]Action
	singles := []Action{}
	if canPack {
		small := []Action{}
		for _, action := range p.Actions {
			if action.Op != "copy" || action.After == nil {
				continue
			}
			if action.After.Size > maxBatchFileBytes {
				singles = append(singles, action)
				continue
			}
			small = append(small, action)
		}
		groups := min(maxConcurrentBatchPacks, max(1, workers))
		packed, packedSingles := packBatchActions(small, maxBatchFiles, profile.PayloadBytes, profile.HeaderBytes, groups)
		packs = append(packs, packed...)
		singles = append(singles, packedSingles...)
	} else {
		for _, action := range p.Actions {
			if action.Op == "copy" && action.After != nil {
				singles = append(singles, action)
			}
		}
	}
	// Seed the packet window first, then use a dedicated single-file lane for
	// large files. The old code filled all packets before touching the singles,
	// which made the tail of a large tree wait behind every small-file packet
	// (and could starve completely when only one worker was configured).
	// Keeping a separate lane means a large file starts immediately and keeps
	// making progress while the packet queue drains.
	reserve := 0
	if len(packs) > 0 && len(singles) > 0 {
		reserve = min(max(1, workers/4), max(1, workers/2), len(singles))
	}
	packCap := min(maxConcurrentBatchPacks, max(1, workers-reserve))
	packSlots := make(chan struct{}, packCap)
	enqueue := func(u unit) bool {
		select {
		case units <- u:
			return true
		case <-ctx.Done():
			if u.release != nil {
				u.release()
			}
			return false
		}
	}
	sendPack := func(pack []Action) bool {
		select {
		case packSlots <- struct{}{}:
		case <-ctx.Done():
			return false
		}
		return enqueue(unit{actions: pack, release: func() { <-packSlots }})
	}
	singleSlots := make(chan struct{}, workers)
	if len(packs) > 0 {
		singleSlots = make(chan struct{}, reserve)
	} else if len(singles) > 0 {
		reserve = workers
		singleSlots = make(chan struct{}, reserve)
	}
	singleDone := make(chan struct{})
	singleIndex := 0
	if reserve > 0 {
		go func() {
			defer close(singleDone)
			for singleIndex < len(singles) {
				select {
				case singleSlots <- struct{}{}:
				case <-ctx.Done():
					return
				}
				action := singles[singleIndex]
				singleIndex++
				if !enqueue(unit{actions: []Action{action}, release: func() { <-singleSlots }}) {
					return
				}
			}
		}()
	} else {
		close(singleDone)
	}
	packIndex := 0
	for packIndex < len(packs) && packIndex < packCap {
		if !sendPack(packs[packIndex]) {
			break
		}
		packIndex++
	}
	for packIndex < len(packs) {
		if !sendPack(packs[packIndex]) {
			break
		}
		packIndex++
	}
	<-singleDone
	close(units)
	wg.Wait()
	if e := remoteErr(); e != nil {
		return Status{}, e
	}
	if failure != nil {
		return fail(failure)
	}
	if e := ContextError(ctx); e != nil {
		return fail(e)
	}
	tick(0, "")
	if direction == "pull" {
		if e := control.Wait(ctx); e != nil {
			return fail(e)
		}
		apply := p
		if applyPlan != nil {
			apply = *applyPlan
		}
		_, failures, e := ApplyWithBackupPartial(ctx, root, data, id, apply, rules, false, verified, cache, report, backup)
		if e != nil {
			return fail(e)
		}
		if e := remoteErr(); e != nil {
			return Status{}, e
		}
		for {
			if e = control.Wait(ctx); e != nil {
				return fail(e)
			}
			var result Status
			e = c.Call(ctx, "POST", "/jobs/"+id+"/finish", nil, &result, grant)
			if e == nil {
				break
			}
			q, cn := context.WithTimeout(ctx, 5*time.Second)
			var state Status
			statusErr := c.Call(q, "GET", "/jobs/"+id, nil, &state, "")
			cn()
			if statusErr == nil && state.State == "paused" {
				control.Observe(state.PausedBy)
				continue
			}
			if statusErr == nil && state.State == "complete" {
				break
			}
			if statusErr == nil && (state.State == "failed" || state.State == "cancelled" || state.State == "rejected" || state.State == "expired") {
				if state.State == "cancelled" {
					return Status{}, ErrCancelled
				}
				if state.Message != "" {
					return Status{}, fmt.Errorf("%s", state.Message)
				}
				return Status{}, ErrCancelled
			}
			return Status{State: "complete", Message: "本机已完成，对端回执未送达"}, nil
		}
		message := "同步完成"
		if backup {
			message += "，旧版本已保留"
		}
		if n := failureCount(failures); n > 0 {
			message += fmt.Sprintf("，%d 个文件未应用（可能被占用或无权限），可在历史页重试", n)
		}
		if n := len(p.Skipped); n > 0 {
			message += fmt.Sprintf("，跳过 %d 项链接/无效名称（未完全一致）", n)
		}
		return Status{State: "complete", Message: message}, nil
	}
	for {
		if e := control.Wait(ctx); e != nil {
			return fail(e)
		}
		var result Status
		e := c.Call(ctx, "POST", "/jobs/"+id+"/commit", nil, &result, grant)
		if e == nil {
			return result, nil
		}
		q, cn := context.WithTimeout(ctx, 5*time.Second)
		var state Status
		statusErr := c.Call(q, "GET", "/jobs/"+id, nil, &state, "")
		cn()
		if statusErr == nil {
			control.Observe(state.PausedBy)
			switch state.State {
			case "complete":
				return state, nil
			case "paused":
				continue
			case "failed", "cancelled", "rejected", "expired":
				if state.State == "cancelled" {
					return Status{}, ErrCancelled
				}
				if state.Message != "" {
					return Status{}, fmt.Errorf("%s", state.Message)
				}
				return Status{}, ErrCancelled
			}
		}
		if re := remoteErr(); re != nil {
			return Status{}, re
		}
		return fail(e)
	}
}
