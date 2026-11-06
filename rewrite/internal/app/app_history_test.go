package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"lanprojectsync/internal/engine"
)

func TestClearLogsActionRemovesPersistedAndVisibleLogs(t *testing.T) {
	a := newTestApp(t)
	for _, name := range []string{"activity.log", "activity.log.1"} {
		if err := os.WriteFile(filepath.Join(a.data, name), []byte("old log entry"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	a.mu.Lock()
	a.logs = []string{"old visible log"}
	a.mu.Unlock()

	if err := a.Action(Command{Action: "clear-logs"}); err != nil {
		t.Fatalf("clear-logs action: %v", err)
	}
	for _, name := range []string{"activity.log", "activity.log.1"} {
		if _, err := os.Stat(filepath.Join(a.data, name)); !os.IsNotExist(err) {
			t.Errorf("%s still exists (stat err: %v)", name, err)
		}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.logs) != 0 {
		t.Fatalf("visible logs were not cleared: %v", a.logs)
	}
}

func TestClearHistoryActionRemovesOnlyFinishedTransfers(t *testing.T) {
	a := newTestApp(t)
	a.service.Mu.Lock()
	a.service.Completed = []engine.JobView{{ID: "incoming", State: "complete"}}
	a.service.Jobs["incoming"] = &engine.Job{ID: "incoming", State: "complete", Cancel: func() {}}
	a.service.Jobs["active"] = &engine.Job{ID: "active", State: "transferring", Cancel: func() {}}
	a.service.Mu.Unlock()

	a.mu.Lock()
	a.outgoing["outgoing"] = engine.JobView{ID: "outgoing", State: "complete"}
	a.outgoing["active-out"] = engine.JobView{ID: "active-out", State: "transferring"}
	a.mu.Unlock()

	if err := a.Action(Command{Action: "clear-history"}); err != nil {
		t.Fatalf("clear-history action: %v", err)
	}

	a.service.Mu.Lock()
	if len(a.service.Completed) != 0 {
		t.Fatalf("incoming history was not cleared: %v", a.service.Completed)
	}
	if _, ok := a.service.Jobs["incoming"]; ok {
		t.Fatal("finished incoming job was not removed")
	}
	if _, ok := a.service.Jobs["active"]; !ok {
		t.Fatal("active incoming job was removed")
	}
	a.service.Mu.Unlock()

	a.mu.Lock()
	if _, ok := a.outgoing["outgoing"]; ok {
		t.Fatal("finished outgoing job was not removed")
	}
	if _, ok := a.outgoing["active-out"]; !ok {
		t.Fatal("active outgoing job was removed")
	}
	a.mu.Unlock()

	raw, err := os.ReadFile(filepath.Join(a.data, "incoming.json"))
	if err != nil {
		t.Fatal(err)
	}
	var incoming []engine.JobView
	if err := json.Unmarshal(raw, &incoming); err != nil || len(incoming) != 0 {
		t.Fatalf("incoming.json not cleared: %s (%v)", raw, err)
	}
	raw, err = os.ReadFile(filepath.Join(a.data, "outgoing.json"))
	if err != nil {
		t.Fatal(err)
	}
	var outgoing map[string]engine.JobView
	if err := json.Unmarshal(raw, &outgoing); err != nil || len(outgoing) != 1 {
		t.Fatalf("outgoing.json not persisted correctly: %s (%v)", raw, err)
	}
	// clear-history keeps in-flight transfers on disk so they survive a restart.
	if job, ok := outgoing["active-out"]; !ok || job.State != "transferring" {
		t.Fatalf("active transfer was not kept in outgoing.json: %s", raw)
	}
}
