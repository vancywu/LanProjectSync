package engine

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestAutomaticApprovalAlsoAllowsProjectPull(t *testing.T) {
	s, _, req := approvalFixture(t)
	id, err := s.Request(req)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.AuthorizeSync(id); err != nil {
		t.Fatal(err)
	}
	s.Cancel(id, false)
	root := s.Config.Projects["project"].Path
	put(t, root, "result.txt", "training result")
	req.Plan, err = BuildPlan(manifest(t, root), Manifest{}, []string{""}, false)
	if err != nil {
		t.Fatal(err)
	}
	req.RequestID = ID()
	req.Direction = "pull"
	id, err = s.Request(req)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		status, err := s.Status(id)
		if err != nil {
			t.Fatal(err)
		}
		if status["state"] == "approved" {
			break
		}
		if status["state"] == "failed" || time.Now().After(deadline) {
			t.Fatalf("pull auto approval failed: %+v", status)
		}
		time.Sleep(time.Millisecond)
	}
	s.Cancel(id, false)
}

func approvalFixture(t *testing.T) (*Service, *Client, Request) {
	src, dst, _, s, c := fixture(t)
	put(t, src, "a.txt", "new data")
	plan, err := BuildPlan(manifest(t, src), manifest(t, dst), []string{""}, false)
	if err != nil {
		t.Fatal(err)
	}
	req := Request{Kind: "project", Direction: "push", Project: "project", Requester: "Client", RequesterID: "device-a", RequestID: ID(), AutoToken: strings.Repeat("a", 64), Plan: plan}
	return s, c, req
}
func TestAutomaticApprovalScopedAndPersistent(t *testing.T) {
	s, c, req := approvalFixture(t)
	var reply struct {
		ID string `json:"id"`
	}
	// The compact wire format must retain the capability as well.
	if err := c.Call(context.Background(), "POST", "/jobs", req, &reply, ""); err != nil {
		t.Fatal(err)
	}
	if err := s.AuthorizeSync(reply.ID); err != nil {
		t.Fatal(err)
	}
	s.Cancel(reply.ID, false)
	cfg, err := LoadConfig(s.Data, "")
	if err != nil || len(cfg.SyncAuthorizations) != 1 {
		t.Fatal("authorization not saved", err)
	}
	req.RequestID = ID()
	id, err := s.Request(req)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		state, err := s.Status(id)
		if err != nil {
			t.Fatal(err)
		}
		if state["state"] == "approved" {
			break
		}
		if state["state"] == "failed" || time.Now().After(deadline) {
			t.Fatalf("auto approval failed: %+v", state)
		}
		time.Sleep(5 * time.Millisecond)
	}
	s.Mu.Lock()
	auto := s.Jobs[id].AutoApproved
	s.Mu.Unlock()
	if !auto {
		t.Fatal("auto approval flag missing")
	}
	s.Cancel(id, false)
	for _, variant := range []string{"token", "device", "project", "root", "missing-token"} {
		t.Run(variant, func(t *testing.T) {
			test := req
			test.RequestID = ID()
			switch variant {
			case "token":
				test.AutoToken = strings.Repeat("b", 64)
			case "device":
				test.RequesterID = "device-b"
			case "missing-token":
				test.AutoToken = ""
			case "project":
				s.Mu.Lock()
				s.Config.Projects["other"] = s.Config.Projects["project"]
				s.Mu.Unlock()
				test.Project = "other"
			case "root":
				s.Mu.Lock()
				p := s.Config.Projects["project"]
				p.Path = t.TempDir()
				s.Config.Projects["project"] = p
				s.Mu.Unlock()
			}
			id, err := s.Request(test)
			if err != nil {
				t.Fatal(err)
			}
			s.Mu.Lock()
			job := s.Jobs[id]
			if job.AutoApproved || job.State != "waiting" {
				t.Error("authorization escaped scope")
			}
			s.Mu.Unlock()
			s.Cancel(id, false)
		})
	}
}
func TestRevokeAndLegacyRequestsRequireApproval(t *testing.T) {
	s, _, req := approvalFixture(t)
	id, err := s.Request(req)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.AuthorizeSync(id); err != nil {
		t.Fatal(err)
	}
	s.Mu.Lock()
	var grantID string
	for key := range s.Config.SyncAuthorizations {
		grantID = key
	}
	s.Mu.Unlock()
	if err = s.RevokeSyncAuthorization(grantID); err != nil {
		t.Fatal(err)
	}
	s.Cancel(id, false)
	req.RequestID = ID()
	id, err = s.Request(req)
	if err != nil {
		t.Fatal(err)
	}
	s.Mu.Lock()
	auto := s.Jobs[id].AutoApproved
	s.Mu.Unlock()
	if auto {
		t.Fatal("revoked grant still worked")
	}
	s.Cancel(id, false)
	req.AutoToken = ""
	req.RequestID = ID()
	id, err = s.Request(req)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.AuthorizeSync(id); err == nil {
		t.Fatal("legacy request authorized without capability")
	}
	cfg, err := LoadConfig(s.Data, "")
	if err != nil || len(cfg.SyncAuthorizations) != 0 {
		t.Fatal("revocation not saved")
	}
}
func TestAuthorizationDoesNotBypassSelectedPathLocks(t *testing.T) {
	s, _, req := approvalFixture(t)
	id, err := s.Request(req)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.AuthorizeSync(id); err != nil {
		t.Fatal(err)
	}
	s.Cancel(id, false)
	s.Mu.Lock()
	lock := s.PathLocksForSelections(s.Config.Projects[req.Project].Path, req.Plan.Selections)[0]
	s.Locks[lock] = true
	s.Mu.Unlock()
	req.RequestID = ID()
	id, err = s.Request(req)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(time.Second)
	waiting := false
	for {
		status, statusErr := s.Status(id)
		if statusErr != nil {
			t.Fatal(statusErr)
		}
		if status["state"] == "waiting" && status["auto_approved"] == true && status["message"] == "自动批准等待所选路径释放" {
			waiting = true
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("busy project lost its automatic approval: %+v", status)
		}
		time.Sleep(time.Millisecond)
	}
	if !waiting {
		t.Fatal("automatic approval did not wait on the project lock")
	}
	s.Mu.Lock()
	delete(s.Locks, lock)
	s.Mu.Unlock()
	deadline = time.Now().Add(5 * time.Second)
	for {
		status, statusErr := s.Status(id)
		if statusErr != nil {
			t.Fatal(statusErr)
		}
		if status["state"] == "approved" {
			break
		}
		if status["state"] == "failed" || time.Now().After(deadline) {
			t.Fatalf("automatic approval did not continue after lock release: %+v", status)
		}
		time.Sleep(time.Millisecond)
	}
	s.Cancel(id, false)
}
func TestStandaloneCannotReceiveProjectAuthorization(t *testing.T) {
	s, _, req := approvalFixture(t)
	req.Kind = "single-file"
	req.Project = ""
	req.Filename = "a.txt"
	req.Plan.Selections = []string{"a.txt"}
	id, err := s.Request(req)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.AuthorizeSync(id); err == nil {
		t.Fatal("standalone send authorized")
	}
}
