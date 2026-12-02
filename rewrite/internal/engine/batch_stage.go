package engine

import "sync"

// recordStagedActions publishes a downloaded packet's files to the pull plan.
// The stage identity is the same stamp the per-file download path records, so
// apply can trust the bytes without re-hashing them.
func recordStagedActions(root, id string, actions []Action, p Plan, verified map[string]string, mu *sync.Mutex) error {
	stage, err := StageDir(root, id)
	if err != nil {
		return err
	}
	stageRoot, err := OpenSafeRoot(stage)
	if err != nil {
		return err
	}
	defer stageRoot.Close()
	folders := transferFolder{root: stageRoot}
	defer folders.close()
	stamps := make([]string, len(actions))
	for i, action := range actions {
		if action.After == nil {
			continue
		}
		folder, leaf, err := folders.file(action.Path, false)
		if err != nil {
			return err
		}
		stamp, err := rootEntryIdentity(folder, leaf)
		if err != nil {
			return err
		}
		stamps[i] = stamp
	}
	mu.Lock()
	defer mu.Unlock()
	for i, action := range actions {
		if action.After == nil {
			continue
		}
		p.Source[action.Path] = *action.After
		if verified != nil && stamps[i] != "" {
			verified[action.Path] = stamps[i]
		}
	}
	return nil
}
