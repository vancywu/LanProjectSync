package engine

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

func Apply(ctx context.Context, root, data, id string, p Plan, rules []string, standalone bool, verified map[string]string, cache *Cache, report Reporter) (string, error) {
	return ApplyWithBackup(ctx, root, data, id, p, rules, standalone, verified, cache, report, true)
}

// Disabled backups use same-volume renames for temporary rollback.
func ApplyWithBackup(ctx context.Context, root, data, id string, p Plan, rules []string, standalone bool, verified map[string]string, cache *Cache, report Reporter, backup bool) (string, error) {
	return applyWithBackup(applyOptions{
		ctx: ctx, root: root, data: data, id: id, plan: p,
		rules: rules, standalone: standalone, verified: verified, report: report, backup: backup,
	})
}

// ApplyWithBackupPartial applies every action it can and returns the files
// that remain blocked by a sharing violation or permission error. Unlike the
// strict variants, a blocked target does not roll back already-applied files;
// its staged file is kept for a later RetryApply.
func ApplyWithBackupPartial(ctx context.Context, root, data, id string, p Plan, rules []string, standalone bool, verified map[string]string, cache *Cache, report Reporter, backup bool) (string, []ApplyFailure, error) {
	failures := []ApplyFailure{}
	record, err := applyWithBackup(applyOptions{
		ctx: ctx, root: root, data: data, id: id, plan: p,
		rules: rules, standalone: standalone, verified: verified, report: report, backup: backup,
		failures: &failures,
	})
	return record, failures, err
}

// applyOptions 描述一次落盘。原来这里是 11 个位置参数，其中
// standalone / backup 两个 bool 紧挨着调用点极难读，改为具名字段。
type applyOptions struct {
	ctx         context.Context
	root        string
	data        string
	id          string
	stageID     string
	retryBackup bool
	plan        Plan
	rules       []string
	standalone  bool
	verified    map[string]string
	report      Reporter
	backup      bool
	failures    *[]ApplyFailure
}

// applyRun 是一次“已批准计划”的执行上下文。
//
// 这些字段原先都是 applyWithBackup 的局部变量，被一个 350 行的闭包捕获；
// 抽成结构体之后，applyWithBackup 只管准备与收尾，事务主体可以单独阅读，
// 也不会再长出第二个巨型闭包。
type applyRun struct {
	ctx       context.Context
	plan      *Plan
	journal   *Journal
	record    string
	folder    string
	stream    *os.File
	projectFS *os.Root
	stageFS   *os.Root
	oldFS     *os.Root
	stageRoot string
	stageDir  string
	rollback  string
	throttle  *throttle
	report    Reporter
	retries   *retryBudget
	partial   bool
	backup    bool
	failures  []ApplyFailure
	applied   int
}

