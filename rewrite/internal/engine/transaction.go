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
	"sort"
	"strings"
	"time"
)

type Journal struct {
	TemporaryOld bool    `json:"temporary_old,omitempty"`
	Format       int     `json:"format"`
	ID           string  `json:"id"`
	Root         string  `json:"root"`
	State        string  `json:"state"`
	Time         float64 `json:"time"`
	Summary      Metrics `json:"summary"`
	Digest       string  `json:"plan_digest"`
	Applied      int     `json:"applied_count"`
	Bulk         string  `json:"bulk_directory,omitempty"`
	BulkIdentity string  `json:"bulk_identity,omitempty"`
}
type Intent struct {
	Action  int      `json:"action"`
	Parents []string `json:"parents"`
}

func StageDir(root, id string) (string, error) {
	if len(id) != 32 || strings.Trim(id, "0123456789abcdef") != "" {
		return "", fmt.Errorf("任务编号无效")
	}
	return Safe(root, ".lps-transfer-"+id)
}
func createStage(data, root, id string, p Plan) error {
	if _, e := StageDir(root, id); e != nil {
		return e
	}
	projectFS, e := OpenSafeRoot(root)
	if e != nil {
		return e
	}
	defer projectFS.Close()
	free, e := diskFree(root)
	if e != nil {
		return e
	}
	need := Summary(p).Bytes
	const reserve = uint64(16 * Chunk)
	if need < 0 || free < reserve || uint64(need) > free-reserve {
		return fmt.Errorf("磁盘空间不足")
	}
	if e = projectFS.Mkdir(".lps-transfer-"+id, 0700); e != nil {
		return e
	}
	return AtomicJSON(filepath.Join(data, "staging", id, "external.json"), map[string]string{"root": root, "job_id": id})
}
func cleanupStage(data, root, id string) {
	if len(id) == 32 && strings.Trim(id, "0123456789abcdef") == "" {
		if projectFS, e := OpenSafeRoot(root); e == nil {
			_ = projectFS.RemoveAll(".lps-transfer-" + id)
			projectFS.Close()
		}
	}
	os.RemoveAll(filepath.Join(data, "staging", id))
}
func prepareBackup(ctx context.Context, root string, p Plan, folder string, report Reporter, enabled bool) error {
	if !enabled {
		return ContextError(ctx)
	}
	return Backup(ctx, root, p, folder, report)
}
func Backup(ctx context.Context, root string, p Plan, folder string, report Reporter) error {
	count := int64(0)
	for _, a := range p.Actions {
		if a.Before != nil && a.Before.Kind == "file" {
			count++
		}
	}
	Report(report, "backup", 0, count, "")
	done := int64(0)
	t := throttle{}
	if e := os.MkdirAll(folder, 0700); e != nil {
		return e
	}
	backupBytes := uint64(0)
	for _, action := range p.Actions {
		if action.Before == nil || action.Before.Kind != "file" {
			continue
		}
		if action.Before.Size < 0 || uint64(action.Before.Size) > ^uint64(0)-backupBytes {
			return fmt.Errorf("备份大小超出支持范围")
		}
		backupBytes += uint64(action.Before.Size)
	}
	free, err := diskFree(folder)
	if err != nil {
		return err
	}
	const reserve = uint64(16 * Chunk)
	if free < reserve || backupBytes > free-reserve {
		return fmt.Errorf("备份磁盘空间不足")
	}
	if e := AtomicJSON(filepath.Join(folder, "backup.json"), map[string]string{"root": root}); e != nil {
		return e
	}
	projectFS, e := OpenSafeRoot(root)
	if e != nil {
		return e
	}
	defer projectFS.Close()
	oldPath := filepath.Join(folder, "old")
	if e = os.MkdirAll(oldPath, 0700); e != nil {
		return e
	}
	oldFS, e := OpenSafeRoot(oldPath)
	if e != nil {
		return e
	}
	defer oldFS.Close()
	for _, a := range p.Actions {
		if a.Before == nil || a.Before.Kind != "file" {
			continue
		}
		if p.Quick {
			current, err := CurrentMetadataAt(projectFS, a.Path)
			if err != nil {
				return err
			}
			if !sameForPlan(current, a.Before, true) {
				return fmt.Errorf("备份前文件已变化：%s", a.Path)
			}
			hash, err := copyBackupDigest(ctx, projectFS, oldFS, a.Path, a.Before)
			if err != nil {
				return err
			}
			if a.Before.SHA != nil && hash != a.Before.Hash() {
				return fmt.Errorf("备份期间文件发生变化：%s", a.Path)
			}
			a.Before.SHA = HashPtr(hash)
			p.Target[a.Path] = *a.Before
			done++
			if t.allow(done == count) {
				Report(report, "backup", done, count, a.Path)
			}
			continue
		}
		if e = RootCopy(ctx, projectFS, a.Path, oldFS, a.Path); e != nil {
			return e
		}
		hash, e := RootHash(ctx, oldFS, a.Path)
		if e != nil || hash != a.Before.Hash() {
			return fmt.Errorf("备份期间文件发生变化：%s", a.Path)
		}
		done++
		if t.allow(done == count) {
			Report(report, "backup", done, count, a.Path)
		}
	}
	return nil
}
func VerifyTarget(ctx context.Context, root string, p Plan, rules []string, standalone bool, cache *Cache, report Reporter) error {
	if p.Quick {
		return verifyPlanPaths(ctx, root, p, report)
	}
	var current Manifest
	var e error
	if standalone {
		current, e = ScanSelected(ctx, root, p.Selections[0], rules, cache, report)
	} else {
		current, _, e = Scan(ctx, root, rules, false, 16, cache, report)
		current = Scope(current, p.Selections)
	}
	if e != nil {
		return e
	}
	if !Equivalent(current, p.Target) {
		return fmt.Errorf("目标文件已变化，请重新检查并申请")
	}
	return nil
}
func Current(ctx context.Context, root, name string) (*Entry, error) {
	rootFS, e := OpenSafeRoot(root)
	if e != nil {
		return nil, e
	}
	defer rootFS.Close()
	return CurrentAt(ctx, rootFS, name)
}

