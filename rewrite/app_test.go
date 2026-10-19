package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"lanprojectsync/internal/engine"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func freePort(t *testing.T) int {
	t.Helper()
	l, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}
func newTestApp(t *testing.T) *App {
	t.Helper()
	a, e := NewApp(Args{Data: filepath.Join(t.TempDir(), "data"), Port: freePort(t), NoDiscovery: true})
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { a.shutdown(context.Background()) })
	return a
}
func TestClearLogsActionRemovesPersistedAndVisibleLogs(t *testing.T) {
	a := newTestApp(t)
	for _, name := range []string{"activity.log", "activity.log.1"} {
		if err := os.WriteFile(filepath.Join(a.data, name), []byte("old log entry"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	a.mu.Lock()
	a.logs = []string{"old visible log"}
	a.mu.Unlock()

	if err := a.Action(Command{Action: "clear-logs"}); err != nil {
		t.Fatalf("clear-logs action: %v", err)
	}
	for _, name := range []string{"activity.log", "activity.log.1"} {
		if _, err := os.Stat(filepath.Join(a.data, name)); !os.IsNotExist(err) {
			t.Errorf("%s still exists (stat err: %v)", name, err)
		}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.logs) != 0 {
		t.Fatalf("visible logs were not cleared: %v", a.logs)
	}
}

func TestUnavailableSettingsPortRestoresService(t *testing.T) {
	a := newTestApp(t)
	old := a.cfg
	occupied, e := net.Listen("tcp", ":0")
	if e != nil {
		t.Fatal(e)
	}
	defer occupied.Close()
	port := occupied.Addr().(*net.TCPAddr).Port
	e = a.manage(context.Background(), Command{Action: "settings", Name: "Changed", Code: engine.ID(), Parallel: 8, Port: port})
	if e == nil {
		t.Fatal("occupied port accepted")
	}
	if a.cfg.Name != old.Name || a.cfg.Code != old.Code || a.cfg.Port != old.Port {
		t.Fatal("settings were lost")
	}
	c := engine.NewClient(a.Address(), old.Code)
	defer c.Close()
	if _, e = c.Connect(context.Background(), nil); e != nil {
		t.Fatal(e)
	}
}
func TestResetPreservesExplicitPortAndProjectFiles(t *testing.T) {
	a := newTestApp(t)
	port := a.service.Port()
	root := filepath.Join(filepath.Dir(a.data), "project")
	os.MkdirAll(root, 0700)
	os.WriteFile(filepath.Join(root, "untouched"), []byte("keep"), 0600)
	a.cfg.Projects["p"] = engine.Project{Name: "P", Path: root}
	a.save()
	if e := a.manage(context.Background(), Command{Action: "reset-data"}); e != nil {
		t.Fatal(e)
	}
	if a.service.Port() != port || len(a.cfg.Projects) != 0 {
		t.Fatal("reset state incorrect")
	}
	body, _ := os.ReadFile(filepath.Join(root, "untouched"))
	if string(body) != "keep" {
		t.Fatal("project changed")
	}
}
func TestOutgoingHeartbeatKeepsSymmetricState(t *testing.T) {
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
func TestDataDirectoryNeverCanBeProjectOrSendRoot(t *testing.T) {
	a := newTestApp(t)
	for _, root := range []string{a.data, filepath.Dir(a.data), filepath.Join(a.data, "staging")} {
		if !a.overlapsData(root) {
			t.Fatalf("unsafe root: %s", root)
		}
	}
	if a.overlapsData(filepath.Join(filepath.Dir(a.data), "project")) {
		t.Fatal("unrelated sibling rejected")
	}
}
func TestControlRejectsForeignOrigin(t *testing.T) {
	a := newTestApp(t)
	c, e := NewControl(a)
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	req, _ := http.NewRequest("GET", c.origin+"/api/state", nil)
	req.Header.Set("X-LPS-Token", c.token)
	req.Header.Set("Origin", "https://foreign.example")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 403 {
		t.Fatal("foreign origin was accepted")
	}
	req.Header.Del("Origin")
	res, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatal("authorized state failed")
	}
}

func TestControlMutationRequiresSameOriginAndSingleBoundedJSON(t *testing.T) {
	a := newTestApp(t)
	c, err := NewControl(a)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	for _, tc := range []struct {
		name   string
		origin string
		body   string
		want   int
	}{
		{name: "missing origin", body: `{"action":"cancel"}`, want: http.StatusForbidden},
		{name: "trailing json", origin: c.origin, body: `{"action":"cancel"} {}`, want: http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req, err := http.NewRequest(http.MethodPost, c.origin+"/api/action", bytes.NewBufferString(tc.body))
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-LPS-Token", c.token)
			if tc.origin != "" {
				req.Header.Set("Origin", tc.origin)
			}
			res, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			res.Body.Close()
			if res.StatusCode != tc.want {
				t.Fatalf("status=%d want=%d", res.StatusCode, tc.want)
			}
		})
	}
}

func TestPairFreshDevicesAuthenticatesBeforeChangingCode(t *testing.T) {
	a, b := newTestApp(t), newTestApp(t)
	original := a.cfg.Code
	if original == b.cfg.Code {
		t.Fatal("fresh keys should differ")
	}
	if err := a.connect(context.Background(), b.Address(), true, ""); !errors.Is(err, engine.ErrPairingRequired) {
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
	c := engine.NewClient(a.Address(), b.cfg.Code)
	defer c.Close()
	if _, err := c.Connect(context.Background(), nil); err != nil {
		t.Fatal("local listener did not adopt validated key")
	}
}
func TestPairingDoesNotCancelPendingApproval(t *testing.T) {
	a, b := newTestApp(t), newTestApp(t)
	if err := a.connect(context.Background(), b.Address(), true, ""); !errors.Is(err, engine.ErrPairingRequired) {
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

func TestBackupSettingIsExposedAndSaved(t *testing.T) {
	app := newTestApp(t)
	if app.State()["backup_enabled"] != false {
		t.Fatal("fresh UI must show disabled backups")
	}
	for _, enabled := range []bool{true, false} {
		cmd := Command{Action: "settings", Name: app.cfg.Name, Code: app.cfg.Code, Parallel: app.cfg.Parallel, Port: app.cfg.Port, FullCheck: app.cfg.FullCheck, BackupEnabled: enabled}
		if err := app.manage(context.Background(), cmd); err != nil {
			t.Fatal(err)
		}
		cfg, err := engine.LoadConfig(app.data, "")
		if err != nil {
			t.Fatal(err)
		}
		if cfg.BackupEnabled != enabled || app.State()["backup_enabled"] != enabled {
			t.Fatal("backup toggle not persisted or exposed")
		}
	}
}
