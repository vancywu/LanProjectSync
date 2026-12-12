package app

import (
	"context"
	"errors"
	"slices"
	"time"

	"lanprojectsync/internal/agentapi"
	"lanprojectsync/internal/engine"
)

const agentPreviewTTL = 10 * time.Minute
const agentPreviewLabel = "Harness 正在检查同步内容"

var (
	agentBusy          = &agentapi.Error{Code: "BUSY", Message: "当前任务尚未结束"}
	agentJobNotFound   = &agentapi.Error{Code: "JOB_NOT_FOUND", Message: "找不到当前会话的任务"}
	agentPreviewExpiry = &agentapi.Error{Code: "PREVIEW_EXPIRED", Message: "预览已过期，请重新检查"}
)

type agentPreviewJob struct {
	owner     *agentapi.Session
	input     agentapi.SyncPreviewInput
	cancel    context.CancelFunc
	done      chan struct{}
	status    agentapi.JobOutput
	plan      *Preview
	expiresAt time.Time
}

func validAgentPreview(input agentapi.SyncPreviewInput) bool {
	if input.PeerID == "" || input.LocalProjectID == "" || input.RemoteProjectID == "" || input.Direction != "push" && input.Direction != "pull" {
		return false
	}
	if len(input.Selections) > 100_000 || len(input.Exclusions) > 100_000 {
		return false
	}
	for _, selection := range input.Selections {
		if selection == "" {
			continue
		}
		if _, err := engine.Relative(selection); err != nil {
			return false
		}
	}
	for _, exclusion := range input.Exclusions {
		if _, err := engine.Relative(exclusion); err != nil {
			return false
		}
	}
	return true
}

func (a *App) agentPreviewProject(input agentapi.SyncPreviewInput) (engine.Project, bool, int, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.service.Mu.Lock()
	defer a.service.Mu.Unlock()
	if !a.cfg.Agent.Enabled || a.quitting {
		return engine.Project{}, false, 0, agentDisabled
	}
	project, exists := a.cfg.Projects[input.LocalProjectID]
	_, pin := a.agentPairedAddressLocked(input.PeerID)
	if !exists || pin == "" || !slices.Contains(a.cfg.Agent.LocalProjects, input.LocalProjectID) || !slices.Contains(a.cfg.Agent.Peers[input.PeerID], input.RemoteProjectID) {
		return engine.Project{}, false, 0, agentDenied
	}
	return project, a.cfg.FullCheck, a.cfg.Parallel, nil
}

func (a *App) startAgentPreview(session *agentapi.Session, input agentapi.SyncPreviewInput) (agentapi.JobAccepted, error) {
	if !validAgentPreview(input) {
		return agentapi.JobAccepted{}, agentBadInput
	}
	if _, _, _, err := a.agentPreviewProject(input); err != nil {
		return agentapi.JobAccepted{}, err
	}
	a.agentPreviewMu.Lock()
	defer a.agentPreviewMu.Unlock()
	previous := a.agentPreview
	if previous != nil && (previous.status.State == agentapi.JobPreparing || previous.status.State == agentapi.JobCancelRequested) {
		return agentapi.JobAccepted{}, agentBusy
	}
	if err := a.idle(); err != nil {
		return agentapi.JobAccepted{}, agentBusy
	}
	ctx, cancel, err := a.beginTask(agentPreviewLabel)
	if err != nil {
		return agentapi.JobAccepted{}, agentBusy
	}
	if previous != nil {
		previous.plan, previous.status.Preview = nil, nil
		previous.cancel()
	}
	id := engine.ID()
	job := &agentPreviewJob{
		owner: session, input: input, cancel: cancel, done: make(chan struct{}),
		status: agentapi.JobOutput{JobID: id, State: agentapi.JobPreparing, Phase: "connect"},
	}
	a.agentPreview = job
	go a.runAgentPreview(ctx, job)
	return agentapi.JobAccepted{JobID: id}, nil
}

func (a *App) agentPreviewStatus(session *agentapi.Session, id string, cancel bool) (agentapi.JobOutput, error) {
	if id == "" {
		return agentapi.JobOutput{}, agentBadInput
	}
	a.agentPreviewMu.Lock()
	defer a.agentPreviewMu.Unlock()
	job := a.agentPreview
	if job == nil || job.owner != session || job.status.JobID != id {
		return agentapi.JobOutput{}, agentJobNotFound
	}
	if job.status.State == agentapi.JobExpired {
		return agentapi.JobOutput{}, agentPreviewExpiry
	}
	if cancel {
		switch job.status.State {
		case agentapi.JobPreparing:
			job.status.State = agentapi.JobCancelRequested
			job.cancel()
		case agentapi.JobCompleted:
			job.status.State = agentapi.JobCancelled
			job.plan, job.status.Preview = nil, nil
			job.cancel()
		}
	} else if _, _, _, err := a.agentPreviewProject(job.input); err != nil {
		job.cancel()
		return agentapi.JobOutput{}, err
	}
	return job.status, nil
}

func (a *App) stopAgentPreview() {
	a.agentPreviewMu.Lock()
	job := a.agentPreview
	if job != nil {
		job.cancel()
	}
	a.agentPreviewMu.Unlock()
	if job == nil {
		return
	}
	<-job.done
	a.agentPreviewMu.Lock()
	if a.agentPreview == job {
		a.agentPreview = nil
	}
	a.agentPreviewMu.Unlock()
}

