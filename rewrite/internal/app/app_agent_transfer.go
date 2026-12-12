package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"lanprojectsync/internal/agentapi"
	"lanprojectsync/internal/engine"
)

const agentTransferLabel = "正在处理 Harness 传输"
const agentConfirmTTL = time.Minute

var (
	agentRequestConflict       = &agentapi.Error{Code: "REQUEST_CONFLICT", Message: "此操作编号已用于另一项传输"}
	agentTransferUnsupported   = &agentapi.Error{Code: "UNSUPPORTED_CAPABILITY", Message: "请先将对端更新到支持此 Harness 传输操作的版本"}
	agentConfirmationExpired   = &agentapi.Error{Code: "CONFIRMATION_EXPIRED", Message: "本机确认已过期，请重新发起传输"}
	agentPullFinishUnconfirmed = &agentapi.Error{Code: "FINISH_UNCONFIRMED", Message: "本机已应用拉取结果，对端尚未确认回执"}
)

type agentTransferScope struct {
	peerID, localID, remoteID string
	direction                 string
	mirror                    bool
}

type agentTransferInput struct {
	previewID string
	send      agentapi.SendInput
}

type agentTransferJob struct {
	owner                        *agentapi.Session
	scope                        agentTransferScope
	input                        agentTransferInput
	anchorPath, pin              string
	plan                         *Preview
	peerName, remoteName         string
	expiresAt                    time.Time
	decision                     chan struct{}
	decided, approved, submitted bool
	cancel                       context.CancelFunc
	done                         chan struct{}
	status                       agentapi.JobOutput
}

type agentConfirmationView struct {
	JobID      string      `json:"job_id"`
	Preview    PreviewView `json:"preview"`
	PeerName   string      `json:"peer_name"`
	RemoteName string      `json:"remote_name"`
	ExpiresAt  string      `json:"expires_at"`
	Skipped    int         `json:"skipped"`
	Scope      string      `json:"scope"`
	Direction  string      `json:"direction"`
	Mirror     bool        `json:"mirror"`
	SourcePath string      `json:"source_path,omitempty"`
}

func (a *App) agentTransferProject(scope agentTransferScope) (engine.Project, string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.service.Mu.Lock()
	defer a.service.Mu.Unlock()
	settings := a.cfg.Agent
	if !settings.Enabled || a.quitting {
		return engine.Project{}, "", agentDisabled
	}
	project, exists := a.cfg.Projects[scope.localID]
	remote, peerAllowed := settings.Peers[scope.peerID]
	_, pin := a.agentPairedAddressLocked(scope.peerID)
	if !exists || !peerAllowed || pin == "" || !slices.Contains(settings.LocalProjects, scope.localID) {
		return engine.Project{}, "", agentDenied
	}
	if scope.remoteID == "" {
		grant := engine.AgentSendGrant{PeerID: scope.peerID, LocalProjectID: scope.localID}
		if !settings.SendEnabled || !slices.Contains(settings.SendGrants, grant) {
			return engine.Project{}, "", agentDenied
		}
		return project, pin, nil
	}
	enabled, grants := settings.PushEnabled, settings.PushGrants
	if scope.direction == "pull" {
		enabled, grants = settings.PullEnabled, settings.PullGrants
	}
	if !enabled || !slices.Contains(remote, scope.remoteID) || !slices.ContainsFunc(grants, func(grant engine.AgentSyncGrant) bool {
		return grant.PeerID == scope.peerID && grant.LocalProjectID == scope.localID && grant.RemoteProjectID == scope.remoteID && (!scope.mirror || grant.Mirror)
	}) {
		return engine.Project{}, "", agentDenied
	}
	return project, pin, nil
}

func (scope agentTransferScope) supported(info engine.Info) bool {
	return info.Capabilities["agent_sync_origin"] &&
		(scope.remoteID != "" && scope.direction == "push" && !scope.mirror || info.Capabilities["agent_transfer"])
}

