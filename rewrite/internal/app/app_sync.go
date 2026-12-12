package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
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
	client, peer, generation := a.client, a.peer, a.generation
	a.mu.Unlock()
	if client == nil || peer == nil {
		return fmt.Errorf("请先连接设备")
	}
	report, finish := a.relay(ctx, client, "walk", false, "", nil)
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
	p := &Preview{ID: engine.ID(), Kind: kind, PID: cmd.Project, RID: cmd.Remote, Direction: direction, Client: client}
	if kind == "file" || kind == "directory" {
		state, err := a.prepareStandalone(ctx, &cmd, kind, client, p, report)
		if err != nil {
			return err
		}
		if err := planSyncPreview(ctx, p, state, cmd.Selections, cmd.Exclusions, cmd.Mirror, false, peer.Capabilities); err != nil {
			return err
		}
	} else {
		if err := a.prepareProject(ctx, cmd, peer, p, report); err != nil {
			return err
		}
	}
	plan := p.Plan
	a.mu.Lock()
	if a.generation != generation {
		a.mu.Unlock()
		return fmt.Errorf("设备已切换，请重新检查")
	}
	a.preview = p
	a.message = "请确认传输内容"
	if len(plan.Actions) == 0 {
		a.message = "所选内容已同步"
		if len(plan.Skipped) > 0 {
			a.message = "所选内容仅包含已跳过的路径"
		}
	} else if len(plan.Skipped) > 0 {
		a.message = fmt.Sprintf("请确认传输内容（已跳过 %d 个路径）", len(plan.Skipped))
	}
	a.mu.Unlock()
	if len(plan.Skipped) > 0 {
		limit := len(plan.Skipped)
		if limit > 10 {
			limit = 10
		}
		for _, name := range plan.Skipped[:limit] {
			a.Log("已跳过路径：" + name)
		}
		if len(plan.Skipped) > limit {
			a.Log(fmt.Sprintf("已跳过 %d 个路径", len(plan.Skipped)))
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

func (a *App) prepareProject(ctx context.Context, cmd Command, peer *engine.Info, p *Preview, report engine.Reporter) error {
	a.service.Mu.Lock()
	project, ok := a.cfg.Projects[cmd.Project]
	fullCheck, parallel := a.cfg.FullCheck, a.cfg.Parallel
	a.service.Mu.Unlock()
	if !ok {
		return fmt.Errorf("请选择本机项目")
	}
	remote, ok := findRemoteProject(peer.Projects, cmd.Remote)
	if !ok {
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
	if mapping[cmd.Project] != cmd.Remote {
		mapping[cmd.Project] = cmd.Remote
		a.cfg.Mappings[peer.ID] = mapping
		a.save()
	}
	a.service.Mu.Unlock()
	rules, e := engine.MergeRules(project.Excludes, remote.Excludes)
	if e != nil {
		return e
	}
	project.Excludes = rules
	p.Project = project
	p.Name = project.Name
	p.SourceRoot = project.Path
	quick := !fullCheck && peer.Capabilities["quick_sync"]
	key := fmt.Sprintf("%s|%s|%s|%t", cmd.Project, cmd.Remote, peer.ID, quick)
	a.mu.Lock()
	cached := cmd.Reuse && a.scanKey == key && a.local != nil && a.remote != nil
	state := prepareState{source: a.local, target: a.remote, sourceSkipped: a.localSkipped, targetSkipped: a.remoteSkipped}
	a.mu.Unlock()
	if !cached {
		state, e = scanProjectPair(ctx, p.Client, project, remote.ID, quick, parallel, a.cache, report)
		if e != nil {
			return e
		}
		a.mu.Lock()
		if a.client == p.Client {
			a.scanKey = key
			a.local, a.remote = state.source, state.target
			a.localSkipped, a.remoteSkipped = state.sourceSkipped, state.targetSkipped
		}
		a.mu.Unlock()
	}
	return planSyncPreview(ctx, p, state, cmd.Selections, cmd.Exclusions, cmd.Mirror, quick, peer.Capabilities)
}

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

const controlLinkTimeout = 15 * time.Second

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

func (a *App) resumeTransfer(ctx context.Context, id string) (err error) {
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
	var state engine.Status
	var reply engine.ResumeReply
	if err := retryIdempotentControlCall(ctx, client, "POST", "/jobs/"+id+"/resume-request", nil, nil, resume.Grant); err != nil {
		if !isResumeGone(err) {
			return err
		}
		// The receiver may already have committed the job before the old connection was lost.
		if probeErr := queryJobStatus(ctx, client, id, &state); probeErr != nil && !isResumeGone(probeErr) {
			return fmt.Errorf("无法确认对端续传状态：%w", probeErr)
		}
		if state.State != "complete" {
			// A record left by a terminal/removed peer job otherwise stays in
			// the history forever and every retry only produces a delete
			// prompt. Remove the pointer first, then cascade local stage cleanup.
			if removeErr := a.dropResumeAndArtifacts(resume, client, true); removeErr != nil {
				a.Log("清理失效续传记录失败：" + removeErr.Error())
			}
			return fmt.Errorf("对端续传会话已失效，已清理本地记录；请重新检查并开始新的同步")
		}
	}
	approved := false
	reqKind := resume.Kind
	if reqKind == "" {
		reqKind = "project"
	}
	reportPlan := resume.Plan
	if len(resume.DestinationSkipped) > 0 {
		reportPlan.Actions = slices.Concat(resume.Plan.Actions, resume.DestinationSkipped)
	}
	out := engine.JobView{
		ID:        id,
		Initiator: resume.Initiator,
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
	defer func() {
		if err == nil || out.State != "resume-waiting" {
			return
		}
		out.State, out.Message = "interrupted", err.Error()
		a.mu.Lock()
		a.outgoing[id] = out
		saved := a.snapshotOutgoingLocked()
		a.mu.Unlock()
		a.writeOutgoingSnapshot(saved)
		a.changed()
	}()
	deadline := time.Now().Add(10 * time.Minute)
	lastReply := time.Now()
	for time.Now().Before(deadline) {
		var pollErr error
		if state.State != "complete" {
			pollErr = queryJobStatus(ctx, client, id, &state)
		}
		if pollErr != nil {
			if ctx.Err() != nil {
				return engine.ContextError(ctx)
			}
			if isResumeGone(pollErr) {
				if removeErr := a.dropResumeAndArtifacts(resume, client, true); removeErr != nil {
					a.Log("清理失效续传记录失败：" + removeErr.Error())
				}
				return fmt.Errorf("对端续传会话已失效，已清理本地记录；请重新检查并开始新的同步")
			}
			if engine.IsRetryableTransferError(pollErr) {
				if time.Since(lastReply) >= controlLinkTimeout {
					return fmt.Errorf("等待对端同意续传：%w", engine.ErrPeerDisconnected)
				}
				if waitErr := waitControlRetry(ctx, time.Second); waitErr != nil {
					return waitErr
				}
				continue
			}
			return pollErr
		}
		lastReply = time.Now()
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
			results := appendDestinationSkips(state.Results, resume.DestinationSkipped)
			out.ResultCounts = engine.CountResults(results, len(reportPlan.Actions), true)
			out.ResultCounts.Skipped += len(resume.Plan.Skipped)
			a.mu.Lock()
			a.outgoing[id] = out
			a.lastResult = &TransferResult{ID: id, Name: resume.Project, Direction: resume.Direction, State: "complete", Message: msg, Summary: engine.Summary(reportPlan), Plan: reportPlan, Results: results, Created: engine.Now()}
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
	report, finish := a.relay(ctx, client, "transfer", false, id, nil)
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
	if err != nil && resume.Initiator == engine.InitiatorAgent && result.LocalApplied {
		result.Message = agentPullFinishUnconfirmed.Message
		a.Log(result.Message)
		err = nil
	}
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
		} else if errors.Is(err, engine.ErrPeerDisconnected) {
			out.State, out.Message = "interrupted", "与对端连接已断开，可从历史继续"
		} else {
			out.State = "failed"
			out.Message = err.Error()
		}
		a.outgoing[id] = out
		a.lastResult = &TransferResult{ID: id, Name: resume.Project, Direction: resume.Direction, State: out.State, Message: out.Message, Summary: engine.Summary(reportPlan), Plan: reportPlan, Results: appendDestinationSkips(result.Results, resume.DestinationSkipped), Created: engine.Now()}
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
	results := appendDestinationSkips(result.Results, resume.DestinationSkipped)
	out.ResultCounts = engine.CountResults(results, len(reportPlan.Actions), true)
	out.ResultCounts.Skipped += len(resume.Plan.Skipped)
	a.outgoing[id] = out
	a.lastResult = &TransferResult{ID: id, Name: resume.Project, Direction: resume.Direction, State: "complete", Message: result.Message, Summary: engine.Summary(reportPlan), Plan: reportPlan, Results: results, Created: engine.Now()}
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
	const approvalWait = 610 * time.Second
	var deadline time.Time
	var state engine.Status
	wait := 150 * time.Millisecond
	lastReply := time.Now()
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
			if time.Since(lastReply) >= controlLinkTimeout {
				return state, fmt.Errorf("等待对端批准：%w", engine.ErrPeerDisconnected)
			}
			if !deadline.IsZero() && time.Now().After(deadline) {
				return state, fmt.Errorf("等待对端批准超时")
			}
			if e := waitControlRetry(ctx, time.Second); e != nil {
				return state, e
			}
			continue
		}
		lastReply = time.Now()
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
				deadline = time.Now().Add(approvalWait)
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
		if engine.Terminal(v.State) || v.State == "interrupted" {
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
	req := a.syncRequest(p, engine.ID())
	if req.Kind == "project" && p.Client.Info.Capabilities["auto_approval"] {
		token, err := a.autoApprovalToken(p)
		if err != nil && !errors.Is(err, terminal.ErrVaultUnsupported) {
			return engine.Status{}, fmt.Errorf("读取自动批准凭据失败：%w", err)
		}
		if err == nil {
			req.AutoToken = token
		}
	}
	result, err := a.transferPreview(ctx, p, req, nil)
	if err == nil {
		a.mu.Lock()
		a.message = result.Message
		if a.preview == p {
			a.preview = nil
			a.clearManifestCacheLocked()
		}
		a.mu.Unlock()
		a.changed()
	}
	return result, err
}

func (a *App) syncRequest(p *Preview, requestID string) engine.Request {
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
	return req
}

func (a *App) transferPreview(ctx context.Context, p *Preview, req engine.Request, observe engine.Reporter) (result engine.Status, err error) {
	agent := req.Initiator == engine.InitiatorAgent
	unlockPaths, lockErr := a.lockPreviewPaths(p)
	if lockErr != nil {
		return engine.Status{}, lockErr
	}
	defer unlockPaths()
	a.report(engine.Progress{TaskID: req.RequestID, Phase: "request"})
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
			break
		}
		if !engine.IsRetryableTransferError(e) {
			break
		}
		if err := waitControlRetry(ctx, time.Duration(i+1)*250*time.Millisecond); err != nil {
			e = err
			break
		}
	}
	if e != nil {
		switch {
		case agent && ctx.Err() != nil:
			return cancelAgentPeerTransfer(p.Client, req.RequestID, false)
		case ctx.Err() != nil:
			return engine.Status{}, engine.ErrCancelled
		case agent && engine.IsRetryableTransferError(e):
			probe, stop := context.WithTimeout(ctx, 5*time.Second)
			var existing engine.Status
			queryErr := queryJobStatus(probe, p.Client, req.RequestID, &existing)
			stop()
			if queryErr != nil {
				settled, settleErr := cancelAgentPeerTransfer(p.Client, req.RequestID, false)
				if settleErr != nil || ctx.Err() != nil {
					return settled, settleErr
				}
				return engine.Status{}, e
			}
			response.ID = existing.ID
		default:
			return engine.Status{}, e
		}
	}
	report, finish := a.relay(ctx, p.Client, "approval", true, req.RequestID, observe)
	defer finish()
	out := engine.JobView{ID: response.ID, Name: p.Name, Kind: req.Kind, Direction: p.Direction, Requester: req.Requester, Initiator: req.Initiator, Created: engine.Now(), Summary: p.Metrics, State: "waiting", Outgoing: true}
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
	plan := p.Plan
	var approvalSkipped []engine.Action
	defer func() {
		if agent && failed {
			switch {
			case ctx.Err() != nil || cancelled:
				if observe != nil {
					observe(engine.Progress{TaskID: response.ID, Phase: "cancel-requested"})
				}
				result, err = cancelAgentPeerTransfer(p.Client, response.ID, true)
				failed = result.State != "complete"
			case resumeSaved && !engine.Terminal(result.State):
				result.State, result.Message = "interrupted", "传输中断，可从历史继续"
			case !engine.Terminal(result.State):
				settled, settleErr := cancelAgentPeerTransfer(p.Client, response.ID, true)
				if settleErr != nil {
					result, err = settled, settleErr
				} else if settled.State == "complete" {
					result, err, failed = settled, nil, false
				}
			}
			if resumeSaved && engine.Terminal(result.State) {
				if removeErr := a.removeResume(response.ID); removeErr != nil {
					a.Log("清理续传记录失败：" + removeErr.Error())
				}
			}
		}
		result.ID = response.ID
		resultPlan := plan
		if agent {
			result.Results = appendDestinationSkips(result.Results, approvalSkipped)
			resultPlan = p.Plan
		}
		a.mu.Lock()
		out.State = "complete"
		out.Message = strings.TrimSpace(result.Message)
		if out.Message == "" {
			out.Message = "已完成"
		}
		if failed {
			if agent {
				switch result.State {
				case "cancelled", "rejected", "expired", "interrupted":
					out.State = result.State
				case "cancel_requested":
					out.State, out.Message = "failed", "已请求取消，等待对端确认"
				default:
					out.State, out.Message = "failed", transferFailureMessage(result.Message, err)
				}
			} else if cancelled || ctx.Err() != nil || errors.Is(ctx.Err(), context.Canceled) {
				out.State = "cancelled"
				out.Message = "已取消"
			} else if resumeSaved && errors.Is(err, engine.ErrPeerDisconnected) {
				out.State, out.Message = "interrupted", "与对端连接已断开，可从历史继续"
			} else {
				out.State, out.Message = "failed", transferFailureMessage(result.Message, err)
			}
		}
		counts := engine.CountResults(result.Results, len(resultPlan.Actions), out.State == "complete")
		out.ResultCounts = counts
		a.lastResult = &TransferResult{ID: out.ID, Name: p.Name, Direction: p.Direction, State: out.State, Message: out.Message, Summary: p.Metrics, Plan: resultPlan, Results: result.Results, Created: engine.Now()}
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
		var fields map[string]any
		if agent {
			fields = map[string]any{"initiator": req.Initiator}
		}
		a.logJobEvent(level, event, out.Message, out.ID, p.PID, p.Direction, out.State, transferStarted, fields)
		for _, detail := range summarizeResultReasons(result.Results, 5) {
			a.Log(detail)
		}
		if failed && !agent {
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
		if agent && req.Kind != "project" && state.State == "complete" {
			failed = false
			return state, nil
		}
		return state, approveErr
	}
	out.State = "approved"
	out.Message = "对方已批准"
	a.mu.Lock()
	a.outgoing[out.ID] = out
	a.transferGrant = state.Grant
	transferCtl.Observe(state.PausedBy)
	a.mu.Unlock()
	a.changed()
	if (p.Kind == "directory" || agent && p.Kind == "file") && len(state.Skip) > 0 {
		skipped := map[string]bool{}
		for _, path := range state.Skip {
			skipped[path] = true
		}
		actions := []engine.Action{}
		for _, v := range plan.Actions {
			if skipped[v.Path] && (v.Op == "copy" || agent && v.Op == "mkdir") {
				if agent {
					approvalSkipped = append(approvalSkipped, v)
				}
				continue
			}
			actions = append(actions, v)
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
			ID:            response.ID, Kind: req.Kind, Initiator: req.Initiator, PeerID: p.Client.Info.ID, PeerAddress: p.Client.Address,
			Project: resumeName, Remote: p.RID, Direction: p.Direction,
			Grant: state.Grant, SourceRoot: p.Project.Path, Plan: plan,
			DestinationSkipped: approvalSkipped,
			Rules:              p.Project.Excludes, Created: engine.Now(), Touched: engine.Now(),
		}); err != nil {
			return engine.Status{}, fmt.Errorf("保存续传记录失败：%w", err)
		}
		resumeSaved = true
	}
	out.State = "transferring"
	out.Message = "正在传输"
	a.mu.Lock()
	a.outgoing[out.ID] = out
	a.mu.Unlock()
	a.changed()
	if observe != nil {
		observe(engine.Progress{TaskID: out.ID, Phase: "transfer"})
	}
	sourceRoot := p.Project.Path
	parallel, backup := a.transferSettings()
	result, e = engine.TransferControlled(ctx, p.Client, response.ID, sourceRoot, a.data, plan, p.Direction, state.Grant, p.Project.Excludes, parallel, a.cache, transferCtl, report, engine.TransferOptions{BackupEnabled: backup, KeepStage: p.Direction == "pull" && req.Resume})
	if e != nil && (!agent || !result.LocalApplied) {
		cancelled = errors.Is(e, engine.ErrCancelled)
		return result, e
	}
	failed = false
	if e != nil {
		result.State, result.Message = "complete", agentPullFinishUnconfirmed.Message
		e = agentPullFinishUnconfirmed
	}
	if req.Resume {
		if err := a.removeResume(response.ID); err != nil {
			a.Log("清理续传记录失败：" + err.Error())
		} else if p.Direction == "pull" {
			engine.CleanupTransferStage(a.data, p.Project.Path, response.ID)
		}
	}
	return result, e
}

func transferFailureMessage(message string, err error) string {
	if err != nil {
		return err.Error()
	}
	if message = strings.TrimSpace(message); message != "" {
		return message
	}
	return "传输未完成"
}

func appendDestinationSkips(results []engine.ActionResult, skipped []engine.Action) []engine.ActionResult {
	for _, action := range skipped {
		results = append(results, engine.ActionResult{Path: action.Path, Op: action.Op, State: engine.ResultSkipped})
	}
	return results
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
