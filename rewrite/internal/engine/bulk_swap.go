package engine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

var errBulkSwapOutOfDate = errors.New("接收目录已变化")

// bulkSwapEligible reports whether candidate can be replaced as one directory
// tree without losing any destination content. It is intentionally strict:
//
//   - every current target entry under candidate is still described by p.Target;
//   - every target file is either copied, explicitly deleted by mirror mode, or
//     hard-linked into the staged tree unchanged;
//   - every target directory is retained or present in the source manifest;
//   - no skipped/reparse/invalid-name entry is hidden under the tree;
//   - every copy action still matches its approved Before metadata/hash.
//
// Anything that cannot be represented safely (directory deletes, skipped or
// excluded target content, changed target files) falls back to the existing
// per-file journal/replace path. That keeps mirror semantics and exclusions
// unchanged while making a fully modelled tree one same-volume swap.
func bulkSwapEligible(ctx context.Context, projectFS *os.Root, candidate string, p Plan) (bool, error) {
	if projectFS == nil || candidate == "" || p.NoBulk {
		return false, nil
	}
	targetRoot, err := projectFS.OpenRoot(filepath.FromSlash(candidate))
	if err != nil {
		return false, nil
	}
	defer targetRoot.Close()
	children, skipped, err := scanAt(ctx, targetRoot, candidate, filepath.Join(projectFS.Name(), filepath.FromSlash(candidate)), nil, true, 16, nil, nil)
	if err != nil {
		return false, err
	}
	if len(skipped) != 0 {
		return false, nil
	}
	actual := Manifest{candidate: Entry{Kind: "dir"}}
	for name, entry := range children {
		actual[name] = entry
	}
	expectedTargets := 0
	for name, expected := range p.Target {
		if name != candidate && !strings.HasPrefix(name, candidate+"/") {
			continue
		}
		expectedTargets++
		current, ok := actual[name]
		if !ok || current.Kind != expected.Kind {
			return false, nil
		}
		if current.Kind == "file" && (current.Size != expected.Size || expected.MTime != 0 && !sameCurrentForPlan(&current, &expected, true)) {
			return false, nil
		}
	}
	if expectedTargets != len(actual) {
		return false, nil
	}
	actions := make(map[string]Action, len(p.Actions))
	for _, action := range p.Actions {
		if action.Path == candidate || strings.HasPrefix(action.Path, candidate+"/") {
			actions[action.Path] = action
		}
	}
	desired, ok := bulkSwapDesired(p, candidate)
	if !ok {
		return false, nil
	}
	for name, entry := range actual {
		if name == candidate {
			continue
		}
		switch entry.Kind {
		case "file":
			action, hasAction := actions[name]
			if hasAction {
				switch action.Op {
				case "delete":
					if _, sourceHas := p.Source[name]; sourceHas {
						return false, nil
					}
					continue
				case "copy":
					if action.Before == nil || action.Before.Kind != "file" {
						return false, nil
					}
					if _, sourceHas := p.Source[name]; !sourceHas || p.Source[name].Kind != "file" {
						return false, nil
					}
					current, err := CurrentMetadataFastAt(projectFS, name)
					if err != nil {
						return false, err
					}
					matches, compareErr := currentMatchesPlan(ctx, projectFS, name, current, action.Before, p.Quick)
					if compareErr != nil {
						return false, compareErr
					}
					if !matches {
						return false, nil
					}
					continue
				default:
					return false, nil
				}
			}
			// Unchanged or unselected destination content is hard-linked into
			// the staged tree, so it is retained rather than overwritten.
			if want, ok := desired[name]; !ok || want.Kind != "file" {
				return false, nil
			}
		case "dir":
			if action, hasAction := actions[name]; hasAction {
				if action.Op == "delete" || action.Op == "copy" {
					return false, nil
				}
			}
			if want, ok := desired[name]; !ok || want.Kind != "dir" {
				return false, nil
			}
		}
	}
	for _, action := range actions {
		switch action.Op {
		case "copy":
			if action.Before != nil && action.Before.Kind == "file" {
				continue
			}
			if _, sourceHas := p.Source[action.Path]; !sourceHas {
				return false, nil
			}
		case "delete":
			if target, ok := p.Target[action.Path]; !ok || target.Kind != "file" {
				return false, nil
			}
			if _, sourceHas := p.Source[action.Path]; sourceHas {
				return false, nil
			}
		case "mkdir":
		default:
			return false, nil
		}
	}
	for name, entry := range desired {
		if entry.Kind != "file" {
			continue
		}
		if _, sourceHas := p.Source[name]; sourceHas {
			continue
		}
		if target, ok := p.Target[name]; !ok || target.Kind != "file" {
			return false, nil
		}
	}
	return true, nil
}

