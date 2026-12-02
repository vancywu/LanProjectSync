//go:build !windows && !darwin

package engine

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
)

// WatchDirectoryWait is the Phase-1 non-Windows placeholder. It validates that
// the project root exists as a directory and waits for cancellation so
// scheduled auto-sync keeps running without error spam until FSEvents lands.
func WatchDirectoryWait(ctx context.Context, root string, changed func()) error {
	path, err := filepath.Abs(root)
	if err != nil {
		return err
	}
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("监听路径不是目录：%s", path)
	}
	<-ctx.Done()
	return ContextError(ctx)
}