func (a *App) runAgentPreview(ctx context.Context, job *agentPreviewJob) {
	defer close(job.done)
	defer job.cancel()
	stop := context.AfterFunc(job.owner, job.cancel)
	defer stop()
	report := func(progress engine.Progress) {
		a.agentPreviewMu.Lock()
		progress.TaskID = job.status.JobID
		job.status.Phase, job.status.Done, job.status.Total = progress.Phase, progress.Done, progress.Total
		a.agentPreviewMu.Unlock()
		a.report(progress)
	}
	report(engine.Progress{Phase: "connect"})
	preview, err := a.prepareAgentPreview(ctx, job.input, report)
	var result *agentapi.SyncPreviewResult
	if err == nil {
		result = agentPreviewResult(job.input, preview)
	}
	if ctx.Err() != nil {
		err = engine.ErrCancelled
	}
	a.endTask(agentPreviewLabel, err)

	a.agentPreviewMu.Lock()
	if a.agentPreview != job {
		a.agentPreviewMu.Unlock()
		return
	}
	if job.owner.Err() != nil {
		a.agentPreview = nil
		a.agentPreviewMu.Unlock()
		return
	}
	if ctx.Err() != nil || errors.Is(err, engine.ErrCancelled) {
		job.status.State = agentapi.JobCancelled
		a.agentPreviewMu.Unlock()
		return
	}
	if err != nil {
		job.status.State = agentapi.JobFailed
		if !errors.As(err, &job.status.Error) {
			job.status.Error = &agentapi.Error{Code: "PREVIEW_FAILED", Message: "无法生成同步预览，请在桌面端查看详情"}
		}
		a.agentPreviewMu.Unlock()
		return
	}
	expires := time.Now().Add(agentPreviewTTL)
	job.expiresAt = expires
	result.ExpiresAt = expires.UTC().Format(time.RFC3339)
	job.plan = preview
	job.status.Preview = result
	job.status.State, job.status.Phase = agentapi.JobCompleted, "complete"
	a.agentPreviewMu.Unlock()

	timer := time.NewTimer(time.Until(expires))
	defer timer.Stop()
	state := agentapi.JobExpired
	select {
	case <-ctx.Done():
		state = agentapi.JobCancelled
	case <-timer.C:
	}
	a.agentPreviewMu.Lock()
	defer a.agentPreviewMu.Unlock()
	if a.agentPreview == job {
		job.plan, job.status.Preview = nil, nil
		if job.owner.Err() != nil {
			a.agentPreview = nil
		} else if job.status.State == agentapi.JobCompleted {
			job.status.State = state
		}
	}
}

func (a *App) prepareAgentPreview(ctx context.Context, input agentapi.SyncPreviewInput, report engine.Reporter) (*Preview, error) {
	project, fullCheck, parallel, err := a.agentPreviewProject(input)
	if err != nil {
		return nil, err
	}
	if err := a.service.RecoveryError(project.Path); err != nil {
		return nil, err
	}
	peer, err := a.agentPeerFor(ctx, input.PeerID, input.RemoteProjectID)
	if err != nil {
		return nil, err
	}
	defer peer.close()
	remote, ok := findRemoteProject(peer.info.Projects, input.RemoteProjectID)
	if !ok {
		return nil, agentDenied
	}
	project.Excludes, err = engine.MergeRules(project.Excludes, remote.Excludes, peer.excludes)
	if err != nil {
		return nil, err
	}
	quick := !fullCheck && peer.info.Capabilities["quick_sync"]
	state, err := scanProjectPair(ctx, peer.client, project, remote.ID, quick, parallel, a.cache, report)
	if err != nil {
		return nil, err
	}
	report(engine.Progress{Phase: "plan"})
	preview := &Preview{
		ID: engine.ID(), Kind: "project", Name: project.Name, Project: project, SourceRoot: project.Path,
		PID: input.LocalProjectID, RID: remote.ID, Client: peer.client, Direction: input.Direction,
	}
	if err := planSyncPreview(ctx, preview, state, input.Selections, input.Exclusions, input.Mirror, quick, peer.info.Capabilities); err != nil {
		return nil, err
	}
	if _, _, _, err := a.agentPreviewProject(input); err != nil {
		return nil, err
	}
	return preview, nil
}

func agentPreviewResult(input agentapi.SyncPreviewInput, preview *Preview) *agentapi.SyncPreviewResult {
	const sampleLimit = 12
	result := &agentapi.SyncPreviewResult{
		PreviewID: preview.ID,
		PeerID:    input.PeerID, LocalProjectID: preview.PID, RemoteProjectID: preview.RID, Direction: preview.Direction, Mirror: preview.Plan.Mirror,
		Summary: agentapi.PreviewSummary{New: preview.Metrics.Copy, Delete: preview.Metrics.Delete, Mkdir: preview.Metrics.Mkdir,
			Skipped: len(preview.Plan.Skipped), TotalBytes: preview.Metrics.Bytes},
		SampleActions: make([]agentapi.PreviewAction, 0, min(sampleLimit, len(preview.Plan.Actions))),
	}
	for _, action := range preview.Plan.Actions {
		status := actionStatus(action)
		if status == "overwrite" {
			result.Summary.New--
			result.Summary.Overwrite++
		}
		if len(result.SampleActions) == sampleLimit || len(action.Path) > 1024 {
			continue
		}
		size := int64(0)
		if action.After != nil {
			size = action.After.Size
		} else if action.Before != nil {
			size = action.Before.Size
		}
		result.SampleActions = append(result.SampleActions, agentapi.PreviewAction{Op: action.Op, Status: status, Path: action.Path, Size: size})
	}
	return result
}
