package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	wr "github.com/wailsapp/wails/v2/pkg/runtime"

	"lanprojectsync/internal/campus"
	"lanprojectsync/internal/engine"
	"lanprojectsync/internal/updater"
)

type Command struct {
	Campus           *campus.Command `json:"campus,omitempty"`
	AuthorizeSync    bool            `json:"authorize_sync"`
	Action           string          `json:"action"`
	Address          string          `json:"address"`
	ID               string          `json:"id"`
	Kind             string          `json:"kind"`
	Project          string          `json:"project"`
	Remote           string          `json:"remote"`
	Direction        string          `json:"direction"`
	Mirror           bool            `json:"mirror"`
	Snapshot         bool            `json:"snapshot"`
	Selections       []string        `json:"selections"`
	Reuse            bool            `json:"reuse"`
	Path             string          `json:"path"`
	Name             string          `json:"name"`
	Code             string          `json:"code"`
	Parallel         int             `json:"parallel"`
	BackupEnabled    bool            `json:"backup_enabled"`
	FullCheck        bool            `json:"full_check"`
	Port             int             `json:"port"`
	Rules            []string        `json:"rules"`
	FileWrite        *bool           `json:"file_write,omitempty"`
	AutoCheck        bool            `json:"auto_check"`
	AutoDownload     bool            `json:"auto_download"`
	AutoEnabled      bool            `json:"auto_enabled"`
	AutoWatch        bool            `json:"auto_watch"`
	AutoSchedule     string          `json:"auto_schedule"`
	AutoTime         string          `json:"auto_time"`
	AutoDirection    string          `json:"auto_direction"`
	AutoConflictKeep bool            `json:"auto_conflict_keep"`
}

