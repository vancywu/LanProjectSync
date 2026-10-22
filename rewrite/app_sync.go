package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	wr "github.com/wailsapp/wails/v2/pkg/runtime"

	"lanprojectsync/internal/engine"
	"lanprojectsync/internal/terminal"
)

func (a *App) Pick(kind string) (string, error) {
	if a.ctx == nil {
		return "", fmt.Errorf("请从桌面打开网页版以选择文件")
	}
	if kind == "file" {
		return wr.OpenFileDialog(a.ctx, wr.OpenDialogOptions{Title: "选择文件"})
	}
	return wr.OpenDirectoryDialog(a.ctx, wr.OpenDialogOptions{Title: "选择文件夹", CanCreateDirectories: true})
}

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
	return err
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

func (a *App) prepare(ctx context.Context, cmd Command) error {
	a.mu.Lock()
	client, peer := a.client, a.peer
	a.mu.Unlock()
	if client == nil || peer == nil {
		return fmt.Errorf("请先连接设备")
	}
	report, finish := a.relay(ctx, client, "walk", false)
	defer finish()
	kind := cmd.Kind
	if kind == "" {
		kind = "project"
	}
	direction := cmd.Direction
	if direction == "" {
		direction = "push"
	}
	if direction != "push" && direction != "pull" {
		return fmt.Errorf("同步方向无效")
	}
	if cmd.Snapshot && kind != "project" {
		return fmt.Errorf("一致性快照仅支持项目同步")
	}
	if err := a.discardSnapshot(); err != nil {
		return err
	}
	var pendingSnapshot *engine.VSSSnapshot
	var pendingRemoteSnapshot string
	defer func() {
		// If scanning or planning failed, do not leave an unreferenced shadow.
		if pendingSnapshot != nil {
			_ = engine.DeleteVSSSnapshot(pendingSnapshot.ID)
		}
		if pendingRemoteSnapshot != "" {
			q, cn := context.WithTimeout(context.Background(), 8*time.Second)
			_ = client.DeleteSourceSnapshot(q, pendingRemoteSnapshot)
			cn()
		}
	}()
	p := &Preview{ID: engine.ID(), Kind: kind, PID: cmd.Project, RID: cmd.Remote, Direction: direction, Client: client}
	var source, target engine.Manifest
	var sourceSkipped, targetSkipped []string
	var e error
	warnings := []string{}
	if kind == "file" || kind == "directory" {
		selected := cmd.Path
		if selected == "" {
			selected, e = a.Pick(kind)
			if e != nil {
				return e
			}
		}
		if selected == "" {
			return nil
		}
		selected, e = filepath.Abs(selected)
		if e != nil {
			return e
		}
		if a.overlapsData(selected) {
			return fmt.Errorf("请选择软件数据目录以外的内容")
		}
		name := filepath.Base(selected)
		if _, e = engine.Relative(name); e != nil {
			return e
		}
		p.SourcePath = selected
		p.Name = name
		p.Project = engine.Project{Path: filepath.Dir(selected), Excludes: []string{}}
		p.Direction = "push"
		p.PID = ""
		p.RID = ""
		if kind == "file" {
			fi, e := os.Stat(selected)
			if e != nil {
				return e
			}
			entry := engine.Entry{Kind: "file", Size: fi.Size(), MTime: fi.ModTime().UnixNano()}
			if !client.Info.Capabilities["fast_send"] {
				hash, e := engine.Hash(ctx, selected)
				if e != nil {
					return e
				}
				entry.SHA = engine.HashPtr(hash)
			}
			source = engine.Manifest{name: entry}
		} else {
			children, skipped, e := engine.Scan(ctx, selected, nil, client.Info.Capabilities["fast_send"], a.cfg.Parallel, a.cache, report)
			if e != nil {
				return e
			}
			// Standalone manifests are prefixed with the selected folder name;
			// skipped paths must use the same namespace for plan filtering.
			for i := range skipped {
				skipped[i] = name + "/" + skipped[i]
			}
			warnings = skipped
			sourceSkipped = skipped
			source = make(engine.Manifest, len(children)+1)
			source[name] = engine.Entry{Kind: "dir"}
			for path, v := range children {
				source[name+"/"+path] = v
			}
		}
		target = engine.Manifest{}
		cmd.Selections = []string{name}
		cmd.Mirror = false
	} else {
		a.service.Mu.Lock()
		project, ok := a.cfg.Projects[cmd.Project]
		a.service.Mu.Unlock()
		if !ok {
			return fmt.Errorf("请选择本机项目")
		}
		var remote *engine.RemoteProject
		for i := range peer.Projects {
			if peer.Projects[i].ID == cmd.Remote {
				remote = &peer.Projects[i]
			}
		}
		if remote == nil {
			return fmt.Errorf("请选择对端项目")
		}
		if e := a.service.RecoveryError(project.Path); e != nil {
			return e
		}
		a.service.Mu.Lock()
		mapping := a.cfg.Mappings[peer.ID]
		if mapping == nil {
			mapping = map[string]string{}
		}
		mapping[cmd.Project] = cmd.Remote
		a.cfg.Mappings[peer.ID] = mapping
		a.save()
		a.service.Mu.Unlock()
		rules, e := engine.MergeRules(project.Excludes, remote.Excludes)
		if e != nil {
			return e
		}
		project.Excludes = rules
		p.Project = project
		p.Name = project.Name
		scanRoot := project.Path
		if cmd.Snapshot && direction == "pull" {
			if !client.Info.Capabilities["snapshot_vss"] {
				return fmt.Errorf("对端版本不支持一致性快照")
			}
			a.LogEvent("info", "snapshot.create_start", "remote source snapshot requested", map[string]any{"project": cmd.Project, "remote": cmd.Remote})
			snapshotID, snapshotErr := client.CreateSourceSnapshot(ctx, cmd.Remote)
			if snapshotErr != nil {
				a.LogEvent("error", "snapshot.create_failed", snapshotErr.Error(), map[string]any{"project": cmd.Project, "remote": cmd.Remote})
				return snapshotErr
			}
			pendingRemoteSnapshot = snapshotID
			p.RemoteSnapshot = snapshotID
			a.LogEvent("info", "snapshot.created", "remote source snapshot created", map[string]any{"project": cmd.Project, "snapshot_id": snapshotID})
		} else if cmd.Snapshot {
			a.LogEvent("info", "snapshot.create_start", "local snapshot requested", map[string]any{"project": cmd.Project})
			snapshot, snapshotErr := engine.CreateVSSSnapshotContext(ctx, project.Path)
			if snapshotErr != nil {
				a.LogEvent("error", "snapshot.create_failed", snapshotErr.Error(), map[string]any{"project": cmd.Project})
				return snapshotErr
			}
			pendingSnapshot = snapshot
			p.Snapshot = snapshot
			p.SourceRoot = snapshot.Root
			scanRoot = snapshot.Root
			a.LogEvent("info", "snapshot.created", "local snapshot created", map[string]any{"project": cmd.Project, "snapshot_id": snapshot.ID})
		}
		quick := !a.cfg.FullCheck && client.Info.Capabilities["quick_sync"]
		snapshotKey := p.RemoteSnapshot
		if pendingSnapshot != nil {
			snapshotKey = pendingSnapshot.ID
		}
		key := fmt.Sprintf("%s|%s|%s|%t|%s", cmd.Project, cmd.Remote, client.Address, quick, snapshotKey)
		a.mu.Lock()
		cached := !cmd.Snapshot && cmd.Reuse && a.scanKey == key && a.local != nil && a.remote != nil
		local, remoteM := a.local, a.remote
		localSkipped, remoteSkipped := a.localSkipped, a.remoteSkipped
		a.mu.Unlock()
		if !cached {
			localSkipped, remoteSkipped = nil, nil
			var wg sync.WaitGroup
			wg.Add(2)
			var le, re error
			go func() {
				defer wg.Done()
				local, localSkipped, le = engine.Scan(ctx, scanRoot, rules, quick, a.cfg.Parallel, a.cache, func(p engine.Progress) {
					if p.Phase == "complete" {
						p.Phase = "peer-wait"
					}
					report(p)
				})
			}()
			go func() {
				defer wg.Done()
				remoteM, remoteSkipped, re = client.ManifestSnapshot(ctx, cmd.Remote, rules, quick, p.RemoteSnapshot)
			}()
			wg.Wait()
			if le != nil {
				return le
			}
			if re != nil {
				return re
			}
			a.mu.Lock()
			a.scanKey = key
			a.local = local
			a.remote = remoteM
			a.localSkipped = localSkipped
			a.remoteSkipped = remoteSkipped
			a.mu.Unlock()
		}
		source, target = local, remoteM
		sourceSkipped, targetSkipped = localSkipped, remoteSkipped
		if direction == "pull" {
			source, target = target, source
			sourceSkipped, targetSkipped = targetSkipped, sourceSkipped
		}
		warnings = append(append([]string{}, localSkipped...), remoteSkipped...)
		if len(cmd.Selections) == 0 {
			cmd.Selections = []string{""}
		}
	}
	quickPlan := p.Kind != "file" && p.Kind != "directory" && !a.cfg.FullCheck && client.Info.Capabilities["quick_sync"]
	plan, e := engine.BuildPlanModeSkipped(source, target, cmd.Selections, cmd.Mirror, quickPlan, sourceSkipped, targetSkipped)
	if e != nil {
		return e
	}
	if len(plan.Skipped) > 0 && !client.Info.Capabilities["skip_links"] {
		return fmt.Errorf("对端版本不支持链接跳过，请先更新两端软件")
	}
	if engine.SkippedNeedsV2(plan.Skipped) && !client.Info.Capabilities["skip_invalid_names"] {
		return fmt.Errorf("对端版本不支持无效 Windows 名称跳过，请先更新两端软件")
	}
	p.Plan = plan
	p.Metrics = engine.Summary(plan)
	rows := map[string]FileRow{}
	folderCounts := map[string]int{}
	for _, action := range plan.Actions {
		size := int64(0)
		kind := "file"
		if action.After != nil {
			size = action.After.Size
			kind = action.After.Kind
		} else if action.Before != nil {
			kind = action.Before.Kind
		}
		depth := strings.Count(action.Path, "/") + 1
		rows[action.Path] = FileRow{Path: action.Path, Op: action.Op, Size: size, Kind: kind, Depth: depth}
		if kind == "dir" {
			folderCounts[action.Path]++
		}
		for parent := path.Dir(action.Path); parent != "."; parent = path.Dir(parent) {
			folderCounts[parent]++
			if _, exists := rows[parent]; !exists {
				rows[parent] = FileRow{Path: parent, Op: "scope", Kind: "dir", Depth: strings.Count(parent, "/") + 1}
			}
		}
	}
	for folder, count := range folderCounts {
		row := rows[folder]
		row.Count = count
		rows[folder] = row
	}
	for _, row := range rows {
		p.Rows = append(p.Rows, row)
	}
	// Use a low separator sort key so each directory stays before its descendants.
	keys := make(map[string]string, len(p.Rows))
	for _, row := range p.Rows {
		keys[row.Path] = strings.ReplaceAll(row.Path, "/", "\x00")
	}
	sort.Slice(p.Rows, func(i, j int) bool { return keys[p.Rows[i].Path] < keys[p.Rows[j].Path] })
	var unusedSnapshot *engine.VSSSnapshot
	var unusedRemoteSnapshot string
	if len(plan.Actions) == 0 && pendingSnapshot != nil {
		unusedSnapshot = pendingSnapshot
		pendingSnapshot = nil
		p.Snapshot = nil
		p.SourceRoot = ""
	}
	if len(plan.Actions) == 0 && pendingRemoteSnapshot != "" {
		unusedRemoteSnapshot = pendingRemoteSnapshot
		pendingRemoteSnapshot = ""
		p.RemoteSnapshot = ""
	}
	a.mu.Lock()
	a.preview = p
	if pendingRemoteSnapshot != "" {
		pendingRemoteSnapshot = ""
	}
	a.message = "请确认传输内容"
	if len(plan.Actions) == 0 {
		a.message = "所选内容已同步"
		if len(plan.Skipped) > 0 {
			a.message = "所选内容仅包含已跳过的链接、保留名称或无效路径"
		}
	} else if len(plan.Skipped) > 0 {
		a.message = fmt.Sprintf("请确认传输内容（已跳过 %d 项链接、保留名称或无效路径）", len(plan.Skipped))
	}
	a.mu.Unlock()
	if pendingSnapshot != nil {
		if err := a.addSnapshot(pendingSnapshot); err != nil {
			a.Log("保存快照记录失败：" + err.Error())
		}
		pendingSnapshot = nil
	}
	if unusedSnapshot != nil {
		if err := engine.DeleteVSSSnapshot(unusedSnapshot.ID); err != nil {
			a.Log("删除空快照失败：" + err.Error())
		}
	}
	if unusedRemoteSnapshot != "" {
		q, cn := context.WithTimeout(context.Background(), 8*time.Second)
		if err := client.DeleteSourceSnapshot(q, unusedRemoteSnapshot); err != nil {
			a.Log("删除对端空快照失败：" + err.Error())
		}
		cn()
	}
	if len(warnings) > 0 {
		limit := len(warnings)
		if limit > 10 {
			limit = 10
		}
		for _, name := range warnings[:limit] {
			a.Log("已跳过链接、保留名称或无效 Windows 路径：" + name)
		}
		if len(warnings) > limit {
			a.Log(fmt.Sprintf("已跳过 %d 项链接、保留名称或无效路径", len(warnings)))
		}
	}
	a.changed()
	return nil
}

