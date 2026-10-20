package engine

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestRetryPlanNarrowsFailedCopy(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "src")
	dst := filepath.Join(root, "dst")
	if err := os.MkdirAll(src, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dst, 0700); err != nil {
		t.Fatal(err)
	}
	put(t, src, "locked.txt", "new")
	put(t, dst, "locked.txt", "old")
	p := plan(t, src, dst, []string{""}, false)
	failures := []ApplyFailure{{Path: "locked.txt", Op: "copy", Error: "sharing violation", Attempts: 4, Retryable: true}}
	retry, ok := retryPlan(p, failures)
	if !ok {
		t.Fatal("retry plan was rejected")
	}
	if len(retry.Actions) != 1 || retry.Actions[0].Path != "locked.txt" || !retry.NoBulk {
		t.Fatalf("unexpected retry plan: %+v", retry)
	}
	if err := ValidatePlan(retry, false); err != nil {
		t.Fatalf("retry plan does not validate: %v", err)
	}
}

func TestRetryPlanNarrowsFailedDelete(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "src")
	dst := filepath.Join(root, "dst")
	if err := os.MkdirAll(src, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dst, 0700); err != nil {
		t.Fatal(err)
	}
	put(t, dst, "delete-me.txt", "old")
	p := plan(t, src, dst, []string{""}, true)
	failures := []ApplyFailure{{Path: "delete-me.txt", Op: "delete", Error: "sharing violation", Attempts: 4, Retryable: true}}
	retry, ok := retryPlan(p, failures)
	if !ok || len(retry.Actions) != 1 || retry.Actions[0].Op != "delete" || !retry.NoBulk {
		t.Fatalf("unexpected delete retry plan: ok=%v plan=%+v", ok, retry)
	}
	if err := ValidatePlan(retry, false); err != nil {
		t.Fatalf("delete retry plan does not validate: %v", err)
	}
}

func TestRetryPlanNotCreatedForNonRetryableFailure(t *testing.T) {
	p := Plan{
		Source:     Manifest{"a.txt": {Kind: "file", Size: 1, SHA: HashPtr(Digest([]byte("a")))}},
		Target:     Manifest{},
		Selections: []string{""},
		Actions: []Action{{
			Path: "a.txt", Op: "copy",
			After: &Entry{Kind: "file", Size: 1, SHA: HashPtr(Digest([]byte("a")))},
		}},
	}
	if _, ok := retryPlan(p, []ApplyFailure{{Path: "a.txt", Op: "copy", Retryable: false}}); ok {
		t.Fatal("non-retryable failure produced a retry plan")
	}
}

func TestRetryViewsAndDiscard(t *testing.T) {
	root := t.TempDir()
	data := filepath.Join(root, "data")
	project := filepath.Join(root, "project")
	stage := filepath.Join(project, ".lps-transfer-"+ID())
	if err := os.MkdirAll(stage, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(project, 0700); err != nil {
		t.Fatal(err)
	}
	id := filepath.Base(stage)[len(".lps-transfer-"):]
	record := RetryRecord{
		ID: id, Root: project,
		Plan: Plan{
			Source:     Manifest{"a.txt": {Kind: "file", Size: 1, SHA: HashPtr(Digest([]byte("a")))}},
			Target:     Manifest{},
			Selections: []string{""},
			NoBulk:     true,
			Actions: []Action{{
				Path: "a.txt", Op: "copy",
				After: &Entry{Kind: "file", Size: 1, SHA: HashPtr(Digest([]byte("a")))},
			}},
		},
		Failures: []ApplyFailure{{Path: "a.txt", Op: "copy", Error: "locked", Retryable: true}},
	}
	if err := saveRetryRecord(data, record); err != nil {
		t.Fatal(err)
	}
	views := ListRetryViews(data)
	if len(views) != 1 || views[0].Count != 1 || views[0].Root != project {
		t.Fatalf("unexpected retry views: %+v", views)
	}
	if !RetryExists(data, id) {
		t.Fatal("retry record missing")
	}
	if err := DiscardRetry(data, id); err != nil {
		t.Fatal(err)
	}
	if RetryExists(data, id) {
		t.Fatal("retry record survived discard")
	}
	if _, err := os.Stat(stage); !os.IsNotExist(err) {
		t.Fatalf("stage survived discard: %v", err)
	}
}

func TestCleanupStaleStagesKeepsRetryStage(t *testing.T) {
	root := t.TempDir()
	data := filepath.Join(root, "data")
	project := filepath.Join(root, "project")
	if err := os.MkdirAll(project, 0700); err != nil {
		t.Fatal(err)
	}
	id := ID()
	if err := createStage(data, project, id, Plan{Actions: []Action{}, Source: Manifest{}, Target: Manifest{}, Selections: []string{""}}); err != nil {
		t.Fatal(err)
	}
	record := RetryRecord{
		ID: id, Root: project,
		Plan: Plan{
			Source:     Manifest{"a.txt": {Kind: "file", Size: 1, SHA: HashPtr(Digest([]byte("a")))}},
			Selections: []string{""},
			NoBulk:     true,
			Actions: []Action{{
				Path: "a.txt", Op: "copy",
				After: &Entry{Kind: "file", Size: 1, SHA: HashPtr(Digest([]byte("a")))},
			}},
		},
		Failures: []ApplyFailure{{Path: "a.txt", Op: "copy", Error: "locked", Retryable: true}},
	}
	if err := saveRetryRecord(data, record); err != nil {
		t.Fatal(err)
	}
	CleanupStaleStages(data)
	stage, _ := StageDir(project, id)
	if _, err := os.Stat(stage); err != nil {
		t.Fatalf("retry stage was swept: %v", err)
	}
}

func TestRetryApplyRejectsMissingStage(t *testing.T) {
	root := t.TempDir()
	data := filepath.Join(root, "data")
	id := ID()
	record := RetryRecord{
		ID: id, Root: filepath.Join(root, "project"),
		Plan: Plan{
			Source:     Manifest{"a.txt": {Kind: "file", Size: 1, SHA: HashPtr(Digest([]byte("a")))}},
			Selections: []string{""},
			Actions: []Action{{
				Path: "a.txt", Op: "copy",
				After: &Entry{Kind: "file", Size: 1, SHA: HashPtr(Digest([]byte("a")))},
			}},
		},
		Failures: []ApplyFailure{{Path: "a.txt", Op: "copy", Error: "locked", Retryable: true}},
	}
	if err := saveRetryRecord(data, record); err != nil {
		t.Fatal(err)
	}
	if _, _, err := RetryApply(context.Background(), data, id, nil, nil); err == nil {
		t.Fatal("retry with a missing stage was accepted")
	}
}
