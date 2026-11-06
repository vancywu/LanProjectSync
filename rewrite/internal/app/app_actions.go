package app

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
	Campus                          *campus.Command `json:"campus,omitempty"`
	AuthorizeSync                   bool            `json:"authorize_sync"`
	Action                          string          `json:"action"`
	Address                         string          `json:"address"`
	ID                              string          `json:"id"`
	Kind                            string          `json:"kind"`
	Project                         string          `json:"project"`
	Remote                          string          `json:"remote"`
	Direction                       string          `json:"direction"`
	Mirror                          bool            `json:"mirror"`
	Snapshot                        bool            `json:"snapshot"`
	Selections                      []string        `json:"selections"`
	Exclusions                      []string        `json:"exclusions,omitempty"`
	Reuse                           bool            `json:"reuse"`
	Path                            string          `json:"path"`
	Name                            string          `json:"name"`
	Code                            string          `json:"code"`
	Parallel                        int             `json:"parallel"`
	BackupEnabled                   bool            `json:"backup_enabled"`
	FullCheck                       bool            `json:"full_check"`
	SnapshotEnabled                 bool            `json:"snapshot_enabled"`
	ResumeEnabled                   bool            `json:"resume_enabled"`
	Port                            int             `json:"port"`
	LANEnabled                      bool            `json:"lan_enabled"`
	AyakaleafBackgroundCheckEnabled bool            `json:"background_check_enabled"`
	NetBirdManagementURL            string          `json:"netbird_management_url"`
	NetBirdDeviceName               string          `json:"netbird_device_name"`
	NetBirdSetupKey                 string          `json:"netbird_setup_key"`
	Rules                           []string        `json:"rules"`
	FileWrite                       *bool           `json:"file_write,omitempty"`
	AutoCheck                       bool            `json:"auto_check"`
	AutoDownload                    bool            `json:"auto_download"`
	AutoEnabled                     bool            `json:"auto_enabled"`
	AutoWatch                       bool            `json:"auto_watch"`
	AutoSchedule                    string          `json:"auto_schedule"`
	AutoTime                        string          `json:"auto_time"`
	AutoDirection                   string          `json:"auto_direction"`
	AutoConflictKeep                bool            `json:"auto_conflict_keep"`
}

func (a *App) Action(cmd Command) error {
	if handler, ok := a.actions()[cmd.Action]; ok {
		return handler(cmd)
	}
	return fmt.Errorf("操作无效")
}

