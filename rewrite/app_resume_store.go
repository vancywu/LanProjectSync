package main

import (
	"encoding/json"
	"fmt"
	"os"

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
	keep := resumes
	if engine.VSSElevated() {
		keep = make([]TransferResume, 0, len(resumes))
		for _, resume := range resumes {
			if resume.SchemaVersion == 0 {
				resume.SchemaVersion = 1
			}
			if resume.Direction == "push" {
				if resume.Snapshot == nil {
					continue
				}
				if info, statErr := os.Stat(resume.Snapshot.Root); statErr != nil || !info.IsDir() {
					continue
				}
			}
			keep = append(keep, resume)
		}
	}
	a.mu.Lock()
	a.resumes = keep
	saveErr := a.saveResumesLocked()
	a.mu.Unlock()
	if saveErr != nil {
		a.Log("保存清理后的续传记录失败：" + saveErr.Error())
	}
	if len(keep) != len(resumes) {
		a.Log(fmt.Sprintf("启动对账：清理了 %d 个源快照已不存在的续传记录", len(resumes)-len(keep)))
	}
}

func (a *App) saveResumesLocked() error {
	return engine.AtomicJSON(a.resumeFile, a.resumes)
}

func (a *App) upsertResume(resume TransferResume) error {
	if resume.SchemaVersion == 0 {
		resume.SchemaVersion = 1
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
	return err
}

func (a *App) resumeViews() any {
	// Caller holds a.mu.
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