// bulkSwapDesired builds the exact final manifest of the candidate subtree.
// Source entries win; destination files explicitly deleted are omitted;
// otherwise unselected destination files/directories are retained.
func bulkSwapDesired(p Plan, candidate string) (Manifest, bool) {
	desired := Manifest{}
	for name, entry := range p.Source {
		if name == candidate || strings.HasPrefix(name, candidate+"/") {
			desired[name] = entry
		}
	}
	if wanted := desired[candidate]; wanted.Kind != "dir" {
		return nil, false
	}
	actions := make(map[string]Action, len(p.Actions))
	for _, action := range p.Actions {
		if action.Path == candidate || strings.HasPrefix(action.Path, candidate+"/") {
			actions[action.Path] = action
		}
	}
	for name, entry := range p.Target {
		if name == candidate || !strings.HasPrefix(name, candidate+"/") {
			continue
		}
		action, hasAction := actions[name]
		if hasAction && action.Op == "delete" {
			if entry.Kind == "dir" {
				return nil, false
			}
			continue
		}
		if _, sourceHas := p.Source[name]; sourceHas {
			continue
		}
		if entry.Kind == "file" || entry.Kind == "dir" {
			desired[name] = entry
		}
	}
	return desired, true
}

func prepareBulkSwapStage(ctx context.Context, projectFS, stageFS *os.Root, stageRootName string, p Plan, desired Manifest) error {
	names := make([]string, 0, len(desired))
	for name := range desired {
		names = append(names, name)
	}
	sort.Strings(names)
	actions := make(map[string]Action, len(p.Actions))
	for _, action := range p.Actions {
		actions[action.Path] = action
	}
	for _, name := range names {
		if desired[name].Kind != "dir" {
			continue
		}
		if err := asUser(func() error { return stageFS.MkdirAll(filepath.FromSlash(name), 0700) }); err != nil {
			return err
		}
	}
	for _, name := range names {
		entry := desired[name]
		if entry.Kind != "file" {
			continue
		}
		local, err := RootName(name)
		if err != nil {
			return err
		}
		info, err := stageFS.Lstat(local)
		if err == nil {
			if !info.Mode().IsRegular() || info.Size() != entry.Size {
				return fmt.Errorf("暂存目录与批准内容不一致")
			}
			continue
		}
		if !os.IsNotExist(err) {
			return err
		}
		if action, hasAction := actions[name]; hasAction && action.Op == "copy" {
			return fmt.Errorf("暂存文件缺失：%s", name)
		}
		target, ok := p.Target[name]
		if !ok || target.Kind != "file" || target.Size != entry.Size {
			return errBulkSwapOutOfDate
		}
		targetAbs := filepath.Join(projectFS.Name(), filepath.FromSlash(name))
		stageAbs := filepath.Join(projectFS.Name(), filepath.FromSlash(filepath.Join(stageRootName, name)))
		if linkErr := os.Link(longPath(targetAbs), longPath(stageAbs)); linkErr != nil {
			if copyErr := RootCopy(ctx, projectFS, name, projectFS, filepath.ToSlash(filepath.Join(stageRootName, name))); copyErr != nil {
				if os.IsNotExist(copyErr) {
					return errBulkSwapOutOfDate
				}
				return copyErr
			}
		}
	}
	return nil
}

