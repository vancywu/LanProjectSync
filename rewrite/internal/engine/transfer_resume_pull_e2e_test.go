package engine

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"
)

func TestCanceledPullResumeCompletes(t *testing.T) {
	if testing.Short() {
		t.Skip("端到端拉取取消后续传：完整档运行")
	}
	local, remote, _, service, client := fixture(t)
	for i := 0; i < 120; i++ {
		put(t, remote, fmt.Sprintf("bulk/%03d.bin", i), string(make([]byte, 256*1024)))
	}
	p := plan(t, remote, local, []string{""}, true)
	id, err := service.Request(Request{
		Kind: "project", Project: "project", Direction: "pull",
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
	data := t.TempDir()
	go func() {
		_, err := TransferControlled(ctx, client, id, local, data, p, "pull", grant, nil, 16, nil, control, func(progress Progress) {
			if progress.Done > 0 {
				once.Do(func() {
					_ = control.Pause("test")
					close(progressed)
				})
			}
		}, TransferOptions{BackupEnabled: false, KeepStage: true})
		done <- err
	}()
	select {
	case <-progressed:
		cancel()
	case <-time.After(5 * time.Second):
		cancel()
	}
	if err := <-done; !errors.Is(err, ErrCancelled) {
		t.Fatalf("canceled pull returned %v", err)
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
	localCompleted, err := CompletedStaged(context.Background(), local, id, &p)
	if err != nil {
		t.Fatal(err)
	}
	for name := range localCompleted {
		completed[name] = true
	}
	remaining := p
	remaining.Actions = make([]Action, 0, len(p.Actions))
	for _, action := range p.Actions {
		if !completed[action.Path] {
			remaining.Actions = append(remaining.Actions, action)
		}
	}
	if _, err := TransferControlled(context.Background(), client, id, local, data, remaining, "pull", newGrant, nil, 16, nil, NewTransferControl(), nil, TransferOptions{
		BackupEnabled: false, KeepStage: true, ApplyPlan: &p,
	}); err != nil {
		t.Fatal(err)
	}
	if !Equivalent(manifest(t, remote), manifest(t, local)) {
		t.Fatal("resumed pull did not produce equivalent target")
	}
}
