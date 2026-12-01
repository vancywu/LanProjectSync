package app

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"

	"lanprojectsync/internal/engine"
)

type autoBaselineEntry struct {
	Size  int64  `json:"size"`
	MTime int64  `json:"mtime"`
	SHA   string `json:"sha,omitempty"`
}

type autoBaseline struct {
	PeerID   string                       `json:"peer_id"`
	RemoteID string                       `json:"remote_id"`
	Files    map[string]autoBaselineEntry `json:"files"`
}

func (a *App) autoBaselinePath(projectID string) string {
	return filepath.Join(a.data, "auto-baselines", projectID+".json")
}

func (a *App) loadAutoBaseline(projectID string, profile engine.AutoSync) map[string]autoBaselineEntry {
	raw, err := os.ReadFile(a.autoBaselinePath(projectID))
	if err != nil {
		return nil
	}
	var baseline autoBaseline
	if json.Unmarshal(raw, &baseline) != nil || baseline.PeerID != profile.PeerID || baseline.RemoteID != profile.RemoteID {
		return nil
	}
	return baseline.Files
}

func (a *App) saveAutoBaseline(projectID string, profile engine.AutoSync, plan engine.Plan, direction string, previous map[string]autoBaselineEntry) error {
	local := plan.Source
	if direction == "pull" {
		local = plan.Target
	}
	files := make(map[string]autoBaselineEntry, len(local))
	for rel, entry := range local {
		if entry.Kind == "file" {
			files[rel] = baselineEntry(entry)
		}
	}
	if direction == "pull" {
		for _, action := range plan.Actions {
			switch action.Op {
			case "copy":
				files[action.Path] = baselineEntry(*action.After)
			case "delete":
				delete(files, action.Path)
			}
		}
	}
	if previous != nil && maps.Equal(previous, files) {
		return nil
	}
	filename := a.autoBaselinePath(projectID)
	a.diskMu.Lock()
	defer a.diskMu.Unlock()
	if err := os.MkdirAll(filepath.Dir(filename), 0700); err != nil {
		return fmt.Errorf("创建自动同步基线目录：%w", err)
	}
	if err := engine.AtomicJSON(filename, autoBaseline{PeerID: profile.PeerID, RemoteID: profile.RemoteID, Files: files}); err != nil {
		return fmt.Errorf("保存自动同步基线：%w", err)
	}
	return nil
}

func baselineEntry(entry engine.Entry) autoBaselineEntry {
	return autoBaselineEntry{Size: entry.Size, MTime: entry.MTime, SHA: entry.Hash()}
}

func (a *App) removeAutoBaseline(projectID string) {
	if projectID == "" {
		return
	}
	a.diskMu.Lock()
	_ = os.Remove(a.autoBaselinePath(projectID))
	a.diskMu.Unlock()
}

func matchesBaseline(entry engine.Entry, base autoBaselineEntry) bool {
	if entry.Size != base.Size {
		return false
	}
	if sha := entry.Hash(); sha != "" && base.SHA != "" {
		return sha == base.SHA
	}
	return entry.MTime == base.MTime
}
