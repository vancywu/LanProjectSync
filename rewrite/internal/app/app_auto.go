package app

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"lanprojectsync/internal/engine"
)

type ConflictRecord struct {
	ID          string  `json:"id"`
	Project     string  `json:"project"`
	ProjectName string  `json:"project_name"`
	Path        string  `json:"path"`
	Run         string  `json:"run"`
	Copy        string  `json:"copy"`
	Time        float64 `json:"time"`
	Size        int64   `json:"size"`
	SHA         string  `json:"sha,omitempty"`
	Restored    bool    `json:"restored,omitempty"`
}

type AutoSyncView struct {
	Project      string  `json:"project"`
	ProjectName  string  `json:"project_name"`
	Enabled      bool    `json:"enabled"`
	Watch        bool    `json:"watch"`
	Schedule     string  `json:"schedule"`
	Time         string  `json:"time"`
	Direction    string  `json:"direction"`
	Mirror       bool    `json:"mirror"`
	ConflictKeep bool    `json:"conflict_keep"`
	PeerName     string  `json:"peer_name"`
	RemoteName   string  `json:"remote_name"`
	LastRun      float64 `json:"last_run"`
	LastResult   string  `json:"last_result"`
	LastError    string  `json:"last_error"`
	NextRun      float64 `json:"next_run"`
}

func (a *App) conflictsPath() string {
	return filepath.Join(a.data, "conflicts.json")
}

func (a *App) loadConflicts() {
	raw, err := os.ReadFile(a.conflictsPath())
	if err == nil && json.Unmarshal(raw, &a.conflicts) == nil {
		return
	}
	a.conflicts = []ConflictRecord{}
}

func (a *App) saveConflicts() error {
	a.mu.Lock()
	raw, err := json.Marshal(a.conflicts)
	a.mu.Unlock()
	if err != nil {
		return err
	}
	return engine.AtomicJSON(a.conflictsPath(), json.RawMessage(raw))
}

func (a *App) autoViewsLocked(now time.Time) []AutoSyncView {
	views := make([]AutoSyncView, 0, len(a.cfg.AutoSync))
	for id, p := range a.cfg.AutoSync {
		project, ok := a.cfg.Projects[id]
		if !ok {
			continue
		}
		next := autoNextRun(p, now)
		nextRun := float64(0)
		if !next.IsZero() {
			nextRun = float64(next.Unix())
		}
		views = append(views, AutoSyncView{
			Project: id, ProjectName: project.Name, Enabled: p.Enabled, Watch: p.Watch,
			Schedule: p.Schedule, Time: p.Time, Direction: p.Direction, Mirror: p.Mirror,
			ConflictKeep: p.ConflictKeep, PeerName: p.PeerName, RemoteName: p.RemoteName, LastRun: p.LastRun,
			LastResult: p.LastResult, LastError: p.LastError,
			NextRun: nextRun,
		})
	}
	sort.Slice(views, func(i, j int) bool {
		if views[i].ProjectName == views[j].ProjectName {
			return views[i].Project < views[j].Project
		}
		return views[i].ProjectName < views[j].ProjectName
	})
	return views
}

func autoNextRun(p engine.AutoSync, now time.Time) time.Time {
	if !p.Enabled {
		return time.Time{}
	}
	last := time.Time{}
	if p.LastRun > 0 {
		last = time.Unix(0, int64(p.LastRun*1e9))
	}
	switch p.Schedule {
	case "15m":
		if last.IsZero() {
			return now
		}
		return last.Add(15 * time.Minute)
	case "1h":
		if last.IsZero() {
			return now
		}
		return last.Add(time.Hour)
	case "daily":
		clock, err := time.Parse("15:04", p.Time)
		if err != nil {
			return time.Time{}
		}
		today := time.Date(now.Year(), now.Month(), now.Day(), clock.Hour(), clock.Minute(), 0, 0, now.Location())
		if now.Before(today) && (last.IsZero() || last.Before(today)) {
			return today
		}
		if last.Before(today) && !now.Before(today) {
			return now
		}
		return today.Add(24 * time.Hour)
	}
	return time.Time{}
}

func autoDue(p engine.AutoSync, now time.Time) bool {
	if !p.Enabled || p.Schedule == "" || p.Schedule == "off" {
		return false
	}
	next := autoNextRun(p, now)
	return !next.IsZero() && !next.After(now)
}

func (a *App) autoSyncLoop(ctx context.Context) {
	a.refreshAutoWatchers()
	ticker := time.NewTicker(20 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			a.maybeScheduledSync()
		}
	}
}