// execute 落地计划：先把这一组的意图写进日志，再逐个执行；返回第一个不可
// 继续的错误，由调用方决定回滚。r.applied 与 r.failures 是输出。
// executeBulk 处理“整目录换入”的快速路径：暂存区已经是完整目录，校验后
// 一次性重命名到位。handled=false 表示这不是 bulk 计划。
func (r *applyRun) executeBulk() (bool, error) {
	if r.journal.Bulk == "" {
		return false, nil
	}
	var e error
	for i, a := range r.plan.Actions {
		if e := ContextError(r.ctx); e != nil {
			return true, e
		}
		switch a.Op {
		case "delete":
			// A mirror delete has no staged replacement: the entry is simply
			// omitted from the desired tree before the bulk swap. It still
			// counts as one completed action below. Skipping it (as the old
			// continue did) left the last apply event short of len(actions),
			// so the UI froze just below 100% until the swap finished.
		case "mkdir":
			local, err := RootName(a.Path)
			if err != nil {
				return true, err
			}
			if e = asUser(func() error { return r.stageFS.MkdirAll(local, 0700) }); e != nil {
				return true, e
			}
		}
		if r.throttle.allow(i+1 == len(r.plan.Actions)) {
			Report(r.report, "apply", int64(i+1), int64(len(r.plan.Actions)), a.Path)
		}
	}
	bulkExpected := r.plan.Source
	fallbackBulk := func() (bool, error) {
		r.journal.Bulk = ""
		r.journal.BulkSwap = false
		r.journal.BulkIdentity = ""
		r.journal.BulkOldIdentity = ""
		if err := AtomicJSON(r.record, *r.journal); err != nil {
			return true, err
		}
		return false, nil
	}
	if r.journal.BulkSwap {
		desired, ok := bulkSwapDesired(*r.plan, r.journal.Bulk)
		if !ok {
			return true, fmt.Errorf("接收目录与批准内容不一致")
		}
		if e = prepareBulkSwapStage(r.ctx, r.projectFS, r.stageFS, r.stageRoot, *r.plan, desired); e != nil {
			if errors.Is(e, errBulkSwapOutOfDate) {
				return fallbackBulk()
			}
			return true, e
		}
		bulkExpected = desired
	}
	bulkRoot, e := r.stageFS.OpenRoot(filepath.FromSlash(r.journal.Bulk))
	if e != nil {
		return true, e
	}
	children, _, e := scanAt(r.ctx, bulkRoot, r.journal.Bulk, filepath.Join(r.stageDir, filepath.FromSlash(r.journal.Bulk)), nil, true, 16, nil, nil)
	bulkRoot.Close()
	if e != nil {
		return true, e
	}
	actual := Manifest{r.journal.Bulk: Entry{Kind: "dir"}}
	for name, entry := range children {
		actual[name] = entry
	}
	if len(actual) != len(bulkExpected) {
		return true, fmt.Errorf("暂存目录含未获批内容")
	}
	for name, v := range actual {
		expected, ok := bulkExpected[name]
		if !ok || v.Kind != expected.Kind || v.Kind == "file" && v.Size != expected.Size {
			return true, fmt.Errorf("暂存目录与批准内容不一致")
		}
	}
	from, e := RootName(filepath.ToSlash(filepath.Join(r.stageRoot, filepath.FromSlash(r.journal.Bulk))))
	if e != nil {
		return true, e
	}
	to, e := RootName(r.journal.Bulk)
	if e != nil {
		return true, e
	}
	if !r.journal.BulkSwap {
		if _, e = r.projectFS.Lstat(to); !os.IsNotExist(e) {
			return true, fmt.Errorf("接收目录已出现，请重新申请")
		}
	}
	stageInfo, e := r.projectFS.Stat(from)
	if e != nil {
		return true, e
	}
	stageFile, e := r.projectFS.Open(from)
	if e != nil {
		return true, e
	}
	r.journal.BulkIdentity = objectIdentityFromFile(stageFile, stageInfo)
	stageFile.Close()
	if r.journal.BulkSwap {
		if e = commitBulkSwap(r.ctx, r.projectFS, r.stageFS, r.stageRoot, r.journal.Bulk, *r.plan, r.journal, r.record, filepath.Join(r.folder, "operations.jsonl")); e != nil {
			if errors.Is(e, errBulkSwapOutOfDate) {
				return fallbackBulk()
			}
			return true, e
		}
		r.applied = len(r.plan.Actions)
		return true, nil
	}
	if e = AtomicJSON(r.record, *r.journal); e != nil {
		return true, e
	}
	if _, e = r.stream.WriteString(`{"action":-1,"parents":[]}` + "\n"); e != nil {
		return true, e
	}
	if e = r.stream.Sync(); e != nil {
		return true, e
	}
	if e = asUser(func() error { return renameRoot(r.projectFS, from, to) }); e != nil {
		return true, e
	}
	r.applied = len(r.plan.Actions)
	return true, nil
}

