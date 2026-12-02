package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"
)

// restoreBulk 处理“整目录换入”计划的回滚：整批动作只有一个顶层目录。
func restoreBulk(ctx context.Context, record string, rootFS *os.Root, j *Journal, p Plan, ops *operationIndex, store func() error, force bool) (string, error) {
	if j.Bulk != "" {
		if j.BulkSwap {
			return restoreBulkSwap(ctx, record, rootFS, j, p, store)
		}
		intended := j.Format <= 2 && ops.Len() > 0 || ops.bulkIntent
		if !intended {
			j.State = "restored"
			return record, store()
		}
		target, e := RootName(j.Bulk)
		if e != nil {
			return record, e
		}
		if fi, statErr := rootFS.Lstat(target); statErr == nil {
			if fi.Mode()&os.ModeSymlink != 0 || linked(filepath.Join(rootFS.Name(), target), fi) {
				return record, fmt.Errorf("接收目录包含链接，无法安全恢复")
			}
			opened, openErr := rootFS.Open(target)
			if openErr != nil {
				return record, openErr
			}
			if j.BulkIdentity != "" && objectIdentityFromFile(opened, fi) != j.BulkIdentity {
				opened.Close()
				return record, fmt.Errorf("接收目录已被替换，无法安全恢复")
			}
			opened.Close()
			dirFS, openErr := rootFS.OpenRoot(target)
			if openErr != nil {
				return record, openErr
			}
			m, warnings, e := scanAt(ctx, dirFS, j.Bulk, filepath.Join(rootFS.Name(), target), nil, false, 16, nil, nil)
			dirFS.Close()
			if e != nil {
				return record, e
			}
			if len(warnings) > 0 {
				return record, fmt.Errorf("目录含新增保留名称，无法安全恢复")
			}
			actual := Manifest{j.Bulk: Entry{Kind: "dir"}}
			for name, entry := range m {
				actual[name] = entry
			}
			if !Equivalent(actual, p.Source) && !force {
				return record, fmt.Errorf("目录在传输后已变化，无法安全恢复")
			}
			discard, moveErr := moveProjectTreeToDiscard(rootFS, target, j.ID)
			if moveErr != nil {
				return record, moveErr
			}
			_ = rootFS.RemoveAll(discard)
		} else if !os.IsNotExist(statErr) {
			return record, statErr
		}
		j.State = "restored"
		return record, store()
	}
	return record, nil
}

// restoreActions 逆序回滚每个动作：新建的删掉、原有的从备份树搬回。
func restoreActions(ctx context.Context, rootFS, oldFS *os.Root, j *Journal, p Plan, ops *operationIndex, staged map[int]bool, oldErr error, report Reporter) error {
	var e error
	for i := ops.Len() - 1; i >= 0; i-- {
		if e = ContextError(ctx); e != nil {
			return e
		}
		in, readErr := ops.At(i)
		if readErr != nil {
			return readErr
		}
		a := p.Actions[in.Action]
		to, e := RootName(a.Path)
		if e != nil {
			return e
		}
		if staged[in.Action] {
			target := filepath.Join(".lps-transfer-"+j.StageID, to)
			if _, err := rootFS.Lstat(target); os.IsNotExist(err) {
				if err := renameRoot(rootFS, to, target); err != nil {
					return err
				}
			} else if err != nil {
				return err
			}
		}
		if a.Before == nil {
			if _, e := rootFS.Lstat(to); e == nil {
				e = rootFS.Remove(to)
				if e != nil {
					return e
				}
			} else if !os.IsNotExist(e) {
				return e
			}
		} else if a.Before.Kind == "dir" {
			if e = rootFS.MkdirAll(to, 0700); e != nil {
				return e
			}
		} else {
			if oldErr != nil {
				return oldErr
			}
			if j.TemporaryOld {
				old, e := CurrentMetadataAt(oldFS, a.Path)
				if e != nil {
					return e
				}
				if old != nil {
					if e = renameRoot(rootFS, filepath.Join(".lps-rollback-"+j.ID, to), to); e != nil {
						return e
					}
				}
			} else if e = RootCopy(ctx, oldFS, a.Path, rootFS, a.Path); e != nil {
				return e
			}
			mt := time.Unix(0, a.Before.MTime)
			if e = rootFS.Chtimes(to, mt, mt); e != nil {
				return e
			}
		}
		for _, par := range in.Parents {
			file, e := RootName(par)
			if e == nil {
				_ = rootFS.Remove(file)
			}
		}
		Report(report, "apply", int64(ops.Len()-i), int64(ops.Len()), a.Path)
	}
	return nil
}