func (a *App) maybeScheduledSync() {
	a.mu.Lock()
	busy := a.busy
	a.mu.Unlock()
	if busy || a.hasActiveJobs() {
		return
	}
	now := time.Now()
	a.service.Mu.Lock()
	due := ""
	for id, p := range a.cfg.AutoSync {
		if autoDue(p, now) {
			due = id
			break
		}
	}
	a.service.Mu.Unlock()
	if due != "" {
		a.startAutoSync(due, "定时")
	}
}

func (a *App) saveAutoSync(cmd Command) error {
	schedule := strings.TrimSpace(cmd.AutoSchedule)
	if schedule != "" && schedule != "off" && schedule != "15m" && schedule != "1h" && schedule != "daily" {
		return fmt.Errorf("自动同步频率无效")
	}
	if schedule == "daily" {
		if _, err := time.Parse("15:04", cmd.AutoTime); err != nil {
			return fmt.Errorf("每日同步时间无效")
		}
	}
	if cmd.AutoEnabled && (schedule == "" || schedule == "off") && !cmd.AutoWatch {
		return fmt.Errorf("请选择定时频率，或启用“目录变化时同步”")
	}
	direction := cmd.AutoDirection
	if direction != "pull" && direction != "both" {
		direction = "push"
	}
	a.mu.Lock()
	peer, address := a.peer, a.address
	a.mu.Unlock()
	if peer == nil || address == "" {
		return fmt.Errorf("请先连接另一台设备再设置自动同步")
	}
	remoteName := ""
	for _, project := range peer.Projects {
		if project.ID == cmd.Remote {
			remoteName = project.Name
			break
		}
	}
	if remoteName == "" {
		return fmt.Errorf("对端项目不存在")
	}
	a.service.Mu.Lock()
	project, ok := a.cfg.Projects[cmd.Project]
	if !ok {
		a.service.Mu.Unlock()
		return fmt.Errorf("项目不存在")
	}
	old := a.cfg.AutoSync[cmd.Project]
	profile := engine.AutoSync{
		Enabled: cmd.AutoEnabled, Watch: cmd.AutoWatch, Schedule: schedule, Time: cmd.AutoTime,
		Direction: direction, Mirror: false, PeerID: peer.ID, PeerName: peer.Name,
		PeerAddress: address, RemoteID: cmd.Remote, RemoteName: remoteName,
		ConflictKeep: cmd.AutoConflictKeep,
	}
	if old.Enabled {
		profile.LastRun, profile.LastSuccess, profile.LastResult, profile.LastError = old.LastRun, old.LastSuccess, old.LastResult, old.LastError
	}
	a.cfg.AutoSync[cmd.Project] = profile
	err := a.save()
	a.service.Mu.Unlock()
	if err != nil {
		return err
	}
	a.refreshAutoWatchers()
	a.Log(fmt.Sprintf("已保存自动同步：%s → %s（%s）", project.Name, remoteName, direction))
	a.changed()
	return nil
}

func (a *App) removeAutoSync(projectID string) error {
	a.service.Mu.Lock()
	delete(a.cfg.AutoSync, projectID)
	err := a.save()
	a.service.Mu.Unlock()
	a.removeAutoBaseline(projectID)
	a.refreshAutoWatchers()
	a.changed()
	return err
}

func (a *App) refreshAutoWatchers() {
	if a.task == nil {
		return
	}
	type watchTarget struct {
		project string
		root    string
	}
	desired := map[string]watchTarget{}
	a.service.Mu.Lock()
	for id, p := range a.cfg.AutoSync {
		if !p.Enabled || !p.Watch {
			continue
		}
		if project, ok := a.cfg.Projects[id]; ok {
			desired[id] = watchTarget{project: id, root: project.Path}
		}
	}
	a.service.Mu.Unlock()
	a.autoMu.Lock()
	for id, cancel := range a.autoWatchers {
		if _, ok := desired[id]; !ok {
			cancel()
			delete(a.autoWatchers, id)
		}
	}
	for id, target := range desired {
		if _, exists := a.autoWatchers[id]; exists {
			continue
		}
		ctx, cancel := context.WithCancel(a.task)
		a.autoWatchers[id] = cancel
		go func(id, root string) {
			err := engine.WatchDirectoryWait(ctx, root, func() { a.autoChanged(id) })
			if err != nil && ctx.Err() == nil {
				a.Log("目录监听停止：" + err.Error())
			}
		}(id, target.root)
	}
	a.autoMu.Unlock()
}