// persistIntents 把一组的意图先落盘，再返回目标路径。进程若在本组中途
// 退出，恢复逻辑可以凭这些意图安全回滚尚未执行的动作。检查后又被修改的
// 目标不写入意图（也不会被应用），只记录为未应用，交给完成信息汇报。
func (r *applyRun) persistIntents(start, size int, journalWriter *bufio.Writer, folders *transferFolder, promoted []bool) (map[int]string, int, error) {
	var e error
	end := min(start+size, len(r.plan.Actions))
	intents := make([]Intent, 0, end-start)
	toNames := map[int]string{}
	parentMissing := map[string]bool{}
	// Persist all intents before mutating this group. If the process exits
	// mid-group, recovery can safely restore actions that were not reached.
	for i := start; i < end; i++ {
		if e := ContextError(r.ctx); e != nil {
			return nil, 0, e
		}
		if promoted != nil && promoted[i] {
			continue
		}
		a := r.plan.Actions[i]
		folder, leaf, currentErr := folders.file(a.Path, false)
		var current *Entry
		if currentErr == nil {
			current, currentErr = CurrentMetadataFastAt(folder, leaf)
		}
		parentNotDir := isNotDirectoryError(currentErr)
		if currentErr != nil && !os.IsNotExist(currentErr) && !parentNotDir {
			return nil, 0, currentErr
		}
		var same bool
		var compareErr error
		if parentNotDir {
			same = false
		} else {
			same, compareErr = currentMatchesPlan(r.ctx, folder, leaf, current, a.Before, r.plan.Quick)
		}
		if compareErr != nil {
			return nil, 0, compareErr
		}
		if !same {
			if a.Op == "delete" && current == nil {
				// 目标已不存在，删除目标已经达成，不属于“应用前变化”。
				continue
			}
			if !r.partial {
				return nil, 0, fmt.Errorf("应用前文件已变化：%s", a.Path)
			}
			r.failures = append(r.failures, ApplyFailure{Path: a.Path, Op: a.Op, Error: "应用前文件已变化，已跳过", Changed: true})
			continue
		}
		to, nameErr := RootName(a.Path)
		if nameErr != nil {
			return nil, 0, nameErr
		}
		parents := []string{}
		if a.Op == "copy" || a.Op == "mkdir" {
			for parent := path.Dir(a.Path); parent != "."; parent = path.Dir(parent) {
				if missing, known := parentMissing[parent]; known {
					if missing {
						parents = append(parents, parent)
					}
					continue
				}
				local, pathErr := RootName(parent)
				if pathErr != nil {
					return nil, 0, pathErr
				}
				_, statErr := r.projectFS.Stat(local)
				if os.IsNotExist(statErr) || isNotDirectoryError(statErr) {
					parentMissing[parent] = true
					parents = append(parents, parent)
				} else if statErr != nil {
					return nil, 0, statErr
				} else {
					parentMissing[parent] = false
				}
			}
		}
		intents = append(intents, Intent{i, parents})
		toNames[i] = to
	}
	for _, intent := range intents {
		line, marshalErr := json.Marshal(intent)
		if marshalErr != nil {
			return nil, 0, marshalErr
		}
		if _, e = journalWriter.Write(append(line, '\n')); e != nil {
			return nil, 0, e
		}
	}
	return toNames, end, nil
}

func currentMatchesPlan(ctx context.Context, root *os.Root, name string, current, expected *Entry, quick bool) (bool, error) {
	if !sameCurrentForPlan(current, expected, true) {
		return false, nil
	}
	if quick || current == nil || current.Kind != "file" {
		return true, nil
	}
	full, err := CurrentFastAt(ctx, root, name)
	if err != nil {
		return false, err
	}
	return sameForPlan(full, expected, false), nil
}

type applyCopyDirectories struct {
	target   map[string]bool
	rollback map[string]bool
}

