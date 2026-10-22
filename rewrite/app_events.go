package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

// ActivityEvent is the machine-readable counterpart of activity.log. The
// human-readable log stays stable for the UI; JSONL is for diagnostics and
// future local metrics.
type ActivityEvent struct {
	SchemaVersion int            `json:"schema_version"`
	Time          string         `json:"time"`
	Level         string         `json:"level"`
	Event         string         `json:"event"`
	Message       string         `json:"message,omitempty"`
	JobID         string         `json:"job_id,omitempty"`
	Project       string         `json:"project,omitempty"`
	Direction     string         `json:"direction,omitempty"`
	Phase         string         `json:"phase,omitempty"`
	DurationMS    int64          `json:"duration_ms,omitempty"`
	ErrorCode     string         `json:"error_code,omitempty"`
	Fields        map[string]any `json:"fields,omitempty"`
}

const activityEventLog = "activity.jsonl"

// LogEvent writes one JSON line and rotates at 4 MiB. It intentionally does not
// call Log: callers choose whether the event also deserves a user-visible line.
func (a *App) LogEvent(level, event, message string, fields map[string]any) {
	a.writeActivityEvent(ActivityEvent{
		SchemaVersion: 1,
		Time:          time.Now().Format(time.RFC3339Nano),
		Level:         level,
		Event:         event,
		Message:       message,
		Fields:        fields,
	})
}

func (a *App) logJobEvent(level, event, message, jobID, project, direction, phase string, started time.Time, fields map[string]any) {
	if fields == nil {
		fields = map[string]any{}
	}
	record := ActivityEvent{
		SchemaVersion: 1,
		Time:          time.Now().Format(time.RFC3339Nano),
		Level:         level,
		Event:         event,
		Message:       message,
		JobID:         jobID,
		Project:       project,
		Direction:     direction,
		Phase:         phase,
		Fields:        fields,
	}
	if !started.IsZero() {
		record.DurationMS = time.Since(started).Milliseconds()
	}
	a.writeActivityEvent(record)
}

func (a *App) writeActivityEvent(record ActivityEvent) {
	raw, err := json.Marshal(record)
	if err != nil {
		return
	}
	a.diskMu.Lock()
	defer a.diskMu.Unlock()
	path := filepath.Join(a.data, activityEventLog)
	if fi, err := os.Stat(path); err == nil && fi.Size() > 4<<20 {
		_ = os.Remove(path + ".1")
		_ = os.Rename(path, path+".1")
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return
	}
	_, _ = f.Write(append(raw, '\n'))
	_ = f.Close()
}