func (a *App) autoChanged(projectID string) {
	if a.task == nil || a.task.Err() != nil {
		return
	}
	a.service.Mu.Lock()
	profile, ok := a.cfg.AutoSync[projectID]
	a.service.Mu.Unlock()
	if !ok || !profile.Enabled || !profile.Watch {
		return
	}
	a.mu.Lock()
	busy := a.busy
	a.mu.Unlock()
	a.autoMu.Lock()
	suppressed := time.Now().Before(a.autoSuppress[projectID])
	if suppressed || a.autoRunning || busy {
		a.autoMu.Unlock()
		a.scheduleAutoRetry(projectID)
		return
	}
	if timer := a.autoPending[projectID]; timer != nil {
		timer.Stop()
	}
	a.autoPending[projectID] = time.AfterFunc(2*time.Second, func() {
		a.autoMu.Lock()
		delete(a.autoPending, projectID)
		a.autoMu.Unlock()
		a.startAutoSync(projectID, "目录变化")
	})
	a.autoMu.Unlock()
}

func (a *App) scheduleAutoRetry(projectID string) {
	a.autoMu.Lock()
	if a.autoPending[projectID] != nil {
		a.autoMu.Unlock()
		return
	}
	delay := autoRetryDelay(time.Now(), a.autoSuppress[projectID])
	a.autoPending[projectID] = time.AfterFunc(delay, func() {
		a.autoMu.Lock()
		delete(a.autoPending, projectID)
		suppressed := time.Now().Before(a.autoSuppress[projectID])
		a.autoMu.Unlock()
		if suppressed {
			a.scheduleAutoRetry(projectID)
			return
		}
		a.startAutoSync(projectID, "目录变化")
	})
	a.autoMu.Unlock()
}

func autoRetryDelay(now, suppressUntil time.Time) time.Duration {
	if remaining := suppressUntil.Sub(now); remaining > 0 {
		return remaining
	}
	return 12 * time.Second
}

func (a *App) startAutoSync(projectID, reason string) {
	if a.task == nil || a.task.Err() != nil {
		return
	}
	a.service.Mu.Lock()
	profile, ok := a.cfg.AutoSync[projectID]
	project, hasProject := a.cfg.Projects[projectID]
	a.service.Mu.Unlock()
	if !ok || !hasProject || (!profile.Enabled && reason != "手动") {
		return
	}
	if reason == "目录变化" {
		a.autoMu.Lock()
		suppressed := time.Now().Before(a.autoSuppress[projectID])
		a.autoMu.Unlock()
		if suppressed {
			a.scheduleAutoRetry(projectID)
			return
		}
	}
	if reason != "手动" && hasRetryForRoot(a.data, project.Path) {
		a.autoMu.Lock()
		a.autoSuppress[projectID] = time.Now().Add(25 * time.Second)
		a.autoMu.Unlock()
		a.service.Mu.Lock()
		if p, ok := a.cfg.AutoSync[projectID]; ok {
			p.LastRun = float64(time.Now().Unix())
			p.LastResult = reason + " · 有未应用文件待重试"
			p.LastError = ""
			a.cfg.AutoSync[projectID] = p
			a.save()
		}
		a.service.Mu.Unlock()
		a.changed()
		return
	}
	a.mu.Lock()
	busy := a.busy
	a.mu.Unlock()
	if busy || a.hasActiveJobs() {
		// A running transfer will include current file changes in its scan only
		// if it starts now; retry after it finishes instead of dropping the
		// watcher notification.
		a.scheduleAutoRetry(projectID)
		return
	}
	a.autoMu.Lock()
	if a.autoRunning {
		a.autoMu.Unlock()
		// Another project's auto-sync is in flight. Defer this one instead of
		// dropping the notification, so its change is not lost.
		a.scheduleAutoRetry(projectID)
		return
	}
	a.autoRunning = true
	a.autoMu.Unlock()
	go func() {
		err := a.runTask("自动同步："+project.Name, func(ctx context.Context) error {
			return a.runAutoProfile(ctx, projectID, reason == "手动")
		})
		a.autoMu.Lock()
		a.autoRunning = false
		a.autoSuppress[projectID] = time.Now().Add(25 * time.Second)
		a.autoMu.Unlock()
		result := "已完成"
		if err != nil {
			result = "失败"
		}
		a.service.Mu.Lock()
		if p, ok := a.cfg.AutoSync[projectID]; ok {
			p.LastRun = float64(time.Now().Unix())
			p.LastResult = reason + " · " + result
			p.LastError = ""
			if err == nil {
				p.LastSuccess = p.LastRun
			} else {
				p.LastError = err.Error()
			}
			a.cfg.AutoSync[projectID] = p
			a.save()
		}
		a.service.Mu.Unlock()
		if err != nil {
			a.Log("自动同步失败：" + err.Error())
		} else {
			a.Log("自动同步完成：" + project.Name)
		}
		a.changed()
	}()
}