func CurrentAt(ctx context.Context, root *os.Root, name string) (*Entry, error) {
	local, e := RootSafe(root, name)
	if e != nil {
		return nil, e
	}
	fi, e := root.Lstat(local)
	if os.IsNotExist(e) {
		return nil, nil
	}
	if e != nil {
		return nil, e
	}
	if linked(filepath.Join(root.Name(), local), fi) || fi.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("拒绝访问链接：%s", name)
	}
	if fi.IsDir() {
		return &Entry{Kind: "dir"}, nil
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("不支持的文件类型：%s", name)
	}
	f, e := root.Open(local)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	opened, e := f.Stat()
	if e != nil || !opened.Mode().IsRegular() || !os.SameFile(fi, opened) {
		if e != nil {
			return nil, e
		}
		return nil, fmt.Errorf("文件在检查期间发生变化：%s", name)
	}
	sha, e := hashReader(ctx, f)
	if e != nil {
		return nil, e
	}
	after, e := root.Lstat(local)
	if e != nil || !os.SameFile(opened, after) || after.Size() != opened.Size() || after.ModTime() != opened.ModTime() || linked(filepath.Join(root.Name(), local), after) {
		return nil, fmt.Errorf("文件在检查期间发生变化：%s", name)
	}
	return &Entry{Kind: "file", Size: opened.Size(), SHA: HashPtr(sha), MTime: opened.ModTime().UnixNano()}, nil
}

