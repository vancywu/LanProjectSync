package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"slices"
	"sort"

	"lanprojectsync/internal/agentapi"
	"lanprojectsync/internal/engine"
	"lanprojectsync/internal/hostinfo"
)

var (
	agentDisabled        = &agentapi.Error{Code: "DISABLED", Message: "请在 GeneralStore 设置中开启 AI 接入"}
	agentDenied          = &agentapi.Error{Code: "SCOPE_DENIED", Message: "设备或项目未授权给 Harness"}
	agentBadInput        = &agentapi.Error{Code: "INVALID_ARGUMENT", Message: "Harness 参数无效"}
	agentPeerOffline     = &agentapi.Error{Code: "PEER_OFFLINE", Message: "无法连接到已授权设备"}
	agentIdentityChanged = &agentapi.Error{Code: "PEER_IDENTITY_CHANGED", Message: "设备身份已变化，请在桌面端重新配对"}
)

type agentLaunchConfig struct {
	Command string   `json:"command"`
	Args    []string `json:"args"`
}

func (a *App) actionAgentSettings(cmd Command) error {
	if cmd.Agent == nil {
		return fmt.Errorf("缺少 AI 接入设置")
	}
	excludes, err := engine.MergeRules(cmd.Agent.Excludes)
	if err != nil {
		return err
	}
	next := engine.AgentConfig{Enabled: cmd.Agent.Enabled, Peers: make(map[string][]string), Excludes: excludes,
		PushEnabled: cmd.Agent.PushEnabled, PullEnabled: cmd.Agent.PullEnabled, SendEnabled: cmd.Agent.SendEnabled}
	a.mu.Lock()
	a.service.Mu.Lock()
	for _, id := range cmd.Agent.LocalProjects {
		if _, ok := a.cfg.Projects[id]; ok {
			next.LocalProjects = append(next.LocalProjects, id)
		}
	}
	for id, projects := range cmd.Agent.Peers {
		if _, pin := a.agentPairedAddressLocked(id); pin != "" {
			next.Peers[id] = append([]string{}, projects...)
		}
	}
	syncGrants := func(grants []engine.AgentSyncGrant) []engine.AgentSyncGrant {
		var filtered []engine.AgentSyncGrant
		for _, grant := range grants {
			if slices.Contains(next.LocalProjects, grant.LocalProjectID) && slices.Contains(next.Peers[grant.PeerID], grant.RemoteProjectID) && !slices.Contains(filtered, grant) {
				filtered = append(filtered, grant)
			}
		}
		return filtered
	}
	next.PushGrants, next.PullGrants = syncGrants(cmd.Agent.PushGrants), syncGrants(cmd.Agent.PullGrants)
	for _, grant := range cmd.Agent.SendGrants {
		if _, allowed := next.Peers[grant.PeerID]; allowed && slices.Contains(next.LocalProjects, grant.LocalProjectID) && !slices.Contains(next.SendGrants, grant) {
			next.SendGrants = append(next.SendGrants, grant)
		}
	}
	old := a.cfg.Agent
	a.cfg.Agent = next
	err = a.save()
	if err != nil {
		a.cfg.Agent = old
	}
	a.service.Mu.Unlock()
	a.mu.Unlock()
	if err != nil {
		return err
	}
	err = a.refreshAgent()
	a.changed()
	return err
}

func (a *App) refreshAgent() error {
	a.agentMu.Lock()
	defer a.agentMu.Unlock()
	a.closeAgentLocked()
	a.agentError = ""
	a.mu.Lock()
	a.service.Mu.Lock()
	enabled := a.cfg.Agent.Enabled && !a.quitting
	a.service.Mu.Unlock()
	a.mu.Unlock()
	if !enabled {
		return nil
	}
	server, err := agentapi.Listen(a.data, a.agentQuery)
	if err != nil {
		a.agentError = "无法启动 AI 接入：" + err.Error()
		return errors.New(a.agentError)
	}
	a.agentServer = server
	return nil
}

func (a *App) stopAgent() {
	a.agentMu.Lock()
	defer a.agentMu.Unlock()
	a.closeAgentLocked()
	a.agentError = ""
}

func (a *App) closeAgentLocked() {
	if a.agentServer != nil {
		a.agentServer.Close()
		a.agentServer = nil
	}
	a.stopAgentPreview()
	a.stopAgentTransfers()
}

