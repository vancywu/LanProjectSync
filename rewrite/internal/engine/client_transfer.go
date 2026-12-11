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
	"sync/atomic"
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

// IsRetryableTransferError reports transport failures and in-flight conflicts
// that can succeed when the same idempotent operation is retried.
func IsRetryableTransferError(err error) bool {
	return retryableTransferError(err)
}

type Status struct {
	LocalApplied bool           `json:"-"`
	ID           string         `json:"id"`
	State        string         `json:"state"`
	Message      string         `json:"message"`
	Grant        string         `json:"grant"`
	PausedBy     string         `json:"paused_by"`
	AutoApproved bool           `json:"auto_approved"`
	InFlight     bool           `json:"in_flight"`
	Skip         []string       `json:"skip_paths"`
	CopyPaths    []string       `json:"copy_paths"`
	Results      []ActionResult `json:"results,omitempty"`
	Progress     Progress       `json:"apply_progress"`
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

// transferRequest 是一次受控传输的完整输入。
//
// 原来有 13 个位置参数，其中 root/data、direction/grant 两两相邻且都是字符串，
// 调用点写错顺序编译器也不会报错。改成具名字段后，含义写在调用点上。
type transferRequest struct {
	ctx       context.Context
	client    *Client
	id        string
	root      string
	data      string
	plan      Plan
	direction string
	grant     string
	rules     []string
	workers   int
	cache     *Cache
	control   *TransferControl
	report    Reporter
	options   []TransferOptions
}

// TransferControlled 保留原来的入口形状，内部转成 transferRequest。
// 存量调用点（app 层与测试）不必一起改，新增调用点建议直接用 transferRequest。
func TransferControlled(ctx context.Context, c *Client, id, root, data string, p Plan, direction, grant string, rules []string, workers int, cache *Cache, control *TransferControl, report Reporter, options ...TransferOptions) (Status, error) {
	return transferControlled(transferRequest{
		ctx: ctx, client: c, id: id, root: root, data: data, plan: p,
		direction: direction, grant: grant, rules: rules, workers: workers,
		cache: cache, control: control, report: report, options: options,
	})
}

func transferControlled(req transferRequest) (Status, error) {
	ctx, c, id, root, data := req.ctx, req.client, req.id, req.root, req.data
	p, direction, grant := req.plan, req.direction, req.grant
	rules, workers, cache := req.rules, req.workers, req.cache
	control, report, options := req.control, req.report, req.options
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
	var remoteMu sync.Mutex
	var remoteFailure error
	remoteErr := func() error { remoteMu.Lock(); defer remoteMu.Unlock(); return remoteFailure }
	fail := func(e error) (Status, error) {
		if parentCtx.Err() != nil {
			cancelRemote()
			return Status{}, ErrCancelled
		}
		if err := remoteErr(); err != nil {
			return Status{}, err
		}
		if errors.Is(e, ErrPeerDisconnected) {
			return Status{}, e
		}
		failRemote(e)
		return Status{}, e
	}
	transferCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	var paths *TransferPaths
	paths, _ = DiscoverTransferPaths(transferCtx, c)
	if paths != nil {
		limit := effectiveTransferWorkers(c, workers)
		// A shared budget covers chunks across all files and all interfaces.
		// Otherwise four large files could each create their own full worker set.
		paths.mu.Lock()
		paths.slots = make(chan struct{}, limit)
		paths.mu.Unlock()
		c.BindTransferPaths(paths)
		defer func() {
			c.BindTransferPaths(nil)
			paths.Close()
		}()
	}
	statusDone := pollRemoteStatus(transferCtx, c, id, control, report, cancel, &remoteMu, &remoteFailure)
	stopStatus := func() { cancel(); <-statusDone }
	defer stopStatus()
	if direction == "pull" {
		if e := control.Wait(transferCtx); e != nil {
			return fail(e)
		}
		if e := prepareBackup(transferCtx, root, p, filepath.Join(data, "backups", id), report, backup); e != nil {
			return fail(e)
		}
		// Apply re-reads and verifies every target immediately before writing it.
		// A separate full-tree VerifyTarget pass here duplicated that walk.
		if e := createStage(data, root, id, p); e != nil {
			return fail(e)
		}
	}
	total := Summary(p).Bytes
	mu := sync.Mutex{}
	verified := map[string]string{}
	tracker := &atomicTransferProgress{
		total:   total,
		started: time.Now(),
		paths:   paths,
		report:  report,
	}
	tick := tracker.tick
	units := make(chan transferUnit)
	ctx = transferCtx
	workers = effectiveTransferWorkers(c, workers)
	if paths != nil {
		paths.SetConcurrency(workers)
	}

	// transferOne is the isolated fallback used when a batch packet fails.
	// Re-sending the whole packet would repeat every already-good file and can
	// loop forever when one source/target entry is locked. File-level retries
	// bound the damage to the failing entry while the rest of the packet
	// completes.
	record := func(path string, after Entry, stamp string) {
		mu.Lock()
		p.Source[path] = after
		if stamp != "" {
			verified[path] = stamp
		}
		mu.Unlock()
	}
	transferOne := func(action Action) error {
		return transferSingle(ctx, c, id, root, direction, grant, action, control, paths, tick, record)
	}
	// A failed packet can contain thousands of files. Retrying that fallback
	// serially makes one bad entry hold up every other file in the packet, so
	// run the isolated file transfers through a small bounded worker set. The
	// shared fallback budget keeps a burst of failed packets from multiplying
	// the normal worker count, while each packet still makes progress in
	// parallel with its siblings.
	failures := map[string]ActionResult{}
	failedCopy := map[string]bool{}
	recordFailure := func(path, op, message string) {
		if len(message) > 512 {
			message = message[:512]
		}
		mu.Lock()
		failures[path] = ActionResult{Path: path, Op: op, State: ResultFailed, Message: message}
		if op == "copy" {
			failedCopy[path] = true
		}
		mu.Unlock()
	}
	fallbackBudget := min(workers, max(2, workers/2))
	fallbackSlots := make(chan struct{}, max(1, fallbackBudget))
	transferIndividually := func(actions []Action) error {
		fallbackWorkers := min(len(actions), min(8, max(1, workers)))
		errs := runFallbackActions(ctx, actions, fallbackWorkers, fallbackSlots, transferOne)
		for index, err := range errs {
			if err == nil {
				continue
			}
			if fatalTransferError(err, ctx) {
				return err
			}
			recordFailure(actions[index].Path, actions[index].Op, err.Error())
		}
		return nil
	}

	wg := sync.WaitGroup{}
	var failure error
	worker := &transferWorker{ctx: ctx, c: c, id: id, root: root, data: data, direction: direction, grant: grant, paths: paths, control: control, p: p, verified: verified, tick: tick, fallback: transferIndividually, recordFailure: recordFailure, mu: &mu, failure: &failure, cancel: cancel}
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			worker.run(units)
		}()
	}
	produceUnits(ctx, c, p, direction, workers, units)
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
	if direction == "pull" && keepStage && len(failedCopy) > 0 {
		return fail(fmt.Errorf("仍有 %d 个文件未传完，已保留暂存文件，可继续传输", len(failedCopy)))
	}
	// Every unit completed successfully. Make the terminal transfer event
	// authoritative: retry refunds and integer scaling can leave the running
	// byte counter a little short, and a final "99%" event must not survive
	// into the commit/apply phase.
	missing := total - tracker.done.Load()
	tick(missing, "")
	applyBase := p
	if applyPlan != nil {
		applyBase = *applyPlan
	}
	if len(failedCopy) > 0 {
		applyBase = filterTransferPlan(applyBase, failedCopy)
		applyBase.NoBulk = true
	}
	finish := &transferFinish{ctx: ctx, c: c, id: id, root: root, data: data, grant: grant, control: control, plan: p, applyPlan: &applyBase, rules: rules, cache: cache, report: report, backup: backup, verified: verified, failures: failures, failedCopy: failedCopy, fail: fail, remoteErr: remoteErr}
	if direction == "pull" {
		return finish.pull()
	}
	if report != nil {
		report(Progress{Phase: "apply-wait"})
	}
	status, e := finish.push()
	// pollRemoteStatus may have stopped on its last in-flight (pre-completion)
	// poll. The commit response carries the receiver's final apply progress,
	// so relay it explicitly instead of leaving the sender at 99%.
	if e == nil && report != nil && status.Progress.Phase != "" {
		report(status.Progress)
	}
	return status, e
}