// actions 是 Action 的命令表：新增命令只要在表里加一行、再写一个方法，
// 不用在几百行的 switch 里找插入位置，也不会因为分支顺序不同让相近命令
// 的行为悄悄分叉。表外的命令一律按无效处理。
func (a *App) actions() map[string]func(Command) error {
	return map[string]func(Command) error{
		"network":                      a.actionNetwork,
		"netbird-start":                a.actionNetBirdStart,
		"netbird-stop":                 a.actionNetBirdStop,
		"netbird-refresh":              a.actionNetBirdRefresh,
		"netbird-clear-identity":       a.actionNetBirdClearIdentity,
		"ayakaleaf-refresh":            a.actionAyakaleafRefresh,
		"ayakaleaf-background-check":   a.actionAyakaleafBackgroundCheck,
		"ayakaleaf-clean-cache":        a.actionAyakaleafCleanCache,
		"ayakaleaf-install-docker":     a.actionAyakaleafInstallDocker,
		"ayakaleaf-uninstall-docker":   a.actionAyakaleafUninstallDocker,
		"ayakaleaf-uninstall-wsl":      a.actionAyakaleafUninstallWSL,
		"ayakaleaf-uninstall-complete": a.actionAyakaleafUninstallComplete,
		"ayakaleaf-pull-tex-images":    a.actionAyakaleafPullTexImages,
		"ayakaleaf-install":            a.actionAyakaleafInstall,
		"ayakaleaf-start":              a.actionAyakaleafStart,
		"ayakaleaf-stop":               a.actionAyakaleafStop,
		"ayakaleaf-open":               a.actionAyakaleafOpen,
		"ayakaleaf-check-updates":      a.actionAyakaleafCheckUpdates,
		"ayakaleaf-update":             a.actionAyakaleafUpdate,
		"ayakaleaf-lan-access":         a.actionAyakaleafLANAccess,
		"ayakaleaf-backup":             a.actionAyakaleafBackup,
		"ayakaleaf-restore":            a.actionAyakaleafRestore,
		"ayakaleaf-logs":               a.actionAyakaleafLogs,
		"ayakaleaf-clear-dependencies": a.actionAyakaleafClearDependencies,
		"ayakaleaf-clear-images":       a.actionAyakaleafClearImages,
		"revoke-sync-authorization":    a.actionRevokeSyncAuthorization,
		"check-updates":                a.actionCheckUpdates,
		"download-update":              a.actionDownloadUpdate,
		"use-gitee-update":             a.actionUseGiteeUpdate,
		"cancel-update":                a.actionCancelUpdate,
		"update-preferences":           a.actionUpdatePreferences,
		"install-update":               a.actionInstallUpdate,
		"cancel":                       a.actionCancel,
		"reject":                       a.actionRejectJob,
		"cancel-job":                   a.actionRejectJob,
		"pause-job":                    a.actionPauseResumeJob,
		"resume-job":                   a.actionPauseResumeJob,
		"pause-transfer":               a.actionPauseResumeTransfer,
		"resume-transfer":              a.actionPauseResumeTransfer,
		"cancel-transfer":              a.actionCancelTransfer,
		"cancel-pairing":               a.actionCancelPairing,
		"pair-connect":                 a.actionPairConnect,
		"connect":                      a.actionConnect,
		"disconnect":                   a.actionDisconnect,
		"forget-peer":                  a.actionForgetPeer,
		"prepare":                      a.actionPrepare,
		"auto-sync-settings":           a.actionAutoSyncSettings,
		"auto-sync-remove":             a.actionAutoSyncRemove,
		"auto-sync-run":                a.actionAutoSyncRun,
		"conflict-restore":             a.actionConflictRestore,
		"conflict-clear":               a.actionConflictClear,
		"discard-snapshot":             a.actionDiscardSnapshot,
		"discard-stale-snapshots":      a.actionDiscardStaleSnapshots,
		"resume-transfer-session":      a.actionResumeTransferSession,
		"discard-transfer-session":     a.actionDiscardTransferSession,
		"retry-failed":                 a.actionRetryFailed,
		"discard-failed":               a.actionDiscardFailed,
		"send":                         a.actionSend,
		"approve":                      a.actionApprove,
		"add-project":                  a.actionAddProject,
		"favorite":                     a.actionFavorite,
		"clear-logs":                   a.actionClearLogs,
		"clear-history":                a.actionClearHistory,
		"settings":                     a.actionManageProject,
		"remove-project":               a.actionManageProject,
		"project-settings":             a.actionManageProject,
		"clear-backups":                a.actionManageProject,
		"restore":                      a.actionManageProject,
		"reset-data":                   a.actionManageProject,
		"quit":                         a.actionQuit,
		"copy-code":                    a.actionCopyCode,
		"open-browser":                 a.actionOpenBrowser,
	}
}

func (a *App) actionNetBirdStart(cmd Command) error {
	if a.netbird == nil {
		return fmt.Errorf("异地组网模块尚未初始化")
	}
	return a.background("正在连接异地组网", func(ctx context.Context) error {
		a.mu.Lock()
		service := a.service
		a.mu.Unlock()
		if service == nil {
			return fmt.Errorf("同步服务尚未就绪")
		}
		return a.netbird.Start(ctx, cmd.NetBirdManagementURL, cmd.NetBirdDeviceName, cmd.NetBirdSetupKey, service.Port(), service.ServeOverlay)
	})
}

func (a *App) actionNetBirdStop(Command) error {
	if a.netbird == nil {
		return nil
	}
	a.disconnectOverlayPeers()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return a.netbird.Stop(ctx)
}

func (a *App) actionNetBirdClearIdentity(Command) error {
	if a.netbird == nil {
		return nil
	}
	if err := a.netbird.ClearIdentity(); err != nil {
		return err
	}
	a.changed()
	return nil
}

func (a *App) actionNetBirdRefresh(Command) error {
	if a.netbird == nil {
		return fmt.Errorf("异地组网模块尚未初始化")
	}
	return a.netbird.Refresh()
}

func (a *App) rebindNetBird(service *engine.Service) {
	if a.netbird == nil || service == nil {
		return
	}
	if err := a.netbird.Rebind(service.Port(), service.ServeOverlay); err != nil {
		a.Log("异地组网同步入口重建失败：" + err.Error())
	}
}

// network
func (a *App) actionNetwork(cmd Command) error {
	if cmd.Campus == nil {
		return fmt.Errorf("网络操作无效")
	}
	err := a.networkAuth.Action(*cmd.Campus)
	a.changed()
	return err
}

// revoke-sync-authorization
func (a *App) actionRevokeSyncAuthorization(cmd Command) error {
	err := a.service.RevokeSyncAuthorization(cmd.ID)
	a.changed()
	return err
}

// check-updates
func (a *App) actionCheckUpdates(cmd Command) error {
	go func() { _ = a.updates.Check(a.task) }()
	return nil
}

// download-update
func (a *App) actionDownloadUpdate(cmd Command) error {
	return a.updates.Download(a.task)
}

// use-gitee-update
func (a *App) actionUseGiteeUpdate(cmd Command) error {
	return a.updates.UseGitee(a.task)
}

