package app

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"lanprojectsync/internal/engine"
)

func TestDiagnosticsPreservesMappingsAndRedactsPins(t *testing.T) {
	input := map[string]any{
		"mappings":    map[string]any{"proj": "D:\\code"},
		"pin":         "123456",
		"pairing_pin": "654321",
		"secret_code": "top-secret",
	}
	got, ok := redactDiagnosticValue(input).(map[string]any)
	if !ok {
		t.Fatalf("unexpected redacted value type: %T", redactDiagnosticValue(input))
	}
	mappings, ok := got["mappings"].(map[string]any)
	if !ok || mappings["proj"] != "D:\\code" {
		t.Fatalf("mappings should not be redacted: %#v", got["mappings"])
	}
	for _, redactedKey := range []string{"pin", "pairing_pin", "secret_code"} {
		if got[redactedKey] != "[redacted]" {
			t.Fatalf("expected key %q to be redacted, got %#v", redactedKey, got[redactedKey])
		}
	}
}

func TestManageSettingsAndResetDataPreserveWritingAndWebview(t *testing.T) {
	a := newTestApp(t)
	newPort := freePort(t)
	if err := a.manage(context.Background(), Command{
		Action:   "settings",
		Name:     "UpdatedNode",
		Code:     engine.ID(),
		Parallel: 6,
		Port:     newPort,
	}); err != nil {
		t.Fatalf("manage settings failed: %v", err)
	}
	if a.service.Updates != a {
		t.Fatal("rebuilt service did not wire Updates handler")
	}

	retained := []string{
		filepath.Join(a.data, "webview", "EBWebView.lock"),
		filepath.Join(a.data, "integrations", "papilot", "data", "papers", "imported", "main.tex"),
		filepath.Join(a.data, "Ayakaleaf-Projects-Preserved", "projects.tar.gz"),
	}
	for _, path := range retained {
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("retained"), 0600); err != nil {
			t.Fatal(err)
		}
	}

	a.mu.Lock()
	a.lastResult = &TransferResult{ID: "job-1"}
	a.reportedResults = map[string]bool{"job-1": true}
	a.resumes = []TransferResume{{ID: "res-1"}}
	a.retries = []engine.RetryView{{ID: "ret-1"}}
	a.aclCandidates = []engine.ACLCandidate{{Path: "x"}}
	a.pairing = &Pairing{ID: "pair-1"}
	a.updateNotice = &UpdateNoticeView{}
	a.previewCacheID = "cached-preview"
	a.previewCacheRows = []FileRow{{Path: "a.txt"}}
	a.mu.Unlock()

	if err := a.manage(context.Background(), Command{Action: "reset-data"}); err != nil {
		t.Fatalf("reset-data failed: %v", err)
	}
	for _, path := range retained {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("reset-data removed %s: %v", path, err)
		}
	}
	if a.service.Updates != a {
		t.Fatal("reset service did not wire Updates handler")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.lastResult != nil || len(a.reportedResults) != 0 || len(a.resumes) != 0 ||
		len(a.retries) != 0 || len(a.aclCandidates) != 0 || a.pairing != nil ||
		a.updateNotice != nil || a.previewCacheID != "" || len(a.previewCacheRows) != 0 {
		t.Fatalf("reset-data did not clear all transient app state: lastResult=%v reported=%v resumes=%v retries=%v acl=%v pairing=%v update=%v cacheID=%q rows=%d",
			a.lastResult, a.reportedResults, a.resumes, a.retries, a.aclCandidates, a.pairing, a.updateNotice, a.previewCacheID, len(a.previewCacheRows))
	}
}

func TestLocalFilesHomeWritableAndSafetyGuards(t *testing.T) {
	fakeHome := filepath.Join(t.TempDir(), "home")
	if err := os.MkdirAll(fakeHome, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("USERPROFILE", fakeHome)
	t.Setenv("HOME", fakeHome)

	a := newTestApp(t)
	createdDir, err := a.LocalMkdir(fakeHome, "Workspace")
	if err != nil {
		t.Fatalf("LocalMkdir in user home should succeed: %v", err)
	}
	if err := a.LocalDelete(fakeHome); err == nil {
		t.Fatal("LocalDelete on user home itself must be rejected")
	}
	if _, err := a.LocalRename(fakeHome, "RenamedHome"); err == nil {
		t.Fatal("LocalRename on user home itself must be rejected")
	}

	first := filepath.Join(createdDir, "alpha.txt")
	second := filepath.Join(createdDir, "beta.txt")
	if err := os.WriteFile(first, []byte("first"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(second, []byte("second"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := a.LocalRename(first, "beta.txt"); err == nil {
		t.Fatal("LocalRename allowed overwriting existing target")
	}
	if got, _ := os.ReadFile(second); string(got) != "second" {
		t.Fatalf("existing target content altered: %q", string(got))
	}
	if renamed, err := a.LocalRename(first, "Alpha.txt"); err != nil || !strings.EqualFold(filepath.Base(renamed), "Alpha.txt") {
		t.Fatalf("case-only LocalRename failed: path=%q err=%v", renamed, err)
	}

	nested := filepath.Join(createdDir, "sub")
	if err := os.MkdirAll(nested, 0700); err != nil {
		t.Fatal(err)
	}
	if err := a.LocalMove(createdDir, filepath.Join(nested, "moved")); err == nil {
		t.Fatal("LocalMove allowed moving directory into descendant")
	}
	internal := filepath.Join(createdDir, ".lps-stage-test")
	if err := os.MkdirAll(internal, 0700); err != nil {
		t.Fatal(err)
	}
	if err := a.LocalMove(internal, filepath.Join(createdDir, "moved-internal")); err == nil {
		t.Fatal("LocalMove allowed moving internal directory")
	}

	dataSecret := filepath.Join(a.data, "secret.txt")
	if err := os.WriteFile(dataSecret, []byte("secret"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := a.ReadLocalText(dataSecret); err == nil {
		t.Fatal("ReadLocalText read inside app data dir")
	}
	if err := a.WriteLocalText(dataSecret, "tamper", ""); err == nil {
		t.Fatal("WriteLocalText wrote inside app data dir")
	}
	if err := a.LocalMove(dataSecret, filepath.Join(createdDir, "leaked.txt")); err == nil {
		t.Fatal("LocalMove moved file out of app data dir")
	}
	if err := a.LocalCopy(first, filepath.Join(a.data, "injected.txt")); err == nil {
		t.Fatal("LocalCopy copied file into app data dir")
	}
}

func TestMergeLegacyDirectoryPreservesRecoverableDestination(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "legacy")
	destination := filepath.Join(root, "current")
	if err := os.MkdirAll(source, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(destination, 0700); err != nil {
		t.Fatal(err)
	}

	legacyCfg := engine.Config{ID: "legacy-id", Name: "LegacyNode", Code: "LEGACY1234", Port: 47831}
	legacyRaw, err := json.Marshal(legacyCfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "settings.json"), legacyRaw, 0600); err != nil {
		t.Fatal(err)
	}
	// Destination settings.json is empty/corrupt, while settings.json.bak is valid and recoverable.
	if err := os.WriteFile(filepath.Join(destination, "settings.json"), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	destBackup := engine.Config{ID: "current-id", Name: "CurrentNode", Code: "CURRENT123", Port: 47831}
	destRaw, err := json.Marshal(destBackup)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(destination, "settings.json.bak"), destRaw, 0600); err != nil {
		t.Fatal(err)
	}

	if err := mergeLegacyDirectory(source, destination); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(destination, "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "{" {
		t.Fatalf("legacy settings overwrote recoverable destination settings: %q", string(got))
	}
}
