package engine

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestLoadConfigMigratesLegacyDefaultParallel(t *testing.T) {
	root := t.TempDir()
	raw, err := json.Marshal(Config{ID: "device", Name: "test", Code: "paired-integration-code", Parallel: 16})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(root, "settings.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfig(root, "")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Parallel != DefaultParallelFiles {
		t.Fatalf("legacy default parallel = %d, want %d", cfg.Parallel, DefaultParallelFiles)
	}
}

func TestLoadConfigPreservesCustomParallel(t *testing.T) {
	root := t.TempDir()
	raw, err := json.Marshal(Config{ID: "device", Name: "test", Code: "paired-integration-code", Parallel: 16, Custom: true})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(root, "settings.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfig(root, "")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Parallel != 16 {
		t.Fatalf("custom parallel = %d, want 16", cfg.Parallel)
	}
}

func TestLoadConfigClampsParallel(t *testing.T) {
	root := t.TempDir()
	raw, err := json.Marshal(Config{ID: "device", Name: "test", Code: "paired-integration-code", Parallel: 64, Custom: true})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(root, "settings.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfig(root, "")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Parallel != MaxParallelFiles {
		t.Fatalf("clamped parallel = %d, want %d", cfg.Parallel, MaxParallelFiles)
	}
}