// pollRemoteStatus 在后台每 500ms 拉一次对端作业状态；对端失败或取消时
// 记下原因并取消本地传输。返回的 channel 在轮询 goroutine 退出后关闭。
func pollRemoteStatus(ctx context.Context, c *Client, id string, control *TransferControl, report Reporter, cancel context.CancelFunc, mu *sync.Mutex, failure *error) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		poll := func() bool {
			q, cn := context.WithTimeout(ctx, 3*time.Second)
			var state Status
			err := c.Call(q, "GET", "/jobs/"+id, nil, &state, "")
			cn()
			if err != nil && !errors.Is(err, ErrPeerDisconnected) {
				return false
			}
			if err == nil {
				control.Observe(state.PausedBy)
				if report != nil && (state.State == "applying" || state.Progress.Phase == "verify" || state.Progress.Phase == "apply") {
					report(state.Progress)
				}
				switch state.State {
				case "cancelled":
					err = ErrCancelled
				case "failed", "rejected", "expired", "interrupted":
					message := state.Message
					if message == "" {
						message = "对端已结束传输"
					}
					err = errors.New(message)
				default:
					return false
				}
			}
			mu.Lock()
			*failure = err
			mu.Unlock()
			cancel()
			return true
		}
		_ = poll()
		ticker := time.NewTicker(500 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if poll() {
					return
				}
			}
		}
	}()
	return done
}

