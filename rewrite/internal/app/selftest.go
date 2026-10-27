package app

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"lanprojectsync/internal/engine"
	"lanprojectsync/internal/terminal"
)

// testPort 为自检挑一个临时端口；挑不到时返回 0，交给引擎自己选，
// 避免自检因为一个临时端口把整个进程带崩。
func testPort() int {
	listener, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		return 0
	}
	port := listener.Addr().(*net.TCPAddr).Port
	listener.Close()
	return port
}
func SelfTest(report string, assets fs.FS) (err error) {
	checks := []string{}
	defer func() {
		out := map[string]any{"ok": err == nil, "checks": checks}
		if err != nil {
			out["error"] = err.Error()
		}
		engine.AtomicJSON(report, out)
	}()
	base, e := os.MkdirTemp("", "lps-go-selftest-")
	if e != nil {
		return e
	}
	defer os.RemoveAll(base)
	source := filepath.Join(base, "source")
	target := filepath.Join(base, "target")
	loose := filepath.Join(base, "Bundle")
	for _, dir := range []string{source, target, loose, filepath.Join(base, "receiver")} {
		if e = os.MkdirAll(dir, 0700); e != nil {
			return e
		}
	}
	put := func(root, name, text string) error {
		file := filepath.Join(root, filepath.FromSlash(name))
		if e := os.MkdirAll(filepath.Dir(file), 0700); e != nil {
			return e
		}
		return os.WriteFile(file, []byte(text), 0600)
	}
	put(source, "中文/result.txt", "new payload")
	put(target, "中文/result.txt", "old payload")
	put(target, "obsolete.txt", "backup")
	// Fast mode compares size and mtime instead of hashing. Both payloads are
	// 11 bytes, and Windows timestamps have ~15 ms granularity, so a fixture
	// written in one tick would look unchanged and make this check flaky.
	// Backdate the target copy so quick scanning always plans an overwrite.
	old := time.Now().Add(-time.Hour)
	if e := os.Chtimes(filepath.Join(target, "中文", "result.txt"), old, old); e != nil {
		return e
	}
	os.Mkdir(filepath.Join(source, "empty"), 0700)
	app, e := NewApp(Args{Data: filepath.Join(base, "app"), Port: testPort(), NoDiscovery: true}, Build{}, assets)
	if e != nil {
		return e
	}
	app.silent = true
	app.cfg.BackupEnabled = true
	defer app.shutdown(context.Background())
	app.cfg.Projects["local"] = engine.Project{Name: "Project", Path: source, Excludes: []string{}}
	incoming := make(chan string, 4)
	remoteCfg := &engine.Config{ID: engine.ID(), Name: "Remote", BackupEnabled: true, Code: app.cfg.Code, Parallel: 16, Projects: map[string]engine.Project{"remote": {Name: "Project", Path: target, Excludes: []string{}}}}
	remote, e := engine.NewService(filepath.Join(base, "receiver"), remoteCfg, nil, 0, false, func(kind string, v any) {
		if kind == "incoming" {
			incoming <- v.(string)
		}
	})
	if e != nil {
		return e
	}
	defer remote.Close()
	ctx, cn := context.WithTimeout(context.Background(), 30*time.Second)
	defer cn()
	if e = app.connect(ctx, fmt.Sprintf("127.0.0.1:%d", remote.Port()), true, ""); e != nil {
		return e
	}
	checks = append(checks, "Authenticated TLS connection and protocol capabilities")
	run := func(cmd Command, dest string) (string, error) {
		if e := app.prepare(ctx, cmd); e != nil {
			return "", e
		}
		app.mu.Lock()
		id := app.preview.ID
		app.mu.Unlock()
		done := make(chan error, 1)
		go func() { done <- app.submit(ctx, id) }()
		var job string
		select {
		case job = <-incoming:
		case <-ctx.Done():
			return "", fmt.Errorf("approval request timed out")
		}
		state, _ := remote.Status(job)
		if state["state"] != "waiting" {
			return "", fmt.Errorf("approval boundary failed")
		}
		if e := remote.Approve(job, dest); e != nil {
			return job, e
		}
		select {
		case e := <-done:
			return job, e
		case <-ctx.Done():
			return job, ctx.Err()
		}
	}
	id, e := run(Command{Kind: "project", Project: "local", Remote: "remote", Direction: "push", Mirror: true}, "")
	if e != nil {
		return e
	}
	a, _, e := engine.Scan(ctx, source, nil, false, 16, nil, nil)
	if e != nil {
		return e
	}
	b, _, e := engine.Scan(ctx, target, nil, false, 16, nil, nil)
	if e != nil {
		return e
	}
	if !engine.Equivalent(a, b) {
		return fmt.Errorf("mirror content mismatch: %s", manifestMismatch(a, b))
	}
	checks = append(checks, "Approval-bound project push, unicode, empty folders and mirror deletion")
	if _, e = engine.Restore(ctx, filepath.Join(base, "receiver", "backups", id, "journal.json"), false, nil); e != nil {
		return e
	}
	body, _ := os.ReadFile(filepath.Join(target, "中文/result.txt"))
	if string(body) != "old payload" {
		return fmt.Errorf("restore failed")
	}
	checks = append(checks, "Durable backup and restore")
	put(target, "results/from-peer.txt", "pulled result")
	if _, e = run(Command{Kind: "project", Project: "local", Remote: "remote", Direction: "pull", Selections: []string{"results/from-peer.txt"}}, ""); e != nil {
		return e
	}
	body, _ = os.ReadFile(filepath.Join(source, "results/from-peer.txt"))
	if string(body) != "pulled result" {
		return fmt.Errorf("selected pull failed")
	}
	checks = append(checks, "Selected project pull with parent directory creation")
	for i := 0; i < 80; i++ {
		put(loose, fmt.Sprintf("nested/file-%03d.txt", i), fmt.Sprintf("item %d", i))
	}
	os.Mkdir(filepath.Join(loose, "empty"), 0700)
	id, e = run(Command{Kind: "directory", Path: loose}, target)
	if e != nil {
		return e
	}
	if _, e = os.Stat(filepath.Join(target, "Bundle", "nested/file-079.txt")); e != nil {
		return e
	}
	if _, e = engine.Restore(ctx, filepath.Join(base, "receiver", "backups", id, "journal.json"), false, nil); e != nil {
		return e
	}
	checks = append(checks, "Metadata-only folder send, small-file batching, atomic promotion and restore")
	file := filepath.Join(base, "single.txt")
	os.WriteFile(file, []byte("single payload"), 0600)
	if _, e = run(Command{Kind: "file", Path: file}, target); e != nil {
		return e
	}
	body, _ = os.ReadFile(filepath.Join(target, "single.txt"))
	if string(body) != "single payload" {
		return fmt.Errorf("single file failed")
	}
	checks = append(checks, "Standalone file send without project registration")
	control, e := NewControl(app)
	if e != nil {
		return e
	}
	defer control.Close()
	req, _ := http.NewRequest("GET", control.origin+"/api/state", nil)
	req.Header.Set("X-LPS-Token", control.token)
	response, e := http.DefaultClient.Do(req)
	if e != nil {
		return e
	}
	var state map[string]any
	json.NewDecoder(response.Body).Decode(&state)
	response.Body.Close()
	if response.StatusCode != 200 || state["name"] != app.cfg.Name {
		return fmt.Errorf("local browser API failed")
	}
	response, e = http.Get(control.origin + "/api/state")
	if e != nil {
		return e
	}
	response.Body.Close()
	if response.StatusCode != 403 {
		return fmt.Errorf("unauthenticated browser access allowed")
	}
	response, e = http.Get(control.origin + "/")
	if e != nil {
		return e
	}
	response.Body.Close()
	if response.StatusCode != 200 {
		return fmt.Errorf("bundled frontend missing")
	}
	checks = append(checks, "Embedded Vue assets and authenticated loopback browser control")
	app.disconnectAll(true)
	if app.peer != nil {
		return fmt.Errorf("disconnect state failed")
	}
	if e = app.connect(ctx, fmt.Sprintf("127.0.0.1:%d", remote.Port()), true, ""); e != nil {
		return e
	}
	checks = append(checks, "Disconnect/reconnect state")
	return nil
}