func (a *App) agentQuery(ctx context.Context, session *agentapi.Session, method string, params json.RawMessage) (any, error) {
	switch method {
	case agentapi.ListPeers:
		return decodeAgentQuery(ctx, params, a.agentListPeers)
	case agentapi.ListProjects:
		return decodeAgentQuery(ctx, params, a.agentListProjects)
	case agentapi.ListRemoteFiles:
		return decodeAgentQuery(ctx, params, a.agentListRemoteFiles)
	case agentapi.HostMetrics:
		return decodeAgentQuery(ctx, params, a.agentHostMetrics)
	case agentapi.SyncPreview:
		return decodeAgentQuery(ctx, params, func(_ context.Context, input agentapi.SyncPreviewInput) (agentapi.JobAccepted, error) {
			return a.startAgentPreview(session, input)
		})
	case agentapi.SyncExecute:
		return decodeAgentQuery(ctx, params, func(_ context.Context, input agentapi.SyncExecuteInput) (agentapi.JobOutput, error) {
			if input.PreviewID == "" {
				return agentapi.JobOutput{}, agentBadInput
			}
			return a.startAgentTransfer(session, input.RequestID, agentTransferInput{previewID: input.PreviewID})
		})
	case agentapi.Send:
		return decodeAgentQuery(ctx, params, func(_ context.Context, input agentapi.SendInput) (agentapi.JobOutput, error) {
			if input.PeerID == "" || input.LocalProjectID == "" {
				return agentapi.JobOutput{}, agentBadInput
			}
			if _, err := engine.Relative(input.Path); err != nil || engine.InternalPath(input.Path) {
				return agentapi.JobOutput{}, agentSendPathDenied
			}
			return a.startAgentTransfer(session, input.RequestID, agentTransferInput{send: input})
		})
	case agentapi.JobStatus, agentapi.JobCancel:
		return decodeAgentQuery(ctx, params, func(_ context.Context, input agentapi.JobInput) (agentapi.JobOutput, error) {
			return a.agentJobStatus(session, input, method == agentapi.JobCancel)
		})
	default:
		return nil, agentBadInput
	}
}

func decodeAgentQuery[Input, Output any](ctx context.Context, params json.RawMessage, query func(context.Context, Input) (Output, error)) (any, error) {
	var input Input
	decoder := json.NewDecoder(bytes.NewReader(params))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil {
		return nil, agentBadInput
	}
	return query(ctx, input)
}

// agentPairedAddressLocked resolves only devices whose identity was pinned by
// a desktop connection. Callers hold the service lock for Config.
func (a *App) agentPairedAddressLocked(id string) (address, pin string) {
	for _, saved := range a.cfg.Peers {
		if a.cfg.DeviceIDs[saved] == id {
			pin := a.cfg.PeerPins["id:"+id]
			if pin == "" {
				pin = a.cfg.PeerPins[saved]
			}
			return saved, pin
		}
	}
	return "", ""
}

func agentPage[T any](items []T, cursor int) ([]T, int) {
	cursor = min(cursor, len(items))
	end := cursor + min(agentapi.PageSize, len(items)-cursor)
	if end == len(items) {
		return items[cursor:end], 0
	}
	return items[cursor:end], end
}

func (a *App) agentListPeers(_ context.Context, input agentapi.PeersInput) (agentapi.PeersOutput, error) {
	if input.Cursor < 0 {
		return agentapi.PeersOutput{}, agentBadInput
	}
	a.mu.Lock()
	a.service.Mu.Lock()
	if !a.cfg.Agent.Enabled {
		a.service.Mu.Unlock()
		a.mu.Unlock()
		return agentapi.PeersOutput{}, agentDisabled
	}
	now := engine.Now()
	peers := make([]agentapi.Peer, 0, len(a.cfg.Agent.Peers))
	for id := range a.cfg.Agent.Peers {
		address, pin := a.agentPairedAddressLocked(id)
		if pin == "" {
			continue
		}
		live := a.service.Peers[id]
		peer := agentapi.Peer{ID: id, Name: a.cfg.DeviceNames[address], Online: live.Verified && (live.Connected || now-live.Seen <= peerSeenFreshSeconds)}
		if link := a.links[id]; link != nil && link.info.ID == id && link.client.Pin() == pin {
			peer.Name, peer.Online, peer.Capabilities = link.info.Name, true, link.info.Capabilities
		}
		if peer.Name == "" {
			peer.Name = id
		}
		if input.Online == nil || *input.Online == peer.Online {
			peers = append(peers, peer)
		}
	}
	a.service.Mu.Unlock()
	a.mu.Unlock()
	sort.Slice(peers, func(i, j int) bool {
		if peers[i].Name == peers[j].Name {
			return peers[i].ID < peers[j].ID
		}
		return peers[i].Name < peers[j].Name
	})
	peers, next := agentPage(peers, input.Cursor)
	return agentapi.PeersOutput{Peers: peers, NextCursor: next}, nil
}

