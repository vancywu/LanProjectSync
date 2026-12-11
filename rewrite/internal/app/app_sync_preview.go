package app

import (
	"context"
	"fmt"
	"sync"

	"lanprojectsync/internal/engine"
)

func findRemoteProject(projects []engine.RemoteProject, id string) (engine.RemoteProject, bool) {
	for _, project := range projects {
		if project.ID == id {
			return project, true
		}
	}
	return engine.RemoteProject{}, false
}

func scanProjectPair(ctx context.Context, client *engine.Client, project engine.Project, remoteID string, quick bool, parallel int, cache *engine.Cache, report engine.Reporter) (prepareState, error) {
	scan, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	var state prepareState
	var workers sync.WaitGroup
	workers.Go(func() {
		var err error
		state.source, state.sourceSkipped, err = engine.Scan(scan, project.Path, project.Excludes, quick, parallel, cache, func(progress engine.Progress) {
			if progress.Phase == "complete" {
				progress.Phase = "peer-wait"
			}
			report(progress)
		})
		if err != nil {
			cancel(err)
		}
	})
	workers.Go(func() {
		var err error
		state.target, state.targetSkipped, err = client.ManifestMode(scan, remoteID, project.Excludes, quick)
		if err != nil {
			cancel(err)
		}
	})
	workers.Wait()
	if err := engine.ContextError(ctx); err != nil {
		return prepareState{}, err
	}
	return state, context.Cause(scan)
}

func planSyncPreview(ctx context.Context, preview *Preview, state prepareState, selections, exclusions []string, mirror, quick bool, capabilities map[string]bool) error {
	if err := engine.ContextError(ctx); err != nil {
		return err
	}
	if len(selections) == 0 {
		selections = []string{""}
	}
	if preview.Direction == "pull" {
		state.source, state.target = state.target, state.source
		state.sourceSkipped, state.targetSkipped = state.targetSkipped, state.sourceSkipped
	}
	plan, err := engine.BuildPlanModeSkippedExcluded(state.source, state.target, selections, exclusions, mirror, quick, state.sourceSkipped, state.targetSkipped)
	if err != nil {
		return err
	}
	if err := engine.ContextError(ctx); err != nil {
		return err
	}
	if len(plan.Skipped) > 0 && !capabilities["skip_links"] {
		return fmt.Errorf("对端版本不支持链接跳过，请先更新两端软件")
	}
	if engine.SkippedNeedsV2(plan.Skipped) && !capabilities["skip_invalid_names"] {
		return fmt.Errorf("对端版本不支持无效 Windows 名称跳过，请先更新两端软件")
	}
	preview.Plan = plan
	preview.Metrics = engine.Summary(plan)
	return nil
}