func (a *App) Files(id string, page int) map[string]any {
	if page < 0 {
		page = 0
	}
	a.mu.Lock()
	p := a.preview
	if p != nil && p.ID == id {
		start := min(page*100, len(p.Rows))
		end := min(start+100, len(p.Rows))
		rows := append([]FileRow{}, p.Rows[start:end]...)
		a.mu.Unlock()
		return map[string]any{"rows": rows, "total": len(p.Rows)}
	}
	a.mu.Unlock()
	a.service.Mu.Lock()
	defer a.service.Mu.Unlock()
	j := a.service.Jobs[id]
	if j == nil {
		return map[string]any{"rows": []FileRow{}, "total": 0}
	}
	start := min(page*100, len(j.Req.Plan.Actions))
	end := min(start+100, len(j.Req.Plan.Actions))
	rows := []FileRow{}
	for _, v := range j.Req.Plan.Actions[start:end] {
		size := int64(0)
		if v.After != nil {
			size = v.After.Size
		}
		kind := "file"
		if v.After != nil {
			kind = v.After.Kind
		} else if v.Before != nil {
			kind = v.Before.Kind
		}
		rows = append(rows, FileRow{Path: v.Path, Op: v.Op, Size: size, Kind: kind})
	}
	return map[string]any{"rows": rows, "total": len(j.Req.Plan.Actions)}
}

