package engine

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func completedStageFixture(t *testing.T, root, id, name, content string) (*Entry, string) {
	t.Helper()
	stagePath, err := StageDir(root, id)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(stagePath, filepath.Dir(filepath.FromSlash(name))), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stagePath, filepath.FromSlash(name)), []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(stagePath, filepath.FromSlash(name)))
	if err != nil {
		t.Fatal(err)
	}
	entry := &Entry{Kind: "file", Size: info.Size(), MTime: info.ModTime().UnixNano(), SHA: HashPtr(Digest([]byte(content)))}
	stage := mustOpenRoot(t, stagePath)
	stamp, err := rootEntryIdentity(stage, name)
	if err != nil {
		t.Fatal(err)
	}
	return entry, stamp
}

func TestUserCancelSuspendsTransferJob(t *testing.T) {
	service, err := NewService(t.TempDir(), &Config{ID: ID(), Name: "resume", Code: "resume-paired-code", ResumeEnabled: true, Parallel: 32, Projects: map[string]Project{}}, nil, 0, false, nil)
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
	if !service.Suspend(job.ID, "用户取消") {
		t.Fatal("transfer job was not suspended")
	}
	service.Mu.Lock()
	state := job.State
	service.Mu.Unlock()
	if state != "interrupted" {
		t.Fatalf("state after user cancel = %s, want interrupted", state)
	}
	if err := service.RequestResume(job.ID, "old-grant"); err != nil {
		t.Fatalf("cancelled transfer cannot be resumed: %v", err)
	}
}

