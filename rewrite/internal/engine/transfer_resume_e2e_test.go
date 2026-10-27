package engine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestFailedPushCanResumeAfterFileRestored(t *testing.T) {
	if testing.Short() {
		t.Skip("端到端失败后续传：完整档运行")
	}
	local, remote, _, service, client := fixture(t)
	for i := 0; i < 24; i++ {
		put(t, local, fmt.Sprintf("bulk/%03d.bin", i), string(make([]byte, 64*1024)))
	}
	p := plan(t, local, remote, []string{""}, true)
	missing := filepath.Join(local, "bulk", "007.bin")
	if err := os.Remove(missing); err != nil {
		t.Fatal(err)
	}
	id, err := service.Request(Request{
		Kind: "project", Project: "project", Direction: "push",
		Requester: "Sender", RequestID: ID(), Plan: p, Snapshot: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := service.Approve(id, ""); err != nil {
		t.Fatal(err)
	}
	status, err := service.Status(id)
	if err != nil {
		t.Fatal(err)
	}
	grant, _ := status["grant"].(string)
	if _, err := TransferControlled(context.Background(), client, id, local, t.TempDir(), p, "push", grant, nil, 16, nil, NewTransferControl(), nil, TransferOptions{BackupEnabled: false}); err == nil {
		t.Fatal("transfer with a missing source unexpectedly succeeded")
	}
	waitJobState := func(want string) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			service.Mu.Lock()
			state := service.Jobs[id].State
			service.Mu.Unlock()
			if state == want {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatalf("job did not reach %s", want)
	}
	waitJobState("interrupted")
	put(t, local, "bulk/007.bin", string(make([]byte, 64*1024)))
	var restoredStamp int64
	for _, action := range p.Actions {
		if action.Path == "bulk/007.bin" && action.After != nil {
			restoredStamp = action.After.MTime
			break
		}
	}
	if err := os.Chtimes(missing, time.Unix(0, restoredStamp), time.Unix(0, restoredStamp)); err != nil {
		t.Fatal(err)
	}
	status, err = service.Status(id)
	if err != nil {
		t.Fatal(err)
	}
	oldGrant, _ := status["grant"].(string)
	if err := service.RequestResume(id, oldGrant); err != nil {
		t.Fatalf("failed push was not resumable: %v", err)
	}
	if err := service.ApproveResume(id); err != nil {
		t.Fatal(err)
	}
	service.Mu.Lock()
	newGrant := service.Jobs[id].Grant
	service.Mu.Unlock()
	info, err := service.ResumeInfo(id, newGrant)
	if err != nil {
		t.Fatal(err)
	}
	if len(info.Completed) == 0 {
		t.Fatal("packet fallback did not preserve the files that were still readable")
	}
	completed := map[string]bool{}
	for _, name := range info.Completed {
		completed[name] = true
	}
	remaining := p
	remaining.Actions = make([]Action, 0, len(p.Actions))
	for _, action := range p.Actions {
		if !completed[action.Path] {
			remaining.Actions = append(remaining.Actions, action)
		}
	}
	if _, err := TransferControlled(context.Background(), client, id, local, t.TempDir(), remaining, "push", newGrant, nil, 16, nil, NewTransferControl(), nil, TransferOptions{BackupEnabled: false}); err != nil {
		t.Fatal(err)
	}
	if !Equivalent(manifest(t, local), manifest(t, remote)) {
		t.Fatal("resumed push did not produce equivalent target")
	}
}

// This is the app-level protocol flow: cancel a resumable push, keep the
// receiver stage, approve a resume, download only the missing files, and commit
// the full plan on the receiver.
func TestCanceledPushResumeCompletes(t *testing.T) {
	if testing.Short() {
		t.Skip("端到端取消后续传：完整档运行")
	}
	local, remote, _, service, client := fixture(t)
	for i := 0; i < 120; i++ {
		put(t, local, fmt.Sprintf("bulk/%03d.bin", i), string(make([]byte, 256*1024)))
	}
	p := plan(t, local, remote, []string{""}, true)
	id, err := service.Request(Request{
		Kind: "project", Project: "project", Direction: "push",
		Requester: "Sender", RequestID: ID(), Plan: p, Snapshot: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := service.Approve(id, ""); err != nil {
		t.Fatal(err)
	}
	status, err := service.Status(id)
	if err != nil {
		t.Fatal(err)
	}
	grant, _ := status["grant"].(string)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	progressed := make(chan struct{}, 1)
	done := make(chan error, 1)
	control := NewTransferControl()
	var once sync.Once
	go func() {
		_, err := TransferControlled(ctx, client, id, local, t.TempDir(), p, "push", grant, nil, 16, nil, control, func(progress Progress) {
			if progress.Done > 0 {
				once.Do(func() {
					_ = control.Pause("test")
					close(progressed)
				})
			}
		}, TransferOptions{BackupEnabled: false})
		done <- err
	}()
	select {
	case <-progressed:
		cancel()
	case <-time.After(5 * time.Second):
		cancel()
	}
	if err := <-done; !errors.Is(err, ErrCancelled) {
		t.Fatalf("canceled transfer returned %v", err)
	}
	waitJobState := func(want string) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			service.Mu.Lock()
			state := service.Jobs[id].State
			service.Mu.Unlock()
			if state == want {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatalf("job did not reach %s", want)
	}
	waitJobState("interrupted")
	status, err = service.Status(id)
	if err != nil {
		t.Fatal(err)
	}
	oldGrant, _ := status["grant"].(string)
	if err := service.RequestResume(id, oldGrant); err != nil {
		t.Fatal(err)
	}
	if err := service.ApproveResume(id); err != nil {
		t.Fatal(err)
	}
	service.Mu.Lock()
	newGrant := service.Jobs[id].Grant
	service.Mu.Unlock()
	info, err := service.ResumeInfo(id, newGrant)
	if err != nil {
		t.Fatal(err)
	}
	completed := map[string]bool{}
	for _, name := range info.Completed {
		completed[name] = true
	}
	remaining := p
	remaining.Actions = make([]Action, 0, len(p.Actions))
	for _, action := range p.Actions {
		if !completed[action.Path] {
			remaining.Actions = append(remaining.Actions, action)
		}
	}
	if _, err := TransferControlled(context.Background(), client, id, local, t.TempDir(), remaining, "push", newGrant, nil, 16, nil, NewTransferControl(), nil, TransferOptions{BackupEnabled: false}); err != nil {
		t.Fatal(err)
	}
	if !Equivalent(manifest(t, local), manifest(t, remote)) {
		t.Fatal("resumed push did not produce equivalent target")
	}
	if _, err := os.Stat(filepath.Join(remote, "bulk", "119.bin")); err != nil {
		t.Fatal(err)
	}
}