func (a *App) startAgentTransfer(owner *agentapi.Session, requestID string, input agentTransferInput) (agentapi.JobOutput, error) {
	if len(requestID) != 32 || strings.Trim(requestID, "0123456789abcdef") != "" {
		return agentapi.JobOutput{}, agentBadInput
	}
	a.agentPreviewMu.Lock()
	defer a.agentPreviewMu.Unlock()
	receipts := a.agentTransfers[owner]
	if prior := receipts[requestID]; prior != nil {
		if prior.input != input {
			return agentapi.JobOutput{}, agentRequestConflict
		}
		return a.agentTransferStatus(prior.status, 0), nil
	}
	if owner.Err() != nil {
		return agentapi.JobOutput{}, agentPreviewExpiry
	}
	var plan *Preview
	var scope agentTransferScope
	prepared := a.agentPreview
	if input.previewID != "" {
		if prepared == nil || prepared.owner != owner || prepared.plan == nil || prepared.plan.ID != input.previewID || time.Now().After(prepared.expiresAt) {
			return agentapi.JobOutput{}, agentPreviewExpiry
		}
		plan = prepared.plan
		if len(plan.Plan.Actions) == 0 {
			return agentapi.JobOutput{}, &agentapi.Error{Code: "NO_CHANGES", Message: "所选范围无需传输"}
		}
		scope = agentTransferScope{peerID: prepared.input.PeerID, localID: plan.PID, remoteID: plan.RID, direction: plan.Direction, mirror: plan.Plan.Mirror}
	} else {
		scope = agentTransferScope{peerID: input.send.PeerID, localID: input.send.LocalProjectID, direction: "push"}
	}
	project, pin, err := a.agentTransferProject(scope)
	if err != nil {
		return agentapi.JobOutput{}, err
	}
	var peerName, remoteName string
	if plan != nil {
		if project.Path != plan.SourceRoot || pin != plan.Client.Pin() {
			return agentapi.JobOutput{}, agentPreviewExpiry
		}
		info := plan.Client.Info
		if !scope.supported(info) {
			return agentapi.JobOutput{}, agentTransferUnsupported
		}
		remote, ok := findRemoteProject(info.Projects, plan.RID)
		if !ok {
			return agentapi.JobOutput{}, agentDenied
		}
		peerName, remoteName = info.Name, remote.Name
	}
	if a.activeAgentTransfer != nil || a.idle() != nil {
		return agentapi.JobOutput{}, agentBusy
	}
	ctx, cancel, err := a.beginTask(agentTransferLabel)
	if err != nil {
		return agentapi.JobOutput{}, agentBusy
	}
	if receipts == nil {
		if a.agentTransfers == nil {
			a.agentTransfers = make(map[*agentapi.Session]map[string]*agentTransferJob)
		}
		receipts = make(map[string]*agentTransferJob)
		a.agentTransfers[owner] = receipts
		context.AfterFunc(owner, func() { a.detachAgentTransfers(owner) })
	}
	job := &agentTransferJob{
		owner: owner, scope: scope, input: input, plan: plan, anchorPath: project.Path, pin: pin, peerName: peerName, remoteName: remoteName,
		decision: make(chan struct{}), cancel: cancel, done: make(chan struct{}),
		status: agentapi.JobOutput{JobID: engine.ID(), RequestID: requestID, State: agentapi.JobPreparing, Phase: "walk"},
	}
	if plan != nil {
		job.expiresAt = time.Now().Add(agentConfirmTTL)
		job.status.State, job.status.Phase = agentapi.JobLocalConfirm, "agent-confirmation"
		prepared.plan, prepared.status.Preview = nil, nil
		prepared.status.State = agentapi.JobExpired
		prepared.cancel()
	}
	receipts[requestID] = job
	a.activeAgentTransfer = job
	a.changed()
	go a.runAgentTransfer(ctx, job)
	return job.status, nil
}

func (a *App) actionAgentTransferDecision(cmd Command) error {
	a.agentPreviewMu.Lock()
	defer a.agentPreviewMu.Unlock()
	job := a.activeAgentTransfer
	if job == nil || job.status.JobID != cmd.ID || job.status.State != agentapi.JobLocalConfirm || job.decided || job.owner.Err() != nil || !time.Now().Before(job.expiresAt) {
		return agentConfirmationExpired
	}
	job.decided = true
	job.approved = cmd.Action == "agent-approve-transfer"
	if job.approved {
		job.status.State, job.status.Phase = agentapi.JobPreparing, "connect"
	}
	close(job.decision)
	a.changed()
	return nil
}

func (a *App) detachAgentTransfers(owner *agentapi.Session) {
	a.agentPreviewMu.Lock()
	defer a.agentPreviewMu.Unlock()
	delete(a.agentTransfers, owner)
	if job := a.activeAgentTransfer; job != nil && job.owner == owner && !job.submitted {
		job.cancel()
	}
}

func (a *App) stopAgentTransfers() {
	a.agentPreviewMu.Lock()
	job := a.activeAgentTransfer
	a.agentTransfers = nil
	if job != nil {
		job.cancel()
	}
	a.agentPreviewMu.Unlock()
	if job != nil {
		<-job.done
	}
}

