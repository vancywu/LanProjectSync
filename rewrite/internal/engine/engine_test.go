package engine

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func fixture(t *testing.T) (string, string, string, *Service, *Client) {
	t.Helper()
	base := t.TempDir()
	src := filepath.Join(base, "source")
	dst := filepath.Join(base, "target")
	data := filepath.Join(base, "app")
	os.MkdirAll(src, 0700)
	os.MkdirAll(dst, 0700)
	os.MkdirAll(data, 0700)
	cfg := &Config{ID: ID(), Name: "Receiver", Code: "paired-integration-code", Parallel: 16, Projects: map[string]Project{"project": {Name: "Project", Path: dst, Excludes: []string{}}}}
	s, e := NewService(data, cfg, nil, 0, false, nil)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(s.Close)
	c := NewClient("127.0.0.1:"+fmt.Sprint(s.Port()), cfg.Code)
	if _, e = c.Connect(context.Background(), nil); e != nil {
		t.Fatal(e)
	}
	t.Cleanup(c.Close)
	return src, dst, data, s, c
}
func put(t *testing.T, root, name, text string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(name))
	if e := os.MkdirAll(filepath.Dir(path), 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(path, []byte(text), 0600); e != nil {
		t.Fatal(e)
	}
}
func manifest(t *testing.T, root string) Manifest {
	t.Helper()
	m, _, e := Scan(context.Background(), root, nil, false, 16, nil, nil)
	if e != nil {
		t.Fatal(e)
	}
	return m
}
func plan(t *testing.T, a, b string, selections []string, mirror bool) Plan {
	t.Helper()
	p, e := BuildPlan(manifest(t, a), manifest(t, b), selections, mirror)
	if e != nil {
		t.Fatal(e)
	}
	return p
}
func TestPushMirrorRestore(t *testing.T) {
	a, b, data, s, c := fixture(t)
	put(t, a, "中文/one.txt", "new")
	put(t, b, "old.txt", "old")
	put(t, b, "中文/one.txt", "before")
	os.MkdirAll(filepath.Join(a, "empty"), 0700)
	p := plan(t, a, b, []string{""}, true)
	var response struct {
		ID string `json:"id"`
	}
	e := c.Call(context.Background(), "POST", "/jobs", Request{Project: "project", Direction: "push", Plan: p, Requester: "Sender", RequestID: ID()}, &response, "")
	if e != nil {
		t.Fatal(e)
	}
	if e = c.Upload(context.Background(), response.ID, "中文/one.txt", filepath.Join(a, "中文/one.txt"), p.Source["中文/one.txt"], "unapproved", false, nil); e == nil {
		t.Fatal("unapproved upload accepted")
	}
	if e = s.Approve(response.ID, ""); e != nil {
		t.Fatal(e)
	}
	status, _ := s.Status(response.ID)
	events := []Progress{}
	result, e := Transfer(context.Background(), c, response.ID, a, filepath.Join(t.TempDir(), "sender"), p, "push", status["grant"].(string), nil, 16, nil, func(p Progress) { events = append(events, p) })
	if e != nil || result.State != "complete" {
		t.Fatalf("transfer: %v %v", result, e)
	}
	if !Equivalent(manifest(t, a), manifest(t, b)) {
		t.Fatal("mirror mismatch")
	}
	record := filepath.Join(data, "backups", response.ID, "journal.json")
	if _, e = Restore(context.Background(), record, false, nil); e != nil {
		t.Fatal(e)
	}
	body, _ := os.ReadFile(filepath.Join(b, "中文/one.txt"))
	if string(body) != "before" {
		t.Fatal("restore lost original")
	}
	if _, e = os.Stat(filepath.Join(b, "old.txt")); e != nil {
		t.Fatal(e)
	}
}
func TestPullSelected(t *testing.T) {
	local, remote, data, s, c := fixture(t)
	put(t, local, "keep.txt", "keep")
	put(t, remote, "results/a.txt", "result")
	p := plan(t, remote, local, []string{"results/a.txt"}, false)
	var response struct {
		ID string `json:"id"`
	}
	e := c.Call(context.Background(), "POST", "/jobs", Request{Project: "project", Direction: "pull", Plan: p, Requester: "Requester"}, &response, "")
	if e != nil {
		t.Fatal(e)
	}
	if e = s.Approve(response.ID, ""); e != nil {
		t.Fatal(e)
	}
	status, _ := s.Status(response.ID)
	senderData := filepath.Join(data, "requester")
	os.MkdirAll(senderData, 0700)
	_, e = Transfer(context.Background(), c, response.ID, local, senderData, p, "pull", status["grant"].(string), nil, 16, nil, nil)
	if e != nil {
		t.Fatal(e)
	}
	body, _ := os.ReadFile(filepath.Join(local, "results/a.txt"))
	if string(body) != "result" {
		t.Fatal("pull missing")
	}
	body, _ = os.ReadFile(filepath.Join(local, "keep.txt"))
	if string(body) != "keep" {
		t.Fatal("unselected content changed")
	}
}
func TestFastFolderBatchAndBulkRestore(t *testing.T) {
	a, b, data, s, c := fixture(t)
	folder := filepath.Join(a, "Bundle")
	os.MkdirAll(folder, 0700)
	for i := 0; i < 300; i++ {
		put(t, folder, fmt.Sprintf("nested/f-%03d.txt", i), strings.Repeat("content", i%20))
	}
	os.MkdirAll(filepath.Join(folder, "empty"), 0700)
	m, _, e := Scan(context.Background(), folder, nil, true, 16, nil, nil)
	if e != nil {
		t.Fatal(e)
	}
	source := Manifest{"Bundle": Entry{Kind: "dir"}}
	for name, v := range m {
		source["Bundle/"+name] = v
	}
	p, e := BuildPlan(source, Manifest{}, []string{"Bundle"}, false)
	if e != nil {
		t.Fatal(e)
	}
	var response struct {
		ID string `json:"id"`
	}
	e = c.Call(context.Background(), "POST", "/jobs", Request{Direction: "push", Kind: "single-directory", Directory: "Bundle", Plan: p, Fast: true}, &response, "")
	if e != nil {
		t.Fatal(e)
	}
	if e = s.Approve(response.ID, b); e != nil {
		t.Fatal(e)
	}
	state, _ := s.Status(response.ID)
	_, e = Transfer(context.Background(), c, response.ID, a, t.TempDir(), p, "push", state["grant"].(string), nil, 16, nil, nil)
	if e != nil {
		t.Fatal(e)
	}
	if !Equivalent(manifest(t, folder), manifest(t, filepath.Join(b, "Bundle"))) {
		t.Fatal("folder mismatch")
	}
	if _, e = Restore(context.Background(), filepath.Join(data, "backups", response.ID, "journal.json"), false, nil); e != nil {
		t.Fatal(e)
	}
	if _, e = os.Stat(filepath.Join(b, "Bundle")); !os.IsNotExist(e) {
		t.Fatal("bulk restore did not remove folder")
	}
}
func TestApprovalDetectsChangedTarget(t *testing.T) {
	a, b, _, s, _ := fixture(t)
	put(t, a, "x", "new")
	put(t, b, "x", "old")
	p := plan(t, a, b, []string{""}, false)
	id, e := s.Request(Request{Project: "project", Direction: "push", Plan: p})
	if e != nil {
		t.Fatal(e)
	}
	put(t, b, "x", "changed")
	if s.Approve(id, "") == nil {
		t.Fatal("changed target approved")
	}
	body, _ := os.ReadFile(filepath.Join(b, "x"))
	if string(body) != "changed" {
		t.Fatal("approval changed files")
	}
}
func TestCancelAndReservedPaths(t *testing.T) {
	for _, path := range []string{"../escape", "a/../b", "a\\b", "C:/x", "NUL", "CON.txt", "COM¹", "dir/LPT9.log", "a/./b"} {
		if _, e := Relative(path); e == nil {
			t.Fatalf("unsafe name accepted %q", path)
		}
	}
	a, b, _, s, c := fixture(t)
	put(t, a, "x", "new")
	p := plan(t, a, b, []string{""}, false)
	id, e := s.Request(Request{Project: "project", Direction: "push", Plan: p})
	if e != nil {
		t.Fatal(e)
	}
	if e = s.Approve(id, ""); e != nil {
		t.Fatal(e)
	}
	status, _ := s.Status(id)
	s.Cancel(id, false)
	if e = c.Upload(context.Background(), id, "x", filepath.Join(a, "x"), p.Source["x"], status["grant"].(string), false, nil); e == nil {
		t.Fatal("cancelled upload accepted")
	}
	if _, e = os.Stat(filepath.Join(b, "x")); !os.IsNotExist(e) {
		t.Fatal("cancel wrote target")
	}
}
func TestCacheChangedFileAndPlanTamper(t *testing.T) {
	root := t.TempDir()
	cache, e := OpenCache(root)
	if e != nil {
		t.Fatal(e)
	}
	defer cache.Close()
	project := filepath.Join(root, "project")
	os.Mkdir(project, 0700)
	put(t, project, "x", "one")
	a, _, e := Scan(context.Background(), project, nil, false, 16, cache, nil)
	if e != nil {
		t.Fatal(e)
	}
	before, _ := os.Stat(filepath.Join(project, "x"))
	put(t, project, "x", "two")
	os.Chtimes(filepath.Join(project, "x"), before.ModTime(), before.ModTime())
	b, _, e := Scan(context.Background(), project, nil, false, 16, cache, nil)
	if e != nil {
		t.Fatal(e)
	}
	if a["x"].Hash() == b["x"].Hash() {
		t.Fatal("cache trusted rewritten file with restored timestamps")
	}
	p, _ := BuildPlan(a, Manifest{}, []string{""}, false)
	p.Actions[0].Path = "evil"
	if ValidatePlan(p, false) == nil {
		t.Fatal("tampered plan accepted")
	}
}
func TestRollbackPreservesUnrelatedAndModifiedBackupRefused(t *testing.T) {
	a, b, data, s, c := fixture(t)
	put(t, a, "a", "new-a")
	put(t, a, "b", "new-b")
	put(t, b, "a", "old-a")
	put(t, b, "b", "old-b")
	p := plan(t, a, b, []string{""}, false)
	id, e := s.Request(Request{Project: "project", Direction: "push", Plan: p})
	if e != nil {
		t.Fatal(e)
	}
	if e = s.Approve(id, ""); e != nil {
		t.Fatal(e)
	}
	status, _ := s.Status(id)
	if e = c.Upload(context.Background(), id, "a", filepath.Join(a, "a"), p.Source["a"], status["grant"].(string), false, nil); e != nil {
		t.Fatal(e)
	}
	if e = c.Upload(context.Background(), id, "b", filepath.Join(a, "b"), p.Source["b"], status["grant"].(string), false, nil); e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithCancel(context.Background())
	_, e = Apply(ctx, b, data, id, p, nil, false, nil, nil, func(v Progress) {
		if v.Phase == "apply" && v.Done == 1 {
			cancel()
		}
	})
	if e == nil {
		t.Fatal("cancel expected")
	}
	body, _ := os.ReadFile(filepath.Join(b, "a"))
	if string(body) != "old-a" {
		t.Fatal("rollback failed")
	}
	body, _ = os.ReadFile(filepath.Join(b, "b"))
	if string(body) != "old-b" {
		t.Fatal("rollback modified untouched file")
	}
}
func TestRequestIdempotencyWrongCodeAndProgress(t *testing.T) {
	a, b, _, s, c := fixture(t)
	put(t, a, "x", "x")
	p := plan(t, a, b, []string{""}, false)
	req := Request{Project: "project", Direction: "push", Plan: p, RequestID: ID(), RequesterID: "sender"}
	id, e := s.Request(req)
	if e != nil {
		t.Fatal(e)
	}
	second, e := s.Request(req)
	if e != nil || second != id {
		t.Fatal("duplicate request created job")
	}
	wrong := NewClient(c.Address, "wrong-code-long")
	defer wrong.Close()
	if _, e = wrong.Connect(context.Background(), nil); e == nil {
		t.Fatal("wrong code accepted")
	}
	var value Progress
	s.Report(Progress{Phase: "verify", Done: 2, Total: 4})
	if e = c.Call(context.Background(), "GET", "/progress", nil, &value, ""); e != nil || value.Done != 2 {
		t.Fatal("progress unavailable")
	}
}
func TestPlanDigestPreventsCorruptRestore(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "target")
	os.Mkdir(target, 0700)
	put(t, target, "keep", "keep")
	folder := filepath.Join(root, "backup")
	os.Mkdir(folder, 0700)
	p, _ := BuildPlan(Manifest{}, Manifest{}, []string{""}, false)
	body, _ := json.Marshal(p)
	sum := sha256.Sum256(body)
	j := Journal{Format: 3, Root: target, State: "complete", Time: float64(time.Now().Unix()), Digest: hex.EncodeToString(sum[:])}
	AtomicJSON(filepath.Join(folder, "journal.json"), j)
	os.WriteFile(filepath.Join(folder, "plan.json"), []byte(`{}`), 0600)
	os.WriteFile(filepath.Join(folder, "operations.jsonl"), nil, 0600)
	if _, e := Restore(context.Background(), filepath.Join(folder, "journal.json"), false, nil); e == nil {
		t.Fatal("corrupt plan accepted")
	}
	body, _ = os.ReadFile(filepath.Join(target, "keep"))
	if string(body) != "keep" {
		t.Fatal("restore changed files")
	}
}

