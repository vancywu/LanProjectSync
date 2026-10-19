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
			id := filepath.Base(filepath.Dir(record))
			if base == legacy {
				id = "legacy:" + id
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

// Registry ownership prevents startup cleanup from touching arbitrary project folders.
func CleanupStaleStages(data string) {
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
		cleanupStage(data, root, pointer.ID)
	}
}