func (a *App) ensureAutoPeer(ctx context.Context, profile engine.AutoSync) error {
	a.mu.Lock()
	peer, client := a.peer, a.client
	a.mu.Unlock()
	if client != nil && peer != nil && (profile.PeerID == "" || peer.ID == profile.PeerID) {
		return nil
	}
	address := ""
	if profile.PeerID != "" {
		a.service.Mu.Lock()
		for _, candidate := range a.service.Peers {
			if candidate.ID == profile.PeerID && candidate.Address != "" {
				address = candidate.Address
				break
			}
		}
		a.service.Mu.Unlock()
	}
	if address == "" {
		address = profile.PeerAddress
	}
	if address == "" {
		return fmt.Errorf("找不到自动同步设备地址")
	}
	if client != nil {
		a.disconnectCurrent(false)
	}
	return a.connect(ctx, address, false, "")
}

func (a *App) runAutoProfile(ctx context.Context, projectID string, force bool) error {
	a.service.Mu.Lock()
	profile, ok := a.cfg.AutoSync[projectID]
	project, hasProject := a.cfg.Projects[projectID]
	a.service.Mu.Unlock()
	if !ok || !hasProject || (!profile.Enabled && !force) {
		return nil
	}
	if err := a.ensureAutoPeer(ctx, profile); err != nil {
		return err
	}
	a.mu.Lock()
	peer := a.peer
	a.mu.Unlock()
	if peer == nil {
		return fmt.Errorf("设备未连接")
	}
	found := false
	for _, remote := range peer.Projects {
		if remote.ID == profile.RemoteID {
			found = true
			break
		}
	}
	if !found {
		return fmt.Errorf("对端项目不存在")
	}
	if profile.Direction == "both" {
		// Pull first so no local-only file is lost; then push local-only work.
		if err := a.autoPass(ctx, projectID, project.Path, profile, "pull", true); err != nil {
			return err
		}
		if err := a.autoPass(ctx, projectID, project.Path, profile, "push", false); err != nil {
			return err
		}
		a.saveAutoBaseline(ctx, projectID, project.Path, project.Excludes)
		return nil
	}
	if err := a.autoPass(ctx, projectID, project.Path, profile, profile.Direction, profile.Direction == "pull"); err != nil {
		return err
	}
	a.saveAutoBaseline(ctx, projectID, project.Path, project.Excludes)
	return nil
}

func (a *App) autoPass(ctx context.Context, projectID, projectPath string, profile engine.AutoSync, direction string, conflicts bool) error {
	cmd := Command{Kind: "project", Project: projectID, Remote: profile.RemoteID, Direction: direction, Mirror: profile.Mirror, Selections: []string{""}}
	if err := a.prepare(ctx, cmd); err != nil {
		return err
	}
	a.mu.Lock()
	preview := a.preview
	a.mu.Unlock()
	if preview == nil || len(preview.Plan.Actions) == 0 {
		return nil
	}
	if conflicts && profile.ConflictKeep {
		if _, err := a.recordPullConflicts(ctx, projectPath, profile.PeerName, preview.Plan, profile.LastSuccess); err != nil {
			return err
		}
	}
	return a.submit(ctx, preview.ID)
}

func profileEnabled(a *App, projectID string) bool {
	a.service.Mu.Lock()
	defer a.service.Mu.Unlock()
	p, ok := a.cfg.AutoSync[projectID]
	return ok && p.Enabled
}

func profileConfigured(a *App, projectID string) bool {
	a.service.Mu.Lock()
	defer a.service.Mu.Unlock()
	_, ok := a.cfg.AutoSync[projectID]
	return ok
}

func (a *App) hasActiveJobs() bool {
	a.service.Mu.Lock()
	defer a.service.Mu.Unlock()
	for _, job := range a.service.Jobs {
		if !engine.Terminal(job.State) {
			return true
		}
	}
	return false
}

func autoProjectID(a *App, root string) string {
	a.service.Mu.Lock()
	defer a.service.Mu.Unlock()
	for id, p := range a.cfg.Projects {
		if engine.SameRoot(p.Path, root) {
			return id
		}
	}
	return ""
}