// cancel-update
func (a *App) actionCancelUpdate(cmd Command) error {
	a.updates.Cancel()
	return nil
}

// update-preferences
func (a *App) actionUpdatePreferences(cmd Command) error {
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
}

// install-update
func (a *App) actionInstallUpdate(cmd Command) error {
	for _, session := range a.terminals.Local().Sessions {
		if session.State == "running" {
			return fmt.Errorf("请先结束本机托管的终端再安装更新")
		}
	}
	if err := a.idle(); err != nil {
		return err
	}
	path, artifact, err := a.updates.ReadyArtifact()
	if err != nil {
		return err
	}
	updatesDir := filepath.Join(a.data, "updates")
	if err := os.MkdirAll(updatesDir, 0700); err != nil {
		return err
	}
	manifestPath := filepath.Join(updatesDir, "update-manifest.json")
	if err := os.WriteFile(manifestPath, artifact.Envelope, 0600); err != nil {
		return fmt.Errorf("保存已验签的更新清单失败：%w", err)
	}
	if err := updater.LaunchInstall(path, artifact.Manifest.SHA256, a.data, os.Getpid(), manifestPath); err != nil {
		return err
	}
	if a.ctx != nil {
		wr.Quit(a.ctx)
	} else {
		a.stop()
	}
	return nil
}

// cancel
func (a *App) actionCancel(cmd Command) error {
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
}

// reject / cancel-job
func (a *App) actionRejectJob(cmd Command) error {
	a.service.Cancel(cmd.ID, cmd.Action == "reject")
	return nil
}

// pause-job / resume-job
func (a *App) actionPauseResumeJob(cmd Command) error {
	pause := cmd.Action == "pause-job"
	if err := a.service.SetPaused(cmd.ID, a.cfg.ID, "", pause); err != nil {
		return err
	}
	return nil
}

// pause-transfer / resume-transfer
func (a *App) actionPauseResumeTransfer(cmd Command) error {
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
}

// cancel-transfer
func (a *App) actionCancelTransfer(cmd Command) error {
	a.mu.Lock()
	cancel := a.cancel
	a.mu.Unlock()
	if cancel == nil {
		return fmt.Errorf("当前没有进行中的传输")
	}
	cancel()
	return nil
}

// cancel-pairing
func (a *App) actionCancelPairing(cmd Command) error {
	a.mu.Lock()
	a.pairing = nil
	if !a.busy {
		a.errorText = ""
	}
	a.mu.Unlock()
	a.changed()
	return nil
}

// pair-connect
func (a *App) actionPairConnect(cmd Command) error {
	if err := a.idle(); err != nil {
		return err
	}
	return a.background("正在配对设备", func(ctx context.Context) error { return a.pairConnect(ctx, cmd) })
}

// connect
func (a *App) actionConnect(cmd Command) error {
	return a.background("正在连接设备", func(ctx context.Context) error { return a.connect(ctx, cmd.Address, true, "") })
}

// forget-peer clears a saved certificate pin and device record. It is the
// recovery path when a peer reinstall legitimately changes its certificate.
func (a *App) actionForgetPeer(cmd Command) error {
	address := strings.TrimSpace(cmd.Address)
	if address == "" {
		return fmt.Errorf("请选择设备")
	}
	a.disconnectHost(address)
	a.service.Mu.Lock()
	id := a.cfg.DeviceIDs[address]
	delete(a.cfg.PeerPins, address)
	if id != "" {
		delete(a.cfg.PeerPins, "id:"+id)
		delete(a.service.Peers, id)
	}
	delete(a.cfg.DeviceIDs, address)
	delete(a.cfg.DeviceNames, address)
	kept := a.cfg.Peers[:0]
	for _, value := range a.cfg.Peers {
		if value != address {
			kept = append(kept, value)
		}
	}
	a.cfg.Peers = kept
	err := a.save()
	a.service.Mu.Unlock()
	a.dropTerminalPeers(address, id)
	if err != nil {
		return err
	}
	a.changed()
	return nil
}

// disconnect
func (a *App) actionDisconnect(cmd Command) error {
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
}

// prepare
func (a *App) actionPrepare(cmd Command) error {
	return a.background("正在检查文件", func(ctx context.Context) error { return a.prepare(ctx, cmd) })
}

// auto-sync-settings
func (a *App) actionAutoSyncSettings(cmd Command) error {
	if err := a.idle(); err != nil {
		return err
	}
	return a.saveAutoSync(cmd)
}

// auto-sync-remove
func (a *App) actionAutoSyncRemove(cmd Command) error {
	if err := a.idle(); err != nil {
		return err
	}
	return a.removeAutoSync(cmd.Project)
}

