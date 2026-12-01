package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWritingUpgradeRequiresRetiringTheOldRuntime(t *testing.T) {
	data := t.TempDir()
	legacy := t.TempDir()
	legacyRuntime := filepath.Join(legacy, "integrations", "ayakaleaf-pro")
	if err := os.MkdirAll(legacyRuntime, 0700); err != nil {
		t.Fatal(err)
	}
	if err := checkAyakaleafRetired(data, []string{legacy}); err == nil || !strings.Contains(err.Error(), legacyRuntime) {
		t.Fatalf("expected retirement message for %s, got %v", legacyRuntime, err)
	}
	if err := os.Rename(legacyRuntime, filepath.Join(legacy, "Ayakaleaf-Projects-Preserved")); err != nil {
		t.Fatal(err)
	}
	if err := checkAyakaleafRetired(data, []string{legacy}); err != nil {
		t.Fatalf("a preserved archive should allow upgrade: %v", err)
	}
}
