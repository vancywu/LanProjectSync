package app

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"

	"lanprojectsync/internal/engine"
)

type autoBaselineEntry struct {
	Size  int64  `json:"size"`
	MTime int64  `json:"mtime"`
	SHA   string `json:"sha,omitempty"`
}

func (a *App) autoBaselinePath(projectID string) string {
	return filepath.Join(a.data, "auto-baselines", projectID+".json")
}

func (a *App) loadAutoBaseline(projectID string) map[string]autoBaselineEntry {
	if projectID == "" {
		return nil
	}
	raw, err := os.ReadFile(a.autoBaselinePath(projectID))
	if err != nil {
		return nil
	}
	var out map[string]autoBaselineEntry
	if json.Unmarshal(raw, &out) != nil {
		return nil
	}
	return out
}

func (a *App) saveAutoBaseline(ctx context.Context, projectID, projectPath string, rules []string) {
	if projectID == "" || projectPath == "" {
		return
	}
	manifest, _, err := engine.Scan(ctx, projectPath, rules, false, 16, a.cache, nil)
	if err != nil {
		return
	}
	snapshot := make(map[string]autoBaselineEntry, len(manifest))
	for rel, entry := range manifest {
		if entry.Kind != "file" {
			continue
		}
		snapshot[rel] = autoBaselineEntry{
			Size:  entry.Size,
			MTime: entry.MTime,
			SHA:   entry.Hash(),
		}
	}
	dir := filepath.Dir(a.autoBaselinePath(projectID))
	a.diskMu.Lock()
	defer a.diskMu.Unlock()
	if os.MkdirAll(dir, 0700) == nil {
		_ = engine.AtomicJSON(a.autoBaselinePath(projectID), snapshot)
	}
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
