package engine

import (
	"context"
	"path/filepath"
	"time"

	"golang.org/x/sys/windows"
)

const (
	watchFilter = windows.FILE_NOTIFY_CHANGE_FILE_NAME |
		windows.FILE_NOTIFY_CHANGE_DIR_NAME |
		windows.FILE_NOTIFY_CHANGE_SIZE |
		windows.FILE_NOTIFY_CHANGE_LAST_WRITE |
		windows.FILE_NOTIFY_CHANGE_CREATION |
		windows.FILE_NOTIFY_CHANGE_SECURITY
	waitObject0 = 0
	waitTimeout = 258
)

// WatchDirectoryWait watches a project subtree using the Windows change
// notification API. It deliberately reports only "something changed" and lets
// the app debounce and run the normal scan/plan pipeline; parsing raw
// ReadDirectoryChangesW records would add complexity without changing the
// conflict-safe semantics. The one-second wait keeps cancellation responsive.
func WatchDirectoryWait(ctx context.Context, root string, changed func()) error {
	path, err := filepath.Abs(root)
	if err != nil {
		return err
	}
	handle, err := windows.FindFirstChangeNotification(longPath(path), true, watchFilter)
	if err != nil {
		return err
	}
	defer windows.FindClose(handle)
	for {
		if err := ContextError(ctx); err != nil {
			return err
		}
		event, err := windows.WaitForSingleObject(handle, 1000)
		if err != nil {
			return err
		}
		switch event {
		case waitObject0:
			if err := windows.FindNextChangeNotification(handle); err != nil {
				return err
			}
			changed()
		case waitTimeout:
			continue
		default:
			// WAIT_ABANDONED or an unexpected wait result: retry once after a
			// short delay so the caller can observe cancellation.
			select {
			case <-ctx.Done():
				return ContextError(ctx)
			case <-time.After(200 * time.Millisecond):
			}
		}
	}
}
