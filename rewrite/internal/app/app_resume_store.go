package app

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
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
		// 断点续传默认关闭：旧续传会话不再保留，连同本地暂存一起清理。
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
		// Keep only resumes whose source still matches the saved transfer kind.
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
	if resume.SourceRoot == "" {
		return false
	}
	kind := resume.Kind
	if kind == "" {
		kind = "project"
	}
	if kind == "project" {
		project, hasProject := a.cfg.Projects[resume.Project]
		if !hasProject || !engine.SameRoot(project.Path, resume.SourceRoot) {
			return false
		}
	} else if kind == "single-file" || kind == "single-directory" {
		if resume.Direction != "push" || len(resume.Plan.Selections) != 1 {
			return false
		}
		name := resume.Plan.Selections[0]
		if _, err := engine.Relative(name); err != nil || strings.Contains(name, "/") {
			return false
		}
		entry, exists := resume.Plan.Source[name]
		if !exists || (kind == "single-file" && entry.Kind != "file") || (kind == "single-directory" && entry.Kind != "dir") {
			return false
		}
	} else {
		return false
	}
	if resume.Direction != "push" && resume.Direction != "pull" {
		return false
	}
	if kind != "project" && resume.Direction != "push" {
		return false
	}
	info, err := os.Stat(resume.SourceRoot)
	if err != nil || !info.IsDir() {
		return false
	}
	_, stageErr := engine.StageDir(resume.SourceRoot, resume.ID)
	return stageErr == nil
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
// record was removed successfully so a restart cannot resume an invalid session.
func (a *App) discardResumeArtifacts(resume TransferResume, client *engine.Client, samePeer bool) {
	if resume.Direction != "pull" || !a.validResumeSource(resume) {
		return
	}
	engine.CleanupTransferStage(a.data, resume.SourceRoot, resume.ID)
}

// dropResumeAndArtifacts removes a stale local pointer and its retained
// resources. It returns the save error so callers do not clean up artifacts
// while the pointer is still present on disk.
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
