package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadConfigRecoversLastGoodBackup(t *testing.T) {
	data := t.TempDir()
	cfg := Config{ID: "device", Name: "first", Code: "0123456789abcdef", Port: Port, Parallel: DefaultParallelFiles, Projects: map[string]Project{}, AutoSync: map[string]AutoSync{}, Peers: []string{}, Favorites: []string{}, DeviceNames: map[string]string{}, DeviceIDs: map[string]string{}, Mappings: map[string]map[string]string{}}
	if err := AtomicJSON(filepath.Join(data, "settings.json"), cfg); err != nil {
		t.Fatal(err)
	}
	cfg.Name = "second"
	if err := AtomicJSON(filepath.Join(data, "settings.json"), cfg); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(data, "settings.json"), []byte("{broken"), 0600); err != nil {
		t.Fatal(err)
	}
	got, err := LoadConfig(data, "")
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "first" || got.ID != "device" {
		t.Fatalf("recovered %+v", got)
	}
	entries, _ := os.ReadDir(data)
	found := false
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "settings.json.corrupt-") {
			found = true
		}
	}
	if !found {
		t.Fatal("damaged settings file was not preserved")
	}
}
