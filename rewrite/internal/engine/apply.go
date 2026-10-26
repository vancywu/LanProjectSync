package engine

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
)

func Apply(ctx context.Context, root, data, id string, p Plan, rules []string, standalone bool, verified map[string]string, cache *Cache, report Reporter) (string, error) {
	return ApplyWithBackup(ctx, root, data, id, p, rules, standalone, verified, cache, report, true)
}

// Disabled backups use same-volume renames for temporary rollback.
func ApplyWithBackup(ctx context.Context, root, data, id string, p Plan, rules []string, standalone bool, verified map[string]string, cache *Cache, report Reporter, backup bool) (string, error) {
	return applyWithBackup(ctx, root, data, id, p, rules, standalone, verified, cache, report, backup, nil)
}

// ApplyWithBackupPartial applies every action it can and returns the files
// that remain blocked by a sharing violation or permission error. Unlike the
// strict variants, a blocked target does not roll back already-applied files;
// its staged file is kept for a later RetryApply.
func ApplyWithBackupPartial(ctx context.Context, root, data, id string, p Plan, rules []string, standalone bool, verified map[string]string, cache *Cache, report Reporter, backup bool) (string, []ApplyFailure, error) {
	failures := []ApplyFailure{}
	record, err := applyWithBackup(ctx, root, data, id, p, rules, standalone, verified, cache, report, backup, &failures)
	return record, failures, err
}

