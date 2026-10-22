package engine

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

type interruptedJob struct {
	SchemaVersion int               `json:"schema_version,omitempty"`
	ID            string            `json:"id"`
	Req           Request           `json:"request"`
	Message       string            `json:"message"`
	Grant         string            `json:"grant"`
	Root          string            `json:"root"`
	SnapshotID    string            `json:"snapshot_id,omitempty"`
	Created       float64           `json:"created"`
	Touched       time.Time         `json:"touched"`
	Summary       Metrics           `json:"summary"`
	Skip          []string          `json:"skip,omitempty"`
	Verified      map[string]string `json:"verified,omitempty"`
}

func (s *Service) interruptedPath() string {
	return filepath.Join(s.Data, "interrupted-jobs.json")
}

func (s *Service) persistInterrupted() {
	s.Mu.Lock()
	records := make([]interruptedJob, 0)
	for _, j := range s.Jobs {
		if j.State != "interrupted" || !j.Resumable {
			continue
		}
		records = append(records, interruptedJob{
			SchemaVersion: 1,
			ID:            j.ID, Req: j.Req, Message: j.Message, Grant: j.Grant, Root: j.Root,
			SnapshotID: j.SnapshotID,
			Created:    j.Created, Touched: j.Touched, Summary: j.Summary, Skip: j.Skip,
			Verified: j.Verified,
		})
	}
	s.Mu.Unlock()
	_ = AtomicJSON(s.interruptedPath(), records)
}

func (s *Service) removeInterrupted(id string) {
	s.Mu.Lock()
	records := make([]interruptedJob, 0)
	var existing []interruptedJob
	if raw, err := os.ReadFile(s.interruptedPath()); err == nil {
		_ = json.Unmarshal(raw, &existing)
	}
	for _, record := range existing {
		if record.ID != id {
			records = append(records, record)
		}
	}
	s.Mu.Unlock()
	_ = AtomicJSON(s.interruptedPath(), records)
}

func (s *Service) loadInterrupted() {
	raw, err := os.ReadFile(s.interruptedPath())
	if err != nil {
		return
	}
	var records []interruptedJob
	if err := json.Unmarshal(raw, &records); err != nil {
		quarantineStore(s.interruptedPath())
		return
	}
	s.Mu.Lock()
	defer s.Mu.Unlock()
	for _, record := range records {
		if record.ID == "" || record.Req.Plan.Actions == nil {
			continue
		}
		ctx, cancel := context.WithCancel(s.ctx)
		copyMap := map[string]*Entry{}
		for i := range record.Req.Plan.Actions {
			a := &record.Req.Plan.Actions[i]
			if a.Op == "copy" {
				copyMap[a.Path] = a.After
			}
		}
		s.Jobs[record.ID] = &Job{
			ID: record.ID, Req: record.Req, State: "interrupted", Message: record.Message,
			Grant: record.Grant, Root: record.Root, SnapshotID: record.SnapshotID, Created: record.Created, Touched: record.Touched,
			Ctx: ctx, Cancel: cancel, Active: map[string]bool{}, Verified: record.Verified,
			Copy: copyMap, RangeStates: map[string]*parallelChunkState{},
			RangeActive: map[string]map[int64]bool{}, Cancels: map[string]context.CancelFunc{},
			Summary: record.Summary, Skip: record.Skip, Resumable: true,
		}
	}
}
