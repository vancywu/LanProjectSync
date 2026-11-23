package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

type lostControlTransport struct {
	base    http.RoundTripper
	mu      sync.Mutex
	trigger string
	follow  string
	left    map[string]int
	seen    bool
}

func (t *lostControlTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	t.mu.Lock()
	if req.URL.Path == t.trigger && t.left[req.URL.Path] > 0 {
		t.left[req.URL.Path]--
		t.seen = true
		t.mu.Unlock()
		return nil, fmt.Errorf("connection lost")
	}
	if t.seen && req.URL.Path == t.follow && t.left[req.URL.Path] > 0 {
		t.left[req.URL.Path]--
		t.mu.Unlock()
		return nil, fmt.Errorf("connection lost")
	}
	t.mu.Unlock()
	return t.base.RoundTrip(req)
}

func TestPushRecoversWhenCommitReplyDropsDuringApply(t *testing.T) {
	_, _, _, service, client := fixture(t)
	id := ID()
	jobCtx, cancel := context.WithCancel(service.ctx)
	defer cancel()
	job := &Job{
		ID: id, State: "applying", Applying: true, Resumable: true, Grant: "grant",
		Ctx: jobCtx, Cancel: cancel, Req: Request{Kind: "project", Project: "project", Direction: "push"},
		Active: map[string]bool{}, RangeActive: map[string]map[int64]bool{}, Cancels: map[string]context.CancelFunc{},
	}
	service.Mu.Lock()
	service.Jobs[id] = job
	service.Mu.Unlock()
	client.HTTP.Transport = &lostControlTransport{
		base: client.HTTP.Transport, trigger: "/jobs/" + id + "/commit", follow: "/jobs/" + id,
		left: map[string]int{"/jobs/" + id + "/commit": 1},
	}
	finish := &transferFinish{
		ctx: context.Background(), c: client, id: id, grant: "grant", control: NewTransferControl(),
		plan: Plan{}, failedCopy: map[string]bool{}, remoteErr: func() error { return nil },
		fail: func(err error) (Status, error) {
			_ = service.FailAuthorized(id, "grant", err.Error())
			return Status{}, err
		},
	}
	result := make(chan error, 1)
	go func() {
		_, err := finish.push()
		result <- err
	}()
	time.Sleep(100 * time.Millisecond)
	service.Mu.Lock()
	state := service.Jobs[id].State
	service.Mu.Unlock()
	if state != "applying" {
		t.Fatalf("lost commit reply cancelled active apply: state = %s", state)
	}
	service.Mu.Lock()
	job.State = "complete"
	job.Applying = false
	job.Message = "同步完成"
	service.Mu.Unlock()
	select {
	case err := <-result:
		if err != nil {
			t.Fatalf("transfer did not recover the commit status: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("transfer did not observe completed apply")
	}
	service.Mu.Lock()
	state = service.Jobs[id].State
	service.Mu.Unlock()
	if state != "complete" {
		t.Fatalf("job state = %s, want complete", state)
	}
}

func TestPullRetriesFinishAfterAmbiguousControlFailures(t *testing.T) {
	local, remote, _, service, client := fixture(t)
	put(t, remote, "result.txt", "pulled content")
	p := plan(t, remote, local, []string{""}, false)
	id, err := service.Request(Request{Kind: "project", Project: "project", Direction: "pull", Requester: "Receiver", RequestID: ID(), Plan: p, Resume: true})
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
	client.overlay = true
	client.HTTP.Transport = &lostControlTransport{
		base:    client.HTTP.Transport,
		trigger: "/jobs/" + id + "/finish",
		follow:  "/jobs/" + id,
		left: map[string]int{
			"/jobs/" + id + "/finish": 1,
			"/jobs/" + id:             1,
		},
	}
	finish := &transferFinish{
		ctx: context.Background(), c: client, id: id, grant: grant,
		control: NewTransferControl(), fail: func(err error) (Status, error) { return Status{}, err },
		remoteErr: func() error { return nil },
	}
	if err := finish.finishPull(); err != nil {
		t.Fatalf("pull did not retry finish: %v", err)
	}
	service.Mu.Lock()
	state := service.Jobs[id].State
	service.Mu.Unlock()
	if state != "complete" {
		t.Fatalf("job state = %s, want complete", state)
	}
}

func TestResumeInfoDropsChangedCompletedStageAndKeepsMatchingContent(t *testing.T) {
	data := t.TempDir()
	root := t.TempDir()
	id := ID()
	stagePath, err := StageDir(root, id)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(stagePath, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stagePath, "done.txt"), []byte("wrong"), 0600); err != nil {
		t.Fatal(err)
	}
	entry := Entry{Kind: "file", Size: int64(len("right")), SHA: HashPtr(Digest([]byte("right")))}
	job := &Job{
		ID: id, State: "approved", Resumable: true, Grant: "grant", Root: root,
		Copy: map[string]*Entry{"done.txt": &entry}, Verified: map[string]string{"done.txt": "previous-file-identity"},
	}
	service := &Service{Data: data, Jobs: map[string]*Job{id: job}}

	reply, err := service.ResumeInfo(id, "grant")
	if err != nil {
		t.Fatal(err)
	}
	if len(reply.Completed) != 0 {
		t.Fatalf("changed stage file was reported complete: %+v", reply.Completed)
	}
	if _, exists := job.Verified["done.txt"]; exists {
		t.Fatal("stale completion marker was retained")
	}

	if err := os.WriteFile(filepath.Join(stagePath, "done.txt"), []byte("right"), 0600); err != nil {
		t.Fatal(err)
	}
	job.Verified["done.txt"] = "previous-file-identity"
	reply, err = service.ResumeInfo(id, "grant")
	if err != nil {
		t.Fatal(err)
	}
	if len(reply.Completed) != 1 || reply.Completed[0] != "done.txt" {
		t.Fatalf("content-matching stage file was not preserved: %+v", reply.Completed)
	}
	stage := mustOpenRoot(t, stagePath)
	stamp, err := rootEntryIdentity(stage, "done.txt")
	if err != nil {
		t.Fatal(err)
	}
	if job.Verified["done.txt"] != stamp {
		t.Fatal("current stage identity was not saved")
	}
	raw, err := os.ReadFile(service.interruptedFile(id))
	if err != nil {
		t.Fatal(err)
	}
	var saved interruptedJob
	if err := json.Unmarshal(raw, &saved); err != nil {
		t.Fatal(err)
	}
	if saved.Verified["done.txt"] != stamp {
		t.Fatal("refreshed stage identity was not persisted")
	}
}

func TestResumeInfoWithoutCompletedFilesDoesNotRequireReceiverStage(t *testing.T) {
	job := &Job{ID: ID(), State: "approved", Grant: "grant", Root: t.TempDir(), Verified: map[string]string{}}
	service := &Service{Jobs: map[string]*Job{job.ID: job}}
	reply, err := service.ResumeInfo(job.ID, "grant")
	if err != nil {
		t.Fatal(err)
	}
	if reply.Grant != "grant" || len(reply.Completed) != 0 {
		t.Fatalf("empty resume info = %+v", reply)
	}
}

func TestVerifyStageRechecksChangedVerifiedFile(t *testing.T) {
	stagePath := t.TempDir()
	if err := os.WriteFile(filepath.Join(stagePath, "file.txt"), []byte("wrong"), 0600); err != nil {
		t.Fatal(err)
	}
	stage := mustOpenRoot(t, stagePath)
	after := Entry{Kind: "file", Size: int64(len("right")), SHA: HashPtr(Digest([]byte("right")))}
	plan := Plan{Actions: []Action{{Path: "file.txt", Op: "copy", After: &after}}}
	if err := verifyStage(context.Background(), plan, stage, map[string]string{"file.txt": "old-identity"}, nil); err == nil {
		t.Fatal("changed staged content passed verification")
	}
}

func TestCurrentMatchesPlanRestoresFullContentCheck(t *testing.T) {
	rootPath := t.TempDir()
	if err := os.WriteFile(filepath.Join(rootPath, "file.txt"), []byte("new!"), 0600); err != nil {
		t.Fatal(err)
	}
	root := mustOpenRoot(t, rootPath)
	current, err := CurrentMetadataFastAt(root, "file.txt")
	if err != nil {
		t.Fatal(err)
	}
	expected := *current
	expected.SHA = HashPtr(Digest([]byte("old!")))
	quick, err := currentMatchesPlan(context.Background(), root, "file.txt", current, &expected, true)
	if err != nil {
		t.Fatal(err)
	}
	full, err := currentMatchesPlan(context.Background(), root, "file.txt", current, &expected, false)
	if err != nil {
		t.Fatal(err)
	}
	if !quick {
		t.Fatal("quick comparison should retain metadata-only behavior")
	}
	if full {
		t.Fatal("full comparison accepted changed bytes with unchanged metadata")
	}
}

func TestInterruptedCheckpointSerializesConcurrentReceive(t *testing.T) {
	data := t.TempDir()
	entries := make(Manifest, 64)
	verified := make(map[string]string, len(entries))
	for index := 0; index < 64; index++ {
		name := fmt.Sprintf("file-%02d", index)
		entries[name] = Entry{Kind: "file", Size: 1, SHA: HashPtr(Digest([]byte("x")))}
		verified[name] = "initial"
	}
	job := &Job{
		ID: ID(), State: "interrupted", Resumable: true,
		Req:      Request{Plan: Plan{Source: entries}},
		Verified: verified,
	}
	service := &Service{Data: data, Jobs: map[string]*Job{job.ID: job}}
	var workers sync.WaitGroup
	workers.Add(2)
	go func() {
		defer workers.Done()
		for index := 0; index < 100; index++ {
			service.Mu.Lock()
			name := fmt.Sprintf("file-%02d", index%64)
			entry := job.Req.Plan.Source[name]
			entry.MTime++
			job.Req.Plan.Source[name] = entry
			job.Verified[name] = fmt.Sprint(index)
			service.Mu.Unlock()
		}
	}()
	go func() {
		defer workers.Done()
		for index := 0; index < 100; index++ {
			if err := service.persistInterrupted(job.ID); err != nil {
				t.Errorf("persist interrupted state: %v", err)
				return
			}
		}
	}()
	workers.Wait()
	raw, err := os.ReadFile(service.interruptedFile(job.ID))
	if err != nil {
		t.Fatal(err)
	}
	var saved interruptedJob
	if err := json.Unmarshal(raw, &saved); err != nil {
		t.Fatalf("invalid interrupted checkpoint: %v", err)
	}
}

func TestRetryableTransferErrorExcludesPermanentFailures(t *testing.T) {
	if !IsRetryableTransferError(fmt.Errorf("连接或传输中断: %w", io.EOF)) {
		t.Fatal("transport interruption was not retryable")
	}
	if IsRetryableTransferError(errors.New("目标项目不存在")) {
		t.Fatal("permanent application error was marked retryable")
	}
}
