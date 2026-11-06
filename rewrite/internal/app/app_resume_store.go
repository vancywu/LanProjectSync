package app

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"lanprojectsync/internal/engine"
)

func (a *App) loadResumes() {
	raw, err := os.ReadFile(a.resumeFile)
	if err != nil {
		return
	}
	var resumes []TransferResume
	if err := json.Unmarshal(raw, &resumes); err != nil {
		a.quarantineCorruptStore(a.resumeFile, err.Error())
		return
	}
	if !a.cfg.ResumeEnabled {
		// 断点续传默认关闭：旧续传会话不再保留，连同本地暂存与快照一起清理。
		droppedAll := make([]TransferResume, 0, len(resumes))
		for i := range resumes {
			if resumes[i].SchemaVersion == 0 {
				resumes[i].SchemaVersion = 1
			}
			droppedAll = append(droppedAll, resumes[i])
		}
		a.mu.Lock()
		a.resumes = []TransferResume{}
		saveErr := a.saveResumesLocked()
		a.mu.Unlock()
		if saveErr != nil {
			a.Log("保存清理后的续传记录失败：" + saveErr.Error())
			return
		}
		for i := range droppedAll {
			a.discardResumeArtifacts(droppedAll[i], nil, false)
		}
		if len(droppedAll) > 0 {
			a.Log(fmt.Sprintf("断点续传已关闭，清理了 %d 个旧续传会话", len(droppedAll)))
		}
		return
	}
	keep := make([]TransferResume, 0, len(resumes))
	dropped := make([]TransferResume, 0)
	for _, resume := range resumes {
		if resume.SchemaVersion == 0 {
			resume.SchemaVersion = 1
		}
		last := resume.Touched
		if last <= 0 {
			last = resume.Created
		}
		if last > 0 && time.Since(time.Unix(int64(last), 0)) > engine.ResumeRetention {
			dropped = append(dropped, resume)
			continue
		}
		// A persisted resume can influence which local files are read or
		// deleted. Confine push snapshots to our staging directory and pull
		// roots to the configured project before retaining any record.
		if !a.validResumeSource(resume) {
			dropped = append(dropped, resume)
			continue
		}
		keep = append(keep, resume)
	}
	a.mu.Lock()
	a.resumes = keep
	saveErr := a.saveResumesLocked()
	a.mu.Unlock()
	if saveErr != nil {
		a.Log("保存清理后的续传记录失败：" + saveErr.Error())
		return
	}
	for i := range dropped {
		a.discardResumeArtifacts(dropped[i], nil, false)
	}
	if len(dropped) > 0 {
		a.Log(fmt.Sprintf("启动对账：清理了 %d 个已不可用的续传记录", len(dropped)))
	}
}

func (a *App) saveResumesLocked() error {
	return engine.AtomicJSON(a.resumeFile, a.resumes)
}

func (a *App) validResumeSource(resume TransferResume) bool {
	if _, err := engine.StageDir(a.data, resume.ID); err != nil {
		return false
	}
	project, hasProject := a.cfg.Projects[resume.Project]
	switch resume.Direction {
	case "push":
		if resume.Snapshot == nil || engine.ValidateStagedSnapshot(resume.Snapshot, filepath.Join(a.data, "staged-snapshots")) != nil ||
			!engine.SameRoot(resume.SourceRoot, resume.Snapshot.Root) {
			return false
		}
		return !hasProject || engine.SameRoot(project.Path, resume.Snapshot.Project)
	case "pull":
		if !hasProject || resume.SourceRoot == "" || !engine.SameRoot(project.Path, resume.SourceRoot) {
			return false
		}
		info, err := os.Stat(resume.SourceRoot)
		if err != nil || !info.IsDir() {
			return false
		}
		_, stageErr := engine.StageDir(resume.SourceRoot, resume.ID)
		return stageErr == nil
	default:
		return false
	}
}

func (a *App) upsertResume(resume TransferResume) error {
	if resume.SchemaVersion == 0 {
		resume.SchemaVersion = 1
	}
	if resume.Touched <= 0 {
		resume.Touched = engine.Now()
	}
	a.mu.Lock()
	replaced := false
	for i := range a.resumes {
		if a.resumes[i].ID == resume.ID {
			a.resumes[i] = resume
			replaced = true
			break
		}
	}
	if !replaced {
		a.resumes = append(a.resumes, resume)
	}
	err := a.saveResumesLocked()
	a.mu.Unlock()
	return err
}

func (a *App) removeResume(id string) error {
	a.mu.Lock()
	kept := a.resumes[:0]
	for _, resume := range a.resumes {
		if resume.ID != id {
			kept = append(kept, resume)
		}
	}
	a.resumes = kept
	err := a.saveResumesLocked()
	a.mu.Unlock()
	if err == nil {
		a.changed()
	}
	return err
}

// discardResumeArtifacts is the single cleanup path for a resume pointer that
// has become terminal or unreachable. It deliberately runs only after the
// record was removed successfully: deleting a snapshot while a stale record
// still exists on disk would make the next restart resume an invalid session.
func (a *App) discardResumeArtifacts(resume TransferResume, client *engine.Client, samePeer bool) {
	if resume.Snapshot != nil {
		if err := a.discardSnapshotID(resume.Snapshot.ID); err != nil {
			a.Log("清理续传快照失败：" + err.Error())
		}
	}
	if resume.Direction != "pull" || !a.validResumeSource(resume) {
		return
	}
	engine.CleanupTransferStage(a.data, resume.SourceRoot, resume.ID)
	if resume.RemoteSnapshot == "" {
		return
	}
	if !samePeer || client == nil {
		a.Log("续传已失效，但原设备未连接；对端快照将在对端过期后清理")
		return
	}
	q, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	if err := client.DeleteSourceSnapshot(q, resume.RemoteSnapshot); err != nil {
		a.Log("删除对端快照失败：" + err.Error())
	}
}

// dropResumeAndArtifacts removes a stale local pointer and its retained
// resources. It returns the save error so callers do not delete a snapshot
// when the pointer is still present on disk.
func (a *App) dropResumeAndArtifacts(resume TransferResume, client *engine.Client, samePeer bool) error {
	if err := a.removeResume(resume.ID); err != nil {
		return err
	}
	a.discardResumeArtifacts(resume, client, samePeer)
	return nil
}

func (a *App) resumeViews() any {
	// Caller holds a.mu.
	if !a.cfg.ResumeEnabled {
		return []map[string]any{}
	}
	out := make([]map[string]any, 0, len(a.resumes))
	for _, resume := range a.resumes {
		out = append(out, map[string]any{
			"id": resume.ID, "project": resume.Project, "remote": resume.Remote,
			"direction": resume.Direction, "created": resume.Created,
			"bytes": engine.Summary(resume.Plan).Bytes, "files": len(resume.Plan.Actions),
		})
	}
	return out
}
