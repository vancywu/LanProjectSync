package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

func (s *Service) sourceSnapshotsPath() string {
	return filepath.Join(s.Data, "source-snapshots.json")
}

func (s *Service) loadSnapshots() {
	raw, err := os.ReadFile(s.sourceSnapshotsPath())
	if err != nil {
		return
	}
	var snapshots map[string]*VSSSnapshot
	if err := json.Unmarshal(raw, &snapshots); err != nil {
		quarantineStore(s.sourceSnapshotsPath())
		return
	}
	s.Mu.Lock()
	for id, snapshot := range snapshots {
		if id != "" && snapshot != nil {
			if snapshot.SchemaVersion == 0 {
				snapshot.SchemaVersion = SnapshotSchemaVersion
			}
			s.Snapshots[id] = snapshot
		}
	}
	s.Mu.Unlock()
}

func (s *Service) persistSnapshotsLocked() {
	// Caller holds s.Mu. The write is small and only happens on snapshot
	// creation/removal, so keeping it under the service lock is acceptable.
	_ = AtomicJSON(s.sourceSnapshotsPath(), s.Snapshots)
}

func (s *Service) createProjectSnapshot(ctx context.Context, projectID string) (*VSSSnapshot, error) {
	s.Mu.Lock()
	project, ok := s.Config.Projects[projectID]
	s.Mu.Unlock()
	if !ok {
		return nil, fmt.Errorf("对端项目不存在")
	}
	snapshot, err := CreateVSSSnapshotContext(ctx, project.Path)
	if err != nil {
		return nil, err
	}
	s.Mu.Lock()
	s.Snapshots[snapshot.ID] = snapshot
	s.persistSnapshotsLocked()
	s.Mu.Unlock()
	return snapshot, nil
}

func (s *Service) snapshotForProject(id, projectID string) (*VSSSnapshot, error) {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	snapshot := s.Snapshots[id]
	if snapshot == nil {
		return nil, fmt.Errorf("快照不存在或已过期")
	}
	project, ok := s.Config.Projects[projectID]
	if !ok || !SameRoot(project.Path, snapshot.Project) {
		return nil, fmt.Errorf("快照与项目不匹配")
	}
	return snapshot, nil
}

func (s *Service) deleteSourceSnapshot(ctx context.Context, id string) error {
	s.Mu.Lock()
	snapshot := s.Snapshots[id]
	s.Mu.Unlock()
	if snapshot == nil {
		return nil
	}
	if err := DeleteVSSSnapshotContext(ctx, id); err != nil {
		return err
	}
	s.Mu.Lock()
	delete(s.Snapshots, id)
	s.persistSnapshotsLocked()
	s.Mu.Unlock()
	return nil
}

// SnapshotProject creates a source snapshot for a remote pull. The caller has
// already authenticated the paired peer; this is read-only project metadata,
// similar to asking for a manifest.
func (s *Service) SnapshotProject(ctx context.Context, projectID string) (string, error) {
	if !s.Config.SnapshotEnabled {
		return "", fmt.Errorf("一致性快照已禁用")
	}
	snapshot, err := s.createProjectSnapshot(ctx, projectID)
	if err != nil {
		return "", err
	}
	return snapshot.ID, nil
}

func (s *Service) DeleteProjectSnapshot(ctx context.Context, id string) error {
	return s.deleteSourceSnapshot(ctx, id)
}

// Drop source snapshots that no interrupted job references. Snapshots created
// during a failed prepare and then abandoned would otherwise stay until reboot.
func (s *Service) cleanupUnreferencedSnapshots() {
	s.Mu.Lock()
	referenced := map[string]bool{}
	for _, j := range s.Jobs {
		if j.SnapshotID != "" {
			referenced[j.SnapshotID] = true
		}
	}
	unreferenced := make([]string, 0)
	for id := range s.Snapshots {
		if !referenced[id] {
			unreferenced = append(unreferenced, id)
		}
	}
	s.Mu.Unlock()
	for _, id := range unreferenced {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		err := DeleteVSSSnapshotContext(ctx, id)
		cancel()
		if err == nil {
			s.Mu.Lock()
			delete(s.Snapshots, id)
			s.persistSnapshotsLocked()
			s.Mu.Unlock()
		}
	}
}
