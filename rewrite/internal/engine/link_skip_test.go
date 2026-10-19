package engine

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func makeDirLink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err == nil {
		return
	}
	// Directory symlinks need developer mode or elevation on Windows, but
	// junctions are available to a normal user and are detected the same way.
	out, err := exec.Command("cmd.exe", "/c", "mklink", "/J", link, target).CombinedOutput()
	if err != nil {
		t.Skipf("cannot create a directory link on this system: %v (%s)", err, strings.TrimSpace(string(out)))
	}
}

func TestScanSkipsLinks(t *testing.T) {
	for _, metadata := range []bool{false, true} {
		t.Run(fmt.Sprintf("metadata_%t", metadata), func(t *testing.T) {
			root := t.TempDir()
			put(t, root, "keep.txt", "keep")
			outside := t.TempDir()
			put(t, outside, "secret.txt", "secret")
			makeDirLink(t, outside, filepath.Join(root, "node_modules"))

			m, skipped, err := Scan(context.Background(), root, nil, metadata, 16, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			if _, ok := m["node_modules"]; ok {
				t.Fatal("linked directory was included in the manifest")
			}
			if _, ok := m["node_modules/secret.txt"]; ok {
				t.Fatal("linked subtree was followed")
			}
			entry, ok := m["keep.txt"]
			if !ok || entry.Kind != "file" {
				t.Fatalf("regular sibling missing from manifest: %+v", m)
			}
			found := false
			for _, name := range skipped {
				if name == "node_modules" {
					found = true
					break
				}
			}
			if !found {
				t.Fatalf("link path not reported as skipped: %v", skipped)
			}
		})
	}
}

func TestPlanSkipsSourceLinkActions(t *testing.T) {
	file := Entry{Kind: "file", Size: 1, MTime: 1, SHA: HashPtr(Digest([]byte("x")))}
	source := Manifest{"keep.txt": file}
	target := Manifest{
		"keep.txt":            file,
		"node_modules":        {Kind: "dir"},
		"node_modules/pkg.js": file,
	}
	plan, err := BuildPlanModeSkipped(source, target, []string{""}, true, false, []string{"node_modules"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, action := range plan.Actions {
		if action.Path == "node_modules" || strings.HasPrefix(action.Path, "node_modules/") {
			t.Fatalf("mirror planned an action behind a skipped source link: %+v", action)
		}
	}
	if len(plan.Skipped) != 1 || plan.Skipped[0] != "node_modules" {
		t.Fatalf("skipped paths not preserved: %v", plan.Skipped)
	}
	if err := ValidatePlan(plan, false); err != nil {
		t.Fatalf("filtered source-link plan is invalid: %v", err)
	}
}

func TestPlanSkipsTargetLinkActions(t *testing.T) {
	file := Entry{Kind: "file", Size: 1, MTime: 1, SHA: HashPtr(Digest([]byte("x")))}
	source := Manifest{
		"keep.txt":            file,
		"node_modules/pkg.js": file,
	}
	target := Manifest{"keep.txt": file}
	plan, err := BuildPlanModeSkipped(source, target, []string{""}, false, false, nil, []string{"node_modules"})
	if err != nil {
		t.Fatal(err)
	}
	for _, action := range plan.Actions {
		if action.Path == "node_modules" || strings.HasPrefix(action.Path, "node_modules/") {
			t.Fatalf("copy planned over a skipped target link: %+v", action)
		}
	}
	if err := ValidatePlan(plan, false); err != nil {
		t.Fatalf("filtered target-link plan is invalid: %v", err)
	}
}
