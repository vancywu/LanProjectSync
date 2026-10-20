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
	for _, action := range actions {
		if action.After == nil {
			continue
		}
		stamp, stampErr := rootEntryIdentity(stageRoot, action.Path)
		if stampErr != nil {
			return stampErr
		}
		mu.Lock()
		p.Source[action.Path] = *action.After
		if verified != nil {
			verified[action.Path] = stamp
		}
		mu.Unlock()
	}
	return nil
}
