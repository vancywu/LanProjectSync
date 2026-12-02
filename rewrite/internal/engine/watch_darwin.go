//go:build darwin

package engine

/*
#cgo LDFLAGS: -framework CoreServices
#include <CoreServices/CoreServices.h>
#include <dispatch/dispatch.h>
#include <stdint.h>
#include <stdlib.h>

extern int lps_fsevents_start(const char *path, uintptr_t token, FSEventStreamRef *out_stream, dispatch_queue_t *out_queue);
extern void lps_fsevents_stop(FSEventStreamRef stream, dispatch_queue_t queue);
*/
import "C"

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"unsafe"
)

type darwinWatcher struct {
	abs         string
	initialInfo os.FileInfo
	notify      chan struct{}
	rootGone    chan struct{}
	goneOnce    sync.Once
}

var (
	fsWatchMu     sync.Mutex
	fsWatchNext   uintptr
	fsWatchByID   = map[uintptr]*darwinWatcher{}
)

//export goFSEventsCallback
func goFSEventsCallback(token uintptr, flags uint32) {
	fsWatchMu.Lock()
	w := fsWatchByID[token]
	fsWatchMu.Unlock()
	if w == nil {
		return
	}
	const rootLossFlags = uint32(C.kFSEventStreamEventFlagRootChanged | C.kFSEventStreamEventFlagUnmount)
	if flags&rootLossFlags != 0 {
		cur, err := os.Stat(w.abs)
		if err != nil || !cur.IsDir() || !os.SameFile(w.initialInfo, cur) {
			w.goneOnce.Do(func() { close(w.rootGone) })
			return
		}
	}
	select {
	case w.notify <- struct{}{}:
	default:
	}
}

// WatchDirectoryWait watches a project subtree using macOS FSEvents. Like the
// Windows implementation, it reports "something changed" and lets the caller
// debounce and run the conflict-safe scan/plan pipeline.
func WatchDirectoryWait(ctx context.Context, root string, changed func()) error {
	abs, err := filepath.Abs(root)
	if err != nil {
		return err
	}
	initialInfo, err := os.Stat(abs)
	if err != nil {
		return err
	}
	if !initialInfo.IsDir() {
		return fmt.Errorf("监听路径不是目录：%s", abs)
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return err
	}

	w := &darwinWatcher{
		abs:         abs,
		initialInfo: initialInfo,
		notify:      make(chan struct{}, 1),
		rootGone:    make(chan struct{}),
	}
	fsWatchMu.Lock()
	fsWatchNext++
	token := fsWatchNext
	fsWatchByID[token] = w
	fsWatchMu.Unlock()

	cPath := C.CString(resolved)
	var stream C.FSEventStreamRef
	var queue C.dispatch_queue_t
	started := C.lps_fsevents_start(cPath, C.uintptr_t(token), &stream, &queue)
	C.free(unsafe.Pointer(cPath))
	if started == 0 {
		fsWatchMu.Lock()
		delete(fsWatchByID, token)
		fsWatchMu.Unlock()
		return fmt.Errorf("启动 FSEvents 目录监听失败：%s", abs)
	}

	defer func() {
		// Stop and invalidate the stream before removing the token so no in-flight
		// dispatch callback observes a stale lookup or races teardown.
		C.lps_fsevents_stop(stream, queue)
		fsWatchMu.Lock()
		delete(fsWatchByID, token)
		fsWatchMu.Unlock()
	}()

	for {
		select {
		case <-ctx.Done():
			return ContextError(ctx)
		case <-w.rootGone:
			return fmt.Errorf("监听目录不可用：%s", abs)
		case <-w.notify:
			if err := ContextError(ctx); err != nil {
				return err
			}
			if changed != nil {
				changed()
			}
		}
	}
}
