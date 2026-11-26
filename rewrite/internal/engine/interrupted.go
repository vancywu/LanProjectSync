package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const interruptedStoreSchema = 2

type interruptedJob struct {
	SchemaVersion int               `json:"schema_version,omitempty"`
	ID            string            `json:"id"`
	Req           Request           `json:"request"`
	Message       string            `json:"message"`
	Grant         string            `json:"grant"`
	ResumeGrant   string            `json:"resume_grant,omitempty"`
	Root          string            `json:"root"`
	BackupEnabled bool              `json:"backup_enabled,omitempty"`
	Created       float64           `json:"created"`
	Touched       time.Time         `json:"touched"`
	Summary       Metrics           `json:"summary"`
	Skip          []string          `json:"skip,omitempty"`
	Verified      map[string]string `json:"verified,omitempty"`
}

// interruptedPath is the legacy single-file store. New builds write one file
// per job under interruptedDir, which keeps a state change from rewriting every
// resumable plan and lets a save failure be attributed to the job it concerns.
// The legacy file is read and migrated by loadInterrupted.
func (s *Service) interruptedPath() string {
	return filepath.Join(s.Data, "interrupted-jobs.json")
}

func (s *Service) interruptedDir() string {
	return filepath.Join(s.Data, "interrupted")
}

func (s *Service) interruptedFile(id string) string {
	return filepath.Join(s.interruptedDir(), Digest([]byte(id))+".json")
}

func resumableStoreState(state string) bool {
	switch state {
	case "interrupted", "resume-waiting", "approved", "paused", "transferring":
		return true
	default:
		return false
	}
}

func interruptedRecord(j *Job) interruptedJob {
	return interruptedJob{
		SchemaVersion: interruptedStoreSchema,
		ID:            j.ID, Req: j.Req, Message: j.Message, Grant: j.Grant, ResumeGrant: j.ResumeGrant, Root: j.Root,
		BackupEnabled: j.BackupEnabled,
		Created:       j.Created, Touched: j.Touched, Summary: j.Summary, Skip: j.Skip,
		Verified: j.Verified,
	}
}

// writeInterruptedRecordBytesLocked writes one pre-marshaled job record. Callers
// hold ResumeStoreMu to preserve ordering while keeping s.Mu unlocked during disk sync.
func (s *Service) writeInterruptedRecordBytesLocked(id string, data []byte) error {
	if id == "" {
		return fmt.Errorf("续传记录缺少任务编号")
	}
	return AtomicBytes(s.interruptedFile(id), data)
}

// writeInterruptedRecordLocked writes exactly one job. Callers hold
// ResumeStoreMu; keeping that lock around the write preserves ordering between
// a state transition and a slower retry that could otherwise overwrite it.
func (s *Service) writeInterruptedRecordLocked(record interruptedJob) error {
	if record.ID == "" {
		return fmt.Errorf("续传记录缺少任务编号")
	}
	if record.SchemaVersion == 0 {
		record.SchemaVersion = interruptedStoreSchema
	}
	return AtomicJSON(s.interruptedFile(record.ID), record)
}

// persistInterrupted saves one resumable job instead of the whole Job map.
// A missing or terminal job is not an error: Finish owns removing its file.
func (s *Service) persistInterrupted(id string) error {
	s.ResumeStoreMu.Lock()
	defer s.ResumeStoreMu.Unlock()
	s.Mu.Lock()
	j := s.Jobs[id]
	if j == nil || !j.Resumable || !resumableStoreState(j.State) {
		s.Mu.Unlock()
		return nil
	}
	// Marshal while s.Mu protects shared Job maps/entries, then unlock before fsync.
	record := interruptedRecord(j)
	data, err := json.Marshal(record)
	s.Mu.Unlock()
	if err != nil {
		return err
	}
	return s.writeInterruptedRecordBytesLocked(record.ID, data)
}

func (s *Service) removeInterrupted(id string) error {
	s.ResumeStoreMu.Lock()
	defer s.ResumeStoreMu.Unlock()
	return s.removeInterruptedLocked(id)
}

func (s *Service) removeInterruptedLocked(id string) error {
	if id == "" {
		return nil
	}
	if err := os.Remove(s.interruptedFile(id)); err != nil && !os.IsNotExist(err) {
		return err
	}
	return s.removeLegacyInterruptedLocked(id)
}

