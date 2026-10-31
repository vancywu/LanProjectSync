//go:build windows

package updater

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
		Staged: filepath.Join(data, "updates", ".generalstore-installer.tmp.exe"),
		SHA256: strings.Repeat("a", 64),
		Parent: 1,
		Health: filepath.Join(data, "update-started-test.marker"),
	}
	if err := validateInstallConfig(cfg, configPath, helperPath); err != nil {
		t.Fatalf("valid helper configuration rejected: %v", err)
	}

	tests := []struct {
		name string
		edit func(*installConfig, *string)
	}{
		{name: "staged file outside install directory", edit: func(c *installConfig, _ *string) { c.Staged = filepath.Join(root, "other.exe") }},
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
		Staged: filepath.Join(data, "updates", ".generalstore-installer.tmp.exe"),
		SHA256: "not-a-digest",
		Parent: 1,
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

func TestMoveOrCopyRetryUsesFastMove(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "source.exe")
	target := filepath.Join(root, "target.exe")
	if err := os.WriteFile(source, []byte("update payload"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := moveOrCopyRetry(source, target); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(source); !os.IsNotExist(err) {
		t.Fatalf("same-volume source was not moved: %v", err)
	}
	body, err := os.ReadFile(target)
	if err != nil || string(body) != "update payload" {
		t.Fatalf("moved payload=%q err=%v", body, err)
	}
}
