package engine

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCleanupStaleStagesKeepsResumeAndInterruptedStages(t *testing.T) {
	root := t.TempDir()
	data := filepath.Join(root, "data")
	project := filepath.Join(root, "project")
	if err := os.MkdirAll(project, 0700); err != nil {
		t.Fatal(err)
	}
	newStage := func(id string) string {
		t.Helper()
		if err := createStage(data, project, id, Plan{Actions: []Action{}, Source: Manifest{}, Target: Manifest{}, Selections: []string{""}}); err != nil {
			t.Fatal(err)
		}
		stage, _ := StageDir(project, id)
		return stage
	}

	resumeID := ID()
	resumeStage := newStage(resumeID)
	if err := AtomicJSON(filepath.Join(data, "transfer-resumes.json"), []map[string]string{{"id": resumeID}}); err != nil {
		t.Fatal(err)
	}

	interruptedID := ID()
	interruptedStage := newStage(interruptedID)
	if err := os.MkdirAll(filepath.Join(data, "interrupted"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := AtomicJSON(filepath.Join(data, "interrupted", Digest([]byte(interruptedID))+".json"), map[string]string{"id": interruptedID}); err != nil {
		t.Fatal(err)
	}

	orphanID := ID()
	orphanStage := newStage(orphanID)

	CleanupStaleStages(data)
	for name, stage := range map[string]string{"resume": resumeStage, "interrupted": interruptedStage} {
		if _, err := os.Stat(stage); err != nil {
			t.Fatalf("%s stage was swept: %v", name, err)
		}
	}
	if _, err := os.Stat(orphanStage); !os.IsNotExist(err) {
		t.Fatalf("orphan stage survived: %v", err)
	}
}
