package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type Journal struct {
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
	stage, e := StageDir(root, id)
	if e != nil {
		return e
	}
	free, e := diskFree(root)
	if e != nil {
		return e
	}
	need := Summary(p).Bytes
	for _, a := range p.Actions {
		if a.Before != nil && a.Before.Kind == "file" {
			need += a.Before.Size
		}
	}
	if uint64(need)+16*Chunk > free {
		return fmt.Errorf("磁盘空间不足")
	}
	if e = os.Mkdir(stage, 0700); e != nil {
		return e
	}
	return AtomicJSON(filepath.Join(data, "staging", id, "external.json"), map[string]string{"root": root, "job_id": id})
}
func cleanupStage(data, root, id string) {
	stage, e := StageDir(root, id)
	if e == nil {
		if fi, e := os.Lstat(stage); e == nil && !linked(stage, fi) {
			os.RemoveAll(stage)
		}
	}
	os.RemoveAll(filepath.Join(data, "staging", id))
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
	if e := AtomicJSON(filepath.Join(folder, "backup.json"), map[string]string{"root": root}); e != nil {
		return e
	}
	for _, a := range p.Actions {
		if a.Before == nil || a.Before.Kind != "file" {
			continue
		}
		from, e := Safe(root, a.Path)
		if e != nil {
			return e
		}
		to, e := Safe(filepath.Join(folder, "old"), a.Path)
		if e != nil {
			return e
		}
		if e = CopyFile(ctx, from, to); e != nil {
			return e
		}
		hash, e := Hash(ctx, to)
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
	file, e := Safe(root, name)
	if e != nil {
		return nil, e
	}
	fi, e := os.Lstat(file)
	if os.IsNotExist(e) {
		return nil, nil
	}
	if e != nil {
		return nil, e
	}
	if linked(file, fi) {
		return nil, fmt.Errorf("拒绝访问链接：%s", name)
	}
	if fi.IsDir() {
		return &Entry{Kind: "dir"}, nil
	}
	sha, e := Hash(ctx, file)
	if e != nil {
		return nil, e
	}
	return &Entry{Kind: "file", Size: fi.Size(), SHA: HashPtr(sha), MTime: fi.ModTime().UnixNano()}, nil
}
func entryIdentity(file string) (string, error) {
	fi, e := os.Lstat(file)
	if e != nil {
		return "", e
	}
	if linked(file, fi) || !fi.Mode().IsRegular() {
		return "", fmt.Errorf("暂存文件类型无效")
	}
	return fmt.Sprintf("%d|%d|%s", fi.Size(), fi.ModTime().UnixNano(), identity(file, fi)), nil
}
func Apply(ctx context.Context, root, data, id string, p Plan, rules []string, standalone bool, verified map[string]string, cache *Cache, report Reporter) (string, error) {
	if e := ValidatePlan(p, false); e != nil {
		return "", e
	}
	if e := VerifyTarget(ctx, root, p, rules, standalone, cache, report); e != nil {
		return "", e
	}
	stage, e := StageDir(root, id)
	if e != nil {
		return "", e
	}
	folder := filepath.Join(data, "backups", id)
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
		file, e := Safe(stage, a.Path)
		if e != nil {
			return "", e
		}
		stamp, e := entryIdentity(file)
		if e != nil {
			return "", e
		}
		if verified[a.Path] != stamp {
			sha, e := Hash(ctx, file)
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
		if a.Before != nil && a.Before.Kind == "file" {
			old, e := Safe(filepath.Join(folder, "old"), a.Path)
			if e != nil {
				return "", e
			}
			sha, e := Hash(ctx, old)
			if e != nil || sha != a.Before.Hash() {
				return "", fmt.Errorf("旧版本备份校验失败")
			}
		}
	}
	if e = VerifyTarget(ctx, root, p, rules, standalone, cache, report); e != nil {
		return "", e
	}
	j := Journal{Format: 3, ID: id, Root: root, State: "applying", Time: Now(), Summary: Summary(p)}
	if standalone && len(p.Target) == 0 && p.Source[p.Selections[0]].Kind == "dir" {
		j.Bulk = p.Selections[0]
	}
	if e = AtomicJSON(filepath.Join(folder, "plan.json"), p); e != nil {
		return "", e
	}
	planBytes, _ := json.Marshal(p)
	j.Digest = Digest(planBytes)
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
				file, e := Safe(stage, a.Path)
				if e != nil {
					return e
				}
				if a.Op == "mkdir" {
					if e = os.MkdirAll(file, 0700); e != nil {
						return e
					}
				} else {
					stamp, e := entryIdentity(file)
					if e != nil {
						return e
					}
					if verified[a.Path] != stamp {
						sha, e := Hash(ctx, file)
						if e != nil || sha != a.After.Hash() {
							return fmt.Errorf("暂存文件已变化")
						}
					}
					stampTime := time.Unix(0, a.After.MTime)
					if e = os.Chtimes(file, stampTime, stampTime); e != nil {
						return e
					}
				}
				if t.allow(i+1 == len(p.Actions)) {
					Report(report, "apply", int64(i+1), int64(len(p.Actions)), a.Path)
				}
			}
			actual, _, e := Scan(ctx, stage, nil, true, 16, nil, nil)
			if e != nil {
				return e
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
			from, e := Safe(stage, j.Bulk)
			if e != nil {
				return e
			}
			to, e := Safe(root, j.Bulk)
			if e != nil {
				return e
			}
			if _, e = os.Lstat(to); !os.IsNotExist(e) {
				return fmt.Errorf("接收目录已出现，请重新申请")
			}
			stageInfo, e := os.Stat(from)
			if e != nil {
				return e
			}
			j.BulkIdentity = objectIdentity(from, stageInfo)
			if e = AtomicJSON(record, j); e != nil {
				return e
			}
			if _, e = stream.WriteString(`{"action":-1,"parents":[]}` + "\n"); e != nil {
				return e
			}
			if e = stream.Sync(); e != nil {
				return e
			}
			if e = os.Rename(from, to); e != nil {
				return e
			}
			applied = len(p.Actions)
			return nil
		}
		for i, a := range p.Actions {
			if e := ContextError(ctx); e != nil {
				return e
			}
			current, e := Current(ctx, root, a.Path)
			if e != nil {
				return e
			}
			if !Same(current, a.Before) {
				return fmt.Errorf("应用前文件已变化：%s", a.Path)
			}
			to, e := Safe(root, a.Path)
			if e != nil {
				return e
			}
			parents := []string{}
			if a.Op == "copy" || a.Op == "mkdir" {
				for par := path.Dir(a.Path); par != "."; par = path.Dir(par) {
					file, e := Safe(root, par)
					if e != nil {
						return e
					}
					if _, e = os.Stat(file); os.IsNotExist(e) {
						parents = append(parents, par)
					}
				}
			}
			intent, _ := json.Marshal(Intent{i, parents})
			if _, e = stream.Write(append(intent, '\n')); e != nil {
				return e
			}
			if e = stream.Sync(); e != nil {
				return e
			}
			switch a.Op {
			case "mkdir":
				e = os.MkdirAll(to, 0700)
			case "copy":
				from, err := Safe(stage, a.Path)
				if err != nil {
					return err
				}
				if e = os.MkdirAll(filepath.Dir(to), 0700); e == nil {
					e = replaceFile(from, to)
				}
				if e == nil {
					mt := time.Unix(0, a.After.MTime)
					e = os.Chtimes(to, mt, mt)
				}
			case "delete":
				if a.Before.Kind == "dir" {
					children, err := os.ReadDir(to)
					if err != nil {
						return err
					}
					if len(children) == 0 {
						e = os.Remove(to)
					} else {
						e = nil
					}
				} else {
					e = os.Remove(to)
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
		return nil
	}()
	j.Applied = applied
	if applyErr != nil {
		stream.Close()
		if _, e = Restore(context.Background(), record, false, report); e != nil {
			j.State = "recovery_required"
			AtomicJSON(record, j)
			return record, fmt.Errorf("%v；恢复未完成：%v", applyErr, e)
		}
		j.State = "rolled_back"
		AtomicJSON(record, j)
		return record, applyErr
	}
	j.State = "complete"
	if e = AtomicJSON(record, j); e != nil {
		return record, e
	}
	cleanupStage(data, root, id)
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
	if e = rootValid(j.Root); e != nil {
		return record, e
	}
	var p Plan
	raw, e = os.ReadFile(filepath.Join(folder, "plan.json"))
	if os.IsNotExist(e) && j.Format < 2 {
		var legacy struct {
			Plan json.RawMessage `json:"plan"`
		}
		if json.Unmarshal(originalJournal, &legacy) == nil && len(legacy.Plan) > 0 {
			raw = legacy.Plan
			e = nil
		}
	}
	if e != nil {
		return record, e
	}
	if j.Digest != "" && Digest(raw) != j.Digest {
		return record, fmt.Errorf("恢复计划损坏，备份已保留")
	}
	if e = json.Unmarshal(raw, &p); e != nil {
		return record, e
	}
	if len(p.Actions) == 0 {
		p, e = BuildPlan(p.Source, p.Target, p.Selections, p.Mirror)
		if e != nil {
			return record, e
		}
	}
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
	raw, e = os.ReadFile(filepath.Join(folder, "operations.jsonl"))
	if os.IsNotExist(e) && j.Format < 2 {
		var legacy struct {
			Applied []Action `json:"applied"`
			Parents []string `json:"created_parents"`
		}
		if json.Unmarshal(originalJournal, &legacy) == nil {
			raw = nil
			for i, action := range legacy.Applied {
				index := -2
				for k, v := range p.Actions {
					if v.Path == action.Path && v.Op == action.Op {
						index = k
						break
					}
				}
				if index < 0 {
					return record, fmt.Errorf("恢复记录无效")
				}
				in := Intent{Action: index}
				if i == 0 {
					in.Parents = legacy.Parents
				}
				line, _ := json.Marshal(in)
				raw = append(raw, line...)
				raw = append(raw, '\n')
			}
			e = nil
		}
	}
	if e != nil {
		return record, e
	}
	lines := strings.Split(string(raw), "\n")
	ops := []Intent{}
	for _, line := range lines[:len(lines)-1] {
		if line == "" {
			continue
		}
		var in Intent
		if e = json.Unmarshal([]byte(line), &in); e != nil {
			return record, e
		}
		if in.Action >= len(p.Actions) || in.Action < -1 {
			return record, fmt.Errorf("恢复记录无效")
		}
		for _, parent := range in.Parents {
			if _, err := Relative(parent); err != nil || in.Action < 0 || !strings.HasPrefix(p.Actions[in.Action].Path, parent+"/") {
				return record, fmt.Errorf("恢复目录记录无效")
			}
		}
		ops = append(ops, in)
	}
	if j.Bulk != "" {
		intended := j.Format <= 2 && len(ops) > 0
		for _, op := range ops {
			if op.Action == -1 {
				intended = true
			}
		}
		if !intended {
			j.State = "restored"
			return record, store()
		}
		target, e := Safe(j.Root, j.Bulk)
		if e != nil {
			return record, e
		}
		if fi, statErr := os.Stat(target); statErr == nil {
			if j.BulkIdentity != "" && objectIdentity(target, fi) != j.BulkIdentity {
				return record, fmt.Errorf("接收目录已被替换，无法安全恢复")
			}
			m, warnings, e := Scan(ctx, target, nil, false, 16, nil, nil)
			if e != nil {
				return record, e
			}
			if len(warnings) > 0 {
				return record, fmt.Errorf("目录含新增保留名称，无法安全恢复")
			}
			out := Manifest{j.Bulk: Entry{Kind: "dir"}}
			for name, v := range m {
				out[j.Bulk+"/"+name] = v
			}
			if !Equivalent(out, p.Source) && !force {
				return record, fmt.Errorf("目录在传输后已变化，无法安全恢复")
			}
			if e = os.RemoveAll(target); e != nil {
				return record, e
			}
		}
		j.State = "restored"
		return record, store()
	}
	for _, in := range ops {
		a := p.Actions[in.Action]
		cur, e := Current(ctx, j.Root, a.Path)
		if e != nil {
			return record, e
		}
		if !force && !Same(cur, a.After) && !Same(cur, a.Before) {
			return record, fmt.Errorf("文件在同步后已变化：%s", a.Path)
		}
		if a.Before != nil && a.Before.Kind == "file" {
			old, e := Safe(filepath.Join(folder, "old"), a.Path)
			if e != nil {
				return record, e
			}
			sha, e := Hash(ctx, old)
			if e != nil || sha != a.Before.Hash() {
				return record, fmt.Errorf("恢复备份已损坏：%s", a.Path)
			}
		}
	}
	j.State = "restoring"
	if e = store(); e != nil {
		return record, e
	}
	Report(report, "apply", 0, int64(len(ops)), "")
	for i := len(ops) - 1; i >= 0; i-- {
		if e = ContextError(ctx); e != nil {
			return record, e
		}
		a := p.Actions[ops[i].Action]
		to, e := Safe(j.Root, a.Path)
		if e != nil {
			return record, e
		}
		if a.Before == nil {
			if fi, e := os.Stat(to); e == nil {
				if fi.IsDir() {
					e = os.Remove(to)
				} else {
					e = os.Remove(to)
				}
				if e != nil {
					return record, e
				}
			}
		} else if a.Before.Kind == "dir" {
			if e = os.MkdirAll(to, 0700); e != nil {
				return record, e
			}
		} else {
			old, e := Safe(filepath.Join(folder, "old"), a.Path)
			if e != nil {
				return record, e
			}
			tmp := to + ".lps-restore-" + ID()
			if e = CopyFile(ctx, old, tmp); e != nil {
				os.Remove(tmp)
				return record, e
			}
			if e = replaceFile(tmp, to); e != nil {
				os.Remove(tmp)
				return record, e
			}
			mt := time.Unix(0, a.Before.MTime)
			os.Chtimes(to, mt, mt)
		}
		for _, par := range ops[i].Parents {
			file, e := Safe(j.Root, par)
			if e == nil {
				os.Remove(file)
			}
		}
		Report(report, "apply", int64(len(ops)-i), int64(len(ops)), a.Path)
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
