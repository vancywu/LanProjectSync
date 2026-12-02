//go:build darwin

package papilot

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type tarFixtureEntry struct {
	name     string
	typeflag byte
	mode     int64
	body     string
	linkname string
}

func writeTarGzFixture(t *testing.T, archivePath string, entries []tarFixtureEntry) {
	t.Helper()
	f, err := os.Create(archivePath)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	for _, entry := range entries {
		hdr := &tar.Header{
			Name:     entry.name,
			Typeflag: entry.typeflag,
			Mode:     entry.mode,
			Size:     int64(len(entry.body)),
			Linkname: entry.linkname,
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if entry.typeflag == tar.TypeReg && len(entry.body) > 0 {
			if _, err := tw.Write([]byte(entry.body)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestDarwinExtractNodeTarGz(t *testing.T) {
	prefix := "node-v22.22.0-darwin-arm64/"
	archive := filepath.Join(t.TempDir(), "node.tar.gz")
	writeTarGzFixture(t, archive, []tarFixtureEntry{
		{name: prefix + "bin", typeflag: tar.TypeDir, mode: 0755},
		{name: prefix + "bin/node", typeflag: tar.TypeReg, mode: 0755, body: "#!/bin/sh\necho node\n"},
		{name: prefix + "lib/node_modules/npm/bin/npm-cli.js", typeflag: tar.TypeReg, mode: 0644, body: "console.log('npm');\n"},
		{name: prefix + "bin/npm", typeflag: tar.TypeSymlink, mode: 0777, linkname: "../lib/node_modules/npm/bin/npm-cli.js"},
	})

	dest := t.TempDir()
	if err := extractNodeTarGz(context.Background(), archive, prefix, dest); err != nil {
		t.Fatalf("extractNodeTarGz failed: %v", err)
	}
	nodeInfo, err := os.Stat(nodeExecutable(dest))
	if err != nil {
		t.Fatalf("extracted node missing: %v", err)
	}
	if nodeInfo.Mode().Perm()&0100 == 0 {
		t.Fatalf("node binary lost executable bit: %o", nodeInfo.Mode().Perm())
	}
	if !fileExists(npmCLIPath(dest)) {
		t.Fatalf("npm-cli.js missing at %q", npmCLIPath(dest))
	}
	linkTarget, err := os.Readlink(filepath.Join(dest, "bin", "npm"))
	if err != nil || linkTarget != "../lib/node_modules/npm/bin/npm-cli.js" {
		t.Fatalf("symlink unexpected: %q, %v", linkTarget, err)
	}
}

func TestDarwinExtractNodeTarGzRejectsTraversalAndEscapingSymlink(t *testing.T) {
	prefix := "node-v22.22.0-darwin-arm64/"
	traversal := filepath.Join(t.TempDir(), "traversal.tar.gz")
	writeTarGzFixture(t, traversal, []tarFixtureEntry{
		{name: prefix + "../escape.txt", typeflag: tar.TypeReg, mode: 0644, body: "bad"},
	})
	if err := extractNodeTarGz(context.Background(), traversal, prefix, t.TempDir()); err == nil {
		t.Fatal("expected traversal tar entry to be rejected")
	}

	escapeLink := filepath.Join(t.TempDir(), "escape-link.tar.gz")
	writeTarGzFixture(t, escapeLink, []tarFixtureEntry{
		{name: prefix + "bin/bad", typeflag: tar.TypeSymlink, mode: 0777, linkname: "../../outside"},
	})
	if err := extractNodeTarGz(context.Background(), escapeLink, prefix, t.TempDir()); err == nil {
		t.Fatal("expected escaping symlink to be rejected")
	}
}

func TestDarwinAugmentProcessEnvAddsToolPathsWithoutDuplicates(t *testing.T) {
	env := []string{"HOME=/Users/test", "PATH=/usr/bin:/opt/homebrew/bin:/usr/bin"}
	got := augmentProcessEnv(env)
	pathCount := 0
	pathVal := ""
	for _, entry := range got {
		if key, val, ok := strings.Cut(entry, "="); ok && key == "PATH" {
			pathCount++
			pathVal = val
		}
	}
	if pathCount != 1 {
		t.Fatalf("expected single PATH entry, got %d (%v)", pathCount, got)
	}
	parts := strings.Split(pathVal, ":")
	seen := map[string]int{}
	for _, part := range parts {
		seen[part]++
	}
	for _, want := range []string{"/opt/homebrew/bin", "/usr/local/bin", "/Library/TeX/texbin", "/usr/bin"} {
		if seen[want] != 1 {
			t.Fatalf("expected %q exactly once in PATH %q, count=%d", want, pathVal, seen[want])
		}
	}
}