// removeLegacyInterruptedLocked keeps a downgrade safe when an old
// interrupted-jobs.json still exists. The new store is authoritative, but a
// record left in the legacy array must not reappear after the per-job file was
// deleted.
func (s *Service) removeLegacyInterruptedLocked(id string) error {
	raw, err := os.ReadFile(s.interruptedPath())
	if err != nil {
		return nil
	}
	var records []interruptedJob
	if json.Unmarshal(raw, &records) != nil {
		return nil
	}
	kept := make([]interruptedJob, 0, len(records))
	changed := false
	for _, record := range records {
		if record.ID == id {
			changed = true
			continue
		}
		kept = append(kept, record)
	}
	if !changed {
		return nil
	}
	if len(kept) == 0 {
		if err := os.Remove(s.interruptedPath()); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	return AtomicJSON(s.interruptedPath(), kept)
}

func (s *Service) loadInterrupted() {
	perJob := s.readInterruptedFiles()
	legacy := s.readLegacyInterrupted()
	if !s.Config.ResumeEnabled {
		// 断点续传默认关闭：旧版本留下的续传记录不再恢复，连同暂存一起清理。
		for id, record := range perJob {
			_ = s.removeInterrupted(id)
			cleanupStage(s.Data, record.Root, id)
		}
		for _, record := range legacy {
			if record.ID != "" {
				cleanupStage(s.Data, record.Root, record.ID)
			}
		}
		if len(legacy) > 0 {
			_ = os.Remove(s.interruptedPath())
		}
		return
	}
	records := make(map[string]interruptedJob, len(perJob)+len(legacy))
	for id, record := range perJob {
		records[id] = record
	}
	for _, record := range legacy {
		if record.ID == "" {
			continue
		}
		if _, exists := records[record.ID]; !exists {
			records[record.ID] = record
		}
	}

	s.Mu.Lock()
	for _, record := range records {
		s.restoreInterruptedLocked(record)
	}
	s.Mu.Unlock()

	s.migrateLegacyInterrupted(legacy, perJob)
}

func (s *Service) restoreInterruptedLocked(record interruptedJob) {
	if record.ID == "" || record.Req.Plan.Actions == nil {
		return
	}
	if _, exists := s.Jobs[record.ID]; exists {
		return
	}
	if record.Touched.IsZero() {
		// Old files could omit touched. Do not make every such job look like it
		// expired years ago on the first maintenance pass.
		record.Touched = time.Now()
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
		Grant: record.Grant, ResumeGrant: record.ResumeGrant, Root: record.Root, BackupEnabled: record.BackupEnabled, Created: record.Created, Touched: record.Touched,
		Ctx: ctx, Cancel: cancel, Active: map[string]bool{}, Verified: record.Verified,
		Copy: copyMap, RangeStates: map[string]*parallelChunkState{},
		RangeActive: map[string]map[int64]bool{}, Cancels: map[string]context.CancelFunc{},
		Summary: record.Summary, Skip: record.Skip, Resumable: true,
	}
}

func (s *Service) readInterruptedFiles() map[string]interruptedJob {
	out := map[string]interruptedJob{}
	entries, err := os.ReadDir(s.interruptedDir())
	if err != nil {
		return out
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		path := filepath.Join(s.interruptedDir(), entry.Name())
		raw, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var record interruptedJob
		if json.Unmarshal(raw, &record) != nil || record.ID == "" {
			quarantineStore(path)
			continue
		}
		if record.SchemaVersion == 0 {
			record.SchemaVersion = interruptedStoreSchema
		}
		out[record.ID] = record
	}
	return out
}

func (s *Service) readLegacyInterrupted() []interruptedJob {
	raw, err := os.ReadFile(s.interruptedPath())
	if err != nil {
		return nil
	}
	var records []interruptedJob
	if json.Unmarshal(raw, &records) != nil {
		quarantineStore(s.interruptedPath())
		return nil
	}
	if len(records) == 0 {
		_ = os.Remove(s.interruptedPath())
		return nil
	}
	for i := range records {
		if records[i].SchemaVersion == 0 {
			records[i].SchemaVersion = interruptedStoreSchema
		}
	}
	return records
}

func (s *Service) migrateLegacyInterrupted(legacy []interruptedJob, perJob map[string]interruptedJob) {
	if len(legacy) == 0 {
		return
	}
	s.ResumeStoreMu.Lock()
	defer s.ResumeStoreMu.Unlock()
	allWritten := true
	for _, record := range legacy {
		if record.ID == "" {
			continue
		}
		if _, exists := perJob[record.ID]; exists {
			continue
		}
		if err := s.writeInterruptedRecordLocked(record); err != nil {
			allWritten = false
			continue
		}
		perJob[record.ID] = record
	}
	if allWritten {
		// Keep the legacy file on any write failure so a retry on the next start
		// can still migrate it.
		_ = os.Remove(s.interruptedPath())
	}
}
