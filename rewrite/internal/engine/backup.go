package engine

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
)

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
	return currentAtLocal(ctx, root, name, local)
}

// CurrentFastAt is the hashing counterpart of CurrentMetadataFastAt. The
// caller must validate the parent chain once (Apply caches that per directory);
// the file's content is still fully hashed.
func CurrentFastAt(ctx context.Context, root *os.Root, name string) (*Entry, error) {
	local, e := RootName(name)
	if e != nil {
		return nil, e
	}
	return currentAtLocal(ctx, root, name, local)
}

func currentAtLocal(ctx context.Context, root *os.Root, name, local string) (*Entry, error) {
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