func (a *App) resumeTransfer(ctx context.Context, id string) error {
	a.mu.Lock()
	client := a.client
	var resume TransferResume
	found := false
	for _, candidate := range a.resumes {
		if candidate.ID == id {
			resume = candidate
			found = true
			break
		}
	}
	a.mu.Unlock()
	if !found || client == nil {
		return fmt.Errorf("续传会话不存在或设备未连接")
	}
	if !client.Info.Capabilities["snapshot_vss"] {
		return fmt.Errorf("对端版本不支持一致性快照续传，请先把两台设备升级到同一版本")
	}
	a.LogEvent("info", "transfer.resume_start", "resume requested", map[string]any{"job_id": id, "direction": resume.Direction, "project": resume.Project})
	if resume.Direction == "push" {
		if resume.Snapshot == nil {
			return fmt.Errorf("快照续传记录无效")
		}
		if info, err := os.Stat(resume.Snapshot.Root); err != nil || !info.IsDir() {
			return fmt.Errorf("源快照已不可用，请重新检查并开始新的同步")
		}
	} else if resume.Direction == "pull" {
		if resume.RemoteSnapshot == "" {
			return fmt.Errorf("对端源快照记录无效")
		}
		if info, err := os.Stat(resume.SourceRoot); err != nil || !info.IsDir() {
			return fmt.Errorf("本地项目目录不可用")
		}
	} else {
		return fmt.Errorf("续传方向无效")
	}
	var reply engine.ResumeReply
	if err := client.Call(ctx, "POST", "/jobs/"+id+"/resume-request", nil, nil, resume.Grant); err != nil {
		return err
	}
	var state engine.Status
	deadline := time.Now().Add(10 * time.Minute)
	for time.Now().Before(deadline) {
		if err := client.Call(ctx, "GET", "/jobs/"+id, nil, &state, ""); err != nil {
			return err
		}
		switch state.State {
		case "approved", "transferring":
		case "resume-waiting":
			select {
			case <-ctx.Done():
				return engine.ContextError(ctx)
			case <-time.After(time.Second):
			}
			continue
		case "cancelled", "rejected", "expired", "failed":
			if state.Message != "" {
				return fmt.Errorf("%s", state.Message)
			}
			return fmt.Errorf("对端未同意续传")
		default:
			return fmt.Errorf("续传状态异常")
		}
		break
	}
	if state.Grant == "" {
		return fmt.Errorf("等待对端同意续传超时")
	}
	if err := client.Call(ctx, "POST", "/jobs/"+id+"/resume-info", nil, &reply, state.Grant); err != nil {
		return err
	}
	completed := make(map[string]bool, len(reply.Completed))
	for _, name := range reply.Completed {
		completed[name] = true
	}
	if resume.Direction == "pull" {
		localCompleted, completedErr := engine.CompletedStaged(ctx, resume.SourceRoot, id, &resume.Plan)
		if completedErr != nil {
			return completedErr
		}
		for name := range localCompleted {
			completed[name] = true
		}
	}
	remaining := resume.Plan
	remaining.Actions = make([]engine.Action, 0, len(resume.Plan.Actions))
	for _, action := range resume.Plan.Actions {
		if !completed[action.Path] {
			remaining.Actions = append(remaining.Actions, action)
		}
	}
	resume.Grant = reply.Grant
	if err := a.upsertResume(resume); err != nil {
		a.Log("更新续传记录失败：" + err.Error())
	}
	ctl := engine.NewTransferControl()
	a.mu.Lock()
	a.transferID = id
	a.transferCtl = ctl
	a.transferGrant = reply.Grant
	a.mu.Unlock()
	a.changed()
	report, finish := a.relay(ctx, client, "transfer", false)
	defer finish()
	result, err := engine.TransferControlled(ctx, client, id, resume.SourceRoot, a.data, remaining, resume.Direction, reply.Grant, resume.Rules, a.cfg.Parallel, a.cache, ctl, report, engine.TransferOptions{
		BackupEnabled: a.cfg.BackupEnabled,
		KeepStage:     resume.Direction == "pull",
		ApplyPlan: func() *engine.Plan {
			if resume.Direction == "pull" {
				return &resume.Plan
			}
			return nil
		}(),
	})
	a.mu.Lock()
	if a.transferID == id {
		a.transferID = ""
		a.transferCtl = nil
		a.transferGrant = ""
	}
	a.mu.Unlock()
	if err != nil {
		return err
	}
	if err := a.removeResume(id); err != nil {
		a.Log("清理续传记录失败：" + err.Error())
	}
	if resume.Direction == "push" && resume.Snapshot != nil {
		if err := a.discardSnapshotID(resume.Snapshot.ID); err != nil {
			a.Log("续传完成但删除快照失败：" + err.Error())
		}
	}
	if resume.Direction == "pull" {
		engine.CleanupTransferStage(a.data, resume.SourceRoot, id)
		q, cn := context.WithTimeout(context.Background(), 8*time.Second)
		if err := client.DeleteSourceSnapshot(q, resume.RemoteSnapshot); err != nil {
			a.Log("续传完成但删除对端快照失败：" + err.Error())
		}
		cn()
	}
	a.mu.Lock()
	a.message = result.Message
	a.mu.Unlock()
	a.LogEvent("info", "transfer.resume_complete", "resume completed", map[string]any{"job_id": id, "direction": resume.Direction, "project": resume.Project})
	a.changed()
	return nil
}

