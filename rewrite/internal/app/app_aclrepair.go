package app

import (
	"context"
	"crypto/sha256"
	"fmt"
	"path/filepath"
	"time"

	"lanprojectsync/internal/engine"
)

type aclRepairState struct {
	Scanning   bool
	Scanned    int
	Projects   int
	Total      int
	Candidates []engine.ACLCandidate
	Truncated  bool
	Errors     []string
	Backup     string
	Done       bool
	Last       engine.ACLRepairResult
}

func (a *App) actionACLRepairScan(cmd Command) error {
	if e := a.idle(); e != nil {
		return e
	}
	return a.background("正在检查文件权限", func(ctx context.Context) error {
		a.mu.Lock()
		a.aclRepair = aclRepairState{Scanning: true}
		a.aclCandidates = nil
		a.mu.Unlock()
		a.changed()
		a.service.Mu.Lock()
		projects := make([]engine.ACLProject, 0, len(a.cfg.Projects))
		for id, project := range a.cfg.Projects {
			if project.Path == "" {
				continue
			}
			projects = append(projects, engine.ACLProject{ID: id, Name: project.Name, Root: project.Path, Excludes: project.Excludes})
		}
		a.service.Mu.Unlock()
		result := engine.ScanACLs(ctx, projects, a.report)
		if ctx.Err() != nil {
			result.Candidates = nil
			result.Errors = append(result.Errors, "扫描已取消，未完成检查的项目不计入结果")
		}
		a.mu.Lock()
		a.aclCandidates = result.Candidates
		view := aclRepairState{
			Scanned: result.Scanned, Projects: result.Projects, Total: len(result.Candidates),
			Errors: result.Errors, Done: true,
		}
		const maxVisible = 2000
		if len(result.Candidates) > maxVisible {
			view.Candidates = result.Candidates[:maxVisible]
			view.Truncated = true
		} else {
			view.Candidates = result.Candidates
		}
		a.aclRepair = view
		if ctx.Err() != nil {
			a.message = "权限扫描已取消"
		} else {
			a.message = fmt.Sprintf("扫描完成：%d 个项目，%d 项，需修复 %d 项", result.Projects, result.Scanned, len(result.Candidates))
		}
		a.mu.Unlock()
		a.changed()
		return nil
	})
}

func (a *App) actionACLRepairApply(cmd Command) error {
	if e := a.idle(); e != nil {
		return e
	}
	return a.background("正在修复文件权限", func(ctx context.Context) error {
		a.mu.Lock()
		candidates := append([]engine.ACLCandidate(nil), a.aclCandidates...)
		a.aclRepair.Scanning = false
		a.mu.Unlock()
		if len(candidates) == 0 {
			return fmt.Errorf("没有需要修复的项目，请先扫描")
		}
		a.service.Mu.Lock()
		roots := map[string]string{}
		for id, project := range a.cfg.Projects {
			roots[id] = project.Path
		}
		a.service.Mu.Unlock()
		stamp := time.Now().Format("20060102-150405")
		backupDir := filepath.Join(a.data, "acl-backups", "acl-repair-"+stamp)
		markBackupCancelled := func() {
			a.mu.Lock()
			a.aclRepair.Done = true
			a.aclRepair.Scanning = false
			a.aclRepair.Backup = backupDir
			a.aclRepair.Last = engine.ACLRepairResult{Cancelled: len(candidates)}
			a.message = "权限修复已取消，尚未修改权限"
			a.mu.Unlock()
			a.changed()
		}
		backedUp := map[string]bool{}
		for _, candidate := range candidates {
			if err := engine.ContextError(ctx); err != nil {
				markBackupCancelled()
				return nil
			}
			if backedUp[candidate.Name] {
				continue
			}
			root := roots[candidate.Name]
			if root == "" {
				continue
			}
			path := filepath.Join(backupDir, fmt.Sprintf("%x.acl", sha256.Sum256([]byte(candidate.Name))))
			if err := engine.BackupACLTree(ctx, root, path); err != nil {
				if ctx.Err() != nil {
					markBackupCancelled()
					return nil
				}
				return fmt.Errorf("修复前备份失败（未修改任何权限）：%w", err)
			}
			backedUp[candidate.Name] = true
		}
		result := engine.RepairACLs(ctx, candidates, a.report)
		a.mu.Lock()
		a.aclRepair = aclRepairState{Done: true, Last: result, Backup: backupDir, Scanned: len(candidates), Total: 0}
		a.aclCandidates = nil
		if ctx.Err() != nil || result.Cancelled > 0 {
			a.message = fmt.Sprintf("权限修复已取消：完成 %d 项，失败 %d 项，未处理 %d 项", result.Repaired, result.Failed, result.Cancelled)
		} else {
			a.message = fmt.Sprintf("权限修复完成：成功 %d 项，失败 %d 项", result.Repaired, result.Failed)
		}
		a.mu.Unlock()
		a.changed()
		return nil
	})
}

func (a *App) aclRepairViewLocked() map[string]any {
	if a.aclRepair.Projects == 0 && a.aclRepair.Scanned == 0 && len(a.aclRepair.Candidates) == 0 && !a.aclRepair.Done {
		return nil
	}
	return map[string]any{
		"scanning": a.aclRepair.Scanning, "scanned": a.aclRepair.Scanned,
		"projects": a.aclRepair.Projects, "total": a.aclRepair.Total,
		"candidates": a.aclRepair.Candidates, "truncated": a.aclRepair.Truncated,
		"errors": a.aclRepair.Errors, "backup": a.aclRepair.Backup,
		"done": a.aclRepair.Done, "last": a.aclRepair.Last,
	}
}
