package engine

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func writeScanFixture(t *testing.T, root, name, content string) {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(full), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}

// A project is not complete if hidden `.git` internals or names that merely
// resemble atomic-write temps are silently removed. Only the app's own
// transaction/rollback trees may be excluded.
func TestScanKeepsGitAndUserTemps(t *testing.T) {
	root := t.TempDir()
	names := []string{
		".git/HEAD",
		".git/index",
		".git/objects/ab/cdef1234",
		".git/objects/pack/pack-abcd.pack",
		".git/refs/heads/feature/说明",
		".env",
		"docs/说明 文件.md",
		"docs/a#b!.txt",
		"docs/~$临时.docx",
		".lps-stage-user",
		".lps-old-user",
	}
	for _, name := range names {
		writeScanFixture(t, root, name, name)
	}
	// These are app-owned project-level trees, not user content.
	writeScanFixture(t, root, ".lps-transfer-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/secret", "skip")
	writeScanFixture(t, root, ".lps-conflicts/run/copy", "skip")

	manifest, skipped, err := Scan(context.Background(), root, nil, false, 4, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(skipped) != 0 {
		t.Fatalf("valid files were skipped: %v", skipped)
	}
	for _, name := range names {
		if _, ok := manifest[name]; !ok {
			t.Errorf("scan omitted %q", name)
		}
	}
	quick, skipped, err := Scan(context.Background(), root, nil, true, 4, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(skipped) != 0 {
		t.Fatalf("quick scan skipped valid files: %v", skipped)
	}
	for _, name := range names {
		if _, ok := quick[name]; !ok {
			t.Errorf("quick scan omitted %q", name)
		}
	}
	for _, name := range []string{
		".lps-transfer-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		".lps-transfer-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/secret",
		".lps-conflicts",
		".lps-conflicts/run/copy",
	} {
		if _, ok := manifest[name]; ok {
			t.Errorf("scan included app transaction path %q", name)
		}
	}
}

func TestGitDirectoryPlanIsComplete(t *testing.T) {
	sourceRoot := t.TempDir()
	targetRoot := t.TempDir()
	files := []string{
		".git/HEAD",
		".git/config",
		".git/index",
		".git/logs/HEAD",
		".git/objects/pack/pack-a.pack",
		".git/refs/heads/main",
	}
	for _, name := range files {
		writeScanFixture(t, sourceRoot, name, name)
	}
	for _, name := range []string{".git/HEAD", ".git/config", ".git/index"} {
		writeScanFixture(t, targetRoot, name, "old "+name)
	}
	source, _, err := Scan(context.Background(), sourceRoot, nil, false, 4, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	target, _, err := Scan(context.Background(), targetRoot, nil, false, 4, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := BuildPlan(source, target, []string{""}, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Skipped) != 0 {
		t.Fatalf("git files were skipped: %v", plan.Skipped)
	}
	statuses := map[string]string{}
	for _, action := range previewActionsForTest(plan.Actions) {
		statuses[action.path] = action.status
	}
	for _, name := range files {
		want := "new"
		if name == ".git/HEAD" || name == ".git/config" || name == ".git/index" {
			want = "overwrite"
		}
		if statuses[name] != want {
			t.Errorf("%s status = %q, want %q", name, statuses[name], want)
		}
	}
}

type previewActionForTest struct {
	path   string
	status string
}

func previewActionsForTest(actions []Action) []previewActionForTest {
	out := make([]previewActionForTest, 0, len(actions))
	for _, action := range actions {
		status := ""
		switch action.Op {
		case "copy":
			if action.Before == nil {
				status = "new"
			} else {
				status = "overwrite"
			}
		case "mkdir":
			status = "new"
		case "delete":
			status = "delete"
		}
		out = append(out, previewActionForTest{path: action.Path, status: status})
	}
	return out
}

func TestGitDirectoryTransferRoundTrip(t *testing.T) {
	source, target, data, service, client := fixture(t)
	files := map[string]string{
		".git/HEAD":                        "ref: refs/heads/main\n",
		".git/config":                      "[core]\n\trepositoryformatversion = 0\n",
		".git/index":                       "git index bytes",
		".git/objects/ab/cdef0123456789":   "loose object",
		".git/objects/pack/pack-abcd.pack": "pack object",
		".git/refs/heads/feature/说明":       "ref",
		".git/logs/refs/heads/feature/说明":  "log",
		".lps-stage-user":                  "user content, not our stage",
		".lps-old-user":                    "user content, not our rollback",
	}
	for name, content := range files {
		put(t, source, name, content)
	}
	p := plan(t, source, target, []string{""}, false)
	id, err := service.Request(Request{Kind: "project", Project: "project", Direction: "push", Plan: p})
	if err != nil {
		t.Fatal(err)
	}
	if err := service.Approve(id, ""); err != nil {
		t.Fatal(err)
	}
	state, err := service.Status(id)
	if err != nil {
		t.Fatal(err)
	}
	grant, _ := state["grant"].(string)
	if _, err := Transfer(context.Background(), client, id, source, data, p, "push", grant, nil, 8, nil, nil); err != nil {
		t.Fatal(err)
	}
	for name, want := range files {
		raw, err := os.ReadFile(filepath.Join(target, filepath.FromSlash(name)))
		if err != nil {
			t.Errorf("read %s: %v", name, err)
			continue
		}
		if string(raw) != want {
			t.Errorf("%s = %q, want %q", name, raw, want)
		}
	}
}
