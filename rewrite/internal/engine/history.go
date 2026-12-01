package engine

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type BackupRecord struct {
	ID      string  `json:"id"`
	Root    string  `json:"root"`
	State   string  `json:"state"`
	Time    float64 `json:"time"`
	Summary Metrics `json:"summary"`
	Record  string  `json:"-"`
	Legacy  bool    `json:"legacy"`
}

func Backups(data, legacy string) []BackupRecord {
	out := []BackupRecord{}
	for _, base := range []string{data, legacy} {
		if base == "" {
			continue
		}
		records, _ := filepath.Glob(filepath.Join(base, "backups", "*", "journal.json"))
		for _, record := range records {
			raw, e := os.ReadFile(record)
			if e != nil {
				continue
			}
			var j Journal
			if json.Unmarshal(raw, &j) != nil {
				continue
			}
			if j.StageID != "" && (j.State == "complete" || j.State == "restored" || j.State == "rolled_back") {
				continue
			}
			id := filepath.Base(filepath.Dir(record))
			if base == legacy {
				id = "legacy:" + id
			}
			// A backup-disabled partial apply keeps its journal for crash
			// recovery but has no old-version tree; it is a retry batch, not a
			// user-visible backup.
			if base != legacy && RetryExists(data, id) {
				if _, err := os.Stat(filepath.Join(filepath.Dir(record), "old")); os.IsNotExist(err) {
					continue
				}
			}
			out = append(out, BackupRecord{id, j.Root, j.State, j.Time, j.Summary, record, base == legacy})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Time > out[j].Time })
	return out
}

func CleanBackups(data, root string) error {
	records, _ := filepath.Glob(filepath.Join(data, "backups", "*"))
	for _, folder := range records {
		fi, e := os.Lstat(folder)
		if e != nil || linked(folder, fi) {
			continue
		}
		if RetryExists(data, filepath.Base(folder)) {
			// Keep the journal/stage of a pending retry, even if the user
			// clears ordinary backup history.
			continue
		}
		var value struct {
			Root  string `json:"root"`
			State string `json:"state"`
		}
		raw, e := os.ReadFile(filepath.Join(folder, "journal.json"))
		if os.IsNotExist(e) {
			raw, e = os.ReadFile(filepath.Join(folder, "backup.json"))
		}
		if e != nil || json.Unmarshal(raw, &value) != nil {
			continue
		}
		if value.State == "applying" || value.State == "restoring" || value.State == "recovery_required" {
			return fmt.Errorf("请先恢复中断任务")
		}
		if root == "" || strings.EqualFold(filepath.Clean(root), filepath.Clean(value.Root)) {
			if e = os.RemoveAll(folder); e != nil {
				return e
			}
		}
	}
	return nil
}

// retainedStageIDs lists jobs that still own a project staging tree. A pull
// resume and an interrupted job both keep verified files there; sweeping them
// before those records are loaded would silently turn a resume into a full
// restart (or lose the only copy of already-transferred data).
func retainedStageIDs(data string) map[string]bool {
	ids := map[string]bool{}
	readArrayIDs := func(path string) {
		f, err := os.Open(path)
		if err != nil {
			return
		}
		defer f.Close()
		dec := json.NewDecoder(f)
		tok, err := dec.Token()
		if err != nil || tok != json.Delim('[') {
			return
		}
		for dec.More() {
			var record struct {
				ID string `json:"id"`
			}
			if err := dec.Decode(&record); err != nil {
				return
			}
			if record.ID != "" {
				ids[record.ID] = true
			}
		}
	}
	readArrayIDs(filepath.Join(data, "transfer-resumes.json"))
	readArrayIDs(filepath.Join(data, "interrupted-jobs.json"))
	if entries, err := os.ReadDir(filepath.Join(data, "interrupted")); err == nil {
		for _, entry := range entries {
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
				continue
			}
			raw, err := os.ReadFile(filepath.Join(data, "interrupted", entry.Name()))
			if err != nil {
				continue
			}
			var record struct {
				ID string `json:"id"`
			}
			if json.Unmarshal(raw, &record) == nil && record.ID != "" {
				ids[record.ID] = true
			}
		}
	}
	return ids
}

// Registry ownership prevents startup cleanup from touching arbitrary project folders.
func CleanupStaleStages(data string) {
	retained := retainedStageIDs(data)
	entries, _ := os.ReadDir(filepath.Join(data, "staging"))
	for _, entry := range entries {
		if !entry.IsDir() || len(entry.Name()) != 32 || strings.Trim(entry.Name(), "0123456789abcdef") != "" {
			continue
		}
		var pointer struct {
			Root string `json:"root"`
			ID   string `json:"job_id"`
		}
		bytes, err := os.ReadFile(filepath.Join(data, "staging", entry.Name(), "external.json"))
		if err != nil || json.Unmarshal(bytes, &pointer) != nil || pointer.ID != entry.Name() || pointer.Root == "" {
			continue
		}
		root, err := filepath.Abs(pointer.Root)
		if err != nil || root != pointer.Root || rootValid(root) != nil {
			continue
		}
		// A partial apply owns its stage through retry.json; a resumable pull
		// owns it through transfer-resumes.json / interrupted records. Do not
		// sweep either even if the process exited before detaching the registry.
		if retained[pointer.ID] || RetryExists(data, pointer.ID) {
			continue
		}
		cleanupStage(data, root, pointer.ID)
	}
}
