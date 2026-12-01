//go:build windows

package updater

import (
	"bytes"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestValidateInstallConfigConstrainsPaths(t *testing.T) {
	root := t.TempDir()
	data := filepath.Join(root, "data")
	install := filepath.Join(root, "install")
	configPath := filepath.Join(data, "update-install.json")
	helperPath := filepath.Join(data, "update-helper.exe")
	target := filepath.Join(install, "GeneralStore.exe")
	cfg := installConfig{
		Target: target,
		Staged: filepath.Join(data, "updates", "artifact.exe"),
		SHA256: strings.Repeat("a", 64),
		Parent: 1,
		Ready:  filepath.Join(data, "update-helper-ready-test.marker"),
		Health: filepath.Join(data, "update-started-test.marker"),
	}
	if err := validateInstallConfig(cfg, configPath, helperPath); err != nil {
		t.Fatalf("valid helper configuration rejected: %v", err)
	}

	tests := []struct {
		name string
		edit func(*installConfig, *string)
	}{
		{name: "staged file outside update cache", edit: func(c *installConfig, _ *string) { c.Staged = filepath.Join(root, "other.exe") }},
		{name: "target has unexpected name", edit: func(c *installConfig, _ *string) { c.Target = filepath.Join(install, "victim.exe") }},
		{name: "health path escapes data directory", edit: func(c *installConfig, _ *string) { c.Health = filepath.Join(root, "update-started-test.marker") }},
		{name: "helper is outside data directory", edit: func(_ *installConfig, helper *string) { *helper = filepath.Join(root, "update-helper.exe") }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			candidate := cfg
			helper := helperPath
			tc.edit(&candidate, &helper)
			if err := validateInstallConfig(candidate, configPath, helper); err == nil {
				t.Fatal("unsafe helper configuration accepted")
			}
		})
	}
}

func TestValidateInstallConfigRejectsInvalidDigestAndParent(t *testing.T) {
	root := t.TempDir()
	data := filepath.Join(root, "data")
	install := filepath.Join(root, "install")
	cfg := installConfig{
		Target: filepath.Join(install, "GeneralStore.exe"),
		Staged: filepath.Join(data, "updates", "artifact.exe"),
		SHA256: "not-a-digest",
		Parent: 1,
		Ready:  filepath.Join(data, "update-helper-ready-test.marker"),
		Health: filepath.Join(data, "update-started-test.marker"),
	}
	if err := validateInstallConfig(cfg, filepath.Join(data, "update-install.json"), filepath.Join(data, "update-helper.exe")); err == nil {
		t.Fatal("invalid digest accepted")
	}
	cfg.SHA256 = strings.Repeat("a", 64)
	cfg.Parent = 0
	if err := validateInstallConfig(cfg, filepath.Join(data, "update-install.json"), filepath.Join(data, "update-helper.exe")); err == nil {
		t.Fatal("empty parent process id accepted")
	}
}

func TestRetryFileOperationRetriesTransientFailure(t *testing.T) {
	attempts := 0
	err := retryFileOperation(func() error {
		attempts++
		if attempts < 3 {
			return errors.New("sharing violation")
		}
		return nil
	})
	if err != nil || attempts != 3 {
		t.Fatalf("retry result=%v attempts=%d", err, attempts)
	}
}

func TestBackupAndRestoreManagedInstallIncludesTermHostAndKeepsDataTermHost(t *testing.T) {
	root := t.TempDir()
	mustWrite := func(rel, content string) {
		t.Helper()
		full := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}

	mustWrite("GeneralStore.exe", "old-main-exe")
	mustWrite("GeneralStore-TermHost.exe", "old-termhost-exe")
	mustWrite(filepath.Join("frontend", "dist", "index.html"), "<html>old</html>")
	mustWrite(filepath.Join("data", "termhost", "abc123456789", "GeneralStore-TermHost.exe"), "running-staged-copy")

	backup := filepath.Join(root, "data", "update-rollback-test")
	if err := backupManagedInstall(root, backup); err != nil {
		t.Fatalf("backupManagedInstall failed: %v", err)
	}

	mustWrite("GeneralStore.exe", "broken-new-exe")
	mustWrite("GeneralStore-TermHost.exe", "broken-new-termhost")
	mustWrite(filepath.Join("frontend", "dist", "index.html"), "<html>broken</html>")

	if err := restoreManagedInstall(root, backup); err != nil {
		t.Fatalf("restoreManagedInstall failed: %v", err)
	}

	check := func(rel, want string) {
		t.Helper()
		got, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatalf("read %s failed: %v", rel, err)
		}
		if !bytes.Equal(got, []byte(want)) {
			t.Fatalf("%s = %q, want %q", rel, string(got), want)
		}
	}
	check("GeneralStore.exe", "old-main-exe")
	check("GeneralStore-TermHost.exe", "old-termhost-exe")
	check(filepath.Join("frontend", "dist", "index.html"), "<html>old</html>")
	check(filepath.Join("data", "termhost", "abc123456789", "GeneralStore-TermHost.exe"), "running-staged-copy")
}

func TestInstalledUpdateKeepsItsLANInstaller(t *testing.T) {
	root := t.TempDir()
	data := filepath.Join(root, "data")
	updates := filepath.Join(data, "updates")
	if err := os.MkdirAll(updates, 0700); err != nil {
		t.Fatal(err)
	}
	asset := filepath.Join(root, AssetName)
	if err := os.WriteFile(asset, []byte("sample installer for distribution"), 0600); err != nil {
		t.Fatal(err)
	}
	pub, private, encoded := testPublicPEM(t)
	now := time.Now()
	manifest, err := BuildManifest(asset, "1.2.3", 9, "", now.Add(-time.Hour), now.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	envelope, err := Sign(manifest, private)
	if err != nil {
		t.Fatal(err)
	}
	verified, err := VerifyInstalled(envelope, pub)
	if err != nil {
		t.Fatal(err)
	}
	staged := filepath.Join(updates, verified.Digest+"-"+AssetName)
	if err := os.Rename(asset, staged); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(updates, shareManifestName), envelope, 0600); err != nil {
		t.Fatal(err)
	}
	obsolete := filepath.Join(updates, strings.Repeat("a", 64)+"-"+AssetName)
	if err := os.WriteFile(obsolete, []byte("older installer"), 0600); err != nil {
		t.Fatal(err)
	}
	key := base64.StdEncoding.EncodeToString(encoded)
	before := NewManager(data, "1.2.3", "9", key, nil, nil)
	if _, ok := before.UpdateManifest(ProductID); !ok {
		t.Fatal("installed version with its cached installer could not share update before cleanup")
	}
	if err := finishInstall(filepath.Join(data, "update-install.json"), filepath.Join(data, "health"), filepath.Join(data, "backup"), staged); err != nil {
		t.Fatal(err)
	}
	after := NewManager(data, "1.2.3", "9", key, nil, nil)
	if _, ok := after.UpdateManifest(ProductID); !ok {
		t.Fatal("the restarted application cannot advertise its installed version")
	}
	chunk, err := after.ReadUpdateChunk(ProductID, verified.Digest, 0)
	if err != nil || string(chunk) != "sample installer for distribution" {
		t.Fatalf("served chunk = %q, %v", chunk, err)
	}
	if _, err := os.Stat(obsolete); !os.IsNotExist(err) {
		t.Fatalf("obsolete installer was not cleared: %v", err)
	}
}
