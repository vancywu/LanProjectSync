package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestActivityEventsAreStructuredJSONL(t *testing.T) {
	app := newTestApp(t)
	app.LogEvent("info", "test.event", "hello", map[string]any{"k": "v"})
	app.logJobEvent("error", "transfer.failed", "boom", "job-1", "project-1", "push", "failed", time.Now().Add(-time.Second), map[string]any{"phase": "transfer"})
	raw, err := os.ReadFile(filepath.Join(app.data, activityEventLog))
	if err != nil {
		t.Fatal(err)
	}
	lines := splitNonEmptyLines(raw)
	if len(lines) != 2 {
		t.Fatalf("expected 2 event lines, got %d", len(lines))
	}
	var first, second ActivityEvent
	if json.Unmarshal([]byte(lines[0]), &first) != nil || json.Unmarshal([]byte(lines[1]), &second) != nil {
		t.Fatalf("invalid JSONL: %q", raw)
	}
	if first.Event != "test.event" || first.Fields["k"] != "v" {
		t.Fatalf("unexpected first event: %+v", first)
	}
	if second.JobID != "job-1" || second.DurationMS <= 0 || second.Level != "error" {
		t.Fatalf("unexpected job event: %+v", second)
	}
}

func splitNonEmptyLines(raw []byte) []string {
	var lines []string
	start := 0
	for i, b := range raw {
		if b == '\n' {
			if i > start {
				lines = append(lines, string(raw[start:i]))
			}
			start = i + 1
		}
	}
	if start < len(raw) {
		lines = append(lines, string(raw[start:]))
	}
	return lines
}