type agentPeer struct {
	client   *engine.Client
	info     engine.Info
	projects []string
	excludes []string
	owned    bool
}

func (p agentPeer) close() {
	if p.owned {
		p.client.Close()
	}
}

func (a *App) agentPeerFor(ctx context.Context, id, project string) (agentPeer, error) {
	a.mu.Lock()
	a.service.Mu.Lock()
	enabled := a.cfg.Agent.Enabled
	projects, allowed := a.cfg.Agent.Peers[id]
	address, pin := a.agentPairedAddressLocked(id)
	code := a.cfg.Code
	if live := a.service.Peers[id]; live.Verified && live.Address != "" && engine.Now()-live.Seen <= peerSeenFreshSeconds {
		address = live.Address
	}
	peer := agentPeer{projects: projects, excludes: a.cfg.Agent.Excludes}
	if link := a.links[id]; link != nil && link.info.ID == id && link.client.Pin() == pin {
		peer.client, peer.info = link.client, link.info
	}
	a.service.Mu.Unlock()
	a.mu.Unlock()
	if !enabled {
		return agentPeer{}, agentDisabled
	}
	if !allowed || pin == "" || project != "" && !slices.Contains(projects, project) {
		return agentPeer{}, agentDenied
	}
	if peer.client != nil {
		return peer, nil
	}
	client := a.newEngineClient(address, code)
	client.Fingerprint = pin
	info, err := client.Connect(ctx, nil)
	if err != nil {
		client.Close()
		if !errors.Is(err, engine.ErrPeerCertificateChanged) && !errors.Is(err, engine.ErrPairingRequired) {
			return agentPeer{}, agentPeerOffline
		}
	} else if info.ID == id {
		peer.client, peer.info, peer.owned = client, info, true
		return peer, nil
	} else {
		client.Close()
	}
	return agentPeer{}, agentIdentityChanged
}

func (a *App) agentListProjects(ctx context.Context, input agentapi.ProjectsInput) (agentapi.ProjectsOutput, error) {
	if input.Cursor < 0 {
		return agentapi.ProjectsOutput{}, agentBadInput
	}
	a.mu.Lock()
	a.service.Mu.Lock()
	if !a.cfg.Agent.Enabled {
		a.service.Mu.Unlock()
		a.mu.Unlock()
		return agentapi.ProjectsOutput{}, agentDisabled
	}
	projects := make([]agentapi.Project, 0, len(a.cfg.Agent.LocalProjects))
	for id, project := range a.cfg.Projects {
		if slices.Contains(a.cfg.Agent.LocalProjects, id) {
			projects = append(projects, agentapi.Project{ID: id, Name: project.Name, Side: "local", MappedRemoteID: a.cfg.Mappings[input.PeerID][id]})
		}
	}
	a.service.Mu.Unlock()
	a.mu.Unlock()
	if input.PeerID != "" {
		peer, err := a.agentPeerFor(ctx, input.PeerID, "")
		if err != nil {
			return agentapi.ProjectsOutput{}, err
		}
		defer peer.close()
		remoteIDs := map[string]bool{}
		for _, project := range peer.info.Projects {
			if slices.Contains(peer.projects, project.ID) {
				projects = append(projects, agentapi.Project{ID: project.ID, Name: project.Name, Side: "remote"})
				remoteIDs[project.ID] = true
			}
		}
		for i := range projects {
			if !remoteIDs[projects[i].MappedRemoteID] {
				projects[i].MappedRemoteID = ""
			}
		}
	}
	sort.Slice(projects, func(i, j int) bool {
		x, y := projects[i], projects[j]
		if x.Side != y.Side {
			return x.Side < y.Side
		}
		if x.Name != y.Name {
			return x.Name < y.Name
		}
		return x.ID < y.ID
	})
	projects, next := agentPage(projects, input.Cursor)
	return agentapi.ProjectsOutput{Projects: projects, NextCursor: next}, nil
}