var stateRetryDelays = []time.Duration{
	250 * time.Millisecond,
	500 * time.Millisecond,
	1 * time.Second,
	1500 * time.Millisecond,
	2 * time.Second,
	2 * time.Second,
	3 * time.Second,
	3 * time.Second,
}

// transferSingle 单独传输一个文件，供批次失败后的文件级回退使用。
func transferSingle(ctx context.Context, c *Client, id, root, direction, grant string, action Action, control *TransferControl, paths *TransferPaths, tick func(int64, string), record func(string, Entry, string)) error {
	if action.After == nil {
		return fmt.Errorf("批次文件无效：%s", action.Path)
	}
	attemptLimit := 3
	stateAttempt := 0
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
						if stampErr != nil {
							stamp = ""
						}
						record(action.Path, *action.After, stamp)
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
		if transferStateRetry(err) && stateAttempt < len(stateRetryDelays) {
			delay := stateRetryDelays[stateAttempt]
			stateAttempt++
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return ContextError(ctx)
			case <-timer.C:
			}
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

// transferUnit 是工作协程从生产者那里领取的一个传输单元。
type transferUnit struct {
	actions []Action
	release func()
}

// transferWorker 把原来内嵌在 transferControlled 里的工作协程搬了出来；
// 共享状态通过指针字段回指，语义与原闭包一致。
type transferWorker struct {
	ctx           context.Context
	c             *Client
	id            string
	root          string
	data          string
	direction     string
	grant         string
	paths         *TransferPaths
	control       *TransferControl
	p             Plan
	verified      map[string]string
	tick          func(int64, string)
	fallback      func([]Action) error
	mu            *sync.Mutex
	failure       *error
	cancel        context.CancelFunc
	recordFailure func(string, string, string)
}

func (w *transferWorker) run(units <-chan transferUnit) {
	for unit := range units {
		if w.ctx.Err() != nil {
			if unit.release != nil {
				unit.release()
			}
			continue
		}
		var e error
		largeTransfer := len(unit.actions) == 1 && unit.actions[0].Op == "copy" && unit.actions[0].After != nil && unit.actions[0].After.Size >= resumeLargeThreshold && w.c.Info.Capabilities["resume_large"]
		attemptLimit := 3
		if len(unit.actions) > 1 {
			// Retry transient transport glitches once as a whole batch before falling
			// back to single-file transfers; permanent per-file errors still isolate
			// immediately on attempt 0.
			attemptLimit = 2
		}
		if largeTransfer {
			attemptLimit = 20
		}
		deltaTried := false
		stateAttempt := 0
	retry:
		for attempt := 0; attempt < attemptLimit; {
			if e = w.control.Wait(w.ctx); e != nil {
				break retry
			}
			attemptCtx, releaseAttempt := w.control.attemptContext(w.ctx)
			var attemptMu sync.Mutex
			attemptBytes := int64(0)
			progress := func(n int64) {
				attemptMu.Lock()
				attemptBytes += n
				attemptMu.Unlock()
				w.tick(n, unit.actions[len(unit.actions)-1].Path)
			}
			if len(unit.actions) > 1 {
				if w.direction == "pull" {
					e = w.c.BatchDownload(attemptCtx, w.id, w.root, unit.actions, w.grant, progress, w.paths)
					if e == nil {
						e = recordStagedActions(w.root, w.id, unit.actions, w.p, w.verified, w.mu)
					}
				} else {
					e = w.c.Batch(attemptCtx, w.id, w.root, unit.actions, w.grant, w.c.Info.Capabilities["fast_send"] && unit.actions[0].After.SHA == nil, progress, w.paths)
					var sourceFailures *batchSourceFailures
					if errors.As(e, &sourceFailures) {
						for _, file := range sourceFailures.files {
							w.recordFailure(file.Path, file.Op, file.Message)
						}
						e = nil
					}
				}
			} else {
				a := unit.actions[0]
				if w.direction == "push" {
					if !deltaTried && deltaEligible(w.c, a) {
						deltaTried = true
						signature, signatureErr := w.c.deltaSignature(attemptCtx, w.id, a.Path, w.grant)
						if signatureErr == nil {
							if deltaErr := w.c.uploadDelta(attemptCtx, w.data, w.id, a.Path, w.root, *a.After, *a.Before, signature, w.grant, progress, w.paths); deltaErr == nil {
								e = nil
							} else {
								e = w.c.Upload(attemptCtx, w.id, a.Path, w.root, *a.After, w.grant, a.After.SHA == nil, progress, w.paths)
							}
						} else {
							e = w.c.Upload(attemptCtx, w.id, a.Path, w.root, *a.After, w.grant, a.After.SHA == nil, progress, w.paths)
						}
					} else {
						e = w.c.Upload(attemptCtx, w.id, a.Path, w.root, *a.After, w.grant, a.After.SHA == nil, progress, w.paths)
					}
				} else {
					stage, _ := StageDir(w.root, w.id)
					if !deltaTried && deltaPullEligible(w.c, a) {
						deltaTried = true
						if deltaErr := w.c.downloadDelta(attemptCtx, w.id, a.Path, w.root, stage, a.After, *a.Before, w.grant, progress); deltaErr == nil {
							e = nil
						} else {
							e = w.c.DownloadEntry(attemptCtx, w.id, a.Path, stage, a.After, w.grant, progress, w.paths)
						}
					} else {
						e = w.c.DownloadEntry(attemptCtx, w.id, a.Path, stage, a.After, w.grant, progress, w.paths)
					}
					if e == nil {
						stageRoot, openErr := OpenSafeRoot(stage)
						if openErr != nil {
							e = openErr
						} else {
							stamp, stampErr := rootEntryIdentity(stageRoot, a.Path)
							stageRoot.Close()
							w.mu.Lock()
							w.p.Source[a.Path] = *a.After
							if stampErr == nil {
								w.verified[a.Path] = stamp
							}
							w.mu.Unlock()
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
				w.tick(-attemptedBytes, unit.actions[0].Path)
			}
			if w.ctx.Err() != nil {
				break
			}
			if w.control.PausedBy() != "" {
				if waitErr := w.control.Wait(w.ctx); waitErr != nil {
					e = waitErr
					break retry
				}
				continue
			}
			if errors.Is(e, ErrPaused) || strings.Contains(e.Error(), ErrPaused.Error()) {
				select {
				case <-w.ctx.Done():
					e = ContextError(w.ctx)
					break retry
				case <-time.After(250 * time.Millisecond):
				}
				continue
			}
			if transferStateRetry(e) && stateAttempt < len(stateRetryDelays) {
				delay := stateRetryDelays[stateAttempt]
				stateAttempt++
				timer := time.NewTimer(delay)
				select {
				case <-w.ctx.Done():
					timer.Stop()
					e = ContextError(w.ctx)
					break retry
				case <-timer.C:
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
			case <-w.ctx.Done():
				timer.Stop()
				break retry
			case <-timer.C:
			}
			attempt++
		}
		if e != nil && len(unit.actions) > 1 && w.ctx.Err() == nil && w.control.PausedBy() == "" {
			e = w.fallback(unit.actions)
		}
		if e != nil {
			if fatalTransferError(e, w.ctx) {
				w.mu.Lock()
				if *w.failure == nil {
					*w.failure = e
					w.cancel()
				}
				w.mu.Unlock()
			} else {
				for _, action := range unit.actions {
					w.recordFailure(action.Path, action.Op, e.Error())
				}
			}
		}
		if unit.release != nil {
			unit.release()
		}
	}
}

// produceUnits 把计划拆成批次包与单文件，交给工作协程消费；返回时 units 已关闭。
func produceUnits(ctx context.Context, c *Client, p Plan, direction string, workers int, units chan transferUnit) {
	batchVersion := batchVersionFor(c.Info.Capabilities)
	profile := batchProfileFor(batchVersion)
	// The receiver accepts larger legacy packets, but many tiny files are
	// limited by staging work even when they fit within the byte budget.
	maxBatchFiles := min(512, profile.MaxFiles)
	canPack := direction == "push" && c.Info.Capabilities["batch_files"] ||
		direction == "pull" && c.Info.Capabilities["batch_download"]
	var packs [][]Action
	singles := []Action{}
	if canPack {
		small := []Action{}
		for _, action := range p.Actions {
			if action.Op != "copy" || action.After == nil {
				continue
			}
			if action.After.Size > profile.MaxFileBytes {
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
	enqueue := func(u transferUnit) bool {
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
		return enqueue(transferUnit{actions: pack, release: func() { <-packSlots }})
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
				if !enqueue(transferUnit{actions: []Action{action}, release: func() { <-singleSlots }}) {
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
}

// transferFinish 负责提交/收尾阶段：拉取侧落盘并回执，推送侧提交作业。
type transferFinish struct {
	ctx        context.Context
	c          *Client
	id         string
	root       string
	data       string
	grant      string
	control    *TransferControl
	plan       Plan
	applyPlan  *Plan
	rules      []string
	cache      *Cache
	report     Reporter
	backup     bool
	verified   map[string]string
	failures   map[string]ActionResult
	failedCopy map[string]bool
	fail       func(error) (Status, error)
	remoteErr  func() error
}

func waitTransferRetry(ctx context.Context) error {
	timer := time.NewTimer(time.Second)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ContextError(ctx)
	case <-timer.C:
		return nil
	}
}

func (f *transferFinish) pull() (Status, error) {
	if e := f.control.Wait(f.ctx); e != nil {
		return f.fail(e)
	}
	apply := f.plan
	if f.applyPlan != nil {
		apply = *f.applyPlan
	}
	_, failures, e := ApplyWithBackupPartial(f.ctx, f.root, f.data, f.id, apply, f.rules, false, f.verified, f.cache, f.report, f.backup)
	if e != nil {
		return f.fail(e)
	}
	results := mergeApplyResults(f.failures, failures)
	message := "同步完成"
	if f.backup {
		message += "，旧版本已保留"
	}
	if n := failureCount(failures); n > 0 {
		message += fmt.Sprintf("，%d 个文件未应用（可能被占用或无权限），可在历史页重试", n)
	}
	if n := changedCount(failures); n > 0 {
		message += fmt.Sprintf("，%d 个文件在应用前已被修改，已跳过（未覆盖你的改动）", n)
	}
	if n := len(f.plan.Skipped); n > 0 {
		message += fmt.Sprintf("，跳过 %d 项链接/无效名称（未完全一致）", n)
	}
	result := Status{LocalApplied: true, Message: message, Results: nonOKResults(results)}
	if e := f.remoteErr(); e != nil {
		return result, e
	}
	if e := f.finishPull(); e != nil {
		return result, e
	}
	result.State = "complete"
	return result, nil
}

func (f *transferFinish) finishPull() error {
	finished := false
	for !finished {
		if e := f.control.Wait(f.ctx); e != nil {
			_, failErr := f.fail(e)
			return failErr
		}
		e := f.postCompletion("finish", nil, nil)
		if e == nil {
			finished = true
			break
		}
		lastErr := e
		deadline := time.Now().Add(45 * time.Second)
		paused := false
		for time.Now().Before(deadline) {
			if err := ContextError(f.ctx); err != nil {
				_, failErr := f.fail(err)
				return failErr
			}
			q, cn := context.WithTimeout(f.ctx, 5*time.Second)
			var state Status
			statusErr := f.c.Call(q, "GET", "/jobs/"+f.id, nil, &state, "")
			cn()
			if statusErr == nil {
				f.control.Observe(state.PausedBy)
				switch state.State {
				case "complete":
					finished = true
				case "paused":
					paused = true
				case "failed", "cancelled", "rejected", "expired":
					if state.State == "cancelled" {
						return ErrCancelled
					}
					if state.Message != "" {
						return fmt.Errorf("%s", state.Message)
					}
					return ErrCancelled
				case "approved", "transferring":
					retryErr := f.postCompletion("finish", nil, nil)
					if retryErr == nil {
						finished = true
					} else {
						if !retryableTransferError(retryErr) {
							_, failErr := f.fail(retryErr)
							return failErr
						}
						lastErr = retryErr
					}
				case "applying":
					deadline = time.Now().Add(45 * time.Second)
				default:
					return fmt.Errorf("无法确认对端接收状态：%s", state.State)
				}
			} else if !retryableTransferError(statusErr) {
				return fmt.Errorf("无法确认对端接收状态：%w", statusErr)
			} else {
				lastErr = statusErr
			}
			if finished || paused {
				break
			}
			if err := waitTransferRetry(f.ctx); err != nil {
				_, failErr := f.fail(err)
				return failErr
			}
		}
		if paused {
			continue
		}
		if !finished {
			if re := f.remoteErr(); re != nil {
				return re
			}
			return fmt.Errorf("无法确认对端完成回执：%w", lastErr)
		}
	}
	return nil
}

// Bound the first reply wait so a lost commit response can be resolved by polling job status.
func (f *transferFinish) postCompletion(action string, body, out any) error {
	ctx, cancel := context.WithTimeout(f.ctx, 15*time.Second)
	defer cancel()
	return f.c.Call(ctx, "POST", "/jobs/"+f.id+"/"+action, body, out, f.grant)
}

func (f *transferFinish) push() (Status, error) {
	var commit any
	if f.c.Info.Capabilities["commit_skip_bitmap"] && len(f.failedCopy) > 0 {
		copyCount, skipBits := encodeSkippedCopies(f.plan, f.failedCopy)
		commit = map[string]any{"copy_count": copyCount, "skip_bits": skipBits}
	} else {
		skip := make([]string, 0, len(f.failedCopy))
		for path := range f.failedCopy {
			skip = append(skip, path)
		}
		commit = map[string]any{"skip": skip}
	}
	for {
		if e := f.control.Wait(f.ctx); e != nil {
			return f.fail(e)
		}
		var result Status
		e := f.postCompletion("commit", commit, &result)
		if e == nil {
			result.Results = mergeResultLists(f.failures, result.Results)
			return result, nil
		}
		lastErr := e
		deadline := time.Now().Add(45 * time.Second)
		paused := false
		for time.Now().Before(deadline) {
			if err := ContextError(f.ctx); err != nil {
				return f.fail(err)
			}
			q, cn := context.WithTimeout(f.ctx, 5*time.Second)
			var state Status
			statusErr := f.c.Call(q, "GET", "/jobs/"+f.id, nil, &state, "")
			cn()
			if statusErr == nil {
				f.control.Observe(state.PausedBy)
				switch state.State {
				case "complete":
					state.Results = mergeResultLists(f.failures, state.Results)
					return state, nil
				case "paused":
					paused = true
				case "failed", "cancelled", "rejected", "expired":
					if state.State == "cancelled" {
						return Status{}, ErrCancelled
					}
					if state.Message != "" {
						return Status{}, fmt.Errorf("%s", state.Message)
					}
					return Status{}, ErrCancelled
				case "applying":
					deadline = time.Now().Add(45 * time.Second)
				case "approved", "transferring":
					var retryResult Status
					if retryErr := f.postCompletion("commit", commit, &retryResult); retryErr == nil {
						retryResult.Results = mergeResultLists(f.failures, retryResult.Results)
						return retryResult, nil
					} else {
						if !retryableTransferError(retryErr) {
							return f.fail(retryErr)
						}
						lastErr = retryErr
					}
				case "interrupted":
					if state.Message != "" {
						return Status{}, fmt.Errorf("%s", state.Message)
					}
					return Status{}, fmt.Errorf("对端已保存传输进度，请重新续传")
				default:
					return Status{}, fmt.Errorf("无法确认对端应用状态：%s", state.State)
				}
			} else if !retryableTransferError(statusErr) {
				return Status{}, fmt.Errorf("无法确认对端应用状态：%w", statusErr)
			} else {
				lastErr = statusErr
			}
			if paused {
				break
			}
			if err := waitTransferRetry(f.ctx); err != nil {
				return f.fail(err)
			}
		}
		if paused {
			continue
		}
		if re := f.remoteErr(); re != nil {
			return Status{}, re
		}
		return Status{}, fmt.Errorf("无法确认对端应用结果：%w", lastErr)
	}
}

func effectiveTransferWorkers(c *Client, workers int) int {
	if workers < 1 {
		workers = DefaultParallelFiles
	}
	maxWorkers := MaxParallelFiles
	if c != nil && c.UsesOverlay() {
		maxWorkers = overlayMaxConcurrency
	}
	parallel := 1
	if c != nil {
		parallel = max(1, c.Info.Parallel)
	}
	return min(maxWorkers, workers, parallel)
}

const transferSpeedWindow = 2500 * time.Millisecond

type transferSpeedSample struct {
	at    time.Time
	bytes int64
}

type atomicTransferProgress struct {
	done        atomic.Int64
	displayDone atomic.Int64
	wireBytes   atomic.Int64
	total       int64
	started     time.Time
	limit       throttle
	paths       *TransferPaths
	report      func(Progress)
	speedMu     sync.Mutex
	samples     []transferSpeedSample
}

func (p *atomicTransferProgress) windowSpeed(now time.Time, curBytes int64) float64 {
	p.speedMu.Lock()
	defer p.speedMu.Unlock()
	p.samples = append(p.samples, transferSpeedSample{at: now, bytes: curBytes})
	cutoff := now.Add(-transferSpeedWindow)
	drop := 0
	for drop+1 < len(p.samples) && p.samples[drop+1].at.Before(cutoff) {
		drop++
	}
	if drop > 0 {
		copy(p.samples, p.samples[drop:])
		p.samples = p.samples[:len(p.samples)-drop]
	}
	anchor := p.samples[0]
	if dt := now.Sub(anchor.at).Seconds(); dt >= 0.2 && curBytes >= anchor.bytes {
		return float64(curBytes-anchor.bytes) / dt
	}
	return float64(curBytes) / max(.05, now.Sub(p.started).Seconds())
}

func (p *atomicTransferProgress) tick(n int64, name string) {
	if n > 0 {
		p.wireBytes.Add(n)
	}
	var cur int64
	for {
		prev := p.done.Load()
		next := max(int64(0), min(p.total, prev+n))
		if p.done.CompareAndSwap(prev, next) {
			cur = next
			break
		}
	}
	var display int64
	for {
		peak := p.displayDone.Load()
		if cur <= peak {
			display = peak
			break
		}
		if p.displayDone.CompareAndSwap(peak, cur) {
			display = cur
			break
		}
	}
	if p.report != nil && p.limit.allow(display == p.total) {
		now := time.Now()
		value := Progress{
			Phase: "transfer",
			Done:  display,
			Total: p.total,
			Path:  name,
			Speed: p.windowSpeed(now, p.wireBytes.Load()),
		}
		if p.paths != nil {
			value.Scheduling = p.paths.Scheduling()
		}
		p.report(value)
	}
}
