package engine

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestConcurrentSendersShareReceiverAndIsolateFailure(t *testing.T) {
	if testing.Short() {
		t.Skip("端到端多发送端并发：完整档运行")
	}
	_, dst, _, service, primary := fixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	type sender struct {
		client               *Client
		root, data, id       string
		destination, project string
		plan                 Plan
	}
	senders := make([]sender, 4)
	for i := range senders {
		c := NewClient(primary.Address, service.Config.Code)
		if _, err := c.Connect(ctx, nil); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(c.Close)
		root := t.TempDir()
		name := fmt.Sprintf("sender-%d", i)
		for n := 0; n < 75; n++ {
			put(t, root, fmt.Sprintf("%s/nested/%03d.txt", name, n), strings.Repeat(name, n+1))
		}
		if i == 1 {
			put(t, root, name+"/large.bin", strings.Repeat("x", 33*1024*1024))
		}
		p, err := BuildPlan(manifest(t, root), Manifest{}, []string{name}, false)
		if err != nil {
			t.Fatal(err)
		}
		destination, project := dst, ""
		if i == 2 {
			project = "project-2"
			destination = filepath.Join(dst, "independent-project")
			if err := os.MkdirAll(destination, 0700); err != nil {
				t.Fatal(err)
			}
			service.Mu.Lock()
			service.Config.Projects[project] = Project{Name: "Independent", Path: destination}
			service.Mu.Unlock()
		}
		senders[i] = sender{client: c, root: root, data: t.TempDir(), plan: p, destination: destination, project: project}
	}
	// Hold the decoder gate to reproduce concurrent POST /jobs contention.
	service.JobSlots <- struct{}{}
	requests := make(chan error, len(senders))
	for i := range senders {
		go func(i int) {
			v := &senders[i]
			var response struct {
				ID string `json:"id"`
			}
			req := Request{Direction: "push", Kind: "single-directory", Directory: v.plan.Selections[0], RequesterID: fmt.Sprintf("device-%d", i), RequestID: ID(), Plan: v.plan}
			if v.project != "" {
				req.Kind = "project"
				req.Project = v.project
				req.Directory = ""
			}
			err := v.client.Call(ctx, "POST", "/jobs", req, &response, "")
			v.id = response.ID
			requests <- err
		}(i)
	}
	select {
	case err := <-requests:
		<-service.JobSlots
		t.Fatalf("submission was rejected instead of waiting: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	<-service.JobSlots
	for range senders {
		if err := <-requests; err != nil {
			t.Fatal(err)
		}
	}
	for _, v := range senders {
		if err := service.Approve(v.id, v.destination); err != nil {
			t.Fatal(err)
		}
	}
	// A cancelled sender must not cancel or unlock the other jobs.
	service.Mu.Lock()
	failed := service.Jobs[senders[0].id]
	service.Mu.Unlock()
	service.Finish(failed, "failed", "simulated sender disconnect")
	results := make(chan error, len(senders)-1)
	for i := 1; i < len(senders); i++ {
		go func(i int) {
			v := senders[i]
			state, err := service.Status(v.id)
			if err == nil {
				_, err = Transfer(ctx, v.client, v.id, v.root, v.data, v.plan, "push", state["grant"].(string), nil, 16, nil, nil)
			}
			results <- err
		}(i)
	}
	for i := 1; i < len(senders); i++ {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}
	for i := 1; i < len(senders); i++ {
		v := senders[i]
		name := v.plan.Selections[0]
		if !Equivalent(manifest(t, filepath.Join(v.root, name)), manifest(t, filepath.Join(v.destination, name))) {
			t.Fatalf("sender %d content mismatch", i)
		}
	}
	if _, err := os.Stat(filepath.Join(dst, "sender-0")); !os.IsNotExist(err) {
		t.Fatalf("failed job wrote destination: %v", err)
	}
	service.Mu.Lock()
	defer service.Mu.Unlock()
	if len(service.Locks) != 0 {
		t.Fatalf("leaked destination locks: %v", service.Locks)
	}
}

func TestDestinationLocksRespectAncestorsAndDrainBeforeRelease(t *testing.T) {
	_, dst, _, s, _ := fixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	key := s.PathLocks(dst, "folder")[0]
	job := &Job{ID: ID(), Ctx: ctx, Cancel: cancel, State: "transferring", Busy: 1, Locks: []string{key}}
	s.Mu.Lock()
	s.Locks[key] = true
	if !s.PathLocked(s.PathLocks(dst, "folder/child")[0]) {
		t.Error("child did not conflict")
	}
	if !s.PathLocked(s.PathLocks(dst, "")[0]) {
		t.Error("parent did not conflict")
	}
	if s.PathLocked(s.PathLocks(dst, "folder-other")[0]) {
		t.Error("sibling incorrectly conflicts")
	}
	s.Mu.Unlock()
	s.Finish(job, "cancelled", "cancelled")
	s.Mu.Lock()
	if !s.Locks[key] {
		t.Error("cancel released path while writer still active")
	}
	job.Busy = 0
	s.Mu.Unlock()
	s.Finish(job, "cancelled", "cancelled")
	s.Mu.Lock()
	defer s.Mu.Unlock()
	if s.Locks[key] {
		t.Error("drained job did not release path")
	}
}

func TestSelectedProjectScopesUseIndependentPathLocks(t *testing.T) {
	_, _, _, service, _ := fixture(t)
	makeRequest := func(scope, requester string) Request {
		source := Manifest{scope + "/file.txt": {Kind: "file", Size: 1, SHA: HashPtr(Digest([]byte("x")))}}
		plan, err := BuildPlan(source, Manifest{}, []string{scope}, false)
		if err != nil {
			t.Fatal(err)
		}
		return Request{Kind: "project", Direction: "push", Project: "project", RequesterID: requester, RequestID: ID(), Plan: plan}
	}
	requestLeft := makeRequest("left", "device-left")
	requestRight := makeRequest("right", "device-right")
	leftID, err := service.Request(requestLeft)
	if err != nil {
		t.Fatal(err)
	}
	rightID, err := service.Request(requestRight)
	if err != nil {
		t.Fatal(err)
	}
	if err := service.Approve(leftID, ""); err != nil {
		t.Fatal(err)
	}
	if err := service.Approve(rightID, ""); err != nil {
		t.Fatalf("disjoint selected range was blocked: %v", err)
	}
	service.Cancel(leftID, false)
	service.Cancel(rightID, false)

	requestParent := makeRequest("shared", "device-parent")
	requestChild := makeRequest("shared/child", "device-child")
	parentID, err := service.Request(requestParent)
	if err != nil {
		t.Fatal(err)
	}
	childID, err := service.Request(requestChild)
	if err != nil {
		t.Fatal(err)
	}
	if err := service.Approve(parentID, ""); err != nil {
		t.Fatal(err)
	}
	if err := service.Approve(childID, ""); err == nil {
		t.Fatal("overlapping selected range was approved concurrently")
	}
	service.Cancel(parentID, false)
	if err := service.Approve(childID, ""); err != nil {
		t.Fatalf("overlapping range did not proceed after lock release: %v", err)
	}
	service.Cancel(childID, false)
}

func TestMultipathReleaseIsIdempotent(t *testing.T) {
	c := newClient("127.0.0.1:1", Key("test"), nil)
	defer c.Close()
	pool := &TransferPaths{control: c, slots: make(chan struct{}, 1), paths: []*transferPath{{client: c, active: true}}}
	_, release, err := pool.AcquireBytes(context.Background(), 1024)
	if err != nil {
		t.Fatal(err)
	}
	release(nil)
	done := make(chan struct{})
	go func() { release(nil); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("double release blocked scheduler")
	}
	if len(pool.slots) != 0 || pool.paths[0].inFlight != 0 {
		t.Fatal("scheduler leaked capacity")
	}
}

func TestProgressIsScopedToRequestedJob(t *testing.T) {
	_, _, _, s, c := fixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ids := []string{ID(), ID()}
	for i, id := range ids {
		s.Jobs[id] = &Job{ID: id, State: "transferring", Ctx: ctx, Cancel: cancel, Req: Request{RequestID: fmt.Sprintf("request-%d", i)}}
	}
	for i := range ids {
		if err := c.Call(ctx, "POST", "/progress", Progress{TaskID: fmt.Sprintf("request-%d", i), Phase: "transfer", Done: int64(10 + i), Total: 100}, nil, ""); err != nil {
			t.Fatal(err)
		}
	}
	for i, id := range ids {
		var progress Progress
		if err := c.Call(ctx, "GET", fmt.Sprintf("/progress?task=request-%d", i), nil, &progress, ""); err != nil {
			t.Fatal(err)
		}
		if progress.TaskID != id || progress.Done != int64(10+i) {
			t.Fatalf("progress from wrong job: %+v", progress)
		}
	}
}

func TestRecoveryCheckDistinguishesActiveApplication(t *testing.T) {
	_, dst, data, s, _ := fixture(t)
	id := ID()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s.Jobs[id] = &Job{ID: id, Applying: true, Ctx: ctx, Cancel: cancel, Touched: time.Now()}
	if err := AtomicJSON(filepath.Join(data, "backups", id, "journal.json"), Journal{ID: id, Root: dst, State: "applying"}); err != nil {
		t.Fatal(err)
	}
	if err := s.RecoveryError(dst); err != nil {
		t.Fatalf("active independent transaction mistaken for interrupted: %v", err)
	}
	s.Jobs[id].Applying = false
	if err := s.RecoveryError(dst); err == nil {
		t.Fatal("interrupted transaction was ignored")
	}
}

func TestMultipathFailureFallsBackWithoutLosingBudget(t *testing.T) {
	c := newClient("127.0.0.1:1", Key("test"), nil)
	defer c.Close()
	bad := newClient("127.0.0.1:2", Key("test"), nil)
	defer bad.Close()
	pool := &TransferPaths{control: c, next: 1, slots: make(chan struct{}, 2), paths: []*transferPath{{client: c, active: true}, {client: bad, active: true}}}
	client, release, err := pool.AcquireBytes(context.Background(), 1024)
	if err != nil || client != bad {
		t.Fatal("did not select initial route")
	}
	release(&net.OpError{Op: "read", Net: "tcp", Err: fmt.Errorf("simulated broken link")})
	client, release, err = pool.AcquireBytes(context.Background(), 1024)
	if err != nil || client != c {
		t.Fatal("failed link was selected again")
	}
	release(nil)
	if len(pool.slots) != 0 || pool.paths[1].active {
		t.Fatal("failed route retained stream budget")
	}
}

func TestMultipathUsesComparableScoresForUnmeasuredRoute(t *testing.T) {
	fast := newClient("127.0.0.1:1", Key("test"), nil)
	defer fast.Close()
	unknown := newClient("127.0.0.1:2", Key("test"), nil)
	defer unknown.Close()
	pool := &TransferPaths{control: fast, slots: make(chan struct{}, 2), paths: []*transferPath{
		{client: fast, active: true, inFlight: 8, inFlightBytes: 64 * 1024 * 1024, bytesPerSecond: 100 * 1024 * 1024},
		{client: unknown, active: true, inFlight: 1, inFlightBytes: 8 * 1024 * 1024},
	}}
	client, release, err := pool.AcquireBytes(context.Background(), 8*1024*1024)
	if err != nil {
		t.Fatal(err)
	}
	defer release(nil)
	if client != unknown {
		t.Fatal("unmeasured route was penalized by comparing request counts to seconds")
	}
}
