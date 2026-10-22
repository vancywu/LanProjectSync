package engine

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCorruptEngineStoresAreQuarantined(t *testing.T) {
	data := t.TempDir()
	for _, name := range []string{"incoming.json", "interrupted-jobs.json", "source-snapshots.json"} {
		if err := os.WriteFile(filepath.Join(data, name), []byte("{broken"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	service, err := NewService(data, &Config{ID: ID(), Name: "test", Code: "corrupt-store-test-code", Parallel: 4, Projects: map[string]Project{}}, nil, 0, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	service.Close()
	for _, name := range []string{"incoming.json", "interrupted-jobs.json", "source-snapshots.json"} {
		matches, err := filepath.Glob(filepath.Join(data, name+".corrupt-*"))
		if err != nil || len(matches) != 1 {
			t.Fatalf("%s was not quarantined: %v %v", name, matches, err)
		}
	}
}