func (a *App) cancelAgentTransferForPeer(peerID string) {
	a.agentPreviewMu.Lock()
	defer a.agentPreviewMu.Unlock()
	if job := a.activeAgentTransfer; job != nil && job.scope.peerID == peerID {
		job.cancel()
	}
	if preview := a.agentPreview; preview != nil && preview.input.PeerID == peerID {
		preview.cancel()
		a.agentPreview = nil
	}
}

func (a *App) agentJobStatus(owner *agentapi.Session, input agentapi.JobInput, cancel bool) (agentapi.JobOutput, error) {
	if input.JobID == "" || input.Cursor < 0 {
		return agentapi.JobOutput{}, agentBadInput
	}
	a.agentPreviewMu.Lock()
	for _, job := range a.agentTransfers[owner] {
		if job.status.JobID != input.JobID {
			continue
		}
		if cancel && a.activeAgentTransfer == job {
			job.status.State = agentapi.JobCancelRequested
			job.cancel()
			a.changed()
		}
		status := job.status
		a.agentPreviewMu.Unlock()
		return a.agentTransferStatus(status, input.Cursor), nil
	}
	a.agentPreviewMu.Unlock()
	return a.agentPreviewStatus(owner, input.JobID, cancel)
}

func (a *App) agentTransferStatus(status agentapi.JobOutput, cursor int) agentapi.JobOutput {
	a.mu.Lock()
	defer a.mu.Unlock()
	if status.State == agentapi.JobTransferring && a.transferID == status.JobID && a.transferCtl != nil && a.transferCtl.PausedBy() != "" {
		status.State = agentapi.JobPaused
	}
	if status.Result == nil {
		return status
	}
	result := *status.Result
	if result.CanResume {
		result.CanResume = slices.ContainsFunc(a.resumes, func(resume TransferResume) bool { return resume.ID == status.JobID })
		if resumed := a.outgoing[status.JobID]; resumed.State == "complete" {
			counts := resumed.ResultCounts
			status.State, status.Error = agentCompletionState(counts), nil
			result = agentapi.JobResult{OK: counts.OK, Failed: counts.Failed, Skipped: counts.Skipped, NotRun: counts.NotRun}
		}
	}
	if current := a.lastResult; current != nil && current.ID == status.JobID {
		total := len(current.Results) + len(current.Plan.Skipped)
		length := 0
		for cursor < total && len(result.Entries) < agentapi.PageSize && length < 64<<10 {
			var entry agentapi.JobResultEntry
			if cursor < len(current.Results) {
				item := current.Results[cursor]
				entry = agentapi.JobResultEntry{Path: item.Path, Op: item.Op, State: item.State}
			} else {
				entry = agentapi.JobResultEntry{Path: current.Plan.Skipped[cursor-len(current.Results)], State: engine.ResultSkipped}
			}
			result.Entries = append(result.Entries, entry)
			length += len(entry.Path)
			cursor++
		}
		if cursor < total {
			result.NextCursor = cursor
		}
	}
	status.Result = &result
	return status
}

func (a *App) agentActivity() (*agentConfirmationView, bool) {
	a.agentPreviewMu.Lock()
	defer a.agentPreviewMu.Unlock()
	if job := a.activeAgentTransfer; job != nil {
		if job.status.State != agentapi.JobLocalConfirm || job.decided {
			return nil, true
		}
		p := job.plan
		scope := "整个项目"
		if !slices.Contains(p.Plan.Selections, "") || len(p.Plan.Exclusions) > 0 {
			scope = fmt.Sprintf("%d 项选定范围 · %d 项例外", len(p.Plan.Selections), len(p.Plan.Exclusions))
		}
		return &agentConfirmationView{JobID: job.status.JobID, PeerName: job.peerName, RemoteName: job.remoteName, ExpiresAt: job.expiresAt.UTC().Format(time.RFC3339), Skipped: len(p.Plan.Skipped), Scope: scope,
			Direction: p.Direction, Mirror: p.Plan.Mirror, SourcePath: job.input.send.Path,
			Preview: PreviewView{ID: p.ID, Kind: p.Kind, Name: p.Name, Summary: p.Metrics, Count: len(p.Plan.Actions)}}, true
	}
	job := a.agentPreview
	return nil, job != nil && (job.status.State == agentapi.JobPreparing || job.status.State == agentapi.JobCancelRequested)
}

