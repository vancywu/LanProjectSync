package app

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"lanprojectsync/internal/engine"
)

func TestLoadResumesDropsUnavailablePullRoot(t *testing.T) {
	data := t.TempDir()
	resumeFile := filepath.Join(data, "transfer-resumes.json")
	missing := filepath.Join(data, "missing")
	good := filepath.Join(data, "good")
	if err := os.MkdirAll(good, 0700); err != nil {
		t.Fatal(err)
	}
	old := float64(time.Now().Add(-engine.ResumeRetention - time.Hour).Unix())
	resumes := []TransferResume{
		{SchemaVersion: 1, ID: "00000000000000000000000000000001", Project: "p", Direction: "pull", SourceRoot: missing},
		{SchemaVersion: 1, ID: "00000000000000000000000000000002", Project: "p", Direction: "pull", SourceRoot: good, Created: old, Touched: old},
		{SchemaVersion: 1, ID: "00000000000000000000000000000003", Project: "p", Direction: "pull", SourceRoot: good},
	}
	if err := engine.AtomicJSON(resumeFile, resumes); err != nil {
		t.Fatal(err)
	}
	app := &App{data: data, resumeFile: resumeFile, notify: make(chan struct{}, 1), cfg: engine.Config{ResumeEnabled: true, Projects: map[string]engine.Project{"p": {Path: good}}}}
	app.loadResumes()
	if len(app.resumes) != 1 || app.resumes[0].ID != "00000000000000000000000000000003" {
		t.Fatalf("resumes after startup reconciliation = %+v", app.resumes)
	}
}

func TestDropResumeRemovesLocalStage(t *testing.T) {
	data := t.TempDir()
	resumeFile := filepath.Join(data, "transfer-resumes.json")
	resume := TransferResume{SchemaVersion: 1, ID: "00000000000000000000000000000001", Project: "p", Direction: "pull", SourceRoot: data}
	if err := engine.AtomicJSON(resumeFile, []TransferResume{resume}); err != nil {
		t.Fatal(err)
	}
	stage := filepath.Join(data, "staging", resume.ID)
	if err := os.MkdirAll(stage, 0700); err != nil {
		t.Fatal(err)
	}
	app := &App{data: data, resumeFile: resumeFile, notify: make(chan struct{}, 1), resumes: []TransferResume{resume}, cfg: engine.Config{Projects: map[string]engine.Project{"p": {Path: data}}}}
	if err := app.dropResumeAndArtifacts(resume, nil, false); err != nil {
		t.Fatal(err)
	}
	if len(app.resumes) != 0 {
		t.Fatalf("resume record survived cleanup: %+v", app.resumes)
	}
	if _, err := os.Stat(stage); !os.IsNotExist(err) {
		t.Fatalf("local transfer stage survived cleanup: %v", err)
	}
}
