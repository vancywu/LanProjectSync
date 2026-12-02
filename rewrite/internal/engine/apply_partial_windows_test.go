//go:build windows

package engine

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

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

func TestStageBatchRetriesWindowsSharingViolation(t *testing.T) {
	path := t.TempDir()
	put(t, path, "pkg/file.dat", "stale")
	name := filepath.Join(path, "pkg", "file.dat")
	handle := lockWithoutDelete(t, name)
	root := mustOpenRoot(t, path)
	writer := newStageBatchWriter(context.Background(), root)
	released := make(chan error, 1)
	time.AfterFunc(50*time.Millisecond, func() { released <- windows.CloseHandle(handle) })
	err := writer.write("pkg/file.dat", bytes.NewBufferString("received"), 0600)
	if err := writer.finish(err); err != nil {
		t.Fatal(err)
	}
	if err := <-released; err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(name); err != nil || string(got) != "received" {
		t.Fatalf("staged file = %q, %v", got, err)
	}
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

func TestRetryKeepsOriginalBackupRestorable(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "src")
	dst := filepath.Join(root, "dst")
	data := filepath.Join(root, "data")
	for _, dir := range []string{src, dst, data} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	put(t, src, "locked.txt", "new locked")
	put(t, src, "other.txt", "new other")
	put(t, dst, "locked.txt", "old locked")
	put(t, dst, "other.txt", "old other")
	p := plan(t, src, dst, []string{""}, false)
	p.NoBulk = true
	id := ID()
	ctx := context.Background()
	if err := createStage(data, dst, id, p); err != nil {
		t.Fatal(err)
	}
	stage, err := StageDir(dst, id)
	if err != nil {
		t.Fatal(err)
	}
	put(t, stage, "locked.txt", "new locked")
	put(t, stage, "other.txt", "new other")
	if err := Backup(ctx, dst, p, filepath.Join(data, "backups", id), nil); err != nil {
		t.Fatal(err)
	}
	lock := lockWithoutDelete(t, filepath.Join(dst, "locked.txt"))
	record, failures, err := ApplyWithBackupPartial(ctx, dst, data, id, p, nil, false, nil, nil, nil, true)
	closeErr := windows.CloseHandle(lock)
	if closeErr != nil {
		t.Fatal(closeErr)
	}
	if err != nil || len(failures) != 1 || failures[0].Path != "locked.txt" {
		t.Fatalf("expected partial apply, got %v, %v", failures, err)
	}
	_, failures, err = RetryApply(ctx, data, id, nil, nil)
	if err != nil || len(failures) != 0 {
		t.Fatalf("expected retry to complete, got %v, %v", failures, err)
	}
	if _, err := Restore(ctx, record, false, nil); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"locked.txt": "old locked", "other.txt": "old other"} {
		got, err := os.ReadFile(filepath.Join(dst, name))
		if err != nil || string(got) != want {
			t.Errorf("after restoring history %s = %q, %v; want %q", name, got, err, want)
		}
	}
}

func TestRetryClearsRecordWhenTargetWasEdited(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "src")
	dst := filepath.Join(root, "dst")
	data := filepath.Join(root, "data")
	for _, dir := range []string{src, dst, data} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	put(t, src, "locked.txt", "new remote")
	put(t, dst, "locked.txt", "old")
	p := plan(t, src, dst, []string{""}, false)
	p.NoBulk = true
	id := ID()
	ctx := context.Background()
	if err := createStage(data, dst, id, p); err != nil {
		t.Fatal(err)
	}
	stage, err := StageDir(dst, id)
	if err != nil {
		t.Fatal(err)
	}
	put(t, stage, "locked.txt", "new remote")
	lock := lockWithoutDelete(t, filepath.Join(dst, "locked.txt"))
	_, failures, err := ApplyWithBackupPartial(ctx, dst, data, id, p, nil, false, nil, nil, nil, false)
	closeErr := windows.CloseHandle(lock)
	if closeErr != nil {
		t.Fatal(closeErr)
	}
	if err != nil || len(failures) != 1 || !failures[0].Retryable {
		t.Fatalf("expected one retryable failure, got %v, %v", failures, err)
	}
	put(t, dst, "locked.txt", "a newer local edit")
	_, failures, err = RetryApply(ctx, data, id, nil, nil)
	if err != nil || len(failures) != 1 || !failures[0].Changed {
		t.Fatalf("expected a changed target result, got %v, %v", failures, err)
	}
	body, err := os.ReadFile(filepath.Join(dst, "locked.txt"))
	if err != nil || string(body) != "a newer local edit" {
		t.Fatalf("local edit was overwritten: got %q, %v", body, err)
	}
	if views := ListRetryViews(data); len(views) > 0 {
		_, statErr := os.Stat(stage)
		t.Errorf("stale retry still advertised: %s, stage stat = %v", views[0].ID, statErr)
	}
}

func TestCancelledRetryRestoresItsStage(t *testing.T) {
	root := t.TempDir()
	source, target, data := filepath.Join(root, "source"), filepath.Join(root, "target"), filepath.Join(root, "data")
	for _, name := range []string{source, target, data} {
		if err := os.Mkdir(name, 0700); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"a.txt", "b.txt"} {
		put(t, source, name, "new "+name)
		put(t, target, name, "old "+name)
	}
	p := plan(t, source, target, []string{""}, false)
	p.NoBulk = true
	id := ID()
	if err := createStage(data, target, id, p); err != nil {
		t.Fatal(err)
	}
	stage, err := StageDir(target, id)
	if err != nil {
		t.Fatal(err)
	}
	for _, action := range p.Actions {
		put(t, stage, action.Path, "new "+action.Path)
	}
	retry := RetryRecord{ID: id, Root: target, Plan: p}
	if err := saveRetryRecord(data, retry); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	if _, _, err := RetryApply(ctx, data, id, nil, func(progress Progress) {
		if progress.Phase == "apply" && progress.Done == 1 {
			cancel()
		}
	}); err == nil {
		t.Fatal("retry completed after being cancelled")
	}
	for _, name := range []string{"a.txt", "b.txt"} {
		for dir, prefix := range map[string]string{stage: "new ", target: "old "} {
			body, err := os.ReadFile(filepath.Join(dir, name))
			if err != nil || string(body) != prefix+name {
				t.Fatalf("%s/%s = %q, %v", dir, name, body, err)
			}
		}
	}
	if _, failures, err := RetryApply(t.Context(), data, id, nil, nil); err != nil || len(failures) != 0 {
		t.Fatalf("resuming cancelled retry: %v, %v", failures, err)
	}
}