func (a *App) runAgentTransfer(ctx context.Context, job *agentTransferJob) {
	defer close(job.done)
	defer job.cancel()
	started := time.Now()
	id, requestID := job.status.JobID, job.status.RequestID
	result, err := a.executeAgentTransfer(ctx, job, id)
	result.JobID, result.RequestID = id, requestID
	if err != nil && result.Error == nil && !errors.As(err, &result.Error) {
		result.Error = &agentapi.Error{Code: "TRANSFER_FAILED", Message: "传输未完成，请在桌面端查看详情"}
	}
	a.logJobEvent("info", "agent.transfer", "Harness 传输", id, job.scope.localID, job.scope.direction, result.State, started,
		map[string]any{"peer_id": job.scope.peerID, "remote_project_id": job.scope.remoteID, "mirror": job.scope.mirror})
	if job.plan != nil {
		a.ReleasePreview(job.plan.ID)
	}
	a.endTask(agentTransferLabel, err)
	a.agentPreviewMu.Lock()
	job.status, job.plan = result, nil
	a.activeAgentTransfer = nil
	a.agentPreviewMu.Unlock()
	a.changed()
}

func (a *App) executeAgentTransfer(ctx context.Context, job *agentTransferJob, id string) (agentapi.JobOutput, error) {
	if job.scope.remoteID == "" && job.input.send.Path != "" {
		plan, peerName, err := a.prepareAgentSend(ctx, job, id)
		a.agentPreviewMu.Lock()
		if ctx.Err() != nil || job.owner.Err() != nil {
			a.agentPreviewMu.Unlock()
			return agentapi.JobOutput{State: agentapi.JobCancelled}, nil
		}
		if err != nil {
			a.agentPreviewMu.Unlock()
			return agentapi.JobOutput{State: agentapi.JobFailed}, err
		}
		job.plan, job.peerName = plan, peerName
		job.expiresAt = time.Now().Add(agentConfirmTTL)
		job.status.State, job.status.Phase, job.status.Done, job.status.Total = agentapi.JobLocalConfirm, "agent-confirmation", 0, 0
		a.agentPreviewMu.Unlock()
		a.changed()
	}
	a.report(engine.Progress{TaskID: id, Phase: "agent-confirmation"})
	timer := time.NewTimer(time.Until(job.expiresAt))
	defer timer.Stop()
	select {
	case <-job.decision:
	case <-job.owner.Done():
	case <-ctx.Done():
	case <-timer.C:
	}
	a.agentPreviewMu.Lock()
	decided, approved := job.decided, job.approved
	a.agentPreviewMu.Unlock()
	if ctx.Err() != nil || job.owner.Err() != nil {
		return agentapi.JobOutput{State: agentapi.JobCancelled}, nil
	}
	if !decided {
		return agentapi.JobOutput{State: agentapi.JobExpired, Error: agentConfirmationExpired}, nil
	}
	if !approved {
		return agentapi.JobOutput{State: agentapi.JobRejected}, nil
	}
	project, err := a.checkAgentTransferProject(job)
	if err != nil {
		return agentapi.JobOutput{State: agentapi.JobFailed}, err
	}
	peer, err := a.agentTransferPeer(ctx, job)
	if err != nil {
		if ctx.Err() != nil {
			return agentapi.JobOutput{State: agentapi.JobCancelled}, nil
		}
		return agentapi.JobOutput{State: agentapi.JobFailed}, err
	}
	defer peer.close()
	var remoteRules []string
	if job.scope.remoteID != "" {
		remote, exists := findRemoteProject(peer.info.Projects, job.scope.remoteID)
		if !exists {
			return agentapi.JobOutput{State: agentapi.JobFailed}, agentDenied
		}
		remoteRules = remote.Excludes
	} else if _, err := a.agentSendSource(ctx, project, job.input.send.Path); err != nil {
		return agentapi.JobOutput{State: agentapi.JobFailed}, err
	}
	rules, err := engine.MergeRules(project.Excludes, remoteRules, peer.excludes)
	if err != nil || !slices.Equal(rules, job.plan.Project.Excludes) {
		return agentapi.JobOutput{State: agentapi.JobFailed}, agentPreviewExpiry
	}
	p := *job.plan
	p.Client = peer.client
	req := a.syncRequest(&p, id)
	req.Initiator = engine.InitiatorAgent
	req.Resume = req.Resume && peer.info.Capabilities["resume_large"]
	a.agentPreviewMu.Lock()
	if ctx.Err() != nil || job.owner.Err() != nil {
		a.agentPreviewMu.Unlock()
		return agentapi.JobOutput{State: agentapi.JobCancelled}, nil
	}
	if _, err := a.checkAgentTransferProject(job); err != nil {
		a.agentPreviewMu.Unlock()
		return agentapi.JobOutput{State: agentapi.JobFailed}, err
	}
	job.submitted = true
	job.status.Phase = "request"
	a.agentPreviewMu.Unlock()
	a.report(engine.Progress{TaskID: id, Phase: "request"})
	result, err := a.transferPreview(ctx, &p, req, func(p engine.Progress) {
		a.agentPreviewMu.Lock()
		defer a.agentPreviewMu.Unlock()
		if job.status.State == agentapi.JobCancelRequested {
			return
		}
		job.status.Phase, job.status.Done, job.status.Total = p.Phase, p.Done, p.Total
		switch p.Phase {
		case "approval":
			job.status.State = agentapi.JobPeerApproval
		case "transfer":
			job.status.State = agentapi.JobTransferring
		case "apply-wait", "verify", "apply":
			job.status.State = agentapi.JobApplying
		case "cancel-requested":
			job.status.State = agentapi.JobCancelRequested
		}
	})
	completed := result.State == "complete"
	counts := engine.CountResults(result.Results, len(p.Plan.Actions), completed)
	counts.Skipped += len(p.Plan.Skipped)
	status := agentapi.JobOutput{State: agentapi.JobFailed, Phase: "done", Result: &agentapi.JobResult{OK: counts.OK, Failed: counts.Failed, Skipped: counts.Skipped, NotRun: counts.NotRun, CanResume: result.State == "interrupted"}}
	switch {
	case completed:
		status.State = agentCompletionState(counts)
	case result.State == "rejected":
		status.State = agentapi.JobRejected
		err = nil
	case result.State == "interrupted":
		status.State = agentapi.JobInterrupted
	case result.State == "cancel_requested":
		status.State = agentapi.JobCancelRequested
		status.Error = &agentapi.Error{Code: "CANCEL_UNCONFIRMED", Message: "对端尚未确认取消，请在桌面查看任务"}
	case result.State == "cancelled" || errors.Is(err, engine.ErrCancelled):
		status.State = agentapi.JobCancelled
		err = nil
	}
	return status, err
}

