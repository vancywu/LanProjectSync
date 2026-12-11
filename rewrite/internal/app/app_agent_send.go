package app

import (
	"context"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"lanprojectsync/internal/agentapi"
	"lanprojectsync/internal/engine"
)

var agentSendPathDenied = &agentapi.Error{Code: "PATH_DENIED", Message: "请选择授权项目中未排除的文件或目录，路径须与项目中的拼写一致"}

func (a *App) prepareAgentSend(ctx context.Context, job *agentTransferJob, id string) (*Preview, string, error) {
	project, err := a.checkAgentTransferProject(job)
	if err != nil {
		return nil, "", err
	}
	peer, err := a.agentTransferPeer(ctx, job)
	if err != nil {
		return nil, "", err
	}
	defer peer.close()
	project.Excludes, err = engine.MergeRules(project.Excludes, peer.excludes)
	if err != nil {
		return nil, "", err
	}
	name := job.input.send.Path
	selected, err := a.agentSendSource(ctx, project, name)
	if err != nil {
		return nil, "", err
	}
	report := func(p engine.Progress) {
		p.TaskID = id
		a.agentPreviewMu.Lock()
		if job.status.State == agentapi.JobPreparing {
			job.status.Phase, job.status.Done, job.status.Total = p.Phase, p.Done, p.Total
		}
		a.agentPreviewMu.Unlock()
		a.report(p)
	}
	manifest, skipped, err := engine.ScanSelectedModeSkipped(ctx, project.Path, name, project.Excludes, a.cache, report, peer.info.Capabilities["fast_send"])
	if err != nil {
		return nil, "", err
	}
	entry, exists := manifest[name]
	if !exists {
		return nil, "", agentSendPathDenied
	}
	base, kind := path.Base(name), "file"
	if entry.Kind == "dir" {
		kind = "directory"
	}
	if dir := path.Dir(name); dir != "." {
		prefix := dir + "/"
		rebased := make(engine.Manifest, len(manifest))
		for filename, entry := range manifest {
			rebased[strings.TrimPrefix(filename, prefix)] = entry
		}
		manifest = rebased
		for i := range skipped {
			skipped[i] = strings.TrimPrefix(skipped[i], prefix)
		}
	}
	preview := &Preview{ID: engine.ID(), Kind: kind, Name: base, PID: job.scope.localID, Direction: "push",
		SourcePath: selected, SourceRoot: project.Path, Client: peer.client,
		Project: engine.Project{Path: filepath.Dir(selected), Excludes: project.Excludes}}
	state := prepareState{source: manifest, target: engine.Manifest{}, sourceSkipped: skipped}
	if err := planSyncPreview(ctx, preview, state, []string{base}, nil, false, false, peer.info.Capabilities); err != nil {
		return nil, "", err
	}
	return preview, peer.info.Name, nil
}

func (a *App) agentSendSource(ctx context.Context, project engine.Project, name string) (string, error) {
	if engine.InternalPath(name) || agentExcludedPath(name, project.Excludes) {
		return "", agentSendPathDenied
	}
	selected, err := engine.Safe(project.Path, name)
	if err != nil || a.overlapsData(selected) {
		return "", agentSendPathDenied
	}
	// Match the stored spelling before applying case-sensitive project rules on
	// a volume that can resolve multiple spellings to the same file.
	dir := project.Path
	for _, component := range strings.Split(name, "/") {
		if err := engine.ContextError(ctx); err != nil {
			return "", err
		}
		if !directoryHasName(dir, component) {
			return "", agentSendPathDenied
		}
		dir = filepath.Join(dir, component)
	}
	return selected, nil
}

func directoryHasName(dir, name string) bool {
	folder, err := os.Open(dir)
	if err != nil {
		return false
	}
	defer folder.Close()
	for {
		names, err := folder.Readdirnames(128)
		if slices.Contains(names, name) {
			return true
		}
		if err != nil || len(names) == 0 {
			return false
		}
	}
}
