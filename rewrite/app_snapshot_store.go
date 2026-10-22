package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"time"

	"lanprojectsync/internal/engine"
)

func (a *App) loadSnapshots() {
	raw, err := os.ReadFile(a.snapshotFile)
	if err != nil {
		return
	}
	var snapshots []engine.VSSSnapshot
	if err := json.Unmarshal(raw, &snapshots); err != nil {
		a.quarantineCorruptStore(a.snapshotFile, err.Error())
		return
	}
	keep := snapshots
	if engine.VSSElevated() {
		keep = make([]engine.VSSSnapshot, 0, len(snapshots))
		for _, snapshot := range snapshots {
			if info, statErr := os.Stat(snapshot.Root); statErr == nil && info.IsDir() {
				if snapshot.SchemaVersion == 0 {
					snapshot.SchemaVersion = engine.SnapshotSchemaVersion
				}
				keep = append(keep, snapshot)
			}
		}
	}
	a.mu.Lock()
	a.snapshots = keep
	err = a.saveSnapshotsLocked()
	a.mu.Unlock()
	if err == nil && len(keep) != len(snapshots) {
		a.Log(fmt.Sprintf("启动对账：清理了 %d 个已不存在的快照记录", len(snapshots)-len(keep)))
	}
}

// Caller holds a.mu when saving through saveSnapshotsLocked.
func (a *App) saveSnapshotsLocked() error {
	return engine.AtomicJSON(a.snapshotFile, a.snapshots)
}

func (a *App) addSnapshot(snapshot *engine.VSSSnapshot) error {
	if snapshot.SchemaVersion == 0 {
		snapshot.SchemaVersion = engine.SnapshotSchemaVersion
	}
	a.mu.Lock()
	a.snapshots = append(a.snapshots, *snapshot)
	a.snapshot = snapshot
	err := a.saveSnapshotsLocked()
	a.mu.Unlock()
	a.scheduleSnapshotStorageRefresh()
	return err
}

func (a *App) scheduleSnapshotStorageRefresh() {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		a.refreshSnapshotStorage(ctx)
	}()
}

func (a *App) discardSnapshotID(id string) error {
	a.mu.Lock()
	for _, resume := range a.resumes {
		if resume.Snapshot != nil && resume.Snapshot.ID == id {
			a.mu.Unlock()
			return fmt.Errorf("该快照属于一个可续传会话，请先在历史页删除续传会话")
		}
	}
	var target *engine.VSSSnapshot
	for i := range a.snapshots {
		if a.snapshots[i].ID == id {
			copyOfSnapshot := a.snapshots[i]
			target = &copyOfSnapshot
			break
		}
	}
	if target == nil && a.snapshot != nil && a.snapshot.ID == id {
		target = a.snapshot
	}
	a.mu.Unlock()
	if target == nil {
		return nil
	}
	if err := engine.DeleteVSSSnapshot(id); err != nil {
		a.LogEvent("error", "snapshot.delete_failed", err.Error(), map[string]any{"snapshot_id": id})
		return err
	}
	a.LogEvent("info", "snapshot.deleted", "snapshot deleted", map[string]any{"snapshot_id": id})
	a.mu.Lock()
	kept := a.snapshots[:0]
	for _, snapshot := range a.snapshots {
		if snapshot.ID != id {
			kept = append(kept, snapshot)
		}
	}
	a.snapshots = kept
	if a.snapshot != nil && a.snapshot.ID == id {
		a.snapshot = nil
	}
	err := a.saveSnapshotsLocked()
	a.mu.Unlock()
	a.scheduleSnapshotStorageRefresh()
	return err
}

func (a *App) discardSnapshot() error {
	a.mu.Lock()
	snapshot := a.snapshot
	a.mu.Unlock()
	if snapshot == nil {
		return nil
	}
	return a.discardSnapshotID(snapshot.ID)
}

// staleSnapshots returns snapshots older than maxAge that are not referenced by
// a resumable transfer. Caller holds a.mu.
func (a *App) staleSnapshots(now time.Time, maxAge time.Duration) []engine.VSSSnapshot {
	referenced := map[string]bool{}
	for _, resume := range a.resumes {
		if resume.Snapshot != nil {
			referenced[resume.Snapshot.ID] = true
		}
	}
	stale := make([]engine.VSSSnapshot, 0)
	for _, snapshot := range a.snapshots {
		if snapshot.Created <= 0 || referenced[snapshot.ID] {
			continue
		}
		if now.Sub(time.Unix(int64(snapshot.Created), 0)) > maxAge {
			stale = append(stale, snapshot)
		}
	}
	return stale
}

func (a *App) discardStaleSnapshots(ctx context.Context) error {
	a.mu.Lock()
	stale := a.staleSnapshots(time.Now(), 7*24*time.Hour)
	a.mu.Unlock()
	if len(stale) == 0 {
		a.mu.Lock()
		a.message = "没有超过 7 天的可清理快照"
		a.mu.Unlock()
		a.changed()
		return nil
	}
	failed := 0
	for _, snapshot := range stale {
		if err := a.discardSnapshotID(snapshot.ID); err != nil {
			failed++
			a.Log("清理过期快照失败 " + snapshot.Project + "：" + err.Error())
		}
	}
	a.mu.Lock()
	if failed == 0 {
		a.message = fmt.Sprintf("已清理 %d 个超过 7 天的快照", len(stale))
	} else {
		a.message = fmt.Sprintf("已清理 %d 个快照，%d 个失败", len(stale)-failed, failed)
	}
	a.mu.Unlock()
	a.LogEvent("info", "snapshot.cleanup_stale", a.message, map[string]any{"candidates": len(stale), "failed": failed})
	a.scheduleSnapshotStorageRefresh()
	a.changed()
	return nil
}

func (a *App) snapshotView() any {
	// Caller holds a.mu.
	out := make([]map[string]any, 0, len(a.snapshots))
	for _, snapshot := range a.snapshots {
		out = append(out, map[string]any{"id": snapshot.ID, "project": snapshot.Project, "root": snapshot.Root, "created": snapshot.Created})
	}
	return out
}

func (a *App) snapshotStorageView() map[string]any {
	// Caller holds a.mu.
	return map[string]any{
		"used": a.snapshotStorage.Used, "allocated": a.snapshotStorage.Allocated,
		"max": a.snapshotStorage.Max, "volumes": a.snapshotStorage.Volumes,
		"checked": a.snapshotStorageAt.Unix(),
	}
}

func (a *App) refreshSnapshotStorage(ctx context.Context) {
	if !engine.VSSElevated() {
		return
	}
	a.snapshotQueryMu.Lock()
	if a.snapshotQuerying {
		a.snapshotQueryMu.Unlock()
		return
	}
	a.snapshotQuerying = true
	a.snapshotQueryMu.Unlock()
	defer func() {
		a.snapshotQueryMu.Lock()
		a.snapshotQuerying = false
		a.snapshotQueryMu.Unlock()
	}()
	storage, err := engine.VSSStorage(ctx)
	if err != nil {
		a.LogEvent("warn", "snapshot.storage_query_failed", err.Error(), nil)
		return
	}
	a.mu.Lock()
	a.snapshotStorage = storage
	a.snapshotStorageAt = time.Now()
	a.mu.Unlock()
	a.changed()
}