func agentCompletionState(counts engine.ResultCounts) string {
	if counts.Failed+counts.Skipped+counts.NotRun > 0 {
		return agentapi.JobPartial
	}
	return agentapi.JobCompleted
}

func (a *App) checkAgentTransferProject(job *agentTransferJob) (engine.Project, error) {
	project, pin, err := a.agentTransferProject(job.scope)
	if err == nil && (project.Path != job.anchorPath || pin != job.pin) {
		err = agentPreviewExpiry
	}
	return project, err
}

func (a *App) agentTransferPeer(ctx context.Context, job *agentTransferJob) (agentPeer, error) {
	infoCtx, stop := context.WithTimeout(ctx, 5*time.Second)
	defer stop()
	peer, err := a.agentPeerFor(infoCtx, job.scope.peerID, job.scope.remoteID)
	if err != nil {
		return agentPeer{}, err
	}
	if !peer.owned {
		// Decode into a fresh Info to avoid retaining capabilities removed by the peer.
		peer.info = engine.Info{}
		if err := peer.client.Call(infoCtx, "GET", "/info", nil, &peer.info, ""); err != nil {
			if errors.Is(err, engine.ErrPeerCertificateChanged) || errors.Is(err, engine.ErrPairingRequired) {
				return agentPeer{}, agentIdentityChanged
			}
			return agentPeer{}, agentPeerOffline
		}
	}
	if peer.info.ID != job.scope.peerID || peer.client.Pin() != job.pin {
		peer.close()
		return agentPeer{}, agentIdentityChanged
	}
	if !job.scope.supported(peer.info) {
		peer.close()
		return agentPeer{}, agentTransferUnsupported
	}
	return peer, nil
}

func cancelAgentPeerTransfer(client *engine.Client, id string, accepted bool) (engine.Status, error) {
	ctx, stop := context.WithTimeout(context.Background(), 20*time.Second)
	defer stop()
	var reply struct {
		Found bool `json:"found"`
	}
	unknown := engine.Status{ID: id, State: "cancel_requested", Message: "已请求取消，等待对端确认"}
	if err := retryIdempotentControlCall(ctx, client, "POST", "/jobs/"+id+"/cancel", nil, &reply, ""); err != nil {
		return unknown, err
	}
	if !reply.Found {
		if accepted {
			return unknown, fmt.Errorf("对端任务已不可查询")
		}
		return engine.Status{ID: id, State: "cancelled", Message: "已取消"}, nil
	}
	for {
		var status engine.Status
		if err := queryJobStatus(ctx, client, id, &status); err != nil {
			return unknown, err
		}
		if !status.InFlight && (engine.Terminal(status.State) || status.State == "interrupted") {
			return status, nil
		}
		if err := waitControlRetry(ctx, 250*time.Millisecond); err != nil {
			return unknown, err
		}
	}
}
