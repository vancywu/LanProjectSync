package engine

import (
	"context"
	"testing"
	"time"
)

func TestInterruptedSnapshotJobSurvivesServiceRestart(t *testing.T) {
	data := t.TempDir()
	cfg := &Config{ID: ID(), Name: "resume", Code: "resume-paired-code", Parallel: 32, Projects: map[string]Project{}}
	service, err := NewService(data, cfg, nil, 0, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	job := &Job{
		ID: ID(), State: "transferring", Resumable: true, Grant: "old-grant",
		Ctx: ctx, Cancel: cancel, Touched: time.Now(),
		Req:      Request{Snapshot: true, Plan: Plan{Actions: []Action{{Path: "a.txt", Op: "copy", After: &Entry{Kind: "file", Size: 1}}}}, PlanFormat: "json"},
		Verified: map[string]string{"done.txt": "stamp"},
	}
	service.Mu.Lock()
	service.Jobs[job.ID] = job
	service.Mu.Unlock()
	service.Interrupt(job, "network lost")
	service.Close()

	restarted, err := NewService(data, cfg, nil, 0, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	restarted.Mu.Lock()
	loaded := restarted.Jobs[job.ID]
	restarted.Mu.Unlock()
	if loaded == nil || loaded.State != "interrupted" || !loaded.Resumable {
		t.Fatalf("interrupted job was not restored: %+v", loaded)
	}
	reply, err := restarted.ResumeJob(job.ID, "old-grant")
	if err != nil {
		t.Fatal(err)
	}
	if len(reply.Completed) != 1 {
		t.Fatalf("completed list lost after restart: %+v", reply.Completed)
	}
}

func TestSnapshotTransferInterruptCanResume(t *testing.T) {
	service, err := NewService(t.TempDir(), &Config{ID: ID(), Name: "resume", Code: "resume-paired-code", Parallel: 32, Projects: map[string]Project{}}, nil, 0, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	job := &Job{
		ID: ID(), State: "transferring", Resumable: true, Grant: "old-grant",
		Ctx: ctx, Cancel: cancel, Touched: time.Now(),
		Verified: map[string]string{"done.txt": "stamp"},
	}
	service.Mu.Lock()
	service.Jobs[job.ID] = job
	service.Mu.Unlock()

	service.Interrupt(job, "network lost")
	service.Mu.Lock()
	state := job.State
	service.Mu.Unlock()
	if state != "interrupted" {
		t.Fatalf("state = %s, want interrupted", state)
	}
	reply, err := service.ResumeJob(job.ID, "old-grant")
	if err != nil {
		t.Fatal(err)
	}
	if reply.Grant == "" || reply.Grant == "old-grant" {
		t.Fatalf("grant was not renewed: %q", reply.Grant)
	}
	if len(reply.Completed) != 1 || reply.Completed[0] != "done.txt" {
		t.Fatalf("completed list lost: %+v", reply.Completed)
	}
	service.Mu.Lock()
	state, grant := job.State, job.Grant
	service.Mu.Unlock()
	if state != "approved" || grant != reply.Grant {
		t.Fatalf("resume state = %s grant=%q", state, grant)
	}
}