func applyWithBackup(ctx context.Context, root, data, id string, p Plan, rules []string, standalone bool, verified map[string]string, cache *Cache, report Reporter, backup bool, failuresOut *[]ApplyFailure) (string, error) {
	partial := failuresOut != nil
	retryBudget := newRetryBudget()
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

	stage, e := StageDir(root, id)
	if e != nil {
		return "", e
	}
	projectFS, e := OpenSafeRoot(root)
	if e != nil {
		return "", e
	}
	defer projectFS.Close()
	stageRootName := ".lps-transfer-" + id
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
	total := int64(Summary(p).Copy)
	done := int64(0)
	t := throttle{}
	Report(report, "verify", 0, total, "")
	for _, a := range p.Actions {
		if e = ContextError(ctx); e != nil {
			return "", e
		}
		if a.Op != "copy" {
			continue
		}
		// The receive path records an identity stamp only after it has written
		// and verified this exact staging file. Reopening and re-hashing every
		// file here made apply proportional to all transferred bytes again.
		if verified[a.Path] == "" {
			if _, e := RootSafe(stageFS, a.Path); e != nil {
				return "", e
			}
			stamp, stampErr := rootEntryIdentity(stageFS, a.Path)
			if stampErr != nil {
				return "", stampErr
			}
			if verified[a.Path] != stamp {
				sha, hashErr := RootHash(ctx, stageFS, a.Path)
				if hashErr != nil || sha != a.After.Hash() {
					return "", fmt.Errorf("暂存文件校验失败：%s", a.Path)
				}
			}
		}
		done++
		if t.allow(done == total) {
			Report(report, "verify", done, total, a.Path)
		}
	}
	// A reporter may cancel after the final verify progress event. Do not start
	// applying (or report success) when that cancellation arrived at the end of
	// the loop, since there is no next iteration to observe it.
	if e = ContextError(ctx); e != nil {
		return "", e
	}
	// Backup() already copies and verifies each old file. Rehashing the entire
	// backup tree here doubled backup I/O for large projects.
	j := Journal{TemporaryOld: !backup, Format: 3, ID: id, Root: root, State: "applying", Time: Now(), Summary: Summary(p)}
	// Each action is revalidated immediately before its journal intent below.
	// VerifyTarget's separate full/quick pass is therefore redundant here and
	// used to make large trees pay for two target walks.
	candidate := ""
	for name, entry := range p.Source {
		if p.NoBulk {
			break
		}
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
		j.Bulk = candidate
		for child := range p.Source {
			if child != candidate && !strings.HasPrefix(child, candidate+"/") {
				j.Bulk = ""
				break
			}
		}
		if j.Bulk != "" {
			for _, action := range p.Actions {
				if action.Path != candidate && !strings.HasPrefix(action.Path, candidate+"/") {
					j.Bulk = ""
					break
				}
			}
		}
		if j.Bulk != "" {
			local, err := RootName(candidate)
			if err != nil {
				return "", err
			}
			info, statErr := projectFS.Lstat(local)
			switch {
			case os.IsNotExist(statErr):
				// A new subtree can be promoted with one rename.
			case statErr != nil:
				j.Bulk = ""
			case !info.IsDir():
				j.Bulk = ""
			default:
				eligible, swapErr := bulkSwapEligible(ctx, projectFS, candidate, p)
				if swapErr != nil {
					return "", swapErr
				}
				if !eligible {
					j.Bulk = ""
				} else {
					j.BulkSwap = true
				}
			}
		}
		if j.Bulk != "" && !j.BulkSwap {
			for targetName := range p.Target {
				if targetName == candidate || strings.HasPrefix(targetName, candidate+"/") {
					j.Bulk = ""
					break
				}
			}
		}
		// Missing implicit parents require ordinary logged creation so restore
		// can remove only those parents this operation actually introduced.
		if j.Bulk != "" {
			if parent := path.Dir(candidate); parent != "." {
				if _, safeErr := RootSafe(projectFS, parent); safeErr != nil {
					j.Bulk = ""
				} else if info, err := projectFS.Stat(filepath.FromSlash(parent)); err != nil || !info.IsDir() {
					j.Bulk = ""
				}
			}
		}
	}
	j.Digest, e = AtomicPlan(ctx, filepath.Join(folder, "plan.json"), p)
	if e != nil {
		return "", e
	}
	record := filepath.Join(folder, "journal.json")
	if e = AtomicJSON(record, j); e != nil {
		return "", e
	}
	stream, e := os.OpenFile(filepath.Join(folder, "operations.jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if e != nil {
		return "", e
	}
	defer stream.Close()
	applied := 0
	applyErr := func() error {
		Report(report, "apply", 0, int64(len(p.Actions)), "")
		if j.Bulk != "" {
			for i, a := range p.Actions {
				if e := ContextError(ctx); e != nil {
					return e
				}
				if a.Op == "delete" {
					continue
				}
				if a.Op == "mkdir" {
					local, err := RootName(a.Path)
					if err != nil {
						return err
					}
					if e = stageFS.MkdirAll(local, 0700); e != nil {
						return e
					}
				} else {
					if verified[a.Path] == "" {
						stamp, stampErr := rootEntryIdentity(stageFS, a.Path)
						if stampErr != nil {
							return stampErr
						}
						if verified[a.Path] != stamp {
							sha, hashErr := RootHash(ctx, stageFS, a.Path)
							if hashErr != nil || sha != a.After.Hash() {
								return fmt.Errorf("暂存文件已变化")
							}
						}
					}
					stampTime := time.Unix(0, a.After.MTime)
					local, err := RootName(a.Path)
					if err != nil {
						return err
					}
					if e = stageFS.Chtimes(local, stampTime, stampTime); e != nil {
						return e
					}
				}
				if t.allow(i+1 == len(p.Actions)) {
					Report(report, "apply", int64(i+1), int64(len(p.Actions)), a.Path)
				}
			}
			bulkExpected := p.Source
			if j.BulkSwap {
				desired, ok := bulkSwapDesired(p, j.Bulk)
				if !ok {
					return fmt.Errorf("接收目录与批准内容不一致")
				}
				if e = prepareBulkSwapStage(ctx, projectFS, stageFS, stageRootName, p, desired); e != nil {
					return e
				}
				bulkExpected = desired
			}
			bulkRoot, e := stageFS.OpenRoot(filepath.FromSlash(j.Bulk))
			if e != nil {
				return e
			}
			children, _, e := scanAt(ctx, bulkRoot, j.Bulk, filepath.Join(stage, filepath.FromSlash(j.Bulk)), nil, true, 16, nil, nil)
			bulkRoot.Close()
			if e != nil {
				return e
			}
			actual := Manifest{j.Bulk: Entry{Kind: "dir"}}
			for name, entry := range children {
				actual[name] = entry
			}
			if len(actual) != len(bulkExpected) {
				return fmt.Errorf("暂存目录含未获批内容")
			}
			for name, v := range actual {
				expected, ok := bulkExpected[name]
				if !ok || v.Kind != expected.Kind || v.Kind == "file" && v.Size != expected.Size {
					return fmt.Errorf("暂存目录与批准内容不一致")
				}
			}
			from, e := RootName(filepath.ToSlash(filepath.Join(stageRootName, filepath.FromSlash(j.Bulk))))
			if e != nil {
				return e
			}
			to, e := RootName(j.Bulk)
			if e != nil {
				return e
			}
			if !j.BulkSwap {
				if _, e = projectFS.Lstat(to); !os.IsNotExist(e) {
					return fmt.Errorf("接收目录已出现，请重新申请")
				}
			}
			stageInfo, e := projectFS.Stat(from)
			if e != nil {
				return e
			}
			stageFile, e := projectFS.Open(from)
			if e != nil {
				return e
			}
			j.BulkIdentity = objectIdentityFromFile(stageFile, stageInfo)
			stageFile.Close()
			if j.BulkSwap {
				if e = commitBulkSwap(ctx, projectFS, stageFS, stageRootName, j.Bulk, p, &j, record, filepath.Join(folder, "operations.jsonl")); e != nil {
					return e
				}
				applied = len(p.Actions)
				return nil
			}
			if e = AtomicJSON(record, j); e != nil {
				return e
			}
			if _, e = stream.WriteString(`{"action":-1,"parents":[]}` + "\n"); e != nil {
				return e
			}
			if e = stream.Sync(); e != nil {
				return e
			}
			if e = projectFS.Rename(from, to); e != nil {
				return e
			}
			applied = len(p.Actions)
			return nil
		}
		const journalGroupSize = 128
		journalWriter := bufio.NewWriterSize(stream, 64*1024)
		ensuredDirs := map[string]bool{}
		oldDirs := map[string]bool{}
		safeParents := map[string]bool{}
		safeParent := func(name string) error {
			parent := path.Dir(name)
			if parent == "." || safeParents[parent] {
				return nil
			}
			if _, err := RootSafe(projectFS, parent); err != nil {
				return err
			}
			safeParents[parent] = true
			return nil
		}
		for start := 0; start < len(p.Actions); start += journalGroupSize {
			end := min(start+journalGroupSize, len(p.Actions))
			intents := make([]Intent, 0, end-start)
			toNames := make([]string, 0, end-start)
			parentMissing := map[string]bool{}
			// Persist all intents before mutating this group. If the process exits
			// mid-group, recovery can safely restore actions that were not reached.
			for i := start; i < end; i++ {
				if e := ContextError(ctx); e != nil {
					return e
				}
				a := p.Actions[i]
				var current *Entry
				var currentErr error
				if currentErr = safeParent(a.Path); currentErr == nil {
					if p.Quick {
						current, currentErr = CurrentMetadataFastAt(projectFS, a.Path)
					} else {
						current, currentErr = CurrentFastAt(ctx, projectFS, a.Path)
					}
				}
				if currentErr != nil {
					return currentErr
				}
				if !sameForPlan(current, a.Before, p.Quick) {
					return fmt.Errorf("应用前文件已变化：%s", a.Path)
				}
				to, nameErr := RootName(a.Path)
				if nameErr != nil {
					return nameErr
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
							return pathErr
						}
						_, statErr := projectFS.Stat(local)
						if os.IsNotExist(statErr) {
							parentMissing[parent] = true
							parents = append(parents, parent)
						} else if statErr != nil {
							return statErr
						} else {
							parentMissing[parent] = false
						}
					}
				}
				intents = append(intents, Intent{i, parents})
				toNames = append(toNames, to)
			}
			for _, intent := range intents {
				line, marshalErr := json.Marshal(intent)
				if marshalErr != nil {
					return marshalErr
				}
				if _, e = journalWriter.Write(append(line, '\n')); e != nil {
					return e
				}
			}
			if e = journalWriter.Flush(); e != nil {
				return e
			}
			if e = stream.Sync(); e != nil {
				return e
			}
			for i := start; i < end; i++ {
				if e := ContextError(ctx); e != nil {
					return e
				}
				a := p.Actions[i]
				to := toNames[i-start]
				attempts := 0
				var opErr error
				movedOld := false
				// A delete has no staged replacement, so move the old file into
				// the rollback tree here. Copies use the same shared swap helper
				// as FileStore, which performs this move itself.
				if !backup && a.Op == "delete" && a.Before != nil && a.Before.Kind == "file" {
					if dir := filepath.Dir(to); dir != "." && !oldDirs[dir] {
						n, err := retryFileAction(ctx, retryBudget, func() error { return oldFS.MkdirAll(dir, 0700) })
						attempts += n
						opErr = err
						if err == nil {
							oldDirs[dir] = true
						}
					}
					if opErr == nil {
						n, err := retryFileAction(ctx, retryBudget, func() error {
							return projectFS.Rename(to, filepath.Join(rollbackName, to))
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
							n, err := retryFileAction(ctx, retryBudget, func() error { return projectFS.MkdirAll(to, 0700) })
							attempts += n
							opErr = err
							if err == nil {
								ensuredDirs[to] = true
							}
						}
					case "copy":
						oldName := ""
						if !backup && a.Before != nil && a.Before.Kind == "file" {
							oldName = to
						}
						n, err := commitStaged(ctx, retryBudget, stagedCommit{
							Root:        projectFS,
							Target:      to,
							StageRoot:   stageFS,
							Stage:       a.Path,
							OldRoot:     oldFS,
							Old:         oldName,
							KeepOld:     true,
							PreserveACL: true,
						})
						attempts += n
						opErr = err
						if opErr == nil {
							mt := time.Unix(0, a.After.MTime)
							// mtime is best-effort: the file content is already
							// in place and must not be reported as unapplied.
							_, _ = retryFileAction(ctx, retryBudget, func() error { return projectFS.Chtimes(to, mt, mt) })
						}
					case "delete":
						if a.Before.Kind == "dir" {
							empty := false
							n, err := retryFileAction(ctx, retryBudget, func() error {
								dir, openErr := projectFS.OpenRoot(to)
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
								n, err = retryFileAction(ctx, retryBudget, func() error { return projectFS.Remove(to) })
								attempts += n
								opErr = err
							}
						} else if !movedOld {
							n, err := retryFileAction(ctx, retryBudget, func() error { return projectFS.Remove(to) })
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
							return projectFS.Rename(filepath.Join(rollbackName, to), to)
						})
						if restoreErr != nil {
							return fmt.Errorf("文件被占用且旧版本恢复失败：%s：%v", a.Path, restoreErr)
						}
					}
					if !partial || !retryableFileError(opErr) {
						return opErr
					}
					message := opErr.Error()
					if len(message) > 512 {
						message = message[:512]
					}
					failures = append(failures, ApplyFailure{Path: a.Path, Op: a.Op, Error: message, Attempts: attempts, Retryable: true})
					if t.allow(true) {
						Report(report, "apply", int64(applied), int64(len(p.Actions)), a.Path)
					}
					continue
				}
				applied = i + 1
				if t.allow(applied == 1 || applied == len(p.Actions)) {
					Report(report, "apply", int64(applied), int64(len(p.Actions)), a.Path)
				}
			}
		}
		return nil
	}()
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
			payload := RetryRecord{ID: id, Root: root, Backup: backup, Standalone: standalone, Plan: plan, Failures: failures}
			if saveErr := saveRetryRecord(data, payload); saveErr == nil {
				if detachErr := detachStageRegistry(data, id); detachErr == nil {
					retrySaved = true
				} else {
					_ = os.Remove(retryPath(data, id))
					failures = append(failures, ApplyFailure{Op: "retry", Error: "无法保存失败文件暂存状态：" + detachErr.Error()})
				}
			} else {
				failures = append(failures, ApplyFailure{Op: "retry", Error: "无法保存失败文件记录：" + saveErr.Error()})
			}
		} else {
			failures = append(failures, ApplyFailure{Op: "retry", Error: "失败文件无法组成可重试计划，请重新同步"})
		}
	}
	if !retrySaved {
		cleanupStage(data, root, id)
	}
	if !backup {
		stream.Close()
		oldFS.Close()
		if e = projectFS.RemoveAll(rollbackName); e != nil && !retrySaved {
			return record, e
		}
		if !retrySaved {
			if e = os.RemoveAll(folder); e != nil {
				return record, e
			}
		}
	}
	Report(report, "complete", int64(len(p.Actions)), int64(len(p.Actions)), "")
	return record, nil
}