func rootEntryIdentity(root *os.Root, name string) (string, error) {
	local, err := RootSafe(root, name)
	if err != nil {
		return "", err
	}
	f, err := root.Open(local)
	if err != nil {
		return "", err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() {
		if err != nil {
			return "", err
		}
		return "", fmt.Errorf("暂存文件类型无效")
	}
	return fmt.Sprintf("%d|%d|%s", fi.Size(), fi.ModTime().UnixNano(), identityFile(f)), nil
}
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
		if _, e := RootSafe(stageFS, a.Path); e != nil {
			return "", e
		}
		stamp, e := rootEntryIdentity(stageFS, a.Path)
		if e != nil {
			return "", e
		}
		if verified[a.Path] != stamp {
			sha, e := RootHash(ctx, stageFS, a.Path)
			if e != nil || sha != a.After.Hash() {
				return "", fmt.Errorf("暂存文件校验失败：%s", a.Path)
			}
		}
		done++
		if t.allow(done == total) {
			Report(report, "verify", done, total, a.Path)
		}
	}
	for _, a := range p.Actions {
		if backup && a.Before != nil && a.Before.Kind == "file" {
			sha, e := RootHash(ctx, oldFS, a.Path)
			if e != nil || sha != a.Before.Hash() {
				return "", fmt.Errorf("旧版本备份校验失败")
			}
		}
	}
	if e = VerifyTarget(ctx, root, p, rules, standalone, cache, report); e != nil {
		return "", e
	}
	j := Journal{TemporaryOld: !backup, Format: 3, ID: id, Root: root, State: "applying", Time: Now(), Summary: Summary(p)}
	if len(p.Target) == 0 {
		// A new selected project subtree can be promoted atomically just like a
		// standalone folder. Its exact content and identity use the same journal
		// and restoration rules, with no per-file move intents.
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
			// Missing implicit parents require ordinary logged creation so restore
			// can remove only those parents this operation actually introduced.
			if parent := path.Dir(candidate); parent != "." {
				info, err := projectFS.Stat(filepath.FromSlash(parent))
				if err != nil || !info.IsDir() {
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
					stamp, e := rootEntryIdentity(stageFS, a.Path)
					if e != nil {
						return e
					}
					if verified[a.Path] != stamp {
						sha, e := RootHash(ctx, stageFS, a.Path)
						if e != nil || sha != a.After.Hash() {
							return fmt.Errorf("暂存文件已变化")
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
		for start := 0; start < len(p.Actions); start += journalGroupSize {
			end := min(start+journalGroupSize, len(p.Actions))
			intents := make([]Intent, 0, end-start)
			toNames := make([]string, 0, end-start)
			// Persist all intents before mutating this group. If the process exits
			// mid-group, recovery can safely restore actions that were not reached.
			for i := start; i < end; i++ {
				if e := ContextError(ctx); e != nil {
					return e
				}
				a := p.Actions[i]
				var current *Entry
				var currentErr error
				if p.Quick {
					current, currentErr = CurrentMetadataAt(projectFS, a.Path)
				} else {
					current, currentErr = CurrentAt(ctx, projectFS, a.Path)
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
						local, pathErr := RootName(parent)
						if pathErr != nil {
							return pathErr
						}
						if _, statErr := projectFS.Stat(local); os.IsNotExist(statErr) {
							parents = append(parents, parent)
						} else if statErr != nil {
							return statErr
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
				movedOld := false
				if !backup && a.Before != nil && a.Before.Kind == "file" {
					if dir := filepath.Dir(to); dir != "." {
						if e = oldFS.MkdirAll(dir, 0700); e != nil {
							return e
						}
					}
					if e = projectFS.Rename(to, filepath.Join(rollbackName, to)); e != nil {
						return e
					}
					movedOld = true
				}
				switch a.Op {
				case "mkdir":
					e = projectFS.MkdirAll(to, 0700)
				case "copy":
					if dir := filepath.Dir(to); dir != "." {
						e = projectFS.MkdirAll(dir, 0700)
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
		p, e = BuildPlanMode(p.Source, p.Target, p.Selections, p.Mirror, p.Quick)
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
	ops, e := openOperationIndex(filepath.Join(folder, "operations.jsonl"), p, originalJournal, j.Format, j.Bulk)
	if e != nil {
		return record, e
	}
	defer ops.Close()
	if j.Bulk != "" {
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
			if e = rootFS.RemoveAll(target); e != nil {
				return record, e
			}
		} else if !os.IsNotExist(statErr) {
			return record, statErr
		}
		j.State = "restored"
		return record, store()
	}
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
		if !force && !Same(cur, a.After) && !sameForPlan(cur, a.Before, j.TemporaryOld && p.Quick) && !(j.TemporaryOld && cur == nil && a.Before != nil && a.Before.Kind == "file") {
			return record, fmt.Errorf("文件在同步后已变化：%s", a.Path)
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
				if old == nil && sameForPlan(cur, a.Before, p.Quick) {
					continue
				}
				if !sameForPlan(old, a.Before, true) {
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
	Report(report, "apply", 0, int64(ops.Len()), "")
	for i := ops.Len() - 1; i >= 0; i-- {
		if e = ContextError(ctx); e != nil {
			return record, e
		}
		in, readErr := ops.At(i)
		if readErr != nil {
			return record, readErr
		}
		a := p.Actions[in.Action]
		to, e := RootName(a.Path)
		if e != nil {
			return record, e
		}
		if a.Before == nil {
			if _, e := rootFS.Lstat(to); e == nil {
				e = rootFS.Remove(to)
				if e != nil {
					return record, e
				}
			} else if !os.IsNotExist(e) {
				return record, e
			}
		} else if a.Before.Kind == "dir" {
			if e = rootFS.MkdirAll(to, 0700); e != nil {
				return record, e
			}
		} else {
			if oldErr != nil {
				return record, oldErr
			}
			if j.TemporaryOld {
				old, e := CurrentMetadataAt(oldFS, a.Path)
				if e != nil {
					return record, e
				}
				if old != nil {
					if e = rootFS.Rename(filepath.Join(".lps-rollback-"+j.ID, to), to); e != nil {
						return record, e
					}
				}
			} else if e = RootCopy(ctx, oldFS, a.Path, rootFS, a.Path); e != nil {
				return record, e
			}
			mt := time.Unix(0, a.Before.MTime)
			if e = rootFS.Chtimes(to, mt, mt); e != nil {
				return record, e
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
	j.State = "restored"
	return record, store()
}

type BackupRecord struct {
	ID      string  `json:"id"`
	Root    string  `json:"root"`
	State   string  `json:"state"`
	Time    float64 `json:"time"`
	Summary Metrics `json:"summary"`
	Record  string  `json:"-"`
	Legacy  bool    `json:"legacy"`
}

func Backups(data, legacy string) []BackupRecord {
	out := []BackupRecord{}
	for _, base := range []string{data, legacy} {
		if base == "" {
			continue
		}
		records, _ := filepath.Glob(filepath.Join(base, "backups", "*", "journal.json"))
		for _, record := range records {
			raw, e := os.ReadFile(record)
			if e != nil {
				continue
			}
			var j Journal
			if json.Unmarshal(raw, &j) != nil {
				continue
			}
			id := filepath.Base(filepath.Dir(record))
			if base == legacy {
				id = "legacy:" + id
			}
			out = append(out, BackupRecord{id, j.Root, j.State, j.Time, j.Summary, record, base == legacy})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Time > out[j].Time })
	return out
}
func CleanBackups(data, root string) error {
	records, _ := filepath.Glob(filepath.Join(data, "backups", "*"))
	for _, folder := range records {
		fi, e := os.Lstat(folder)
		if e != nil || linked(folder, fi) {
			continue
		}
		var value struct {
			Root  string `json:"root"`
			State string `json:"state"`
		}
		raw, e := os.ReadFile(filepath.Join(folder, "journal.json"))
		if os.IsNotExist(e) {
			raw, e = os.ReadFile(filepath.Join(folder, "backup.json"))
		}
		if e != nil || json.Unmarshal(raw, &value) != nil {
			continue
		}
		if value.State == "applying" || value.State == "restoring" || value.State == "recovery_required" {
			return fmt.Errorf("请先恢复中断任务")
		}
		if root == "" || strings.EqualFold(filepath.Clean(root), filepath.Clean(value.Root)) {
			if e = os.RemoveAll(folder); e != nil {
				return e
			}
		}
	}
	return nil
}

// Registry ownership prevents startup cleanup from touching arbitrary project folders.
func CleanupStaleStages(data string) {
	entries, _ := os.ReadDir(filepath.Join(data, "staging"))
	for _, entry := range entries {
		if !entry.IsDir() || len(entry.Name()) != 32 || strings.Trim(entry.Name(), "0123456789abcdef") != "" {
			continue
		}
		var pointer struct {
			Root string `json:"root"`
			ID   string `json:"job_id"`
		}
		bytes, err := os.ReadFile(filepath.Join(data, "staging", entry.Name(), "external.json"))
		if err != nil || json.Unmarshal(bytes, &pointer) != nil || pointer.ID != entry.Name() || pointer.Root == "" {
			continue
		}
		root, err := filepath.Abs(pointer.Root)
		if err != nil || root != pointer.Root || rootValid(root) != nil {
			continue
		}
		cleanupStage(data, root, pointer.ID)
	}
}
