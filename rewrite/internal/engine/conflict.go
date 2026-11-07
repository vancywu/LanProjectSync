package engine

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
)

// CopyConflictFile stores a byte-for-byte copy of a local file under the
// project's internal .lps-conflicts directory. The destination root is created
// on demand and the copy is written through RootWrite, so a concurrent writer
// cannot leave a half-written conflict history entry.
func CopyConflictFile(ctx context.Context, projectRoot, copyRoot, name string) error {
	if err := asUser(func() error { return os.MkdirAll(copyRoot, 0700) }); err != nil {
		return err
	}
	source, err := OpenSafeRoot(projectRoot)
	if err != nil {
		return err
	}
	defer source.Close()
	target, err := OpenSafeRoot(copyRoot)
	if err != nil {
		return err
	}
	defer target.Close()
	if _, err := os.Stat(filepath.Join(copyRoot, filepath.FromSlash(name))); err == nil {
		return fmt.Errorf("冲突副本已存在")
	}
	return RootCopy(ctx, source, name, target, name)
}

// RestoreConflictFile copies a conflict-history file back over the project path.
// The caller is expected to confirm the overwrite in the UI. RootWrite uses a
// same-directory temporary file and rename, so the restore is atomic.
func RestoreConflictFile(ctx context.Context, projectRoot, copyRoot, name string) error {
	source, err := OpenSafeRoot(copyRoot)
	if err != nil {
		return err
	}
	defer source.Close()
	target, err := OpenSafeRoot(projectRoot)
	if err != nil {
		return err
	}
	defer target.Close()
	return RootCopy(ctx, source, name, target, name)
}