func (a *App) discardTransferSession(ctx context.Context, id string) error {
	a.mu.Lock()
	client := a.client
	var resume TransferResume
	found := false
	for _, candidate := range a.resumes {
		if candidate.ID == id {
			resume = candidate
			found = true
			break
		}
	}
	a.mu.Unlock()
	if !found {
		return nil
	}
	if client != nil {
		q, cn := context.WithTimeout(ctx, 8*time.Second)
		_ = client.Call(q, "POST", "/jobs/"+id+"/discard", nil, nil, resume.Grant)
		cn()
	}
	if err := a.removeResume(id); err != nil {
		return err
	}
	if resume.Snapshot != nil {
		if err := a.discardSnapshotID(resume.Snapshot.ID); err != nil {
			return err
		}
	}
	if resume.Direction == "pull" {
		engine.CleanupTransferStage(a.data, resume.SourceRoot, id)
		q, cn := context.WithTimeout(context.Background(), 8*time.Second)
		if err := client.DeleteSourceSnapshot(q, resume.RemoteSnapshot); err != nil {
			a.Log("删除对端快照失败：" + err.Error())
		}
		cn()
	}
	a.mu.Lock()
	a.message = "已放弃续传"
	a.mu.Unlock()
	a.changed()
	return nil
}

func (a *App) submit(ctx context.Context, id string) error {
	a.mu.Lock()
	p := a.preview
	if p == nil || p.ID != id || p.Client != a.client {
		a.mu.Unlock()
		return fmt.Errorf("预览已失效，请重新检查")
	}
	a.mu.Unlock()
	if len(p.Plan.Actions) == 0 {
		return fmt.Errorf("无需同步")
	}
	requestID := engine.ID()
	report, finish := a.relay(ctx, p.Client, "request", true, requestID)
	defer finish()
	a.service.Mu.Lock()
	locks := append([]string{p.PID}, a.service.PathLocks(p.Project.Path, "")...)
	if p.SourcePath != "" {
		locks = a.service.PathLocks(p.Project.Path, filepath.Base(p.SourcePath))
	}
	for _, key := range locks {
		if a.service.PathLocked(key) {
			a.service.Mu.Unlock()
			return fmt.Errorf("项目正在使用")
		}
	}
	for _, key := range locks {
		a.service.Locks[key] = true
	}
	a.service.Mu.Unlock()
	defer func() {
		a.service.Mu.Lock()
		for _, key := range locks {
			delete(a.service.Locks, key)
		}
		a.service.Mu.Unlock()
	}()
	req := engine.Request{Kind: "project", Direction: p.Direction, Project: p.RID, Requester: a.cfg.Name, RequesterID: a.cfg.ID, RequestID: requestID, Plan: p.Plan, Excludes: p.Project.Excludes, Snapshot: p.Snapshot != nil || p.RemoteSnapshot != "", SnapshotID: p.RemoteSnapshot}
	if p.Kind != "file" && p.Kind != "directory" && p.Client.Info.Capabilities["auto_approval"] {
		a.mu.Lock()
		vault := a.terminalVault
		a.mu.Unlock()
		if vault == nil {
			vault, _ = terminal.OpenVault(a.data)
		}
		if vault != nil {
			req.AutoToken, _ = vault.Get("sync:" + p.Client.Pin())
		}
	}
	if p.Kind == "file" {
		req.Kind = "single-file"
		req.Filename = p.Name
		req.Fast = p.Client.Info.Capabilities["fast_send"]
	} else if p.Kind == "directory" {
		req.Kind = "single-directory"
		req.Directory = p.Name
		req.Fast = p.Client.Info.Capabilities["fast_send"]
	}
	var response struct {
		ID string `json:"id"`
	}
	var e error
	for i := 0; i < 3; i++ {
		e = p.Client.Call(ctx, "POST", "/jobs", req, &response, "")
		if e == nil {
			break
		}
		if ctx.Err() != nil {
			return engine.ErrCancelled
		}
		time.Sleep(time.Duration(i+1) * 250 * time.Millisecond)
	}
	if e != nil {
		return e
	}
	out := engine.JobView{ID: response.ID, Name: p.Name, Kind: req.Kind, Direction: p.Direction, Requester: a.cfg.Name, Created: engine.Now(), Summary: p.Metrics, State: "waiting", Outgoing: true}
	transferCtl := engine.NewTransferControl()
	a.mu.Lock()
	a.outgoing[out.ID] = out
	a.transferID = out.ID
	a.transferCtl = transferCtl
	a.transferGrant = ""
	a.mu.Unlock()
	a.changed()
	failed := true
	cancelled := false
	transferStarted := time.Now()
	defer func() {
		a.mu.Lock()
		out.State = "complete"
		out.Message = "已完成"
		if failed {
			if cancelled || ctx.Err() != nil || errors.Is(ctx.Err(), context.Canceled) {
				out.State = "cancelled"
				out.Message = "已取消"
			} else {
				out.State = "failed"
				out.Message = "传输未完成"
			}
		}
		a.outgoing[out.ID] = out
		if a.transferID == out.ID {
			a.transferID = ""
			a.transferCtl = nil
			a.transferGrant = ""
		}
		saved := map[string]engine.JobView{}
		for id, v := range a.outgoing {
			if engine.Terminal(v.State) {
				saved[id] = v
			}
		}
		a.mu.Unlock()
		a.diskMu.Lock()
		engine.AtomicJSON(filepath.Join(a.data, "outgoing.json"), saved)
		a.diskMu.Unlock()
		a.changed()
		level, event := "info", "transfer.complete"
		if out.State == "failed" {
			level, event = "error", "transfer.failed"
		}
		if out.State == "cancelled" {
			level, event = "warn", "transfer.cancelled"
		}
		a.logJobEvent(level, event, out.Message, out.ID, p.PID, p.Direction, out.State, transferStarted, nil)
		if failed {
			if !cancelled && (p.Snapshot != nil || p.RemoteSnapshot != "") {
				// Keep the remote stage and grant so an explicit resume can reuse it.
				a.changed()
				return
			}
			q, cn := context.WithTimeout(context.Background(), 5*time.Second)
			defer cn()
			p.Client.Call(q, "POST", "/jobs/"+response.ID+"/cancel", nil, nil, "")
		}
	}()
	report(engine.Progress{Phase: "approval"})
	deadline := time.Now().Add(610 * time.Second)
	var state engine.Status
	for time.Now().Before(deadline) {
		if e = engine.ContextError(ctx); e != nil {
			return e
		}
		if e = p.Client.Call(ctx, "GET", "/jobs/"+response.ID, nil, &state, ""); e != nil {
			return e
		}
		if state.State == "approved" || state.State == "paused" {
			break
		}
		if engine.Terminal(state.State) {
			return fmt.Errorf("%s", state.Message)
		}
		select {
		case <-ctx.Done():
			return engine.ErrCancelled
		case <-time.After(time.Second):
		}
	}
	if state.State != "approved" && state.State != "paused" {
		return fmt.Errorf("等待对端批准超时")
	}
	out.State = "approved"
	out.Message = "对方已批准"
	a.mu.Lock()
	a.outgoing[out.ID] = out
	a.transferGrant = state.Grant
	transferCtl.Observe(state.PausedBy)
	a.mu.Unlock()
	a.changed()
	if p.Direction == "push" && p.Snapshot != nil || p.Direction == "pull" && p.RemoteSnapshot != "" {
		sourceRoot := p.SourceRoot
		if p.Direction == "pull" {
			sourceRoot = p.Project.Path
		}
		if err := a.upsertResume(TransferResume{
			SchemaVersion: 1,
			ID:            response.ID, PeerID: p.Client.Info.ID, PeerAddress: p.Client.Address,
			Project: p.PID, Remote: p.RID, Direction: p.Direction,
			Grant: state.Grant, SourceRoot: sourceRoot, Plan: p.Plan,
			Rules:    p.Project.Excludes,
			Snapshot: p.Snapshot, RemoteSnapshot: p.RemoteSnapshot, Created: engine.Now(),
		}); err != nil {
			a.Log("保存续传记录失败：" + err.Error())
		}
	}
	plan := p.Plan
	if p.Kind == "directory" && len(state.Skip) > 0 {
		skipped := map[string]bool{}
		for _, path := range state.Skip {
			skipped[path] = true
		}
		actions := []engine.Action{}
		for _, v := range plan.Actions {
			if v.Op != "copy" || !skipped[v.Path] {
				actions = append(actions, v)
			}
		}
		plan.Actions = actions
	}
	out.State = "transferring"
	out.Message = "正在传输"
	a.mu.Lock()
	a.outgoing[out.ID] = out
	a.mu.Unlock()
	a.changed()
	sourceRoot := p.Project.Path
	if p.Direction == "push" && p.SourceRoot != "" {
		sourceRoot = p.SourceRoot
	}
	result, e := engine.TransferControlled(ctx, p.Client, response.ID, sourceRoot, a.data, plan, p.Direction, state.Grant, p.Project.Excludes, a.cfg.Parallel, a.cache, transferCtl, report, engine.TransferOptions{BackupEnabled: a.cfg.BackupEnabled, KeepStage: p.Direction == "pull" && p.RemoteSnapshot != ""})
	if e != nil {
		cancelled = errors.Is(e, engine.ErrCancelled)
		return e
	}
	failed = false
	if p.Direction == "push" && p.Snapshot != nil {
		if err := a.removeResume(response.ID); err != nil {
			a.Log("清理续传记录失败：" + err.Error())
		}
		if err := a.discardSnapshot(); err != nil {
			a.Log("传输完成但删除快照失败：" + err.Error())
		}
	}
	if p.Direction == "pull" && p.RemoteSnapshot != "" {
		if err := a.removeResume(response.ID); err != nil {
			a.Log("清理续传记录失败：" + err.Error())
		}
		engine.CleanupTransferStage(a.data, p.Project.Path, response.ID)
		q, cn := context.WithTimeout(context.Background(), 8*time.Second)
		if err := p.Client.DeleteSourceSnapshot(q, p.RemoteSnapshot); err != nil {
			a.Log("传输完成但删除对端快照失败：" + err.Error())
		}
		cn()
	}
	a.mu.Lock()
	a.message = result.Message
	a.preview = nil
	a.scanKey = ""
	a.mu.Unlock()
	return nil
}
