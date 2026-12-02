package app

import (
	"context"
	"errors"
	"fmt"
	"os"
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
	if kind == "file" {
		return wr.OpenFileDialog(a.ctx, wr.OpenDialogOptions{Title: "选择文件"})
	}
	return wr.OpenDirectoryDialog(a.ctx, wr.OpenDialogOptions{Title: "选择文件夹", CanCreateDirectories: true})
}

func (a *App) syncOptions() (fullCheck bool, parallel int) {
	a.service.Mu.Lock()
	defer a.service.Mu.Unlock()
	return a.cfg.FullCheck, a.cfg.Parallel
}

func (a *App) transferSettings() (parallel int, backup bool) {
	a.service.Mu.Lock()
	defer a.service.Mu.Unlock()
	return a.cfg.Parallel, a.cfg.BackupEnabled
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
	state := prepareState{}
	p := &Preview{ID: engine.ID(), Kind: kind, PID: cmd.Project, RID: cmd.Remote, Direction: direction, Client: client}
	var e error
	if kind == "file" || kind == "directory" {
		state, e = a.prepareStandalone(ctx, &cmd, kind, client, p, report)
	} else {
		state, e = a.prepareProject(ctx, &cmd, direction, client, peer, p, report)
	}
	if e != nil {
		return e
	}
	fullCheck, _ := a.syncOptions()
	quickPlan := p.Kind != "file" && p.Kind != "directory" && !fullCheck && client.Info.Capabilities["quick_sync"]
	plan, e := engine.BuildPlanModeSkippedExcluded(state.source, state.target, cmd.Selections, cmd.Exclusions, cmd.Mirror, quickPlan, state.sourceSkipped, state.targetSkipped)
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
	a.mu.Lock()
	a.preview = p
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
	if len(state.warnings) > 0 {
		limit := len(state.warnings)
		if limit > 10 {
			limit = 10
		}
		for _, name := range state.warnings[:limit] {
			a.Log("已跳过链接、保留名称或无效 Windows 路径：" + name)
		}
		if len(state.warnings) > limit {
			a.Log(fmt.Sprintf("已跳过 %d 项链接、保留名称或无效路径", len(state.warnings)))
		}
	}
	a.changed()
	return nil
}

// prepareState 保存 prepare 两个分支（单文件/单目录、项目同步）算出的清单与跳过项。
type prepareState struct {
	source        engine.Manifest
	target        engine.Manifest
	sourceSkipped []string
	targetSkipped []string
	warnings      []string
}

// prepareStandalone 处理单文件/单目录：扫描选中项并用文件夹名做前缀。
func (a *App) prepareStandalone(ctx context.Context, cmd *Command, kind string, client *engine.Client, p *Preview, report engine.Reporter) (prepareState, error) {
	var st prepareState
	var e error
	_, parallel := a.syncOptions()
	selected := cmd.Path
	if selected == "" {
		selected, e = a.Pick(kind)
		if e != nil {
			return st, e
		}
	}
	if selected == "" {
		return st, fmt.Errorf("请选择要同步的内容")
	}
	selected, e = filepath.Abs(selected)
	if e != nil {
		return st, e
	}
	if a.overlapsData(selected) {
		return st, fmt.Errorf("请选择软件数据目录以外的内容")
	}
	name := filepath.Base(selected)
	if _, e = engine.Relative(name); e != nil {
		return st, e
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
			return st, e
		}
		entry := engine.Entry{Kind: "file", Size: fi.Size(), MTime: fi.ModTime().UnixNano()}
		if !client.Info.Capabilities["fast_send"] {
			hash, e := engine.Hash(ctx, selected)
			if e != nil {
				return st, e
			}
			entry.SHA = engine.HashPtr(hash)
		}
		st.source = engine.Manifest{name: entry}
	} else {
		children, skipped, e := engine.Scan(ctx, selected, nil, client.Info.Capabilities["fast_send"], parallel, a.cache, report)
		if e != nil {
			return st, e
		}
		// Standalone manifests are prefixed with the selected folder name;
		// skipped paths must use the same namespace for plan filtering.
		for i := range skipped {
			skipped[i] = name + "/" + skipped[i]
		}
		st.warnings = skipped
		st.sourceSkipped = skipped
		st.source = make(engine.Manifest, len(children)+1)
		st.source[name] = engine.Entry{Kind: "dir"}
		for path, v := range children {
			st.source[name+"/"+path] = v
		}
	}
	st.target = engine.Manifest{}
	cmd.Selections = []string{name}
	cmd.Mirror = false
	return st, nil
}