func (a *App) agentListRemoteFiles(ctx context.Context, input agentapi.RemoteFilesInput) (agentapi.RemoteFilesOutput, error) {
	if input.PeerID == "" || input.RemoteProjectID == "" {
		return agentapi.RemoteFilesOutput{}, agentBadInput
	}
	if input.Path != "" {
		path, err := engine.Relative(input.Path)
		if err != nil || path != input.Path || engine.InternalPath(path) {
			return agentapi.RemoteFilesOutput{}, &agentapi.Error{Code: "PATH_DENIED", Message: "请选择项目中的相对目录"}
		}
	}
	var cursor agentapi.FileCursor
	if input.Cursor != nil {
		cursor = *input.Cursor
		if cursor.Offset < 0 || cursor.Index < 0 {
			return agentapi.RemoteFilesOutput{}, agentBadInput
		}
	}
	peer, err := a.agentPeerFor(ctx, input.PeerID, input.RemoteProjectID)
	if err != nil {
		return agentapi.RemoteFilesOutput{}, err
	}
	defer peer.close()
	project, ok := findRemoteProject(peer.info.Projects, input.RemoteProjectID)
	if !ok {
		return agentapi.RemoteFilesOutput{}, agentDenied
	}
	rules := append(slices.Clone(project.Excludes), peer.excludes...)
	if agentExcludedPath(input.Path, rules) {
		return agentapi.RemoteFilesOutput{}, &agentapi.Error{Code: "PATH_DENIED", Message: "该目录已被项目排除规则隐藏"}
	}
	listing, err := peer.client.ListFSPage(ctx, input.RemoteProjectID, input.Path, cursor.Offset, agentapi.PageSize)
	if err != nil {
		return agentapi.RemoteFilesOutput{}, &agentapi.Error{Code: "QUERY_FAILED", Message: "无法读取对端共享目录"}
	}
	if cursor.Index > len(listing.Entries) {
		return agentapi.RemoteFilesOutput{}, agentBadInput
	}
	// Peers that ignore the optional page limit still get a stable cursor
	// within the original page before advancing the protocol offset.
	end := cursor.Index + min(agentapi.PageSize, len(listing.Entries)-cursor.Index)
	out := agentapi.RemoteFilesOutput{Path: listing.Path, Entries: make([]agentapi.RemoteFile, 0, end-cursor.Index)}
	for _, item := range listing.Entries[cursor.Index:end] {
		if engine.Excluded(item.Path, rules) {
			continue
		}
		kind := "file"
		if item.Link {
			kind = "link"
		} else if item.Dir {
			kind = "directory"
		}
		out.Entries = append(out.Entries, agentapi.RemoteFile{Name: item.Name, Path: item.Path, Kind: kind, Size: item.Size, Modified: item.Modified})
	}
	if end < len(listing.Entries) {
		out.NextCursor = &agentapi.FileCursor{Offset: cursor.Offset, Index: end}
	} else if listing.NextOffset > cursor.Offset {
		out.NextCursor = &agentapi.FileCursor{Offset: listing.NextOffset}
	}
	return out, nil
}

func agentExcludedPath(name string, rules []string) bool {
	for name != "" && name != "." {
		if engine.Excluded(name, rules) {
			return true
		}
		name = path.Dir(name)
	}
	return false
}

func (a *App) agentHostMetrics(ctx context.Context, input agentapi.MetricsInput) (agentapi.MetricsOutput, error) {
	if input.PeerID == "" {
		return agentapi.MetricsOutput{}, agentBadInput
	}
	peer, err := a.agentPeerFor(ctx, input.PeerID, "")
	if err != nil {
		return agentapi.MetricsOutput{}, err
	}
	defer peer.close()
	if !peer.info.Capabilities["host_metrics"] {
		return agentapi.MetricsOutput{}, &agentapi.Error{Code: "UNSUPPORTED_CAPABILITY", Message: "对端未提供主机监控"}
	}
	var snapshot hostinfo.Report
	if err := peer.client.Call(ctx, "GET", "/metrics", nil, &snapshot, ""); err != nil {
		return agentapi.MetricsOutput{}, &agentapi.Error{Code: "QUERY_FAILED", Message: "无法读取对端主机指标"}
	}
	out := agentapi.MetricsOutput{CPUPercent: snapshot.CPU.Percent, MemoryUsed: snapshot.Memory.Used, MemoryTotal: snapshot.Memory.Total, NetworkRxPerSec: snapshot.Network.DownloadRate, NetworkTxPerSec: snapshot.Network.UploadRate}
	for _, disk := range snapshot.Disks {
		out.DiskUsed += disk.Used
		out.DiskTotal += disk.Total
	}
	return out, nil
}
