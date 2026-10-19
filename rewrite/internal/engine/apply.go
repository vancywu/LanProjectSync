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
				_ = os.RemoveAll(folder)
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
	// Backup() already copies and verifies each old file. Rehashing the entire
	// backup tree here doubled backup I/O for large projects.
	j := Journal{TemporaryOld: !backup, Format: 3, ID: id, Root: root, State: "applying", Time: Now(), Summary: Summary(p)}
	// Each action is revalidated immediately before its journal intent below.
	// VerifyTarget's separate full/quick pass is therefore redundant here and
	// used to make large trees pay for two target walks.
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
			for targetName := range p.Target {
				if targetName == candidate || strings.HasPrefix(targetName, candidate+"/") {
					j.Bulk = ""
					break
				}
			}
		}
		if j.Bulk != "" {
			// p.Target omits skipped links/invalid names. Require the actual
			// destination to be absent so a bulk rename cannot overwrite a
			// skipped target link that has no manifest entry.
			local, err := RootName(candidate)
			if err != nil {
				return "", err
			}
			if _, statErr := projectFS.Lstat(local); !os.IsNotExist(statErr) {
				j.Bulk = ""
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
			if len(actual) != len(p.Source) {
				return fmt.Errorf("暂存目录含未获批内容")
			}
			for name, v := range actual {
				expected, ok := p.Source[name]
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
			if _, e = projectFS.Lstat(to); !os.IsNotExist(e) {
				return fmt.Errorf("接收目录已出现，请重新申请")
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
				if a.Op == "copy" && a.Before != nil && a.Before.Kind == "file" {
					preserveStageACL(root, stage, a.Path, a.Before)
				}
				movedOld := false
				if !backup && a.Before != nil && a.Before.Kind == "file" {
					if dir := filepath.Dir(to); dir != "." && !oldDirs[dir] {
						if e = oldFS.MkdirAll(dir, 0700); e != nil {
							return e
						}
						oldDirs[dir] = true
					}
					if e = projectFS.Rename(to, filepath.Join(rollbackName, to)); e != nil {
						return e
					}
					movedOld = true
				}
				switch a.Op {
				case "mkdir":
					if !ensuredDirs[to] {
						e = projectFS.MkdirAll(to, 0700)
						if e == nil {
							ensuredDirs[to] = true
						}
					}
				case "copy":
					if dir := filepath.Dir(to); dir != "." && !ensuredDirs[dir] {
						e = projectFS.MkdirAll(dir, 0700)
						if e == nil {
							ensuredDirs[dir] = true
						}
					}
					from := filepath.Join(stageRootName, to)
					if e == nil {
						e = projectFS.Rename(from, to)
					}
					if e == nil {
						mt := time.Unix(0, a.After.MTime)
						e = projectFS.Chtimes(to, mt, mt)
					}
				case "delete":
					if a.Before.Kind == "dir" {
						dir, err := projectFS.OpenRoot(to)
						if err != nil {
							return err
						}
						f, err := dir.Open(".")
						if err != nil {
							dir.Close()
							return err
						}
						children, err := f.ReadDir(1)
						f.Close()
						dir.Close()
						if err != nil && err != io.EOF {
							return err
						}
						if len(children) == 0 {
							e = projectFS.Remove(to)
						} else {
							e = nil
						}
					} else {
						if !movedOld {
							e = projectFS.Remove(to)
						}
					}
				}
				if e != nil {
					return e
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
	cleanupStage(data, root, id)
	if !backup {
		stream.Close()
		oldFS.Close()
		if e = projectFS.RemoveAll(rollbackName); e != nil {
			return record, e
		}
		if e = os.RemoveAll(folder); e != nil {
			return record, e
		}
	}
	Report(report, "complete", int64(len(p.Actions)), int64(len(p.Actions)), "")
	return record, nil
}
