package app

import (
	"context"
	"fmt"
	"lanprojectsync/internal/engine"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func (a *App) manage(ctx context.Context, cmd Command) error {
	handlers := map[string]func(context.Context, Command) error{
		"settings":           a.manageSettings,
		"remove-project":     a.manageRemoveProject,
		"project-settings":   a.manageProjectSettings,
		"clear-backups":      a.manageClearBackups,
		"export-diagnostics": a.manageExportDiagnostics,
		"clear-logs":         a.manageClearLogs,
		"clear-history":      a.manageClearHistory,
		"restore":            a.manageRestore,
		"reset-data":         a.manageResetData,
	}
	handler, ok := handlers[cmd.Action]
	if !ok {
		return fmt.Errorf("操作无效")
	}
	return handler(ctx, cmd)
}

// settings
func (a *App) manageSettings(ctx context.Context, cmd Command) error {
	if strings.TrimSpace(cmd.Name) == "" || len([]rune(cmd.Name)) > 80 || len(cmd.Code) < 16 || len(cmd.Code) > 128 || cmd.Parallel < 1 || cmd.Parallel > engine.MaxParallelFiles {
		return fmt.Errorf("设置无效")
	}
	// Keep the config lock across validation, mutation and save so two settings
	// actions cannot interleave and persist a half-updated configuration.
	a.service.Mu.Lock()
	old := a.cfg
	port := cmd.Port
	if port == 0 {
		port = a.cfg.Port
	}
	code := strings.TrimSpace(cmd.Code)
	if port < 1024 || port > 65535 {
		a.service.Mu.Unlock()
		return fmt.Errorf("端口无效")
	}
	if err := validatePairingCode(code, a.cfg.Code); err != nil {
		a.service.Mu.Unlock()
		return err
	}
	restart := code != old.Code || port != old.Port
	// Persist first. A failed write must leave the running service and the old
	// pairing code untouched instead of closing the listener and failing later.
	a.cfg.Name = strings.TrimSpace(cmd.Name)
	a.cfg.Code = code
	a.cfg.Parallel = cmd.Parallel
	a.cfg.FullCheck = cmd.FullCheck
	a.cfg.BackupEnabled = cmd.BackupEnabled
	a.cfg.ResumeEnabled = cmd.ResumeEnabled
	a.cfg.Port = port
	a.cfg.Custom = true
	if err := a.save(); err != nil {
		a.cfg = old
		a.service.Mu.Unlock()
		return err
	}
	a.service.Mu.Unlock()
	if restart {
		a.disconnectAll(true)
		a.service.Close()
		replacement, err := engine.NewService(a.data, &a.cfg, a.cache, port, !a.args.NoDiscovery, a.onEngine)
		if err != nil {
			a.service.Mu.Lock()
			a.cfg = old
			_ = a.save()
			a.service.Mu.Unlock()
			restored, recovery := engine.NewService(a.data, &a.cfg, a.cache, old.Port, !a.args.NoDiscovery, a.onEngine)
			if recovery != nil {
				return fmt.Errorf("保存失败，重启软件后重试：%w", recovery)
			}
			restored.Legacy = a.legacy
			restored.Updates = a
			restored.SetTerminal(a.terminalManager())
			restored.SetMetrics(hostMetrics{})
			a.mu.Lock()
			a.service = restored
			a.mu.Unlock()
			a.rebindNetBird(restored)
			return fmt.Errorf("端口不可用，已保留原设置：%w", err)
		}
		replacement.Legacy = a.legacy
		replacement.Updates = a
		replacement.SetTerminal(a.terminalManager())
		replacement.SetMetrics(hostMetrics{})
		a.mu.Lock()
		a.service = replacement
		a.mu.Unlock()
		a.rebindNetBird(replacement)
	}
	a.mu.Lock()
	a.preview = nil
	a.scanKey = ""
	a.mu.Unlock()
	return nil
}

// remove-project
func (a *App) manageRemoveProject(ctx context.Context, cmd Command) error {
	a.service.Mu.Lock()
	delete(a.cfg.Projects, cmd.ID)
	delete(a.cfg.AutoSync, cmd.ID)
	for key, g := range a.cfg.SyncAuthorizations {
		if g.Project == cmd.ID {
			delete(a.cfg.SyncAuthorizations, key)
		}
	}
	e := a.save()
	a.service.Mu.Unlock()
	if e != nil {
		return e
	}
	a.refreshAutoWatchers()
	a.mu.Lock()
	a.preview = nil
	a.scanKey = ""
	a.mu.Unlock()
	return nil
}

// project-settings
func (a *App) manageProjectSettings(ctx context.Context, cmd Command) error {
	rules, e := engine.MergeRules(cmd.Rules)
	if e != nil {
		return e
	}
	a.service.Mu.Lock()
	p, ok := a.cfg.Projects[cmd.ID]
	if !ok {
		a.service.Mu.Unlock()
		return fmt.Errorf("项目不存在")
	}
	p.Excludes = rules
	if cmd.FileWrite != nil {
		p.FileWrite = *cmd.FileWrite
	}
	if cmd.Name != "" {
		p.Name = strings.TrimSpace(cmd.Name)
	}
	a.cfg.Projects[cmd.ID] = p
	e = a.save()
	a.service.Mu.Unlock()
	if e != nil {
		return e
	}
	a.mu.Lock()
	a.preview = nil
	a.scanKey = ""
	a.mu.Unlock()
	return nil
}

// clear-backups
func (a *App) manageClearBackups(ctx context.Context, cmd Command) error {
	root := ""
	if cmd.Project != "" {
		a.service.Mu.Lock()
		p, ok := a.cfg.Projects[cmd.Project]
		a.service.Mu.Unlock()
		if !ok {
			return fmt.Errorf("项目已移除")
		}
		root = p.Path
	}
	if e := engine.CleanBackups(a.data, root); e != nil {
		return e
	}
	if a.legacy != "" {
		return engine.CleanBackups(a.legacy, root)
	}
	return nil
}

// export-diagnostics
func (a *App) manageExportDiagnostics(ctx context.Context, cmd Command) error {
	if e := a.idle(); e != nil {
		return e
	}
	return a.background("正在导出诊断信息", func(ctx context.Context) error {
		path, e := a.ExportDiagnostics(ctx)
		if e != nil {
			return e
		}
		a.mu.Lock()
		a.message = "诊断包已导出：" + path
		a.mu.Unlock()
		a.Log("诊断包已导出：" + path)
		a.LogEvent("info", "diagnostics.export", "diagnostic bundle exported", map[string]any{"path": path})
		a.changed()
		return nil
	})
}

// clear-logs
func (a *App) manageClearLogs(ctx context.Context, cmd Command) error {
	a.diskMu.Lock()
	for _, base := range []string{a.data, a.legacy} {
		if base == "" {
			continue
		}
		for _, suffix := range []string{"activity.log", "activity.log.1"} {
			if err := os.Remove(filepath.Join(base, suffix)); err != nil && !os.IsNotExist(err) {
				a.diskMu.Unlock()
				return err
			}
		}
	}
	a.mu.Lock()
	a.logs = []string{}
	a.mu.Unlock()
	a.diskMu.Unlock()
	a.changed()
	return nil
}

// clear-history
func (a *App) manageClearHistory(ctx context.Context, cmd Command) error {
	if e := a.service.ClearHistory(); e != nil {
		return e
	}
	// Keep outgoing updates and the history file ordered with the same
	// diskMu -> mu order used by clear-logs.
	a.diskMu.Lock()
	a.mu.Lock()
	for id, job := range a.outgoing {
		if engine.Terminal(job.State) {
			delete(a.outgoing, id)
			if a.transferID == id {
				a.transferID = ""
				a.transferCtl = nil
				a.transferGrant = ""
			}
		}
	}
	// Persist the jobs that survive loop 1 (the active, non-terminal ones).
	// Loop 1 already removed terminal records from memory; writing them back
	// would resurrect cleared history. Keep only what is still in flight so an
	// active transfer survives a restart after clear-history.
	saved := map[string]engine.JobView{}
	for id, job := range a.outgoing {
		if !engine.Terminal(job.State) {
			saved[id] = job
		}
	}
	e := engine.AtomicJSON(filepath.Join(a.data, "outgoing.json"), saved)
	a.mu.Unlock()
	a.diskMu.Unlock()
	if e != nil {
		return e
	}
	a.mu.Lock()
	a.message = "传输记录已清空"
	a.mu.Unlock()
	a.Log("传输记录已清空")
	a.changed()
	return nil
}

// lockProjectRoot holds the path locks an incoming or outgoing transfer uses, so
// a restore cannot interleave with staging or apply on the same tree.
func (a *App) lockProjectRoot(root string) (func(), error) {
	a.service.Mu.Lock()
	keys := a.service.PathLocks(root, "")
	for _, key := range keys {
		if a.service.PathLocked(key) {
			a.service.Mu.Unlock()
			return nil, fmt.Errorf("项目正在同步或恢复，请稍后再试")
		}
	}
	for _, key := range keys {
		a.service.Locks[key] = true
	}
	a.service.Mu.Unlock()
	return func() {
		a.service.Mu.Lock()
		for _, key := range keys {
			delete(a.service.Locks, key)
		}
		a.service.Mu.Unlock()
	}, nil
}

// restore
func (a *App) manageRestore(ctx context.Context, cmd Command) error {
	a.mu.Lock()
	records := append([]engine.BackupRecord{}, a.history...)
	a.mu.Unlock()
	for _, b := range records {
		if b.ID == cmd.ID {
			release, e := a.lockProjectRoot(b.Root)
			if e != nil {
				return e
			}
			defer release()
			_, e = engine.Restore(ctx, b.Record, false, a.report)
			return e
		}
	}
	return fmt.Errorf("备份不存在")
}

// reset-data
func (a *App) manageResetData(ctx context.Context, cmd Command) error {
	if e := validDataRoot(a.data); e != nil {
		return e
	}
	if a.papilot != nil {
		if err := a.papilot.StopForMaintenance(ctx); err != nil {
			return err
		}
	}
	stopCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	err := a.netbird.Stop(stopCtx)
	cancel()
	if err != nil {
		return fmt.Errorf("清理数据前无法停止异地组网：%w", err)
	}
	a.stopAgent()
	if tm := a.terminalManager(); tm != nil {
		tm.Close()
	}
	a.disconnectAll(true)
	a.service.Close()
	a.cache.Close()
	entries, e := os.ReadDir(a.data)
	if e != nil {
		return e
	}
	for _, entry := range entries {
		path := filepath.Join(a.data, entry.Name())
		switch strings.ToLower(entry.Name()) {
		case "webview", "ayakaleaf-projects-preserved":
		case "integrations":
			integrations, err := os.ReadDir(path)
			if err != nil {
				return err
			}
			for _, integration := range integrations {
				if !strings.EqualFold(integration.Name(), "papilot") {
					if err := os.RemoveAll(filepath.Join(path, integration.Name())); err != nil {
						return err
					}
				}
			}
		default:
			if err := os.RemoveAll(path); err != nil {
				return err
			}
		}
	}
	cfg, e := engine.LoadConfig(a.data, "")
	if e != nil {
		return e
	}
	if a.args.Port != 0 {
		cfg.Port = a.args.Port
	}
	cache, e := engine.OpenCache(a.data)
	if e != nil {
		return e
	}
	s, e := engine.NewService(a.data, &cfg, cache, cfg.Port, !a.args.NoDiscovery, a.onEngine)
	if e != nil {
		cache.Close()
		return e
	}
	tm := a.terminalManager()
	a.mu.Lock()
	a.cfg = cfg
	s.Config = &a.cfg
	a.cache = cache
	a.service = s
	s.Legacy = a.legacy
	s.Updates = a
	s.SetTerminal(tm)
	s.SetMetrics(hostMetrics{})
	a.outgoing = map[string]engine.JobView{}
	a.history = nil
	a.historyAt = time.Time{}
	a.conflicts = nil
	a.logs = []string{}
	a.preview = nil
	a.previewCacheID = ""
	a.previewCacheRows = nil
	a.previewCacheCounts = FileStatusCounts{}
	a.clearManifestCacheLocked()
	a.resumes = nil
	a.lastResult = nil
	a.reportedResults = map[string]bool{}
	a.aclRepair = aclRepairState{}
	a.aclCandidates = nil
	a.retries = nil
	a.retriesAt = time.Time{}
	a.pairing = nil
	a.updateNotice = nil
	a.mu.Unlock()
	if e := a.initTerminals(); e != nil {
		return e
	}
	if e := a.netbird.Reload(); e != nil {
		return e
	}
	a.rebindNetBird(s)
	a.refreshAutoWatchers()
	a.mu.Lock()
	a.preview = nil
	a.scanKey = ""
	a.mu.Unlock()
	return nil
}