func shortDigest(sha *[32]byte) string {
	if sha == nil {
		return "无"
	}
	return hex.EncodeToString(sha[:4])
}

// manifestMismatch names the first few differing paths so a failed self-test
// is actionable instead of only reporting that two trees differ.
func manifestMismatch(a, b engine.Manifest) string {
	var diffs []string
	for path, left := range a {
		right, ok := b[path]
		if !ok {
			diffs = append(diffs, "缺少 "+path)
		} else if !engine.Same(&left, &right) {
			diffs = append(diffs, fmt.Sprintf("内容不同 %s（源 %d/%s，目标 %d/%s）", path, left.Size, shortDigest(left.SHA), right.Size, shortDigest(right.SHA)))
		}
	}
	for path := range b {
		if _, ok := a[path]; !ok {
			diffs = append(diffs, "多出 "+path)
		}
	}
	sort.Strings(diffs)
	if len(diffs) > 6 {
		diffs = append(diffs[:6], fmt.Sprintf("等 %d 项", len(diffs)))
	}
	if len(diffs) == 0 {
		return "无路径差异"
	}
	return strings.Join(diffs, "；")
}

func SmokeFixture(app *App) (func(), error) {
	root := filepath.Dir(app.data)
	source := filepath.Join(root, "ui-project")
	target := filepath.Join(root, "ui-remote")
	os.MkdirAll(source, 0700)
	os.MkdirAll(target, 0700)
	for i := 0; i < 135; i++ {
		os.WriteFile(filepath.Join(source, fmt.Sprintf("file-%03d.txt", i)), []byte(fmt.Sprintf("smoke %d", i)), 0600)
	}
	app.cfg.Projects["ui-project"] = engine.Project{Name: "界面测试项目", Path: source, Excludes: []string{}}
	cfg := &engine.Config{ID: engine.ID(), Name: "测试对端", Code: app.cfg.Code, Parallel: 16, Projects: map[string]engine.Project{"ui-remote": {Name: "界面测试项目", Path: target, Excludes: []string{}, FileWrite: true}}}
	data := filepath.Join(root, "ui-peer-data")
	os.MkdirAll(data, 0700)
	unpaired := os.Getenv("LPS_UI_TEST_UNPAIRED") == "1"
	if unpaired {
		cfg.Code = "ui-test-pairing-code"
	}
	remote, e := engine.NewService(data, cfg, nil, 0, false, nil)
	if e != nil {
		return nil, e
	}
	// The UI test peer also hosts a real ConPTY terminal and metrics so the
	// terminal workspace, approval flow and monitor panel can be exercised
	// end-to-end without a second physical machine.
	termManager, termErr := terminal.New(data, nil)
	if termErr == nil {
		remote.SetTerminal(termManager)
	}
	remote.SetMetrics(hostMetrics{})
	stopApprove := make(chan struct{})
	go func() {
		ticker := time.NewTicker(400 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-stopApprove:
				return
			case <-ticker.C:
				if termManager == nil {
					continue
				}
				for _, request := range termManager.Local().Requests {
					_ = termManager.Decide(request.ID, true)
				}
			}
		}
	}()
	ctx, cn := context.WithTimeout(context.Background(), 5*time.Second)
	defer cn()
	if unpaired {
		app.service.Mu.Lock()
		app.service.Peers[cfg.ID] = engine.Peer{ID: cfg.ID, Name: cfg.Name, Address: fmt.Sprintf("127.0.0.1:%d", remote.Port()), Host: "127.0.0.1", Port: remote.Port(), Seen: engine.Now()}
		app.service.Mu.Unlock()
	} else if e = app.connect(ctx, fmt.Sprintf("127.0.0.1:%d", remote.Port()), true, ""); e != nil {
		remote.Close()
		return nil, e
	}
	if e = app.OpenBrowser(); e != nil {
		remote.Close()
		return nil, e
	}
	if app.args.Ready != "" {
		engine.AtomicJSON(app.args.Ready, map[string]any{"url": app.control.URL, "source": source, "port": app.service.Port()})
	}
	return func() {
		close(stopApprove)
		if termManager != nil {
			termManager.Close()
		}
		remote.Close()
	}, nil
}