// commitBulkSwap moves the old destination tree aside and promotes the staged
// tree in one same-volume rename pair. The journal is written before the first
// rename; Restore can therefore recover from a crash at either boundary.
func commitBulkSwap(ctx context.Context, projectFS, stageFS *os.Root, stageRootName, candidate string, p Plan, j *Journal, record, streamPath string) error {
	eligible, err := bulkSwapEligible(ctx, projectFS, candidate, p)
	if err != nil {
		return err
	}
	if !eligible {
		return errBulkSwapOutOfDate
	}
	to, err := RootName(candidate)
	if err != nil {
		return err
	}
	from, err := RootName(filepath.ToSlash(filepath.Join(stageRootName, filepath.FromSlash(candidate))))
	if err != nil {
		return err
	}
	rollback := filepath.Join(".lps-rollback-"+j.ID, filepath.FromSlash(candidate))
	if err := asUser(func() error { return projectFS.MkdirAll(filepath.Dir(rollback), 0700) }); err != nil {
		return err
	}
	info, err := projectFS.Lstat(to)
	if err != nil || !info.IsDir() {
		if err == nil {
			err = fmt.Errorf("接收目录类型已变化")
		}
		return err
	}
	oldFile, err := projectFS.Open(to)
	if err != nil {
		return err
	}
	j.BulkSwap = true
	j.BulkOldIdentity = objectIdentityFromFile(oldFile, info)
	oldFile.Close()
	// A subtree swap bypasses commitStaged, so preserve the old target's ACLs
	// explicitly for every replaced file and directory. New entries keep the
	// stage's inherited ACL, matching the per-file path's best-effort rule.
	preserveBulkSwapACLs(projectFS, stageFS, candidate, p)
	if err := AtomicJSON(record, *j); err != nil {
		return err
	}
	stream, err := os.OpenFile(streamPath, os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	if _, err = stream.WriteString("{\"action\":-1,\"parents\":[]}\n"); err == nil {
		err = stream.Sync()
	}
	closeErr := stream.Close()
	if err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err := asUser(func() error { return renameRoot(projectFS, to, rollback) }); err != nil {
		return err
	}
	if err := asUser(func() error { return renameRoot(projectFS, from, to) }); err != nil {
		// Put the old tree back immediately; Restore remains the final safety
		// net if this restore rename also fails.
		_ = asUser(func() error { return renameRoot(projectFS, rollback, to) })
		return err
	}
	j.Applied = len(p.Actions)
	return nil
}

func preserveBulkSwapACLs(projectFS, stageFS *os.Root, candidate string, p Plan) {
	for name, entry := range p.Target {
		if name != candidate && !strings.HasPrefix(name, candidate+"/") {
			continue
		}
		if entry.Kind != "file" && entry.Kind != "dir" {
			continue
		}
		target := filepath.Join(projectFS.Name(), filepath.FromSlash(name))
		stage := filepath.Join(stageFS.Name(), filepath.FromSlash(name))
		targetInfo, targetErr := os.Lstat(target)
		stageInfo, stageErr := os.Lstat(stage)
		if targetErr != nil || stageErr != nil {
			continue
		}
		if entry.Kind == "file" && os.SameFile(targetInfo, stageInfo) {
			continue
		}
		_ = copyWindowsACL(target, stage)
	}
}

func bulkSwapTreeMatches(ctx context.Context, rootFS *os.Root, candidate string, desired Manifest) (bool, error) {
	targetRoot, err := rootFS.OpenRoot(filepath.FromSlash(candidate))
	if err != nil {
		return false, nil
	}
	defer targetRoot.Close()
	children, skipped, err := scanAt(ctx, targetRoot, candidate, filepath.Join(rootFS.Name(), filepath.FromSlash(candidate)), nil, true, 16, nil, nil)
	if err != nil {
		return false, err
	}
	if len(skipped) != 0 {
		return false, nil
	}
	actual := Manifest{candidate: Entry{Kind: "dir"}}
	for name, entry := range children {
		actual[name] = entry
	}
	if len(actual) != len(desired) {
		return false, nil
	}
	for name, want := range desired {
		got, ok := actual[name]
		if !ok || got.Kind != want.Kind {
			return false, nil
		}
		if want.Kind == "file" {
			if got.Size != want.Size {
				return false, nil
			}
			if want.SHA != nil {
				sha, err := RootHash(ctx, rootFS, name)
				if err != nil {
					return false, err
				}
				if sha != want.Hash() {
					return false, nil
				}
			}
		}
	}
	return true, nil
}

// moveProjectTreeToDiscard renames a project tree before deleting it. Windows
// cannot atomically delete a non-empty directory, so deleting in place leaves a
// half-removed project when one child is locked. The rename gives recovery a
// single, still-reversible step; the caller may remove the discard afterwards.
func moveProjectTreeToDiscard(rootFS *os.Root, target, id string) (string, error) {
	base := ".lps-discard-" + id
	for i := 0; i < 32; i++ {
		name := base
		if i > 0 {
			name = fmt.Sprintf("%s-%d", base, i)
		}
		discard, err := RootName(name)
		if err != nil {
			return "", err
		}
		_, statErr := rootFS.Lstat(discard)
		if statErr == nil {
			continue
		}
		if !os.IsNotExist(statErr) {
			return "", statErr
		}
		if err := asUser(func() error { return renameRoot(rootFS, target, discard) }); err != nil {
			return "", err
		}
		return discard, nil
	}
	return "", fmt.Errorf("无法为待删除目录分配临时名称")
}

func restoreBulkSwap(ctx context.Context, record string, rootFS *os.Root, j *Journal, p Plan, store func() error) (string, error) {
	if err := ContextError(ctx); err != nil {
		return record, err
	}
	target, err := RootName(j.Bulk)
	if err != nil {
		return record, err
	}
	rollback := filepath.Join(".lps-rollback-"+j.ID, filepath.FromSlash(j.Bulk))
	info, targetErr := rootFS.Lstat(target)
	rollbackInfo, rollbackErr := rootFS.Lstat(rollback)
	if targetErr != nil && !os.IsNotExist(targetErr) {
		return record, targetErr
	}
	if rollbackErr != nil && !os.IsNotExist(rollbackErr) {
		return record, rollbackErr
	}
	targetExists := targetErr == nil
	rollbackExists := rollbackErr == nil
	discard := ""
	if targetExists {
		if !info.IsDir() {
			return record, fmt.Errorf("接收目录类型已变化，无法安全恢复")
		}
		f, openErr := rootFS.Open(target)
		if openErr != nil {
			return record, openErr
		}
		identity := objectIdentityFromFile(f, info)
		f.Close()
		if j.BulkIdentity == "" || identity != j.BulkIdentity {
			// The old target was never moved (or was changed externally).
			// Leave it in place so recovery can never delete user content.
			if !rollbackExists {
				j.State = "restored"
				return record, store()
			}
			return record, fmt.Errorf("接收目录内容已变化，无法安全恢复")
		}
		if !rollbackExists {
			return record, fmt.Errorf("旧目录备份缺失，无法安全恢复")
		}
		desired, ok := bulkSwapDesired(p, j.Bulk)
		if !ok {
			return record, fmt.Errorf("恢复计划与接收目录不一致")
		}
		matches, matchErr := bulkSwapTreeMatches(ctx, rootFS, j.Bulk, desired)
		if matchErr != nil {
			return record, matchErr
		}
		if !matches {
			// Someone edited the newly swapped tree. Never delete it just
			// because the directory file ID still matches the journal.
			return record, fmt.Errorf("接收目录内容已变化，无法安全恢复")
		}
		if discard, err = moveProjectTreeToDiscard(rootFS, target, j.ID); err != nil {
			return record, err
		}
	}
	if rollbackExists {
		if !rollbackInfo.IsDir() {
			return record, fmt.Errorf("旧目录备份类型异常，无法安全恢复")
		}
		if j.BulkOldIdentity != "" {
			f, openErr := rootFS.Open(rollback)
			if openErr != nil {
				return record, openErr
			}
			identity := objectIdentityFromFile(f, rollbackInfo)
			f.Close()
			if identity != j.BulkOldIdentity {
				return record, fmt.Errorf("旧目录备份已变化，无法安全恢复")
			}
		}
		if err := asUser(func() error { return renameRoot(rootFS, rollback, target) }); err != nil {
			if discard != "" {
				_ = asUser(func() error { return renameRoot(rootFS, discard, target) })
			}
			return record, err
		}
	} else if !targetExists {
		return record, fmt.Errorf("旧目录备份缺失，无法安全恢复")
	}
	if discard != "" {
		_ = rootFS.RemoveAll(discard)
	}
	_ = rootFS.RemoveAll(".lps-rollback-" + j.ID)
	j.State = "restored"
	return record, store()
}