// auto-sync-run
func (a *App) actionAutoSyncRun(cmd Command) error {
	if profileConfigured(a, cmd.Project) {
		a.startAutoSync(cmd.Project, "手动")
		return nil
	}
	return fmt.Errorf("请先保存自动同步设置")
}

// conflict-restore
func (a *App) actionConflictRestore(cmd Command) error {
	return a.background("正在恢复冲突版本", func(ctx context.Context) error { return a.restoreConflict(ctx, cmd.ID) })
}

// conflict-clear
func (a *App) actionConflictClear(cmd Command) error {
	return a.clearConflictHistory()
}

// discard-snapshot
func (a *App) actionDiscardSnapshot(cmd Command) error {
	if cmd.ID != "" {
		if err := a.discardSnapshotID(cmd.ID); err != nil {
			return err
		}
	} else if err := a.discardSnapshot(); err != nil {
		return err
	}
	a.mu.Lock()
	a.preview = nil
	a.message = "已删除传输前暂存副本"
	a.mu.Unlock()
	a.changed()
	return nil
}

// discard-stale-snapshots
func (a *App) actionDiscardStaleSnapshots(cmd Command) error {
	if e := a.idle(); e != nil {
		return e
	}
	return a.background("正在清理过期快照", a.discardStaleSnapshots)
}

// resume-transfer-session
func (a *App) actionResumeTransferSession(cmd Command) error {
	if !a.cfg.ResumeEnabled {
		return fmt.Errorf("断点续传已在设置中关闭")
	}
	if e := a.idle(); e != nil {
		return e
	}
	return a.background("正在继续传输", func(ctx context.Context) error { return a.resumeTransfer(ctx, cmd.ID) })
}

// discard-transfer-session
func (a *App) actionDiscardTransferSession(cmd Command) error {
	if e := a.idle(); e != nil {
		return e
	}
	return a.background("正在放弃续传", func(ctx context.Context) error { return a.discardTransferSession(ctx, cmd.ID) })
}

// retry-failed
func (a *App) actionRetryFailed(cmd Command) error {
	if e := a.idle(); e != nil {
		return e
	}
	return a.background("正在重试未应用文件", func(ctx context.Context) error { return a.retryFailed(ctx, cmd.ID) })
}

// discard-failed
func (a *App) actionDiscardFailed(cmd Command) error {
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
}

// send
func (a *App) actionSend(cmd Command) error {
	return a.background("正在申请批准", func(ctx context.Context) error { return a.submit(ctx, cmd.ID) })
}

// approve
func (a *App) actionApprove(cmd Command) error {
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
}

// add-project
func (a *App) actionAddProject(cmd Command) error {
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
}

// favorite
func (a *App) actionFavorite(cmd Command) error {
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
}

// clear-logs
func (a *App) actionClearLogs(cmd Command) error {
	// Log cleanup is a small local operation and is safe during transfers;
	// Log and cleanup serialize through diskMu.
	return a.manage(context.Background(), cmd)
}

// clear-history
func (a *App) actionClearHistory(cmd Command) error {
	// Only terminal transfer records are removed; active jobs, projects,
	// backups, and logs are untouched.
	return a.manage(context.Background(), cmd)
}

// settings / remove-project / project-settings / clear-backups / restore / reset-data
func (a *App) actionManageProject(cmd Command) error {
	if e := a.idle(); e != nil {
		return e
	}
	return a.background("正在处理", func(ctx context.Context) error { return a.manage(ctx, cmd) })
}

// quit
func (a *App) actionQuit(cmd Command) error {
	if e := a.idle(); e != nil {
		return e
	}
	if a.ctx != nil {
		wr.Quit(a.ctx)
	} else {
		a.stop()
	}
	return nil
}

// copy-code
func (a *App) actionCopyCode(cmd Command) error {
	if a.ctx == nil {
		return fmt.Errorf("复制失败，请手动复制")
	}
	a.service.Mu.Lock()
	code := a.cfg.Code
	a.service.Mu.Unlock()
	return wr.ClipboardSetText(a.ctx, code)
}

// open-browser
func (a *App) actionOpenBrowser(cmd Command) error {
	return a.OpenBrowser()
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

// validatePairingCode 校验用户自定义的配对码。
//
// 配对码是局域网里唯一的口令：短码（比如 6 位数字）在可信网络里也许够用，
// 但一旦有人能连上端口，几千次尝试就能撞开。这里只拦"改成新短码"，
// 不动已经在用的旧值；留空则交给引擎自动生成。
func validatePairingCode(next, current string) error {
	if next == "" || next == current {
		return nil
	}
	if len(next) < 16 {
		return fmt.Errorf("配对码至少 16 个字符，当前只有 %d 个；留空可自动生成 32 位随机配对码", len(next))
	}
	return nil
}

// manage 处理“项目管理”类动作：它们都需要串行化，并且大多要在后台执行。
// 表外命令按无效处理，与 Action 的约定一致。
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