// prepareProject 处理项目同步：解析规则并并行扫描两端。
func (a *App) prepareProject(ctx context.Context, cmd *Command, direction string, client *engine.Client, peer *engine.Info, p *Preview, report engine.Reporter) (prepareState, error) {
	var st prepareState
	a.service.Mu.Lock()
	project, ok := a.cfg.Projects[cmd.Project]
	fullCheck, parallel := a.cfg.FullCheck, a.cfg.Parallel
	a.service.Mu.Unlock()
	if !ok {
		return st, fmt.Errorf("请选择本机项目")
	}
	var remote *engine.RemoteProject
	for i := range peer.Projects {
		if peer.Projects[i].ID == cmd.Remote {
			remote = &peer.Projects[i]
		}
	}
	if remote == nil {
		return st, fmt.Errorf("请选择对端项目")
	}
	if e := a.service.RecoveryError(project.Path); e != nil {
		return st, e
	}
	a.service.Mu.Lock()
	mapping := a.cfg.Mappings[peer.ID]
	if mapping == nil {
		mapping = map[string]string{}
	}
	if mapping[cmd.Project] != cmd.Remote {
		mapping[cmd.Project] = cmd.Remote
		a.cfg.Mappings[peer.ID] = mapping
		a.save()
	}
	a.service.Mu.Unlock()
	rules, e := engine.MergeRules(project.Excludes, remote.Excludes)
	if e != nil {
		return st, e
	}
	project.Excludes = rules
	p.Project = project
	p.Name = project.Name
	scanRoot := project.Path
	p.SourceRoot = project.Path
	quick := !fullCheck && client.Info.Capabilities["quick_sync"]
	key := fmt.Sprintf("%s|%s|%s|%t", cmd.Project, cmd.Remote, client.Address, quick)
	a.mu.Lock()
	cached := cmd.Reuse && a.scanKey == key && a.local != nil && a.remote != nil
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
			local, localSkipped, le = engine.Scan(ctx, scanRoot, rules, quick, parallel, a.cache, func(p engine.Progress) {
				if p.Phase == "complete" {
					p.Phase = "peer-wait"
				}
				report(p)
			})
		}()
		go func() {
			defer wg.Done()
			remoteM, remoteSkipped, re = client.ManifestMode(ctx, cmd.Remote, rules, quick)
		}()
		wg.Wait()
		if le != nil {
			return st, le
		}
		if re != nil {
			return st, re
		}
		a.mu.Lock()
		a.scanKey = key
		a.local = local
		a.remote = remoteM
		a.localSkipped = localSkipped
		a.remoteSkipped = remoteSkipped
		a.mu.Unlock()
	}
	st.source, st.target = local, remoteM
	st.sourceSkipped, st.targetSkipped = localSkipped, remoteSkipped
	if direction == "pull" {
		st.source, st.target = st.target, st.source
		st.sourceSkipped, st.targetSkipped = st.targetSkipped, st.sourceSkipped
	}
	st.warnings = append(append([]string{}, localSkipped...), remoteSkipped...)
	if len(cmd.Selections) == 0 {
		cmd.Selections = []string{""}
	}
	return st, nil
}

// previewRows builds the confirmation list. A directory can be both an action
// (mkdir/delete) and a scope row used for "select whole folder". Merge those
// into one row so the review table never shows the same directory twice.
func isResumeGone(err error) bool {
	if err == nil {
		return false
	}
	message := err.Error()
	return strings.Contains(message, "续传已失效") ||
		strings.Contains(message, "续传授权已失效") ||
		strings.Contains(message, "任务不存在")
}