// Copy actions are independent once their group has a durable journal entry.
// Keep mkdir and delete ordered so those actions still see a stable tree.
func (r *applyRun) executeCopies(start, end int, paths map[int]string, directories []applyCopyDirectories, dirtyDirs map[string]struct{}) error {
	type outcome struct {
		attempts int
		err      error
	}
	results := make([]outcome, end-start)
	run := func(first, last int, dirs applyCopyDirectories) {
		for i := first; i < last; i++ {
			to, ok := paths[i]
			if !ok {
				continue
			}
			a := r.plan.Actions[i]
			oldName := ""
			if !r.backup && a.Before != nil && a.Before.Kind == "file" {
				oldName = to
			}
			attempts, err := commitStaged(r.ctx, r.retries, stagedCommit{
				Root:           r.projectFS,
				Target:         to,
				StageRoot:      r.stageFS,
				Stage:          a.Path,
				OldRoot:        r.oldFS,
				Old:            oldName,
				KeepOld:        true,
				PreserveACL:    true,
				EnsuredDirs:    dirs.target,
				EnsuredOldDirs: dirs.rollback,
			})
			results[i-start] = outcome{attempts, err}
		}
	}
	workers := min(len(directories), (end-start+15)/16)
	if workers == 1 {
		run(start, end, directories[0])
	} else {
		var wg sync.WaitGroup
		chunk := (end - start + workers - 1) / workers
		for worker := 0; worker < workers; worker++ {
			first := start + worker*chunk
			last := min(first+chunk, end)
			wg.Go(func() { run(first, last, directories[worker]) })
		}
		wg.Wait()
	}
	for i, result := range results {
		to, ok := paths[start+i]
		if !ok {
			continue
		}
		if result.err == nil {
			dirtyDirs[filepath.Join(r.projectFS.Name(), filepath.Dir(to))] = struct{}{}
		}
		if err := r.finishAction(r.plan.Actions[start+i], result.attempts, result.err); err != nil {
			return err
		}
	}
	return nil
}

func (r *applyRun) finishAction(action Action, attempts int, err error) error {
	if err == nil {
		r.applied++
		if r.throttle.allow(r.applied == 1 || r.applied == len(r.plan.Actions)) {
			Report(r.report, "apply", int64(r.applied), int64(len(r.plan.Actions)), action.Path)
		}
		return nil
	}
	if !r.partial || !retryableFileError(err) {
		return err
	}
	message := err.Error()
	if len(message) > 512 {
		message = message[:512]
	}
	r.failures = append(r.failures, ApplyFailure{Path: action.Path, Op: action.Op, Error: message, Attempts: attempts, Retryable: true})
	if r.throttle.allow(true) {
		Report(r.report, "apply", int64(r.applied), int64(len(r.plan.Actions)), action.Path)
	}
	return nil
}