func TestInterruptedTransferJobSurvivesServiceRestart(t *testing.T) {
	data := t.TempDir()
	cfg := &Config{ID: ID(), Name: "resume", Code: "resume-paired-code", ResumeEnabled: true, Parallel: 32, Projects: map[string]Project{}}
	service, err := NewService(data, cfg, nil, 0, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	root := t.TempDir()
	id := ID()
	entry, stamp := completedStageFixture(t, root, id, "done.txt", "done")
	job := &Job{
		ID: id, State: "transferring", Resumable: true, Grant: "old-grant", Root: root,
		Ctx: ctx, Cancel: cancel, Touched: time.Now(),
		Req:      Request{Plan: Plan{Actions: []Action{{Path: "done.txt", Op: "copy", After: entry}}}, PlanFormat: "json"},
		Copy:     map[string]*Entry{"done.txt": entry},
		Verified: map[string]string{"done.txt": stamp},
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
	if err := restarted.RequestResume(job.ID, "old-grant"); err != nil {
		t.Fatal(err)
	}
	if err := restarted.ApproveResume(job.ID); err != nil {
		t.Fatal(err)
	}
	restarted.Mu.Lock()
	newGrant := restarted.Jobs[job.ID].Grant
	restarted.Mu.Unlock()
	info, err := restarted.ResumeInfo(job.ID, newGrant)
	if err != nil {
		t.Fatal(err)
	}
	if len(info.Completed) != 1 {
		t.Fatalf("completed list lost after restart: %+v", info.Completed)
	}
}

func TestResumeRequestRetryAfterApproval(t *testing.T) {
	service, err := NewService(t.TempDir(), &Config{ID: ID(), Name: "resume", Code: "resume-paired-code", ResumeEnabled: true, Parallel: 32, Projects: map[string]Project{}}, nil, 0, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	job := &Job{
		ID: ID(), State: "interrupted", Resumable: true, Grant: "old-grant",
		Ctx: ctx, Cancel: cancel, Touched: time.Now(),
	}
	service.Mu.Lock()
	service.Jobs[job.ID] = job
	service.Mu.Unlock()
	if err := service.RequestResume(job.ID, "old-grant"); err != nil {
		t.Fatal(err)
	}
	// A lost response must not make the waiting session expire.
	if err := service.RequestResume(job.ID, "old-grant"); err != nil {
		t.Fatalf("retry while waiting failed: %v", err)
	}
	if err := service.ApproveResume(job.ID); err != nil {
		t.Fatal(err)
	}
	service.Mu.Lock()
	newGrant := job.Grant
	service.Mu.Unlock()
	// The sender can crash after approval but before /resume-info. With only
	// the old grant left in its persisted record it must still be able to
	// retry, observe the approved state and fetch the rotated grant.
	if err := service.RequestResume(job.ID, "old-grant"); err != nil {
		t.Fatalf("retry after approval failed: %v", err)
	}
	info, err := service.ResumeInfo(job.ID, newGrant)
	if err != nil || len(info.Completed) != 0 {
		t.Fatalf("resume info after retry = %+v, %v", info, err)
	}
}

func TestResumeRequestRejectsTerminalJob(t *testing.T) {
	service, err := NewService(t.TempDir(), &Config{ID: ID(), Name: "resume", Code: "resume-paired-code", ResumeEnabled: true, Parallel: 32, Projects: map[string]Project{}}, nil, 0, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	job := &Job{ID: ID(), State: "cancelled", Resumable: true, Grant: "old-grant", Touched: time.Now(), Ctx: context.Background(), Cancel: func() {}}
	service.Mu.Lock()
	service.Jobs[job.ID] = job
	service.Mu.Unlock()
	if err := service.RequestResume(job.ID, "old-grant"); err == nil {
		t.Fatal("terminal session was accepted for resume")
	}
}

func TestFailAuthorizedKeepsResumableJob(t *testing.T) {
	service, err := NewService(t.TempDir(), &Config{ID: ID(), Name: "resume", Code: "resume-paired-code", ResumeEnabled: true, Parallel: 32, Projects: map[string]Project{}}, nil, 0, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	job := &Job{
		ID: ID(), State: "transferring", Resumable: true, Grant: "old-grant",
		Ctx: ctx, Cancel: cancel, Touched: time.Now(),
	}
	service.Mu.Lock()
	service.Jobs[job.ID] = job
	service.Mu.Unlock()
	if err := service.FailAuthorized(job.ID, "old-grant", "disk disconnected"); err != nil {
		t.Fatal(err)
	}
	service.Mu.Lock()
	state := job.State
	service.Mu.Unlock()
	if state != "interrupted" {
		t.Fatalf("resumable failure state = %s, want interrupted", state)
	}
	if err := service.RequestResume(job.ID, "old-grant"); err != nil {
		t.Fatalf("failed snapshot cannot be resumed: %v", err)
	}
}

func TestDiscardResumeWaitingWithOldGrant(t *testing.T) {
	service, err := NewService(t.TempDir(), &Config{ID: ID(), Name: "resume", Code: "resume-paired-code", ResumeEnabled: true, Parallel: 32, Projects: map[string]Project{}}, nil, 0, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	job := &Job{
		ID: ID(), State: "interrupted", Resumable: true, Grant: "old-grant",
		Ctx: ctx, Cancel: cancel, Touched: time.Now(),
	}
	service.Mu.Lock()
	service.Jobs[job.ID] = job
	service.Mu.Unlock()
	if err := service.RequestResume(job.ID, "old-grant"); err != nil {
		t.Fatal(err)
	}
	if err := service.DiscardInterrupted(job.ID, "old-grant"); err != nil {
		t.Fatalf("discard while waiting: %v", err)
	}
	service.Mu.Lock()
	state := job.State
	service.Mu.Unlock()
	if state != "cancelled" {
		t.Fatalf("state after discard = %s, want cancelled", state)
	}
}

func TestResumeGrantSurvivesReceiverRestart(t *testing.T) {
	data := t.TempDir()
	cfg := &Config{ID: ID(), Name: "resume", Code: "resume-paired-code", ResumeEnabled: true, Parallel: 32, Projects: map[string]Project{}}
	service, err := NewService(data, cfg, nil, 0, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	id := ID()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	after := &Entry{Kind: "file", Size: 1, MTime: 1}
	job := &Job{
		ID: id, State: "interrupted", Resumable: true, Grant: "old-grant",
		Ctx: ctx, Cancel: cancel, Touched: time.Now(),
		Req:      Request{Plan: Plan{Actions: []Action{{Path: "a.txt", Op: "copy", After: after}}}},
		Copy:     map[string]*Entry{"a.txt": after},
		Verified: map[string]string{"a.txt": "stamp"},
	}
	service.Mu.Lock()
	service.Jobs[id] = job
	service.Mu.Unlock()
	if err := service.RequestResume(id, "old-grant"); err != nil {
		t.Fatal(err)
	}
	if err := service.ApproveResume(id); err != nil {
		t.Fatal(err)
	}
	service.Mu.Lock()
	newGrant := service.Jobs[id].Grant
	service.Mu.Unlock()
	service.Close()

	restarted, err := NewService(data, cfg, nil, 0, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	if err := restarted.RequestResume(id, newGrant); err != nil {
		t.Fatalf("new grant was lost across receiver restart: %v", err)
	}
	if err := restarted.RequestResume(id, "old-grant"); err != nil {
		t.Fatalf("old grant was lost across receiver restart: %v", err)
	}
}

func TestSnapshotTransferInterruptCanResume(t *testing.T) {
	service, err := NewService(t.TempDir(), &Config{ID: ID(), Name: "resume", Code: "resume-paired-code", ResumeEnabled: true, Parallel: 32, Projects: map[string]Project{}}, nil, 0, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	root := t.TempDir()
	id := ID()
	entry, stamp := completedStageFixture(t, root, id, "done.txt", "done")
	job := &Job{
		ID: id, State: "transferring", Resumable: true, Grant: "old-grant", Root: root,
		Ctx: ctx, Cancel: cancel, Touched: time.Now(),
		Req:      Request{Plan: Plan{Actions: []Action{{Path: "done.txt", Op: "copy", After: entry}}}},
		Copy:     map[string]*Entry{"done.txt": entry},
		Verified: map[string]string{"done.txt": stamp},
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
	if err := service.RequestResume(job.ID, "old-grant"); err != nil {
		t.Fatal(err)
	}
	if err := service.ApproveResume(job.ID); err != nil {
		t.Fatal(err)
	}
	service.Mu.Lock()
	state, grant := job.State, job.Grant
	service.Mu.Unlock()
	if state != "approved" || grant == "" || grant == "old-grant" {
		t.Fatalf("resume state = %s grant=%q", state, grant)
	}
	reply, err := service.ResumeInfo(job.ID, grant)
	if err != nil {
		t.Fatal(err)
	}
	if len(reply.Completed) != 1 || reply.Completed[0] != "done.txt" {
		t.Fatalf("completed list lost: %+v", reply.Completed)
	}
}

func TestInterruptedJobsUsePerJobStore(t *testing.T) {
	data := t.TempDir()
	cfg := &Config{ID: ID(), Name: "resume", Code: "resume-paired-code", ResumeEnabled: true, Parallel: 32, Projects: map[string]Project{}}
	service, err := NewService(data, cfg, nil, 0, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	job := &Job{
		ID: ID(), State: "transferring", Resumable: true, Grant: "old-grant",
		Ctx: ctx, Cancel: cancel, Touched: time.Now(),
		Req: Request{Plan: Plan{Actions: []Action{{Path: "a.txt", Op: "copy", After: &Entry{Kind: "file", Size: 1}}}}, PlanFormat: "json"},
	}
	service.Mu.Lock()
	service.Jobs[job.ID] = job
	service.Mu.Unlock()
	service.Interrupt(job, "network lost")
	service.Close()
	cancel()

	entries, err := os.ReadDir(filepath.Join(data, "interrupted"))
	if err != nil || len(entries) != 1 {
		t.Fatalf("per-job interrupted store entries = %v, %v", entries, err)
	}
	if _, err := os.Stat(filepath.Join(data, "interrupted-jobs.json")); !os.IsNotExist(err) {
		t.Fatalf("legacy interrupted store still present: %v", err)
	}
	restarted, err := NewService(data, cfg, nil, 0, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	restarted.Mu.Lock()
	loaded := restarted.Jobs[job.ID]
	restarted.Mu.Unlock()
	if loaded == nil || loaded.State != "interrupted" || !loaded.Resumable {
		t.Fatalf("per-job record was not restored: %+v", loaded)
	}
}

func TestLegacyInterruptedStoreIsMigrated(t *testing.T) {
	data := t.TempDir()
	cfg := &Config{ID: ID(), Name: "resume", Code: "resume-paired-code", ResumeEnabled: true, Parallel: 32, Projects: map[string]Project{}}
	id := ID()
	record := interruptedJob{
		SchemaVersion: 1, ID: id, Grant: "old-grant", Touched: time.Now(),
		Req: Request{Plan: Plan{Actions: []Action{{Path: "a.txt", Op: "copy", After: &Entry{Kind: "file", Size: 1}}}}, PlanFormat: "json"},
	}
	if err := AtomicJSON(filepath.Join(data, "interrupted-jobs.json"), []interruptedJob{record}); err != nil {
		t.Fatal(err)
	}
	service, err := NewService(data, cfg, nil, 0, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	service.Mu.Lock()
	loaded := service.Jobs[id]
	service.Mu.Unlock()
	if loaded == nil || loaded.Grant != "old-grant" {
		t.Fatalf("legacy record was not loaded: %+v", loaded)
	}
	if _, err := os.Stat(filepath.Join(data, "interrupted-jobs.json")); !os.IsNotExist(err) {
		t.Fatalf("legacy file was not removed after migration: %v", err)
	}
	if entries, err := os.ReadDir(filepath.Join(data, "interrupted")); err != nil || len(entries) != 1 {
		t.Fatalf("legacy record was not migrated: %v %v", entries, err)
	}
}

func TestApproveResumeRollsBackWhenStoreWriteFails(t *testing.T) {
	data := t.TempDir()
	if err := os.WriteFile(filepath.Join(data, "interrupted"), []byte("not a directory"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	job := &Job{ID: ID(), State: "resume-waiting", Resumable: true, Grant: "old-grant", ResumeGrant: "previous-grant", Ctx: ctx, Cancel: cancel, Touched: time.Now()}
	service := &Service{Data: data, Jobs: map[string]*Job{job.ID: job}, Locks: map[string]bool{}, ctx: context.Background()}
	if err := service.ApproveResume(job.ID); err == nil {
		t.Fatal("approval unexpectedly succeeded when the resume store could not be written")
	}
	if job.State != "resume-waiting" || job.Grant != "old-grant" || job.ResumeGrant != "previous-grant" {
		t.Fatalf("failed approval was not rolled back: state=%s grant=%s previous=%s", job.State, job.Grant, job.ResumeGrant)
	}
}

func TestRequestResumeRollsBackWhenStoreWriteFails(t *testing.T) {
	data := t.TempDir()
	if err := os.WriteFile(filepath.Join(data, "interrupted"), []byte("not a directory"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	job := &Job{ID: ID(), State: "interrupted", Resumable: true, Grant: "old-grant", Ctx: ctx, Cancel: cancel, Touched: time.Now()}
	service := &Service{Data: data, Jobs: map[string]*Job{job.ID: job}, ctx: context.Background()}
	if err := service.RequestResume(job.ID, "old-grant"); err == nil {
		t.Fatal("resume request unexpectedly succeeded when the resume store could not be written")
	}
	if job.State != "interrupted" {
		t.Fatalf("failed request changed state to %s", job.State)
	}
}

func TestResumableIdleExpiry(t *testing.T) {
	now := time.Now()
	job := &Job{State: "approved", Resumable: true, Touched: now.Add(-ResumeRetention - time.Minute)}
	if !resumableIdleExpired(job, now) {
		t.Fatal("old resumable job was not considered expired")
	}
	job.Busy = 1
	if resumableIdleExpired(job, now) {
		t.Fatal("busy resumable job was expired")
	}
	job.Busy = 0
	job.Touched = now
	if resumableIdleExpired(job, now) {
		t.Fatal("fresh resumable job was expired")
	}
	job.Touched = time.Time{}
	if resumableIdleExpired(job, now) {
		t.Fatal("resumable job with unknown touched time was expired")
	}
}

func TestPausedResumeIsRetryableAndInspectable(t *testing.T) {
	service, err := NewService(t.TempDir(), &Config{ID: ID(), Name: "resume", Code: "resume-paired-code", ResumeEnabled: true, Parallel: 32, Projects: map[string]Project{}}, nil, 0, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	root := t.TempDir()
	id := ID()
	entry, stamp := completedStageFixture(t, root, id, "done.txt", "done")
	job := &Job{
		ID: id, State: "paused", Resumable: true, Grant: "old-grant", Root: root,
		Ctx: ctx, Cancel: cancel, Touched: time.Now(),
		Req:      Request{Plan: Plan{Actions: []Action{{Path: "done.txt", Op: "copy", After: entry}}}},
		Copy:     map[string]*Entry{"done.txt": entry},
		Verified: map[string]string{"done.txt": stamp},
	}
	service.Mu.Lock()
	service.Jobs[job.ID] = job
	service.Mu.Unlock()
	if err := service.RequestResume(job.ID, "old-grant"); err != nil {
		t.Fatalf("paused session was treated as gone: %v", err)
	}
	service.Mu.Lock()
	state := job.State
	service.Mu.Unlock()
	if state != "paused" {
		t.Fatalf("paused state changed to %s", state)
	}
	info, err := service.ResumeInfo(job.ID, "old-grant")
	if err != nil {
		t.Fatalf("paused session info was rejected: %v", err)
	}
	if len(info.Completed) != 1 || info.Completed[0] != "done.txt" {
		t.Fatalf("paused session lost completed files: %+v", info.Completed)
	}
}

func TestInterruptedJobPreservesBackupEnabled(t *testing.T) {
	data := t.TempDir()
	cfg := &Config{ID: ID(), Name: "resume", Code: "resume-paired-code", ResumeEnabled: true, BackupEnabled: true, Parallel: 32, Projects: map[string]Project{}}
	service, err := NewService(data, cfg, nil, 0, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	job := &Job{
		ID: ID(), State: "transferring", Resumable: true, BackupEnabled: true, Grant: "old-grant",
		Ctx: ctx, Cancel: cancel, Touched: time.Now(),
		Req: Request{Plan: Plan{Actions: []Action{{Path: "a.txt", Op: "copy", After: &Entry{Kind: "file", Size: 1}}}}, PlanFormat: "json"},
	}
	service.Mu.Lock()
	service.Jobs[job.ID] = job
	service.Mu.Unlock()
	service.Interrupt(job, "network lost")
	service.Close()
	cancel()

	restarted, err := NewService(data, cfg, nil, 0, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	restarted.Mu.Lock()
	loaded := restarted.Jobs[job.ID]
	restarted.Mu.Unlock()
	if loaded == nil || !loaded.BackupEnabled {
		t.Fatalf("interrupted job lost BackupEnabled across restart: %+v", loaded)
	}
}
