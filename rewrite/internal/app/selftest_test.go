package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// TestSelfTestEndToEnd runs the same isolated self-test the installer and
// `--self-test` use: two loopback peers, a real sync, browser control and a
// reconnect. It covers the prepare/submit/apply paths without opening a UI.
func TestSelfTestEndToEnd(t *testing.T) {
	if testing.Short() {
		t.Skip("full loopback self-test skipped in -short")
	}
	// NewApp expects the embed layout: <base>/frontend/dist/index.html.
	root := filepath.Join("..", "..")
	if info, err := os.Stat(filepath.Join(root, "frontend", "dist", "index.html")); err != nil || !info.Mode().IsRegular() {
		t.Skip("frontend dist not built; run npm run build first")
	}
	report := filepath.Join(t.TempDir(), "selftest.json")
	if err := SelfTest(report, os.DirFS(root)); err != nil {
		t.Fatalf("self-test failed: %v", err)
	}
	raw, err := os.ReadFile(report)
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		OK     bool     `json:"ok"`
		Checks []string `json:"checks"`
		Error  string   `json:"error"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("report is not JSON: %v", err)
	}
	if !out.OK || out.Error != "" {
		t.Fatalf("report = %+v", out)
	}
	if len(out.Checks) < 5 {
		t.Fatalf("self-test ran too few checks: %v", out.Checks)
	}
}