func TestExcludedChildrenSurviveMirror(t *testing.T) {
	a, b, data, s, c := fixture(t)
	put(t, a, "new.txt", "new")
	put(t, b, "unused/keep.tmp", "keep")
	source, _, e := Scan(context.Background(), a, []string{"*.tmp"}, false, 16, nil, nil)
	if e != nil {
		t.Fatal(e)
	}
	target, _, e := Scan(context.Background(), b, []string{"*.tmp"}, false, 16, nil, nil)
	if e != nil {
		t.Fatal(e)
	}
	p, e := BuildPlan(source, target, []string{""}, true)
	if e != nil {
		t.Fatal(e)
	}
	id, e := s.Request(Request{Project: "project", Direction: "push", Plan: p, Excludes: []string{"*.tmp"}})
	if e != nil {
		t.Fatal(e)
	}
	if e = s.Approve(id, ""); e != nil {
		t.Fatal(e)
	}
	status, _ := s.Status(id)
	if _, e = Transfer(context.Background(), c, id, a, data, p, "push", status["grant"].(string), []string{"*.tmp"}, 16, nil, nil); e != nil {
		t.Fatal(e)
	}
	body, _ := os.ReadFile(filepath.Join(b, "unused/keep.tmp"))
	if string(body) != "keep" {
		t.Fatal("excluded content deleted")
	}
}