// resumePeerMatches prevents a resume record from being sent to whichever
// peer happens to be connected now. Job IDs and grants are scoped to the
// original receiver; sending them to another receiver can look like a terminal
// job and trigger the stale-record cleanup path.
func resumePeerMatches(client *engine.Client, resume TransferResume) bool {
	if client == nil {
		return false
	}
	if resume.PeerID != "" {
		return client.Info.ID == resume.PeerID
	}
	if resume.PeerAddress != "" {
		// Compatibility for records written before PeerID was added.
		return strings.EqualFold(strings.TrimSpace(client.Address), strings.TrimSpace(resume.PeerAddress))
	}
	return true
}

func resumePeerMismatch(resume TransferResume) error {
	peer := resume.PeerAddress
	if peer == "" {
		peer = resume.PeerID
	}
	if peer == "" {
		peer = "原设备"
	}
	return fmt.Errorf("该续传会话属于设备 %s，请先连接原设备后再继续", peer)
}

// pausedResumeError tells the user which side has to resume first. On a push
// the remote receiver owns the pause; on a pull the remote sender does.
func pausedResumeError(direction, message string) error {
	target := "接收端"
	if direction == "pull" {
		target = "发送端"
	}
	if message != "" && message != "传输已暂停" {
		return fmt.Errorf("对端已暂停续传：%s；请在%s恢复后重试", message, target)
	}
	return fmt.Errorf("对端已暂停续传，请在%s恢复后重试", target)
}

func waitControlRetry(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return engine.ErrCancelled
	case <-timer.C:
		return nil
	}
}

func queryJobStatus(ctx context.Context, client *engine.Client, jobID string, state *engine.Status) error {
	requestCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return client.Call(requestCtx, "GET", "/jobs/"+jobID, nil, state, "")
}