func Restore(ctx context.Context, record string, force bool, report Reporter) (string, error) {
	folder := filepath.Dir(record)
	raw, e := os.ReadFile(record)
	if e != nil {
		return record, e
	}
	originalJournal := append([]byte{}, raw...)
	var j Journal
	if e = json.Unmarshal(raw, &j); e != nil {
		return record, e
	}
	rootFS, e := OpenSafeRoot(j.Root)
	if e != nil {
		return record, e
	}
	defer rootFS.Close()
	var p Plan
	planPath := filepath.Join(folder, "plan.json")
	planFile, planOpenErr := os.Open(planPath)
	var legacyPlan []byte
	if os.IsNotExist(planOpenErr) && j.Format < 2 {
		var legacy struct {
			Plan json.RawMessage `json:"plan"`
		}
		if json.Unmarshal(originalJournal, &legacy) == nil && len(legacy.Plan) > 0 {
			legacyPlan = legacy.Plan
			planOpenErr = nil
		}
	}
	if planOpenErr != nil {
		return record, planOpenErr
	}
	if len(legacyPlan) > 0 {
		if j.Digest != "" && Digest(legacyPlan) != j.Digest {
			return record, fmt.Errorf("恢复计划损坏，备份已保留")
		}
		if e = json.Unmarshal(legacyPlan, &p); e != nil {
			return record, e
		}
	} else {
		defer planFile.Close()
		planDigest, hashErr := hashTempFileContext(ctx, planFile)
		if hashErr != nil {
			return record, hashErr
		}
		if j.Digest != "" && planDigest != j.Digest {
			return record, fmt.Errorf("恢复计划损坏，备份已保留")
		}
		if _, e = planFile.Seek(0, io.SeekStart); e != nil {
			return record, e
		}
		if e = decodeJSONReader(planFile, maxJSONBody, &p); e != nil {
			return record, e
		}
	}
	if len(p.Actions) == 0 {
		p, e = BuildPlanModeSkippedExcluded(p.Source, p.Target, p.Selections, p.Exclusions, p.Mirror, p.Quick, p.Skipped, p.Skipped)
		if e != nil {
			return record, e
		}
	}
	oldPath := filepath.Join(folder, "old")
	if j.TemporaryOld {
		if _, e = StageDir(j.Root, j.ID); e != nil {
			return record, e
		}
		oldPath = filepath.Join(j.Root, ".lps-rollback-"+j.ID)
	}
	oldFS, oldErr := OpenSafeRoot(oldPath)
	if oldErr == nil {
		defer oldFS.Close()
	}
	defer func() {
		if j.TemporaryOld && (j.State == "restored" || j.State == "rolled_back") {
			if oldFS != nil {
				oldFS.Close()
			}
			_ = rootFS.RemoveAll(".lps-rollback-" + j.ID)
		}
	}()
	store := func() error {
		if j.Format <= 2 {
			var preserved map[string]any
			if e := json.Unmarshal(originalJournal, &preserved); e != nil {
				return e
			}
			preserved["state"] = j.State
			return AtomicJSON(record, preserved)
		}
		return AtomicJSON(record, j)
	}
	if j.State == "restored" || j.State == "rolled_back" {
		return record, nil
	}
	if e = ValidatePlan(p, false); e != nil {
		return record, e
	}
	if j.StageID != "" {
		if _, e = StageDir(j.Root, j.StageID); e != nil {
			return record, e
		}
	}
	ops, e := openOperationIndex(filepath.Join(folder, "operations.jsonl"), p, originalJournal, j.Format, j.Bulk)
	if e != nil {
		return record, e
	}
	defer ops.Close()
	if j.Bulk != "" {
		useActionBackup := false
		if j.BulkSwap && !j.TemporaryOld && j.State == "complete" {
			if target, nameErr := RootName(j.Bulk); nameErr == nil {
				rollback := filepath.Join(".lps-rollback-"+j.ID, filepath.FromSlash(target))
				if _, rbErr := rootFS.Lstat(rollback); os.IsNotExist(rbErr) {
					useActionBackup = true
				}
			}
		}
		if !useActionBackup {
			return restoreBulk(ctx, record, rootFS, &j, p, ops, store, force)
		}
		intents := make([]Intent, len(p.Actions))
		for i := range p.Actions {
			intents[i] = Intent{Action: i}
		}
		ops.Close()
		ops = &operationIndex{legacy: intents}
	}
	staged := map[int]bool{}
	for i := 0; i < ops.Len(); i++ {
		in, readErr := ops.At(i)
		if readErr != nil {
			return record, readErr
		}
		a := p.Actions[in.Action]
		cur, e := CurrentAt(ctx, rootFS, a.Path)
		if e != nil {
			return record, e
		}
		if !force && !Same(cur, a.After) && !sameCurrentForPlan(cur, a.Before, j.TemporaryOld && p.Quick) && !(j.TemporaryOld && cur == nil && a.Before != nil && a.Before.Kind == "file") {
			return record, fmt.Errorf("文件在同步后已变化：%s", a.Path)
		}
		if j.StageID != "" && a.Op == "copy" && Same(cur, a.After) {
			staged[in.Action] = true
		}
		if a.Before != nil && a.Before.Kind == "file" {
			if oldErr != nil {
				return record, oldErr
			}
			if j.TemporaryOld {
				old, e := CurrentMetadataAt(oldFS, a.Path)
				if e != nil {
					return record, e
				}
				if old == nil && sameCurrentForPlan(cur, a.Before, p.Quick) {
					continue
				}
				if !sameCurrentForPlan(old, a.Before, true) {
					return record, fmt.Errorf("临时旧文件已变化：%s", a.Path)
				}
			} else {
				sha, e := RootHash(ctx, oldFS, a.Path)
				if e != nil || sha != a.Before.Hash() {
					return record, fmt.Errorf("恢复备份已损坏：%s", a.Path)
				}
			}
		}
	}
	j.State = "restoring"
	if e = store(); e != nil {
		return record, e
	}
	if e = restoreActions(ctx, rootFS, oldFS, &j, p, ops, staged, oldErr, report); e != nil {
		return record, e
	}
	j.State = "restored"
	return record, store()
}
