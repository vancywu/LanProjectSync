package app

import "lanprojectsync/internal/engine"

// captureIncomingResult surfaces the receiver side of a push in the same
// completion dialog the initiator sees. The receiver applied the plan locally,
// so its Job holds both the plan and the non-ok results.
func (a *App) captureIncomingResult() {
	a.mu.Lock()
	if a.reportedResults == nil {
		a.reportedResults = map[string]bool{}
	}
	outgoing := make(map[string]bool, len(a.outgoing))
	for id := range a.outgoing {
		outgoing[id] = true
	}
	reported := make(map[string]bool, len(a.reportedResults))
	for id := range a.reportedResults {
		reported[id] = true
	}
	a.mu.Unlock()
	if a.service == nil {
		return
	}
	a.service.Mu.Lock()
	var chosen *engine.Job
	for id, job := range a.service.Jobs {
		if job == nil || job.Req.Direction != "push" || outgoing[id] || reported[id] {
			continue
		}
		if job.State != "complete" && job.State != "failed" {
			continue
		}
		plan := job.ResultPlan
		if len(plan.Actions) == 0 {
			plan = job.Req.Plan
		}
		if len(plan.Actions) == 0 {
			continue
		}
		if chosen == nil || job.Created > chosen.Created {
			chosen = job
		}
	}
	var result *TransferResult
	if chosen != nil {
		name := chosen.Req.Project
		if project, ok := a.cfg.Projects[chosen.Req.Project]; ok {
			name = project.Name
		}
		plan := chosen.ResultPlan
		if len(plan.Actions) == 0 {
			plan = chosen.Req.Plan
		}
		result = &TransferResult{
			ID: chosen.ID, Name: name, Direction: chosen.Req.Direction, State: chosen.State,
			Message: chosen.Message, Summary: engine.Summary(plan),
			Plan: plan, Results: append([]engine.ActionResult(nil), chosen.Results...),
			Created: engine.Now(),
		}
	}
	a.service.Mu.Unlock()
	if result == nil {
		return
	}
	a.mu.Lock()
	a.reportedResults[result.ID] = true
	a.lastResult = result
	a.mu.Unlock()
	a.changed()
}