func (a *App) recordPullConflicts(ctx context.Context, projectRoot, peerName string, plan engine.Plan, lastRun float64) (int, error) {
	run := time.Now().Format("20060102-150405") + "-" + engine.ID()[:8]
	copyRoot := filepath.Join(projectRoot, ".lps-conflicts", run)
	projectID := autoProjectID(a, projectRoot)
	projectName := ""
	a.service.Mu.Lock()
	if project, ok := a.cfg.Projects[projectID]; ok {
		projectName = project.Name
	}
	a.service.Mu.Unlock()
	// A completed previous run is a lightweight baseline. Files whose mtime is
	// older than that run were already synchronized then, so a remote-only
	// change is not a conflict. Files changed since the last run are the ones
	// that deserve a keep-both copy. First run (lastRun == 0) is conservative.
	baselineMap := a.loadAutoBaseline(projectID)
	baseline := time.Time{}
	if lastRun > 0 {
		baseline = time.Unix(0, int64(lastRun*1e9)).Add(2 * time.Second)
	}
	copied := 0
	seen := map[string]bool{}
	var records []ConflictRecord
	for _, action := range plan.Actions {
		if action.Op != "copy" || action.Before == nil || action.After == nil ||
			action.Before.Kind != "file" || action.After.Kind != "file" || seen[action.Path] {
			continue
		}
		seen[action.Path] = true
		if base, hasBase := baselineMap[action.Path]; hasBase {
			if matchesBaseline(*action.Before, base) {
				continue
			}
		} else if !baseline.IsZero() && action.Before.MTime > 0 && time.Unix(0, action.Before.MTime).Before(baseline) {
			continue
		}
		if err := engine.CopyConflictFile(ctx, projectRoot, copyRoot, action.Path); err != nil {
			return copied, fmt.Errorf("保存冲突副本失败：%s: %w", action.Path, err)
		}
		copied++
		records = append(records, ConflictRecord{
			ID: engine.ID(), Project: projectID, ProjectName: projectName, Path: action.Path, Run: run,
			Copy: path.Join(".lps-conflicts", run, action.Path), Time: engine.Now(),
			Size: action.Before.Size, SHA: action.Before.Hash(),
		})
	}
	if copied == 0 {
		return 0, nil
	}
	a.mu.Lock()
	a.conflicts = append(a.conflicts, records...)
	a.mu.Unlock()
	if err := a.saveConflicts(); err != nil {
		return copied, err
	}
	label := "冲突副本"
	if peerName != "" {
		label = "来自 " + peerName + " 的覆盖前副本"
	}
	a.Log(fmt.Sprintf("双向同步保留了 %d 个%s", copied, label))
	return copied, nil
}

func (a *App) restoreConflict(ctx context.Context, id string) error {
	a.mu.Lock()
	var record ConflictRecord
	found := false
	for _, item := range a.conflicts {
		if item.ID == id && !item.Restored {
			record = item
			found = true
			break
		}
	}
	a.mu.Unlock()
	if !found {
		return fmt.Errorf("冲突记录不存在")
	}
	a.service.Mu.Lock()
	project, ok := a.cfg.Projects[record.Project]
	a.service.Mu.Unlock()
	if !ok {
		return fmt.Errorf("项目不存在")
	}
	release, err := a.lockProjectRoot(project.Path)
	if err != nil {
		return err
	}
	defer release()
	copyRoot := filepath.Join(project.Path, ".lps-conflicts", record.Run)
	if err := engine.RestoreConflictFile(ctx, project.Path, copyRoot, record.Path); err != nil {
		return err
	}
	a.mu.Lock()
	for i := range a.conflicts {
		if a.conflicts[i].ID == id {
			a.conflicts[i].Restored = true
		}
	}
	a.mu.Unlock()
	_ = a.saveConflicts()
	a.Log("已恢复冲突副本：" + record.Path)
	a.changed()
	return nil
}

func (a *App) clearConflictHistory() error {
	a.mu.Lock()
	a.conflicts = []ConflictRecord{}
	a.mu.Unlock()
	if err := a.saveConflicts(); err != nil {
		return err
	}
	a.changed()
	return nil
}

func hasRetryForRoot(data, root string) bool {
	root = filepath.Clean(root)
	for _, retry := range engine.ListRetryViews(data) {
		if strings.EqualFold(filepath.Clean(retry.Root), root) {
			return true
		}
	}
	return false
}
