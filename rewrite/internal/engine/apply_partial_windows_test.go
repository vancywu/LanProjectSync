//go:build windows

package engine

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

func lockWithoutDelete(t *testing.T, path string) windows.Handle {
	t.Helper()
	ptr, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	handle, err := windows.CreateFile(ptr, windows.GENERIC_READ,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil,
		windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	return handle
}

func TestPartialApplyRetriesLockedTargetAfterRelease(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "src")
	dst := filepath.Join(root, "dst")
	data := filepath.Join(root, "data")
	for _, dir := range []string{src, dst, data} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	put(t, src, "locked.txt", "new payload")
	put(t, src, "other.txt", "other payload")
	put(t, dst, "locked.txt", "old payload")
	p := plan(t, src, dst, []string{""}, false)
	id := ID()
	if err := createStage(data, dst, id, p); err != nil {
		t.Fatal(err)
	}
	stage, err := StageDir(dst, id)
	if err != nil {
		t.Fatal(err)
	}
	for _, action := range p.Actions {
		if action.Op != "copy" {
			continue
		}
		body, readErr := os.ReadFile(filepath.Join(src, filepath.FromSlash(action.Path)))
		if readErr != nil {
			t.Fatal(readErr)
		}
		put(t, stage, action.Path, string(body))
	}

	handle := lockWithoutDelete(t, filepath.Join(dst, "locked.txt"))
	record, failures, err := ApplyWithBackupPartial(context.Background(), dst, data, id, p, nil, false, nil, nil, nil, false)
	if err != nil {
		windows.CloseHandle(handle)
		t.Fatal(err)
	}
	if record == "" || len(failures) != 1 || failures[0].Path != "locked.txt" {
		windows.CloseHandle(handle)
		t.Fatalf("unexpected partial result: record=%q failures=%+v", record, failures)
	}
	body, err := os.ReadFile(filepath.Join(dst, "locked.txt"))
	if err != nil || string(body) != "old payload" {
		windows.CloseHandle(handle)
		t.Fatalf("locked target changed unexpectedly: %q err=%v", body, err)
	}
	other, err := os.ReadFile(filepath.Join(dst, "other.txt"))
	if err != nil || string(other) != "other payload" {
		windows.CloseHandle(handle)
		t.Fatalf("unlocked file was not applied: %q err=%v", other, err)
	}
	if !RetryExists(data, id) {
		windows.CloseHandle(handle)
		t.Fatal("retry record was not preserved")
	}
	if views := ListRetryViews(data); len(views) != 1 || views[0].Count != 1 {
		windows.CloseHandle(handle)
		t.Fatalf("unexpected retry views: %+v", views)
	}
	if err := windows.CloseHandle(handle); err != nil {
		t.Fatal(err)
	}
	_, failures, err = RetryApply(context.Background(), data, id, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(failures) != 0 {
		t.Fatalf("retry still failed: %+v", failures)
	}
	body, err = os.ReadFile(filepath.Join(dst, "locked.txt"))
	if err != nil || string(body) != "new payload" {
		t.Fatalf("retry did not apply target: %q err=%v", body, err)
	}
	if RetryExists(data, id) {
		t.Fatal("retry record survived success")
	}
	if _, err := os.Stat(stage); !os.IsNotExist(err) {
		t.Fatalf("stage survived retry: %v", err)
	}
}