func (a *App) Action(cmd Command) error {
	switch cmd.Action {
	case "network":
		if cmd.Campus == nil {
			return fmt.Errorf("网络操作无效")
		}
		err := a.networkAuth.Action(*cmd.Campus)
		a.changed()
		return err
	case "revoke-sync-authorization":
		err := a.service.RevokeSyncAuthorization(cmd.ID)
		a.changed()
		return err
	case "check-updates":
		go func() { _ = a.updates.Check(a.task) }()
		return nil
	case "check-frontend-updates":
		go func() { _ = a.frontendUpdates.Check(a.task) }()
		return nil
	case "download-update":
		return a.updates.Download(a.task)
	case "use-gitee-update":
		return a.updates.UseGitee(a.task)
	case "cancel-update":
		a.updates.Cancel()
		return nil
	case "download-frontend-update":
		return a.frontendUpdates.Download(a.task)
	case "use-gitee-frontend-update":
		return a.frontendUpdates.UseGitee(a.task)
	case "cancel-frontend-update":
		a.frontendUpdates.Cancel()
		return nil
	case "frontend-update-preferences":
		return a.frontendUpdates.SetPreferences(updater.Preferences{AutoCheck: cmd.AutoCheck, AutoDownload: cmd.AutoDownload})
	case "apply-frontend-update":
		return a.applyFrontendUpdate()
	case "frontend-reloaded":
		a.mu.Lock()
		a.frontendReload = false
		a.mu.Unlock()
		a.changed()
		return nil
	case "update-preferences":
		if err := a.updates.SetPreferences(updater.Preferences{AutoCheck: cmd.AutoCheck, AutoDownload: cmd.AutoDownload}); err != nil {
			return err
		}
		if cmd.AutoCheck {
			go func() { _ = a.updates.Check(a.task) }()
		}
		if cmd.AutoDownload {
			view := a.updates.View()
			if view.Available && !view.Downloaded {
				return a.updates.Download(a.task)
			}
		}
		return nil
	case "install-update":
		for _, session := range a.terminals.Local().Sessions {
			if session.State == "running" {
				return fmt.Errorf("请先结束本机托管的终端再安装更新")
			}
		}
		if err := a.idle(); err != nil {
			return err
		}
		path, sha, err := a.updates.ReadyInfo()
		if err != nil {
			return err
		}
		if err := updater.LaunchInstall(path, sha, a.data, os.Getpid()); err != nil {
			return err
		}
		if a.ctx != nil {
			wr.Quit(a.ctx)
		} else {
			a.stop()
		}
		return nil
	case "cancel":
		a.mu.Lock()
		if a.cancel != nil {
			a.cancel()
		}
		a.mu.Unlock()
		a.service.Mu.Lock()
		ids := []string{}
		for id, j := range a.service.Jobs {
			if j.State == "checking" || j.State == "transferring" || j.State == "applying" || j.State == "approved" || j.State == "paused" {
				ids = append(ids, id)
			}
		}
		a.service.Mu.Unlock()
		for _, id := range ids {
			a.service.Cancel(id, false)
		}
		return nil
	case "reject", "cancel-job":
		a.service.Cancel(cmd.ID, cmd.Action == "reject")
		return nil
	case "pause-job", "resume-job":
		pause := cmd.Action == "pause-job"
		if err := a.service.SetPaused(cmd.ID, a.cfg.ID, "", pause); err != nil {
			return err
		}
		return nil
	case "pause-transfer", "resume-transfer":
		a.mu.Lock()
		id, client, control, grant := a.transferID, a.client, a.transferCtl, a.transferGrant
		a.mu.Unlock()
		if id == "" || client == nil || control == nil || grant == "" {
			return fmt.Errorf("当前没有可控制的传输")
		}
		pause := cmd.Action == "pause-transfer"
		route := "/resume"
		if pause {
			route = "/pause"
		}
		q, cn := context.WithTimeout(context.Background(), 8*time.Second)
		err := client.Call(q, "POST", "/jobs/"+id+route, nil, nil, grant)
		cn()
		if err != nil {
			return err
		}
		if pause {
			err = control.Pause(a.cfg.ID)
		} else {
			err = control.Resume(a.cfg.ID)
		}
		if err != nil {
			return err
		}
		a.mu.Lock()
		if view, ok := a.outgoing[id]; ok {
			if pause {
				view.State = "paused"
				view.PausedBy = a.cfg.ID
				view.CanResume = true
			} else {
				view.State = "transferring"
				view.PausedBy = ""
				view.CanResume = false
			}
			a.outgoing[id] = view
		}
		a.mu.Unlock()
		a.changed()
		return nil
	case "cancel-transfer":
		a.mu.Lock()
		cancel := a.cancel
		a.mu.Unlock()
		if cancel == nil {
			return fmt.Errorf("当前没有进行中的传输")
		}
		cancel()
		return nil
	case "cancel-pairing":
		a.mu.Lock()
		a.pairing = nil
		if !a.busy {
			a.errorText = ""
		}
		a.mu.Unlock()
		a.changed()
		return nil
	case "pair-connect":
		if err := a.idle(); err != nil {
			return err
		}
		return a.background("正在配对设备", func(ctx context.Context) error { return a.pairConnect(ctx, cmd) })
	case "connect":
		return a.background("正在连接设备", func(ctx context.Context) error { return a.connect(ctx, cmd.Address, true, "") })
	case "disconnect":
		if strings.TrimSpace(cmd.Address) != "" {
			a.disconnectHost(cmd.Address)
			return nil
		}
		a.mu.Lock()
		busy := a.busy
		a.mu.Unlock()
		if busy {
			return fmt.Errorf("请先结束当前任务")
		}
		a.disconnectAll(true)
		return nil
	case "prepare":
		return a.background("正在检查文件", func(ctx context.Context) error { return a.prepare(ctx, cmd) })
	case "auto-sync-settings":
		if err := a.idle(); err != nil {
			return err
		}
		return a.saveAutoSync(cmd)
	case "auto-sync-remove":
		if err := a.idle(); err != nil {
			return err
		}
		return a.removeAutoSync(cmd.Project)
	case "auto-sync-run":
		if profileConfigured(a, cmd.Project) {
			a.startAutoSync(cmd.Project, "手动")
			return nil
		}
		return fmt.Errorf("请先保存自动同步设置")
	case "conflict-restore":
		return a.background("正在恢复冲突版本", func(ctx context.Context) error { return a.restoreConflict(ctx, cmd.ID) })
	case "conflict-clear":
		return a.clearConflictHistory()
	case "discard-snapshot":
		if cmd.ID != "" {
			if err := a.discardSnapshotID(cmd.ID); err != nil {
				return err
			}
		} else if err := a.discardSnapshot(); err != nil {
			return err
		}
		a.mu.Lock()
		a.preview = nil
		a.message = "已删除一致性快照"
		a.mu.Unlock()
		a.changed()
		return nil
	case "discard-stale-snapshots":
		if e := a.idle(); e != nil {
			return e
		}
		return a.background("正在清理过期快照", a.discardStaleSnapshots)
	case "resume-transfer-session":
		if e := a.idle(); e != nil {
			return e
		}
		return a.background("正在继续传输", func(ctx context.Context) error { return a.resumeTransfer(ctx, cmd.ID) })
	case "discard-transfer-session":
		if e := a.idle(); e != nil {
			return e
		}
		return a.background("正在放弃续传", func(ctx context.Context) error { return a.discardTransferSession(ctx, cmd.ID) })
	case "retry-failed":
		if e := a.idle(); e != nil {
			return e
		}
		return a.background("正在重试未应用文件", func(ctx context.Context) error { return a.retryFailed(ctx, cmd.ID) })
	case "discard-failed":
		if e := a.idle(); e != nil {
			return e
		}
		return a.background("正在放弃未应用文件", func(ctx context.Context) error {
			if err := engine.DiscardRetry(a.data, cmd.ID); err != nil {
				return err
			}
			a.mu.Lock()
			a.retriesAt = time.Time{}
			a.message = "已放弃未应用文件"
			a.mu.Unlock()
			a.Log("已放弃未应用文件批次 " + cmd.ID)
			return nil
		})
	case "send":
		return a.background("正在申请批准", func(ctx context.Context) error { return a.submit(ctx, cmd.ID) })
	case "approve":
		if _, loaded := a.approvals.LoadOrStore(cmd.ID, true); loaded {
			return nil
		}
		approve := func() error {
			a.service.Mu.Lock()
			j := a.service.Jobs[cmd.ID]
			a.service.Mu.Unlock()
			if j == nil {
				return fmt.Errorf("申请不存在")
			}
			if j.State == "resume-waiting" {
				return a.service.ApproveResume(cmd.ID)
			}
			dest := cmd.Path
			if j.Req.Kind != "project" && dest == "" {
				var e error
				a.approvalPicker.Lock()
				dest, e = a.Pick("directory")
				a.approvalPicker.Unlock()
				if e != nil {
					return e
				}
				if dest == "" {
					return nil
				}
			}
			if dest != "" && a.overlapsData(dest) {
				return fmt.Errorf("请选择软件数据目录以外的位置")
			}
			if cmd.AuthorizeSync {
				if err := a.service.AuthorizeSync(cmd.ID); err != nil {
					return err
				}
			}
			return a.service.Approve(cmd.ID, dest)
		}
		go func() {
			defer a.approvals.Delete(cmd.ID)
			if err := approve(); err != nil {
				a.Log(err.Error())
				a.mu.Lock()
				a.errorText = err.Error()
				a.mu.Unlock()
			}
			a.changed()
		}()
		return nil
	case "add-project":
		return a.background("选择项目文件夹", func(ctx context.Context) error {
			selected := cmd.Path
			if selected == "" {
				var e error
				selected, e = a.Pick("directory")
				if e != nil {
					return e
				}
			}
			if selected == "" {
				return nil
			}
			abs, e := filepath.Abs(selected)
			if e != nil {
				return e
			}
			if a.overlapsData(abs) {
				return fmt.Errorf("项目不能包含软件数据目录")
			}
			if e := engine.ValidateRoot(abs); e != nil {
				return e
			}
			info, e := os.Stat(abs)
			if e != nil || !info.IsDir() {
				return fmt.Errorf("项目路径无效")
			}
			a.service.Mu.Lock()
			defer a.service.Mu.Unlock()
			for _, p := range a.cfg.Projects {
				if engine.SameRoot(p.Path, abs) {
					return fmt.Errorf("该项目已添加")
				}
			}
			a.cfg.Projects[engine.ID()] = engine.Project{Name: filepath.Base(abs), Path: abs, Excludes: []string{}}
			return a.save()
		})
	case "favorite":
		a.service.Mu.Lock()
		key := cmd.Address
		for _, p := range a.service.Peers {
			if p.Address == cmd.Address {
				key = "id:" + p.ID
			}
		}
		remove := false
		out := []string{}
		for _, v := range a.cfg.Favorites {
			if v == key || v == cmd.Address {
				remove = true
			} else {
				out = append(out, v)
			}
		}
		if !remove {
			out = append(out, key)
		}
		a.cfg.Favorites = out
		e := a.save()
		a.service.Mu.Unlock()
		a.changed()
		return e
	case "clear-logs":
		// Log cleanup is a small local operation and is safe during transfers;
		// Log and cleanup serialize through diskMu.
		return a.manage(context.Background(), cmd)
	case "clear-history":
		// Only terminal transfer records are removed; active jobs, projects,
		// backups, and logs are untouched.
		return a.manage(context.Background(), cmd)
	case "settings", "remove-project", "project-settings", "clear-backups", "restore", "reset-data":
		if e := a.idle(); e != nil {
			return e
		}
		return a.background("正在处理", func(ctx context.Context) error { return a.manage(ctx, cmd) })
	case "quit":
		if e := a.idle(); e != nil {
			return e
		}
		if a.ctx != nil {
			wr.Quit(a.ctx)
		} else {
			a.stop()
		}
		return nil
	case "copy-code":
		if a.ctx == nil {
			return fmt.Errorf("复制失败，请手动复制")
		}
		return wr.ClipboardSetText(a.ctx, a.cfg.Code)
	case "open-browser":
		return a.OpenBrowser()
	}
	return fmt.Errorf("操作无效")
}

