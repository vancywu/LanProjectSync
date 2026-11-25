package engine

import (
	"context"
	"os"
)

// CompletedStaged scans the preserved pull stage and returns the actions whose
// bytes are complete. It rehashes only during an explicit resume; normal
// transfers continue to trust the write-time identity stamps.
func CompletedStaged(ctx context.Context, root, id string, plan *Plan) (map[string]bool, error) {
	completed := map[string]bool{}
	if plan == nil {
		return completed, nil
	}
	stage, err := StageDir(root, id)
	if err != nil {
		return completed, err
	}
	stageRoot, err := OpenSafeRoot(stage)
	if os.IsNotExist(err) {
		return completed, nil
	}
	if err != nil {
		return completed, err
	}
	defer stageRoot.Close()
	for i := range plan.Actions {
		action := &plan.Actions[i]
		if action.Op != "copy" || action.After == nil || action.After.Kind != "file" {
			continue
		}
		info, statErr := stageRoot.Lstat(action.Path)
		if statErr != nil || !info.Mode().IsRegular() || info.Size() != action.After.Size {
			continue
		}
		sha, hashErr := RootHash(ctx, stageRoot, action.Path)
		if hashErr != nil {
			continue
		}
		if action.After.SHA != nil && sha != action.After.Hash() {
			continue
		}
		if action.After.SHA == nil {
			action.After.SHA = HashPtr(sha)
		}
		if src, ok := plan.Source[action.Path]; ok && src.SHA == nil {
			src.SHA = HashPtr(sha)
			plan.Source[action.Path] = src
		}
		completed[action.Path] = true
	}
	if len(completed) == 0 {
		return completed, nil
	}
	return completed, nil
}
