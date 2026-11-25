package engine

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestCompletedStagedFindsOnlyCompleteFiles(t *testing.T) {
	root := t.TempDir()
	id := ID()
	stage := filepath.Join(root, ".lps-transfer-"+id)
	if err := os.MkdirAll(stage, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stage, "done.txt"), []byte("hello"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stage, "partial.txt"), []byte("hel"), 0600); err != nil {
		t.Fatal(err)
	}
	plan := &Plan{Actions: []Action{
		{Path: "done.txt", Op: "copy", After: &Entry{Kind: "file", Size: 5}},
		{Path: "partial.txt", Op: "copy", After: &Entry{Kind: "file", Size: 5}},
	}}
	completed, err := CompletedStaged(context.Background(), root, id, plan)
	if err != nil {
		t.Fatal(err)
	}
	if !completed["done.txt"] || completed["partial.txt"] {
		t.Fatalf("wrong completed set: %+v", completed)
	}
	if plan.Actions[0].After.SHA == nil {
		t.Fatal("quick-resume plan did not receive a verified hash")
	}
}

func TestCompletedStagedQuickPlanPassesValidatePlan(t *testing.T) {
	root := t.TempDir()
	id := ID()
	stage := filepath.Join(root, ".lps-transfer-"+id)
	if err := os.MkdirAll(stage, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stage, "done.txt"), []byte("hello"), 0600); err != nil {
		t.Fatal(err)
	}
	plan := &Plan{
		Quick:      true,
		Selections: []string{""},
		Source:     Manifest{"done.txt": {Kind: "file", Size: 5}},
		Target:     Manifest{},
		Actions:    []Action{{Path: "done.txt", Op: "copy", After: &Entry{Kind: "file", Size: 5}}},
	}
	completed, err := CompletedStaged(context.Background(), root, id, plan)
	if err != nil {
		t.Fatal(err)
	}
	if !completed["done.txt"] {
		t.Fatal("done.txt was not marked completed")
	}
	if err := ValidatePlan(*plan, false); err != nil {
		t.Fatalf("quick plan failed ValidatePlan after CompletedStaged: %v", err)
	}
}