func (a *App) idle() error {
	a.mu.Lock()
	busy := a.busy
	a.mu.Unlock()
	if busy {
		return fmt.Errorf("当前任务尚未结束")
	}
	a.service.Mu.Lock()
	defer a.service.Mu.Unlock()
	if len(a.service.Locks) > 0 {
		return fmt.Errorf("项目正在使用")
	}
	for _, j := range a.service.Jobs {
		if !engine.Terminal(j.State) {
			return fmt.Errorf("请先处理待审批申请")
		}
	}
	return nil
}

func (a *App) manage(ctx context.Context, cmd Command) error {
	switch cmd.Action {
	case "settings":
		if strings.TrimSpace(cmd.Name) == "" || len([]rune(cmd.Name)) > 80 || len(cmd.Code) < 16 || len(cmd.Code) > 128 || cmd.Parallel < 1 || cmd.Parallel > engine.MaxParallelFiles {
			return fmt.Errorf("设置无效")
		}
		port := cmd.Port
		if port == 0 {
			port = a.cfg.Port
		}
		if port < 1024 || port > 65535 {
			return fmt.Errorf("端口无效")
		}
		old := a.cfg
		restart := strings.TrimSpace(cmd.Code) != old.Code || port != old.Port
		if restart {
			a.disconnectAll(true)
			a.service.Close()
		}
		a.service.Mu.Lock()
		a.cfg.Name = strings.TrimSpace(cmd.Name)
		a.cfg.Code = strings.TrimSpace(cmd.Code)
		a.cfg.Parallel = cmd.Parallel
		a.cfg.FullCheck = cmd.FullCheck
		a.cfg.BackupEnabled = cmd.BackupEnabled
		a.cfg.Port = port
		a.cfg.Custom = true
		a.service.Mu.Unlock()
		if restart {
			replacement, err := engine.NewService(a.data, &a.cfg, a.cache, port, !a.args.NoDiscovery, a.onEngine)
			if err != nil {
				a.cfg = old
				restored, recovery := engine.NewService(a.data, &a.cfg, a.cache, old.Port, !a.args.NoDiscovery, a.onEngine)
				if recovery != nil {
					return fmt.Errorf("保存失败，重启软件后重试：%w", recovery)
				}
				restored.Legacy = a.legacy
				restored.SetTerminal(a.terminals)
				a.mu.Lock()
				a.service = restored
				a.mu.Unlock()
				return fmt.Errorf("端口不可用，已保留原设置：%w", err)
			}
			replacement.Legacy = a.legacy
			replacement.SetTerminal(a.terminals)
			a.mu.Lock()
			a.service = replacement
			a.mu.Unlock()
		}
		if err := a.save(); err != nil {
			return err
		}

	case "remove-project":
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
	case "project-settings":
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
	case "clear-backups":
		root := ""
		if cmd.Project != "" {
			p, ok := a.cfg.Projects[cmd.Project]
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
	case "export-diagnostics":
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
	case "clear-logs":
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
	case "clear-history":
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
		saved := map[string]engine.JobView{}
		for id, job := range a.outgoing {
			if engine.Terminal(job.State) {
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
	case "restore":
		a.mu.Lock()
		records := append([]engine.BackupRecord{}, a.history...)
		a.mu.Unlock()
		for _, b := range records {
			if b.ID == cmd.ID {
				_, e := engine.Restore(ctx, b.Record, false, a.report)
				return e
			}
		}
		return fmt.Errorf("备份不存在")
	case "reset-data":
		if e := a.networkAuth.RemoveSchedule(); e != nil {
			return e
		}
		if e := validDataRoot(a.data); e != nil {
			return e
		}
		a.terminals.Close()
		a.disconnectAll(true)
		a.service.Close()
		a.cache.Close()
		entries, e := os.ReadDir(a.data)
		if e != nil {
			return e
		}
		for _, entry := range entries {
			if e = os.RemoveAll(filepath.Join(a.data, entry.Name())); e != nil {
				return e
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
		a.mu.Lock()
		a.cfg = cfg
		s.Config = &a.cfg
		a.cache = cache
		a.service = s
		s.Legacy = a.legacy
		a.outgoing = map[string]engine.JobView{}
		a.history = nil
		a.conflicts = nil
		a.logs = []string{}
		a.preview = nil
		a.scanKey = ""
		a.mu.Unlock()
		if e := a.initTerminals(); e != nil {
			return e
		}
		a.networkAuth.Reload()
		a.refreshAutoWatchers()
	}
	a.mu.Lock()
	a.preview = nil
	a.scanKey = ""
	a.mu.Unlock()
	return nil
}

func (a *App) retryFailed(ctx context.Context, id string) error {
	record, failures, err := engine.RetryApply(ctx, a.data, id, a.cache, a.report)
	a.mu.Lock()
	a.retriesAt = time.Time{}
	a.mu.Unlock()
	a.changed()
	if err != nil {
		return err
	}
	pending := 0
	for _, failure := range failures {
		if failure.Op != "retry" && failure.Retryable {
			pending++
		}
	}
	if pending > 0 {
		a.Log(fmt.Sprintf("仍有 %d 个文件未应用，请关闭占用这些文件的程序后重试", pending))
		return fmt.Errorf("仍有 %d 个文件未应用，请关闭占用程序后重试", pending)
	}
	a.markRetryResolved(id)
	a.Log("未应用文件已全部重试成功：" + record)
	return nil
}

func (a *App) markRetryResolved(id string) {
	message := "失败文件已全部重试完成"
	a.mu.Lock()
	if job, ok := a.outgoing[id]; ok {
		job.Message = message
		a.outgoing[id] = job
	}
	a.mu.Unlock()
	a.service.Mu.Lock()
	for i := range a.service.Completed {
		if a.service.Completed[i].ID == id {
			a.service.Completed[i].Message = message
		}
	}
	completed := append([]engine.JobView(nil), a.service.Completed...)
	a.service.Mu.Unlock()
	a.diskMu.Lock()
	_ = engine.AtomicJSON(filepath.Join(a.data, "incoming.json"), completed)
	a.diskMu.Unlock()
}
