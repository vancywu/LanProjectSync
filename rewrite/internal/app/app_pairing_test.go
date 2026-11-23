package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"lanprojectsync/internal/engine"
)

func TestPairFreshDevicesAuthenticatesBeforeChangingCode(t *testing.T) {
	a, b := newTestApp(t), newTestApp(t)
	original := a.cfg.Code
	if original == b.cfg.Code {
		t.Fatal("fresh keys should differ")
	}
	if err := a.connect(context.Background(), testAddress(b), true, ""); !errors.Is(err, engine.ErrPairingRequired) {
		t.Fatalf("wrong rejection: %v", err)
	}
	if a.peer != nil || a.pairing == nil || len(b.service.Jobs) != 0 {
		t.Fatal("failed authentication was accepted or created a job")
	}
	before, _ := os.ReadFile(filepath.Join(a.data, "settings.json"))
	service := a.service
	pending := a.pairing
	if err := a.pairConnect(context.Background(), Command{ID: pending.ID, Address: pending.Address, Code: "incorrect-pairing-code"}); err == nil {
		t.Fatal("wrong key accepted")
	}
	after, _ := os.ReadFile(filepath.Join(a.data, "settings.json"))
	if a.cfg.Code != original || service != a.service || !bytes.Equal(before, after) {
		t.Fatal("invalid pairing changed local settings")
	}
	if err := a.pairConnect(context.Background(), Command{ID: pending.ID, Address: pending.Address, Code: b.cfg.Code}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		b.mu.Lock()
		connected := b.peer != nil
		b.mu.Unlock()
		if connected {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	a.mu.Lock()
	connected := a.peer != nil && a.peer.ID == b.cfg.ID && a.pairing == nil
	a.mu.Unlock()
	b.mu.Lock()
	reverse := b.peer != nil && b.peer.ID == a.cfg.ID
	b.mu.Unlock()
	if !connected || !reverse || a.cfg.Code != b.cfg.Code {
		t.Fatal("pairing did not connect both directions")
	}
	if len(a.service.Jobs) != 0 || len(b.service.Jobs) != 0 {
		t.Fatal("connecting created an approval request")
	}
	c := engine.NewClient(testAddress(a), b.cfg.Code)
	defer c.Close()
	if _, err := c.Connect(context.Background(), nil); err != nil {
		t.Fatal("local listener did not adopt validated key")
	}
}

func TestPairingDoesNotCancelPendingApproval(t *testing.T) {
	a, b := newTestApp(t), newTestApp(t)
	if err := a.connect(context.Background(), testAddress(b), true, ""); !errors.Is(err, engine.ErrPairingRequired) {
		t.Fatal(err)
	}
	pending := a.pairing
	root := filepath.Join(filepath.Dir(a.data), "project")
	os.MkdirAll(root, 0700)
	a.cfg.Projects["p"] = engine.Project{Name: "P", Path: root, Excludes: []string{}}
	plan, err := engine.BuildPlan(engine.Manifest{"x": {Kind: "file", Size: 1, SHA: engine.HashPtr(engine.Digest([]byte("x")))}}, engine.Manifest{}, []string{""}, false)
	if err != nil {
		t.Fatal(err)
	}
	id, err := a.service.Request(engine.Request{Project: "p", Direction: "push", Plan: plan})
	if err != nil {
		t.Fatal(err)
	}
	original := a.cfg.Code
	service := a.service
	if err = a.pairConnect(context.Background(), Command{ID: pending.ID, Address: pending.Address, Code: b.cfg.Code}); err == nil {
		t.Fatal("changed key with a pending request")
	}
	if a.cfg.Code != original || a.service != service || a.service.Jobs[id].State != "waiting" {
		t.Fatal("pairing cancelled existing work")
	}
}

func TestApprovalDoesNotUseOutgoingBusyState(t *testing.T) {
	a := newTestApp(t)
	source := engine.Manifest{"independent.txt": {Kind: "file", Size: 3, SHA: engine.HashPtr(engine.Digest([]byte("abc")))}}
	p, err := engine.BuildPlan(source, engine.Manifest{}, []string{"independent.txt"}, false)
	if err != nil {
		t.Fatal(err)
	}
	id, err := a.service.Request(engine.Request{Direction: "push", Kind: "single-file", Filename: "independent.txt", Plan: p})
	if err != nil {
		t.Fatal(err)
	}
	a.mu.Lock()
	a.busy = true
	a.message = "outgoing task"
	a.mu.Unlock()
	if err = a.Action(Command{Action: "approve", ID: id, Path: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		state, _ := a.service.Status(id)
		if state["state"] == "approved" {
			a.mu.Lock()
			busy, message := a.busy, a.message
			a.busy = false
			a.mu.Unlock()
			if !busy || message != "outgoing task" {
				t.Fatal("approval modified unrelated outgoing state")
			}
			return
		}
		if state["state"] == "failed" {
			t.Fatalf("approval failed: %v", state)
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("independent approval did not complete")
}

func TestOutgoingHeartbeatKeepsSymmetricState(t *testing.T) {
	if testing.Short() {
		t.Skip("依赖 14 秒真实心跳周期：完整档运行")
	}
	a := newTestApp(t)
	remoteData := filepath.Join(t.TempDir(), "remote")
	os.MkdirAll(remoteData, 0700)
	cfg := &engine.Config{ID: engine.ID(), Name: "Peer", Code: a.cfg.Code, Parallel: 16, Projects: map[string]engine.Project{}}
	s, e := engine.NewService(remoteData, cfg, nil, 0, false, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	if e = a.connect(context.Background(), fmt.Sprintf("127.0.0.1:%d", s.Port()), true, ""); e != nil {
		t.Fatal(e)
	}
	time.Sleep(14 * time.Second)
	a.mu.Lock()
	connected := a.peer != nil
	a.mu.Unlock()
	if !connected {
		t.Fatal("outgoing heartbeat falsely disconnected peer")
	}
}
