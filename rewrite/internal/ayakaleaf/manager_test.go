package ayakaleaf

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParseFields(t *testing.T) {
	got := parseFields("port=18080\r\nname=demo\r\nnoequals\r\n")
	if got["port"] != "18080" || got["name"] != "demo" {
		t.Fatalf("got %v", got)
	}
	if _, ok := got["noequals"]; ok {
		t.Fatal("line without '=' should be skipped")
	}
}

func TestParsePort(t *testing.T) {
	if parsePort(" 18080 ", 9999) != 18080 {
		t.Error("valid port not parsed")
	}
	if parsePort("abc", 9999) != 9999 {
		t.Error("invalid value should fall back")
	}
	if parsePort("0", 9999) != 9999 {
		t.Error("port < 1 should fall back")
	}
	if parsePort("65536", 9999) != 9999 {
		t.Error("port > 65535 should fall back")
	}
	if parsePort("", 42) != 42 {
		t.Error("empty value should fall back")
	}
}

func TestParseBackups(t *testing.T) {
	raw := "backup=ayakaleaf-20260101-120000-manual.tar.gz\nnoise\nbackup=ayakaleaf-20260102-120000-preupdate.tar.gz\n"
	got := parseBackups(raw)
	if len(got) != 2 {
		t.Fatalf("len=%d want 2", len(got))
	}
	if got[0].ID != "ayakaleaf-20260102-120000-preupdate.tar.gz" {
		t.Errorf("first=%q (want newest first)", got[0].ID)
	}
}

func TestAppendLimited(t *testing.T) {
	var lines []string
	for i := 0; i < 5; i++ {
		lines = appendLimited(lines, fmt.Sprint(i), 3)
	}
	if len(lines) != 3 || lines[0] != "2" || lines[2] != "4" {
		t.Fatalf("got %v", lines)
	}
}

func TestTailLines(t *testing.T) {
	got := tailLines("a\r\nb\r\nc\r\n", 2)
	if len(got) != 2 || got[0] != "b" || got[1] != "c" {
		t.Fatalf("got %v", got)
	}
	if tailLines("\r\n", 5) != nil {
		t.Error("blank input should return nil")
	}
}

func TestIsNewer(t *testing.T) {
	if !isNewer("1.2.3", "1.2.2") {
		t.Error("patch bump should be newer")
	}
	if isNewer("1.2.2", "1.2.3") {
		t.Error("older candidate reported newer")
	}
	if isNewer("1.2.3", "1.2.3") {
		t.Error("equal versions are not newer")
	}
	if !isNewer("2.0.0", "1.9.9") {
		t.Error("major bump should be newer")
	}
	if isNewer("abc", "1.2.3") || isNewer("1.2.3", "abc") {
		t.Error("invalid version must not compare as newer")
	}
}

func TestBackupIDFormat(t *testing.T) {
	id := backupID("manual")
	if !strings.HasPrefix(id, "ayakaleaf-") || !strings.HasSuffix(id, "-manual.tar.gz") {
		t.Fatalf("unexpected id %q", id)
	}
	if !backupPattern.MatchString(id) {
		t.Errorf("id does not match backup pattern: %q", id)
	}
}

func TestShellQuote(t *testing.T) {
	if got := shellQuote("hello"); got != "'hello'" {
		t.Errorf("got %q", got)
	}
	if got := shellQuote("it's"); got != "'it'\\''s'" {
		t.Errorf("got %q", got)
	}
}

func TestFriendlyWSLError(t *testing.T) {
	if got := friendlyWSLError(errors.New("wsl: access denied")); !strings.Contains(got, "WSL2") {
		t.Errorf("access denied not mapped: %q", got)
	}
	if got := friendlyWSLError(errors.New("E_ACCESSDENIED")); !strings.Contains(got, "WSL2") {
		t.Errorf("E_ACCESSDENIED not mapped: %q", got)
	}
	if got := friendlyWSLError(errors.New("some other error")); got != "some other error" {
		t.Errorf("unexpected passthrough: %q", got)
	}
}

func TestSaveAtomicAndPreservesFailedActionStatus(t *testing.T) {
	dataDir := t.TempDir()
	m := New(dataDir, nil)
	m.mu.Lock()
	m.saved.Port = 18123
	m.saved.LAN = true
	m.mu.Unlock()
	if err := m.save(); err != nil {
		t.Fatalf("save failed: %v", err)
	}
	entries, err := os.ReadDir(filepath.Dir(m.statePath))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.Contains(entry.Name(), ".tmp") {
			t.Fatalf("leftover temp file after atomic save: %s", entry.Name())
		}
	}
	reloaded := New(dataDir, nil)
	if reloaded.View().Port != 18123 || !reloaded.View().LANEnabled {
		t.Fatalf("saved state did not persist cleanly: %+v", reloaded.View())
	}

	if err := m.launchWithDetail(context.Background(), "测试操作", "starting", func(context.Context) error {
		return errors.New("simulated failure")
	}); err != nil {
		t.Fatalf("launchWithDetail returned unexpected start error: %v", err)
	}
	deadline := time.Now().Add(15 * time.Second)
	for {
		view := m.View()
		if !view.Busy {
			if view.Error != "simulated failure" || view.Status != "操作未完成" {
				t.Fatalf("failed action status overwritten: status=%q error=%q", view.Status, view.Error)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for launchWithDetail goroutine")
		}
		time.Sleep(25 * time.Millisecond)
	}
}

func TestWslToolkitBootstrapSkipsRuntimeCopyOnProbe(t *testing.T) {
	probeBootstrap := wslToolkitBootstrap(`C:\data\ayakaleaf`, false)
	if strings.Contains(probeBootstrap, "cp -a \"$BASE/toolkit/.\"") || strings.Contains(probeBootstrap, "overleaf.rc") {
		t.Fatalf("probe bootstrap should not clone toolkit or rewrite overleaf.rc:\n%s", probeBootstrap)
	}
	if !strings.Contains(probeBootstrap, `export GENERALSTORE_AYAKALEAF_TOOLKIT="$BASE/toolkit"`) {
		t.Fatalf("probe bootstrap missing toolkit path export")
	}

	actionBootstrap := wslToolkitBootstrap(`C:\data\ayakaleaf`, true)
	if !strings.Contains(actionBootstrap, `cp -a "$BASE/toolkit/." "$RUNTIME/"`) {
		t.Fatalf("action bootstrap missing runtime staging:\n%s", actionBootstrap)
	}
}