func TestFreshSessionRejectsDelayedDisconnectAndHeartbeat(t *testing.T) {
	_, _, _, s, _ := fixture(t)
	identity := func(session string, announce, active bool) map[string]any {
		return map[string]any{"id": "peer", "name": "Peer", "port": float64(49000), "session": session, "announce": announce, "connected": active}
	}
	s.remember(identity(strings.Repeat("a", 32), true, true), "127.0.0.1")
	s.remember(identity(strings.Repeat("b", 32), true, true), "127.0.0.1")
	s.remember(identity(strings.Repeat("a", 32), false, false), "127.0.0.1")
	s.remember(identity(strings.Repeat("a", 32), false, true), "127.0.0.1")
	s.Mu.Lock()
	peer := s.Peers["peer"]
	s.Mu.Unlock()
	if !peer.Connected || peer.Session != strings.Repeat("b", 32) {
		t.Fatal("old session replaced fresh connection")
	}
}
func TestCachedScopeAndLegacyPatterns(t *testing.T) {
	m := Manifest{"deep/a/b.txt": {Kind: "file"}, "deep/a/c.txt": {Kind: "file"}, "other.txt": {Kind: "file"}}
	if len(Scope(m, []string{"deep/a"})) != 2 || len(Scope(m, []string{""})) != 3 {
		t.Fatal("scope selection changed")
	}
	if !Excluded("deep/a/b.txt", []string{"deep/*.txt"}) || !Excluded("deep/a/b.txt", []string{"[!x]*.txt"}) {
		t.Fatal("legacy wildcard mismatch")
	}
	if Excluded("deep/a/b.txt", []string{"*.log"}) {
		t.Fatal("wrong exclusion")
	}
}
func TestOwnedStageCleanupAndTerminalHistory(t *testing.T) {
	_, root, data, s, c := fixture(t)
	id := ID()
	p := Plan{Actions: []Action{}, Source: Manifest{}, Target: Manifest{}, Selections: []string{""}}
	if e := createStage(data, root, id, p); e != nil {
		t.Fatal(e)
	}
	stage, _ := StageDir(root, id)
	put(t, stage, "partial.bin", "incomplete")
	userDir := filepath.Join(root, ".lps-transfer-my-files")
	os.MkdirAll(userDir, 0700)
	put(t, userDir, "keep.txt", "keep")
	CleanupStaleStages(data)
	if _, e := os.Stat(stage); !os.IsNotExist(e) {
		t.Fatal("owned stage retained")
	}
	if _, e := os.Stat(filepath.Join(userDir, "keep.txt")); e != nil {
		t.Fatal("unowned folder was removed")
	}
	scan, _, e := Scan(context.Background(), root, nil, false, 16, nil, nil)
	if e != nil {
		t.Fatal(e)
	}
	if _, ok := scan[".lps-transfer-my-files/keep.txt"]; !ok {
		t.Fatal("unowned folder was hidden")
	}
	source := Manifest{"one.txt": {Kind: "file", Size: 1, SHA: HashPtr(Digest([]byte("x")))}}
	plan, e := BuildPlan(source, Manifest{}, []string{""}, false)
	if e != nil {
		t.Fatal(e)
	}
	var response struct {
		ID string `json:"id"`
	}
	if e = c.Call(context.Background(), "POST", "/jobs", Request{Project: "project", Direction: "push", Plan: plan}, &response, ""); e != nil {
		t.Fatal(e)
	}
	s.Cancel(response.ID, true)
	s.Mu.Lock()
	job := s.Jobs[response.ID]
	if len(job.Req.Plan.Source) != 0 || len(s.Completed) != 1 {
		s.Mu.Unlock()
		t.Fatal("terminal data not released")
	}
	s.Mu.Unlock()
	bytes, e := os.ReadFile(filepath.Join(data, "incoming.json"))
	if e != nil {
		t.Fatal(e)
	}
	var records []JobView
	if json.Unmarshal(bytes, &records) != nil || len(records) != 1 || records[0].State != "rejected" {
		t.Fatal("terminal history not persisted")
	}
}