func (r *applyRun) execute() error {
	var e error
	Report(r.report, "apply", 0, int64(len(r.plan.Actions)), "")
	if handled, err := r.executeBulk(); handled {
		return err
	}
	const journalGroupSize = 128
	journalWriter := bufio.NewWriterSize(r.stream, 64*1024)
	ensuredDirs := map[string]bool{}
	oldDirs := map[string]bool{}
	var copyDirs [4]applyCopyDirectories
	for i := range copyDirs {
		copyDirs[i] = applyCopyDirectories{target: map[string]bool{}, rollback: map[string]bool{}}
	}
	folders := transferFolder{root: r.projectFS}
	defer folders.close()
	dirtyDirs := map[string]struct{}{}
	defer func() {
		for dir := range dirtyDirs {
			syncDir(dir)
		}
	}()
	promoted, err := r.promoteNewTrees(journalWriter, dirtyDirs)
	if err != nil {
		return err
	}
	for start := 0; start < len(r.plan.Actions); start += journalGroupSize {
		toNames, end, intentErr := r.persistIntents(start, journalGroupSize, journalWriter, &folders, promoted)
		folders.close()
		if intentErr != nil {
			return intentErr
		}
		if len(toNames) == 0 {
			continue
		}
		if e = journalWriter.Flush(); e != nil {
			return e
		}
		if e = r.stream.Sync(); e != nil {
			return e
		}
		for i := start; i < end; i++ {
			if e := ContextError(r.ctx); e != nil {
				return e
			}
			a := r.plan.Actions[i]
			to, ok := toNames[i]
			if !ok {
				continue // 文件已变化，已在 persistIntents 中记录为未应用
			}
			if a.Op == "copy" {
				last := i + 1
				for last < end && r.plan.Actions[last].Op == "copy" {
					last++
				}
				if err := r.executeCopies(i, last, toNames, copyDirs[:], dirtyDirs); err != nil {
					return err
				}
				i = last - 1
				continue
			}
			attempts := 0
			var opErr error
			movedOld := false
			// A delete has no staged replacement, so move the old file into
			// the rollback tree here. Copies use the same shared swap helper
			// as FileStore, which performs this move itself.
			if !r.backup && a.Op == "delete" && a.Before != nil && a.Before.Kind == "file" {
				if dir := filepath.Dir(to); dir != "." && !oldDirs[dir] {
					n, err := retryFileAction(r.ctx, r.retries, func() error { return asUser(func() error { return r.oldFS.MkdirAll(dir, 0700) }) })
					attempts += n
					opErr = err
					if err == nil {
						oldDirs[dir] = true
					}
				}
				if opErr == nil {
					n, err := retryFileAction(r.ctx, r.retries, func() error {
						return asUser(func() error { return renameRoot(r.projectFS, to, filepath.Join(r.rollback, to)) })
					})
					attempts += n
					opErr = err
					if err == nil {
						movedOld = true
					}
				}
			}
			if opErr == nil {
				switch a.Op {
				case "mkdir":
					if !ensuredDirs[to] {
						n, err := retryFileAction(r.ctx, r.retries, func() error { return asUser(func() error { return r.projectFS.MkdirAll(to, 0700) }) })
						attempts += n
						opErr = err
						if err == nil {
							ensuredDirs[to] = true
							dirtyDirs[filepath.Join(r.projectFS.Name(), filepath.Dir(to))] = struct{}{}
						}
					}
				case "delete":
					if a.Before.Kind == "dir" {
						empty := false
						n, err := retryFileAction(r.ctx, r.retries, func() error {
							dir, openErr := r.projectFS.OpenRoot(to)
							if openErr != nil {
								return openErr
							}
							f, openErr := dir.Open(".")
							if openErr != nil {
								dir.Close()
								return openErr
							}
							children, readErr := f.ReadDir(1)
							f.Close()
							dir.Close()
							if readErr != nil && readErr != io.EOF {
								return readErr
							}
							empty = len(children) == 0
							return nil
						})
						attempts += n
						opErr = err
						if opErr == nil && empty {
							n, err = retryFileAction(r.ctx, r.retries, func() error { return asUser(func() error { return r.projectFS.Remove(to) }) })
							attempts += n
							opErr = err
						}
					} else if !movedOld {
						n, err := retryFileAction(r.ctx, r.retries, func() error { return asUser(func() error { return r.projectFS.Remove(to) }) })
						attempts += n
						opErr = err
					}
				}
			}
			if opErr != nil {
				// If the old file was renamed away before the copy failed,
				// put it back immediately. Leaving the target missing would
				// be worse than leaving the old version in place.
				if movedOld {
					_, restoreErr := retryFileAction(context.Background(), newRetryBudget(), func() error {
						return asUser(func() error { return renameRoot(r.projectFS, filepath.Join(r.rollback, to), to) })
					})
					if restoreErr != nil {
						return fmt.Errorf("文件被占用且旧版本恢复失败：%s：%v", a.Path, restoreErr)
					}
				}
			}
			if err := r.finishAction(a, attempts, opErr); err != nil {
				return err
			}
		}
	}
	return ContextError(r.ctx)
}