func retryIdempotentControlCall(ctx context.Context, client *engine.Client, method, route string, obj, out any, grant string) error {
	delays := [...]time.Duration{250 * time.Millisecond, 500 * time.Millisecond, time.Second, 2 * time.Second}
	for attempt := 0; ; attempt++ {
		err := client.Call(ctx, method, route, obj, out, grant)
		if err == nil || !engine.IsRetryableTransferError(err) || attempt == len(delays) {
			return err
		}
		if err := waitControlRetry(ctx, delays[attempt]); err != nil {
			return err
		}
	}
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
	if !a.validResumeSource(resume) {
		return fmt.Errorf("续传记录的本地路径无效，请删除该记录后重新同步")
	}
	if !resumePeerMatches(client, resume) {
		return resumePeerMismatch(resume)
	}
	a.LogEvent("info", "transfer.resume_start", "resume requested", map[string]any{"job_id": id, "direction": resume.Direction, "project": resume.Project})
	if resume.Direction != "push" && resume.Direction != "pull" {
		return fmt.Errorf("续传方向无效")
	}
	if info, err := os.Stat(resume.SourceRoot); err != nil || !info.IsDir() {
		if removeErr := a.dropResumeAndArtifacts(resume, client, true); removeErr != nil {
			a.Log("清理失效续传记录失败：" + removeErr.Error())
		}
		return fmt.Errorf("续传源目录已不可用，已清理本地续传记录；请重新检查并开始新的同步")
	}
	unlockPaths, err := a.lockTransferPaths(resume.SourceRoot, resume.Plan.Selections)
	if err != nil {
		return err
	}
	defer unlockPaths()
	resumeSessionActive := true
	defer func() {
		if resumeSessionActive {
			q, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = client.Call(q, "POST", "/jobs/"+id+"/cancel", nil, nil, "")
		}
	}()
	var reply engine.ResumeReply
	if err := retryIdempotentControlCall(ctx, client, "POST", "/jobs/"+id+"/resume-request", nil, nil, resume.Grant); err != nil {
		if isResumeGone(err) {
			// A record left by a terminal/removed peer job otherwise stays in
			// the history forever and every retry only produces a delete
			// prompt. Remove the pointer first, then cascade local stage cleanup.
			if removeErr := a.dropResumeAndArtifacts(resume, client, true); removeErr != nil {
				a.Log("清理失效续传记录失败：" + removeErr.Error())
			}
			return fmt.Errorf("对端续传会话已失效，已清理本地记录；请重新检查并开始新的同步")
		}
		return err
	}
	var state engine.Status
	approved := false
	reqKind := resume.Kind
	if reqKind == "" {
		reqKind = "project"
	}
	out := engine.JobView{
		ID:        id,
		Name:      resume.Project,
		Kind:      reqKind,
		Direction: resume.Direction,
		Created:   resume.Created,
		Summary:   engine.Summary(resume.Plan),
		State:     "resume-waiting",
		Message:   "正在等待对端恢复",
		Outgoing:  true,
	}
	a.mu.Lock()
	a.outgoing[id] = out
	a.mu.Unlock()
	a.changed()
	deadline := time.Now().Add(10 * time.Minute)
	for time.Now().Before(deadline) {
		if err := queryJobStatus(ctx, client, id, &state); err != nil {
			if isResumeGone(err) {
				if removeErr := a.dropResumeAndArtifacts(resume, client, true); removeErr != nil {
					a.Log("清理失效续传记录失败：" + removeErr.Error())
				}
				return fmt.Errorf("对端续传会话已失效，已清理本地记录；请重新检查并开始新的同步")
			}
			if engine.IsRetryableTransferError(err) {
				if waitErr := waitControlRetry(ctx, time.Second); waitErr != nil {
					return waitErr
				}
				continue
			}
			return err
		}
		switch state.State {
		case "approved", "transferring":
			approved = true
		case "complete":
			resumeSessionActive = false
			msg := strings.TrimSpace(state.Message)
			if msg == "" {
				msg = "已完成"
			}
			out.State = "complete"
			out.Message = msg
			a.mu.Lock()
			a.outgoing[id] = out
			a.lastResult = &TransferResult{ID: id, Name: resume.Project, Direction: resume.Direction, State: "complete", Message: msg, Summary: engine.Summary(resume.Plan), Plan: resume.Plan, Results: state.Results, Created: engine.Now()}
			saved := a.snapshotOutgoingLocked()
			a.mu.Unlock()
			a.writeOutgoingSnapshot(saved)
			if removeErr := a.removeResume(id); removeErr != nil {
				a.Log("清理续传记录失败：" + removeErr.Error())
			} else if resume.Direction == "pull" {
				engine.CleanupTransferStage(a.data, resume.SourceRoot, id)
			}
			a.changed()
			return nil
		case "resume-waiting":
			select {
			case <-ctx.Done():
				return engine.ContextError(ctx)
			case <-time.After(time.Second):
			}
			continue
		case "paused":
			// Pausing is not terminal: keep the local record and grant so the
			// user can click continue after the receiving side resumes. Do not
			// let this fall into the generic "异常状态" branch, which made the
			// saved session look unusable.
			resumeSessionActive = false
			out.State = "paused"
			out.Message = "已暂停"
			a.mu.Lock()
			a.outgoing[id] = out
			a.mu.Unlock()
			a.changed()
			return pausedResumeError(resume.Direction, state.Message)
		case "cancelled", "rejected", "expired", "failed":
			out.State = state.State
			out.Message = state.Message
			a.mu.Lock()
			a.outgoing[id] = out
			saved := a.snapshotOutgoingLocked()
			a.mu.Unlock()
			a.writeOutgoingSnapshot(saved)
			if removeErr := a.dropResumeAndArtifacts(resume, client, true); removeErr != nil {
				a.Log("清理已结束的续传记录失败：" + removeErr.Error())
			}
			if state.Message != "" {
				return fmt.Errorf("%s", state.Message)
			}
			return fmt.Errorf("对端未同意续传")
		default:
			return fmt.Errorf("续传状态异常")
		}
		break
	}
	if !approved {
		return fmt.Errorf("等待对端同意续传超时")
	}
	if state.Grant == "" {
		return fmt.Errorf("等待对端同意续传超时")
	}
	if err := retryIdempotentControlCall(ctx, client, "POST", "/jobs/"+id+"/resume-info", nil, &reply, state.Grant); err != nil {
		if isResumeGone(err) {
			if removeErr := a.dropResumeAndArtifacts(resume, client, true); removeErr != nil {
				a.Log("清理失效续传记录失败：" + removeErr.Error())
			}
			return fmt.Errorf("对端续传会话已失效，已清理本地记录；请重新检查并开始新的同步")
		}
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
	resume.Touched = engine.Now()
	if err := a.upsertResume(resume); err != nil {
		a.Log("更新续传记录失败：" + err.Error())
	}
	ctl := engine.NewTransferControl()
	out.State = "transferring"
	out.Message = "正在恢复传输"
	a.mu.Lock()
	a.outgoing[id] = out
	a.transferID = id
	a.transferCtl = ctl
	a.transferGrant = reply.Grant
	a.mu.Unlock()
	a.changed()
	report, finish := a.relay(ctx, client, "transfer", false, id)
	defer finish()
	parallel, backup := a.transferSettings()
	result, err := engine.TransferControlled(ctx, client, id, resume.SourceRoot, a.data, remaining, resume.Direction, reply.Grant, resume.Rules, parallel, a.cache, ctl, report, engine.TransferOptions{
		BackupEnabled: backup,
		KeepStage:     resume.Direction == "pull",
		ApplyPlan: func() *engine.Plan {
			if resume.Direction == "pull" {
				return &resume.Plan
			}
			return nil
		}(),
	})
	if err == nil {
		resumeSessionActive = false
	}
	a.mu.Lock()
	if a.transferID == id {
		a.transferID = ""
		a.transferCtl = nil
		a.transferGrant = ""
	}
	if err != nil {
		if errors.Is(err, engine.ErrCancelled) {
			out.State = "cancelled"
			out.Message = "已取消"
		} else {
			out.State = "failed"
			out.Message = err.Error()
		}
		a.outgoing[id] = out
		a.lastResult = &TransferResult{ID: id, Name: resume.Project, Direction: resume.Direction, State: "failed", Message: err.Error(), Summary: engine.Summary(resume.Plan), Plan: resume.Plan, Created: engine.Now()}
		saved := a.snapshotOutgoingLocked()
		a.mu.Unlock()
		a.writeOutgoingSnapshot(saved)
		a.changed()
		return err
	}
	msg := strings.TrimSpace(result.Message)
	if msg == "" {
		msg = "已完成"
	}
	out.State = "complete"
	out.Message = msg
	a.outgoing[id] = out
	a.lastResult = &TransferResult{ID: id, Name: resume.Project, Direction: resume.Direction, State: "complete", Message: result.Message, Summary: engine.Summary(resume.Plan), Plan: resume.Plan, Results: result.Results, Created: engine.Now()}
	saved := a.snapshotOutgoingLocked()
	a.mu.Unlock()
	a.writeOutgoingSnapshot(saved)
	if err := a.removeResume(id); err != nil {
		a.Log("清理续传记录失败：" + err.Error())
	} else if resume.Direction == "pull" {
		engine.CleanupTransferStage(a.data, resume.SourceRoot, id)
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
	samePeer := client != nil && resumePeerMatches(client, resume)
	if client != nil && !samePeer {
		// Do not delete the local pointer while connected to another device:
		// the original receiver keeps the resumable job and stage indefinitely,
		// and the user would lose the only record that can clean it up.
		return resumePeerMismatch(resume)
	}
	if samePeer {
		q, cn := context.WithTimeout(ctx, 8*time.Second)
		_ = client.Call(q, "POST", "/jobs/"+id+"/discard", nil, nil, resume.Grant)
		cn()
	}
	if err := a.removeResume(id); err != nil {
		return err
	}
	if resume.Direction == "pull" {
		engine.CleanupTransferStage(a.data, resume.SourceRoot, id)
	}
	if !samePeer {
		a.Log("未连接续传会话的原设备；已清理本地记录，对端暂存区保留")
	}
	a.mu.Lock()
	if samePeer {
		a.message = "已放弃续传"
	} else {
		a.message = "已清理本地续传记录；未连接原设备，对端暂存区未清理"
	}
	a.mu.Unlock()
	a.changed()
	return nil
}

// lockPreviewPaths 占住这次预览涉及的路径，返回释放函数。
func (a *App) lockPreviewPaths(p *Preview) (func(), error) {
	return a.lockTransferPaths(p.Project.Path, p.Plan.Selections)
}

func (a *App) lockTransferPaths(root string, selections []string) (func(), error) {
	a.service.Mu.Lock()
	locks := a.service.PathLocksForSelections(root, selections)
	for _, key := range locks {
		if a.service.PathLocked(key) {
			a.service.Mu.Unlock()
			return nil, fmt.Errorf("项目正在使用")
		}
	}
	for _, key := range locks {
		a.service.Locks[key] = true
	}
	a.service.Mu.Unlock()
	return func() {
		a.service.Mu.Lock()
		for _, key := range locks {
			delete(a.service.Locks, key)
		}
		a.service.Mu.Unlock()
	}, nil
}

// waitApproval 轮询对端作业状态，直到批准/暂停或超时。
func waitApproval(ctx context.Context, c *engine.Client, jobID string) (engine.Status, error) {
	var deadline time.Time
	var state engine.Status
	wait := 150 * time.Millisecond
	for {
		if e := engine.ContextError(ctx); e != nil {
			return state, e
		}
		if e := queryJobStatus(ctx, c, jobID, &state); e != nil {
			if ctx.Err() != nil {
				return state, engine.ContextError(ctx)
			}
			if !engine.IsRetryableTransferError(e) {
				return state, e
			}
			if !deadline.IsZero() && time.Now().After(deadline) {
				return state, fmt.Errorf("等待对端批准超时")
			}
			if e := waitControlRetry(ctx, time.Second); e != nil {
				return state, e
			}
			continue
		}
		if state.State == "approved" || state.State == "paused" {
			return state, nil
		}
		if engine.Terminal(state.State) {
			return state, fmt.Errorf("%s", state.Message)
		}
		switch state.State {
		case "checking":
			deadline = time.Time{}
		case "waiting":
			if state.AutoApproved {
				deadline = time.Time{}
			} else if deadline.IsZero() {
				deadline = time.Now().Add(610 * time.Second)
			}
		default:
			return state, fmt.Errorf("对端申请状态异常：%s", state.State)
		}
		if !deadline.IsZero() && time.Now().After(deadline) {
			return state, fmt.Errorf("等待对端批准超时")
		}
		if e := waitControlRetry(ctx, wait); e != nil {
			return state, e
		}
		wait = min(time.Second, wait*2)
	}
}

// autoApprovalToken 获取绑定到稳定设备 ID 的自动批准令牌。
func (a *App) autoApprovalToken(p *Preview) (string, error) {
	a.terminalMu.Lock()
	vault := a.terminalVault
	a.terminalMu.Unlock()
	if vault == nil {
		opened, err := terminal.OpenVault(a.data)
		if err != nil {
			return "", err
		}
		a.terminalMu.Lock()
		if a.terminalVault == nil {
			a.terminalVault = opened
		}
		vault = a.terminalVault
		a.terminalMu.Unlock()
	}
	return vault.GetSyncToken(p.Client.Info.ID, p.Client.Pin())
}

func (a *App) snapshotOutgoingLocked() map[string]engine.JobView {
	saved := map[string]engine.JobView{}
	for id, v := range a.outgoing {
		if engine.Terminal(v.State) {
			saved[id] = v
		}
	}
	return saved
}

func (a *App) writeOutgoingSnapshot(saved map[string]engine.JobView) {
	a.diskMu.Lock()
	engine.AtomicJSON(filepath.Join(a.data, "outgoing.json"), saved)
	a.diskMu.Unlock()
}

func (a *App) submit(ctx context.Context, id string) (engine.Status, error) {
	a.mu.Lock()
	p := a.preview
	if p == nil || p.ID != id || p.Client != a.client {
		a.mu.Unlock()
		return engine.Status{}, fmt.Errorf("预览已失效，请重新检查")
	}
	a.mu.Unlock()
	if len(p.Plan.Actions) == 0 {
		return engine.Status{}, fmt.Errorf("无需同步")
	}
	requestID := engine.ID()
	report, finish := a.relay(ctx, p.Client, "request", true, requestID)
	defer finish()
	unlockPaths, lockErr := a.lockPreviewPaths(p)
	if lockErr != nil {
		return engine.Status{}, lockErr
	}
	defer unlockPaths()
	a.service.Mu.Lock()
	requester, requesterID, resumeEnabled := a.cfg.Name, a.cfg.ID, a.cfg.ResumeEnabled
	a.service.Mu.Unlock()
	req := engine.Request{Kind: "project", Direction: p.Direction, Project: p.RID, Requester: requester, RequesterID: requesterID, RequestID: requestID, Plan: p.Plan, Excludes: p.Project.Excludes}
	if p.Kind == "file" {
		req.Kind = "single-file"
		req.Filename = p.Name
		req.Fast = p.Client.Info.Capabilities["fast_send"]
	} else if p.Kind == "directory" {
		req.Kind = "single-directory"
		req.Directory = p.Name
		req.Fast = p.Client.Info.Capabilities["fast_send"]
	}
	resumableKind := req.Kind == "project" || p.Direction == "push" && (req.Kind == "single-file" || req.Kind == "single-directory")
	req.Resume = resumeEnabled && p.Client.Info.Capabilities["resume_large"] && resumableKind
	if req.Kind == "project" && p.Client.Info.Capabilities["auto_approval"] {
		token, tokenErr := a.autoApprovalToken(p)
		if tokenErr != nil && !errors.Is(tokenErr, terminal.ErrVaultUnsupported) {
			return engine.Status{}, fmt.Errorf("读取自动批准凭据失败：%w", tokenErr)
		}
		if tokenErr == nil {
			req.AutoToken = token
		}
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
			return engine.Status{}, engine.ErrCancelled
		}
		if !engine.IsRetryableTransferError(e) {
			break
		}
		time.Sleep(time.Duration(i+1) * 250 * time.Millisecond)
	}
	if e != nil {
		return engine.Status{}, e
	}
	out := engine.JobView{ID: response.ID, Name: p.Name, Kind: req.Kind, Direction: p.Direction, Requester: requester, Created: engine.Now(), Summary: p.Metrics, State: "waiting", Outgoing: true}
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
	resumeSaved := false
	transferStarted := time.Now()
	var transferStatus engine.Status
	defer func() {
		a.mu.Lock()
		out.State = "complete"
		out.Message = strings.TrimSpace(transferStatus.Message)
		if out.Message == "" {
			out.Message = "已完成"
		}
		if failed {
			if cancelled || ctx.Err() != nil || errors.Is(ctx.Err(), context.Canceled) {
				out.State = "cancelled"
				out.Message = "已取消"
			} else {
				out.State = "failed"
				out.Message = "传输未完成"
			}
		}
		counts := engine.CountResults(transferStatus.Results, len(p.Plan.Actions), out.State == "complete")
		out.ResultCounts = counts
		a.lastResult = &TransferResult{ID: out.ID, Name: p.Name, Direction: p.Direction, State: out.State, Message: out.Message, Summary: p.Metrics, Plan: p.Plan, Results: transferStatus.Results, Created: engine.Now()}
		a.outgoing[out.ID] = out
		if a.transferID == out.ID {
			a.transferID = ""
			a.transferCtl = nil
			a.transferGrant = ""
		}
		saved := a.snapshotOutgoingLocked()
		a.mu.Unlock()
		a.writeOutgoingSnapshot(saved)
		a.changed()
		level, event := "info", "transfer.complete"
		if counts.Failed > 0 || counts.Skipped > 0 || len(p.Plan.Skipped) > 0 {
			level, event = "warn", "transfer.partial"
		}
		if out.State == "failed" {
			level, event = "error", "transfer.failed"
		}
		if out.State == "cancelled" {
			level, event = "warn", "transfer.cancelled"
		}
		a.logJobEvent(level, event, out.Message, out.ID, p.PID, p.Direction, out.State, transferStarted, nil)
		for _, detail := range summarizeResultReasons(transferStatus.Results, 5) {
			a.Log(detail)
		}
		if failed {
			if !cancelled && resumeSaved {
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
	state, approveErr := waitApproval(ctx, p.Client, response.ID)
	if approveErr != nil {
		return engine.Status{}, approveErr
	}
	out.State = "approved"
	out.Message = "对方已批准"
	a.mu.Lock()
	a.outgoing[out.ID] = out
	a.transferGrant = state.Grant
	transferCtl.Observe(state.PausedBy)
	a.mu.Unlock()
	a.changed()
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
	if req.Resume {
		resumeName := p.PID
		if req.Kind != "project" {
			resumeName = p.Name
		}
		if err := a.upsertResume(TransferResume{
			SchemaVersion: 1,
			ID:            response.ID, Kind: req.Kind, PeerID: p.Client.Info.ID, PeerAddress: p.Client.Address,
			Project: resumeName, Remote: p.RID, Direction: p.Direction,
			Grant: state.Grant, SourceRoot: p.Project.Path, Plan: plan,
			Rules: p.Project.Excludes, Created: engine.Now(), Touched: engine.Now(),
		}); err != nil {
			return engine.Status{}, fmt.Errorf("保存续传记录失败：%w", err)
		}
		resumeSaved = true
	}
	out.State = "transferring"
	out.Message = "正在传输"
	a.mu.Lock()
	p.Plan = plan
	a.outgoing[out.ID] = out
	a.mu.Unlock()
	a.changed()
	sourceRoot := p.Project.Path
	parallel, backup := a.transferSettings()
	result, e := engine.TransferControlled(ctx, p.Client, response.ID, sourceRoot, a.data, plan, p.Direction, state.Grant, p.Project.Excludes, parallel, a.cache, transferCtl, report, engine.TransferOptions{BackupEnabled: backup, KeepStage: p.Direction == "pull" && req.Resume})
	transferStatus = result
	if e != nil {
		cancelled = errors.Is(e, engine.ErrCancelled)
		return result, e
	}
	failed = false
	if req.Resume {
		if err := a.removeResume(response.ID); err != nil {
			a.Log("清理续传记录失败：" + err.Error())
		} else if p.Direction == "pull" {
			engine.CleanupTransferStage(a.data, p.Project.Path, response.ID)
		}
	}
	a.mu.Lock()
	a.message = result.Message
	a.preview = nil
	a.clearManifestCacheLocked()
	a.mu.Unlock()
	return result, nil
}

// pathLess orders paths segment by segment without allocating normalized keys.
// A directory always sorts before its descendants, and a subtree stays
// contiguous, which is what the review table expects.
func pathLess(a, b string) bool {
	for a != "" && b != "" {
		ai, bi := strings.IndexByte(a, '/'), strings.IndexByte(b, '/')
		as, bs := a, b
		if ai >= 0 {
			as = a[:ai]
		}
		if bi >= 0 {
			bs = b[:bi]
		}
		if as != bs {
			return as < bs
		}
		if ai < 0 || bi < 0 {
			return ai < 0 && bi >= 0
		}
		a, b = a[ai+1:], b[bi+1:]
	}
	return a < b
}

func summarizeResultReasons(results []engine.ActionResult, maxReasons int) []string {
	if len(results) == 0 || maxReasons <= 0 {
		return nil
	}
	type reasonGroup struct {
		message string
		sample  string
		count   int
	}
	groups := map[string]*reasonGroup{}
	for _, result := range results {
		if result.State == engine.ResultOK || result.State == "" {
			continue
		}
		message := strings.TrimSpace(result.Message)
		if message == "" {
			message = "状态：" + result.State
		}
		group := groups[message]
		if group == nil {
			group = &reasonGroup{message: message, sample: result.Path}
			groups[message] = group
		} else if group.sample == "" || (result.Path != "" && result.Path < group.sample) {
			group.sample = result.Path
		}
		group.count++
	}
	if len(groups) == 0 {
		return nil
	}
	ordered := make([]*reasonGroup, 0, len(groups))
	for _, group := range groups {
		ordered = append(ordered, group)
	}
	sort.Slice(ordered, func(i, j int) bool {
		if ordered[i].count != ordered[j].count {
			return ordered[i].count > ordered[j].count
		}
		return ordered[i].message < ordered[j].message
	})
	if len(ordered) > maxReasons {
		ordered = ordered[:maxReasons]
	}
	lines := make([]string, len(ordered))
	for i, group := range ordered {
		sample := group.sample
		if sample == "" {
			sample = "(未指定路径)"
		}
		lines[i] = fmt.Sprintf("传输失败原因（%d 个文件，示例 %s）：%s", group.count, sample, group.message)
	}
	return lines
}