func TestPairingRejectionNeverAuthenticatesOrPinsPeer(t *testing.T) {
	_, _, _, _, c := fixture(t)
	wrong := NewClient(c.Address, "wrong-code-long")
	defer wrong.Close()
	if _, err := wrong.Connect(context.Background(), nil); !errors.Is(err, ErrPairingRequired) {
		t.Fatalf("pairing hint missing: %v", err)
	}
	if wrong.Pin() != "" || wrong.Info.ID != "" {
		t.Fatal("unverified rejection trusted the server")
	}
	res := &http.Response{StatusCode: 200, Header: http.Header{"X-Proof": []string{strings.Repeat("0", 64)}}, Body: io.NopCloser(bytes.NewReader([]byte(`{"id":"untrusted"}`))), TLS: &tls.ConnectionState{PeerCertificates: []*x509.Certificate{{Raw: []byte("fake-certificate")}}}}
	clean := NewClient(c.Address, "paired-integration-code")
	defer clean.Close()
	var info Info
	if err := clean.response(res, ID(), &info); err == nil || errors.Is(err, ErrPairingRequired) {
		t.Fatal("invalid success proof was accepted as pairing")
	}
	if clean.Pin() != "" || info.ID != "" {
		t.Fatal("invalid proof populated device identity")
	}
}