func verifyStagedFile(ctx context.Context, folders *transferFolder, budget *retryBudget, action Action, verified string) error {
	folder, leaf, err := folders.file(action.Path, false)
	if err != nil {
		return err
	}
	file, stamp, err := openStageEntryRetry(ctx, budget, folder, leaf)
	if err != nil {
		return err
	}
	if verified != stamp {
		sha, err := hashReaderArray(ctx, file)
		if err == nil && (action.After.SHA == nil || sha != *action.After.SHA) {
			err = fmt.Errorf("内容与接收校验值不一致")
		}
		if err != nil {
			file.Close()
			return fmt.Errorf("暂存文件校验失败：%s：%w", action.Path, err)
		}
	}
	_ = file.Close()
	if action.After.MTime != 0 {
		mtime := time.Unix(0, action.After.MTime)
		_, _ = retryFileAction(ctx, budget, func() error {
			return folder.Chtimes(leaf, mtime, mtime)
		})
	}
	return nil
}

// verifyStage reuses the receipt's identity stamp and hashes only files that
// need to be rechecked. Modification times are prepared before the rename.
func verifyStage(ctx context.Context, p Plan, stageFS *os.Root, verified map[string]string, report Reporter) error {
	total := int64(Summary(p).Copy)
	Report(report, "verify", 0, total, "")
	if total == 0 {
		return ContextError(ctx)
	}
	verifyCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	budget := newApplyRetryBudget(int(total))
	workers := min(8, (len(p.Actions)+255)/256)
	chunk := (len(p.Actions) + workers - 1) / workers
	var wg sync.WaitGroup
	var mu sync.Mutex
	var done int64
	var firstErr error
	t := throttle{}
	for start := 0; start < len(p.Actions); start += chunk {
		actions := p.Actions[start:min(start+chunk, len(p.Actions))]
		wg.Go(func() {
			folders := transferFolder{root: stageFS}
			defer folders.close()
			for _, action := range actions {
				if verifyCtx.Err() != nil {
					return
				}
				if action.Op != "copy" {
					continue
				}
				if err := verifyStagedFile(verifyCtx, &folders, budget, action, verified[action.Path]); err != nil {
					mu.Lock()
					if firstErr == nil {
						firstErr = err
						cancel()
					}
					mu.Unlock()
					return
				}
				mu.Lock()
				done++
				if t.allow(done == total) {
					Report(report, "verify", done, total, action.Path)
				}
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	if err := ContextError(ctx); err != nil {
		return err
	}
	return firstErr
}

// bulkCandidate 判断这批动作能否整体换入：只有一个顶层目录、动作全在它
// 下面、目标端可以安全重命名时返回目录名。
func bulkCandidate(p Plan, projectFS *os.Root, rules []string) (string, bool, error) {
	if p.NoBulk || len(rules) > 0 || len(p.Exclusions) > 0 || len(p.Skipped) > 0 {
		return "", false, nil
	}
	bulk := ""
	swap := false
	candidate := ""
	for name, entry := range p.Source {
		if entry.Kind != "dir" {
			continue
		}
		if _, hasParent := p.Source[path.Dir(name)]; hasParent {
			continue
		}
		if candidate != "" {
			candidate = ""
			break
		}
		candidate = name
	}
	if candidate != "" {
		selected := false
		for _, selection := range p.Selections {
			if selection == "" || selection == candidate {
				selected = true
				break
			}
		}
		if !selected {
			return "", false, nil
		}
		bulk = candidate
		for child := range p.Source {
			if child != candidate && !strings.HasPrefix(child, candidate+"/") {
				bulk = ""
				break
			}
		}
		if bulk != "" {
			for _, action := range p.Actions {
				if action.Path != candidate && !strings.HasPrefix(action.Path, candidate+"/") {
					bulk = ""
					break
				}
			}
		}
		if bulk != "" {
			local, err := RootName(candidate)
			if err != nil {
				return "", false, err
			}
			info, statErr := projectFS.Lstat(local)
			switch {
			case os.IsNotExist(statErr):
				// A new subtree can be promoted with one rename.
			case statErr != nil:
				bulk = ""
			case !info.IsDir():
				bulk = ""
			default:
				swap = true
			}
		}
		if bulk != "" && !swap {
			for targetName := range p.Target {
				if targetName == candidate || strings.HasPrefix(targetName, candidate+"/") {
					bulk = ""
					break
				}
			}
		}
		// Missing implicit parents require ordinary logged creation so restore
		// can remove only those parents this operation actually introduced.
		if bulk != "" {
			if parent := path.Dir(candidate); parent != "." {
				if _, safeErr := RootSafe(projectFS, parent); safeErr != nil {
					bulk = ""
				} else if info, err := projectFS.Stat(filepath.FromSlash(parent)); err != nil || !info.IsDir() {
					bulk = ""
				}
			}
		}
	}
	return bulk, swap, nil
}

func applyWithBackup(opts applyOptions) (string, error) {
	ctx, root, data, id := opts.ctx, opts.root, opts.data, opts.id
	p, standalone := opts.plan, opts.standalone
	verified, report, backup := opts.verified, opts.report, opts.backup
	failuresOut := opts.failures
	partial := failuresOut != nil
	retryBudget := newApplyRetryBudget(len(p.Actions))
	failures := []ApplyFailure{}
	if failuresOut != nil {
		defer func() { *failuresOut = failures }()
	}
	if e := ValidatePlan(p, false); e != nil {
		return "", e
	}
	// Untouched quick-plan entries need no digest. Every path actually written
	// or backed up must have a real digest before creating a recovery journal.
	for _, a := range p.Actions {
		if a.Op == "copy" && (a.After == nil || a.After.SHA == nil) || backup && a.Before != nil && a.Before.Kind == "file" && a.Before.SHA == nil {
			return "", fmt.Errorf("操作文件缺少校验值：%s", a.Path)
		}
	}
	if len(p.Actions) == 0 {
		// Nothing to verify, back up, or move. Avoid creating a stage/journal
		// for an already-converged quick sync.
		return "", nil
	}

	stageID := id
	if opts.stageID != "" {
		stageID = opts.stageID
	}
	stage, e := StageDir(root, stageID)
	if e != nil {
		return "", e
	}
	projectFS, e := OpenSafeRoot(root)
	if e != nil {
		return "", e
	}
	defer projectFS.Close()
	stageRootName := ".lps-transfer-" + stageID
	stageFS, e := projectFS.OpenRoot(stageRootName)
	if e != nil {
		return "", e
	}
	defer stageFS.Close()
	folder := filepath.Join(data, "backups", id)
	oldPath := filepath.Join(folder, "old")
	rollbackName := ".lps-rollback-" + id
	if !backup {
		if e = os.MkdirAll(folder, 0700); e != nil {
			return "", e
		}
		if e = projectFS.Mkdir(rollbackName, 0700); e != nil {
			return "", e
		}
		oldPath = filepath.Join(root, rollbackName)
	}
	oldFS, e := OpenSafeRoot(oldPath)
	if e != nil {
		return "", e
	}
	defer oldFS.Close()
	if !backup {
		defer func() {
			var journal Journal
			raw, err := os.ReadFile(filepath.Join(folder, "journal.json"))
			safe := os.IsNotExist(err) || err == nil && json.Unmarshal(raw, &journal) == nil && (journal.State == "complete" || journal.State == "restored" || journal.State == "rolled_back")
			if safe {
				oldFS.Close()
				_ = projectFS.RemoveAll(rollbackName)
				if !RetryExists(data, id) {
					_ = os.RemoveAll(folder)
				}
			}
		}()
	}
	if e = verifyStage(ctx, p, stageFS, verified, report); e != nil {
		return "", e
	}
	// applying (or report success) when that cancellation arrived at the end of
	// the loop, since there is no next iteration to observe it.
	if e = ContextError(ctx); e != nil {
		return "", e
	}
	// Backup() already copies and verifies each old file. Rehashing the entire
	// backup tree here doubled backup I/O for large projects.
	j := Journal{TemporaryOld: !backup, Format: 3, ID: id, StageID: opts.stageID, Root: root, State: "applying", Time: Now(), Summary: Summary(p)}
	// Each action is revalidated immediately before its journal intent below.
	// VerifyTarget's separate full/quick pass is therefore redundant here and
	// used to make large trees pay for two target walks.
	j.Bulk, j.BulkSwap, e = bulkCandidate(p, projectFS, opts.rules)
	if e != nil {
		return "", e
	}
	j.Digest, e = AtomicPlan(ctx, filepath.Join(folder, "plan.json"), p)
	if e != nil {
		return "", e
	}
	record := filepath.Join(folder, "journal.json")
	if e = AtomicJSON(record, j); e != nil {
		return "", e
	}
	// Intent indexes belong to the plan saved for this transaction.
	stream, e := os.OpenFile(filepath.Join(folder, "operations.jsonl"), os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
	if e != nil {
		return "", e
	}
	defer stream.Close()
	t := throttle{}
	run := &applyRun{
		ctx:       ctx,
		plan:      &p,
		journal:   &j,
		record:    record,
		folder:    folder,
		stream:    stream,
		projectFS: projectFS,
		stageFS:   stageFS,
		oldFS:     oldFS,
		stageRoot: stageRootName,
		stageDir:  stage,
		rollback:  rollbackName,
		throttle:  &t,
		report:    report,
		retries:   retryBudget,
		partial:   partial,
		backup:    backup,
	}
	applyErr := run.execute()
	applied := run.applied
	failures = run.failures
	j.Applied = applied
	if applyErr != nil {
		stream.Close()
		if !backup {
			oldFS.Close()
		}
		if _, e = Restore(context.Background(), record, false, report); e != nil {
			j.State = "recovery_required"
			AtomicJSON(record, j)
			return record, fmt.Errorf("%v；恢复未完成：%v", applyErr, e)
		}
		j.State = "rolled_back"
		AtomicJSON(record, j)
		if !backup {
			_ = os.RemoveAll(folder)
		}
		return record, applyErr
	}
	j.State = "complete"
	if e = AtomicJSON(record, j); e != nil {
		return record, e
	}
	if j.BulkSwap {
		// The old tree is no longer needed after the journal is complete.
		_ = projectFS.RemoveAll(rollbackName)
	}
	retrySaved := false
	if partial && len(failures) > 0 {
		if plan, ok := retryPlan(p, failures); ok {
			payload := RetryRecord{ID: stageID, Root: root, Backup: backup || opts.retryBackup, Standalone: standalone, Plan: plan, Failures: failures}
			if saveErr := saveRetryRecord(data, payload); saveErr == nil {
				if detachErr := detachStageRegistry(data, stageID); detachErr == nil {
					retrySaved = true
				} else {
					_ = os.Remove(retryPath(data, stageID))
					failures = append(failures, ApplyFailure{Op: "retry", Error: "无法保存失败文件暂存状态：" + detachErr.Error()})
				}
			} else {
				failures = append(failures, ApplyFailure{Op: "retry", Error: "无法保存失败文件记录：" + saveErr.Error()})
			}
		} else if failureCount(failures) > 0 {
			// Only genuinely blocked files warrant the "cannot build a retry plan"
			// marker; targets skipped because they changed are reported separately.
			failures = append(failures, ApplyFailure{Op: "retry", Error: "失败文件无法组成可重试计划，请重新同步"})
		}
	}
	if !retrySaved {
		if opts.stageID != "" {
			if err := os.Remove(retryPath(data, stageID)); err != nil && !os.IsNotExist(err) {
				return record, fmt.Errorf("清理重试记录失败：%w", err)
			}
		}
		stageFS.Close()
		cleanupStage(data, root, stageID)
	}
	if !backup {
		stream.Close()
		oldFS.Close()
		if e = projectFS.RemoveAll(rollbackName); e != nil && !retrySaved {
			return record, e
		}
		if !retrySaved || id != stageID {
			if e = os.RemoveAll(folder); e != nil {
				return record, e
			}
		}
	}
	Report(report, "complete", int64(len(p.Actions)), int64(len(p.Actions)), "")
	return record, nil
}
