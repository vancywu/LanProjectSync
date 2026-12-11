package app

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"lanprojectsync/internal/agentapi"
	"lanprojectsync/internal/engine"
	"lanprojectsync/internal/hostinfo"
)

type agentTestMetrics struct{}

func (agentTestMetrics) Snapshot() (any, error) {
	return hostinfo.Report{
		CPU:     hostinfo.CPU{Percent: 25},
		Memory:  hostinfo.Memory{Used: 512, Total: 1024},
		Network: hostinfo.Network{DownloadRate: 12, UploadRate: 8},
		Disks:   []hostinfo.Disk{{Used: 10, Total: 100}, {Used: 20, Total: 200}},
	}, nil
}

func TestAgentQueriesUseExplicitScopes(t *testing.T) {
	a := newTestApp(t)
	remote := t.TempDir()
	for _, file := range []string{"visible.txt", ".env", "private-for-harness.txt", "build/private/file.txt"} {
		filename := filepath.Join(remote, file)
		if err := os.MkdirAll(filepath.Dir(filename), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filename, []byte("data"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	cfg := &engine.Config{ID: engine.ID(), Name: "Fixture", Code: a.cfg.Code, Projects: map[string]engine.Project{
		"visible": {Name: "Visible", Path: remote, Excludes: []string{".env", "build/private"}},
		"hidden":  {Name: "Hidden", Path: t.TempDir()},
	}}
	peer, err := engine.NewService(t.TempDir(), cfg, nil, 0, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(peer.Close)
	peer.SetMetrics(agentTestMetrics{})
	ctx := t.Context()
	address := fmt.Sprintf("127.0.0.1:%d", peer.Port())
	if err := a.connect(ctx, address, false, ""); err != nil {
		t.Fatal(err)
	}
	// A query can use a previously paired peer when the desktop has no active link.
	a.disconnectHost(cfg.ID)
	localPath, unsharedPath := t.TempDir(), t.TempDir()
	a.service.Mu.Lock()
	a.cfg.Projects["local"] = engine.Project{Name: "Local", Path: localPath}
	a.cfg.Projects["unshared"] = engine.Project{Name: "Unshared", Path: unsharedPath}
	a.cfg.Mappings[cfg.ID] = map[string]string{"local": "hidden"}
	a.service.Mu.Unlock()

	client := agentapi.NewClient(a.data)
	t.Cleanup(client.Close)
	checkError := func(err error, code string) {
		t.Helper()
		var failure *agentapi.Error
		if !errors.As(err, &failure) || failure.Code != code {
			t.Fatalf("error = %v, want %s", err, code)
		}
	}
	var peers agentapi.PeersOutput
	checkError(client.Call(ctx, agentapi.ListPeers, agentapi.PeersInput{}, &peers), "DESKTOP_NOT_RUNNING")
	settings := &engine.AgentConfig{Enabled: true, LocalProjects: []string{"local"}, Peers: map[string][]string{cfg.ID: {"visible"}}, Excludes: []string{"private-for-harness.txt"}}
	if err := a.Action(Command{Action: "agent-settings", Agent: settings}); err != nil {
		t.Fatal(err)
	}
	if err := client.Call(ctx, agentapi.ListPeers, agentapi.PeersInput{}, &peers); err != nil || len(peers.Peers) != 1 || peers.Peers[0].ID != cfg.ID {
		t.Fatalf("peers = %+v, err = %v", peers, err)
	}
	var projects agentapi.ProjectsOutput
	if err := client.Call(ctx, agentapi.ListProjects, agentapi.ProjectsInput{PeerID: cfg.ID}, &projects); err != nil {
		t.Fatal(err)
	}
	if len(projects.Projects) != 2 || projects.Projects[0].ID != "local" || projects.Projects[0].MappedRemoteID != "" || projects.Projects[1].ID != "visible" {
		t.Fatalf("unexpected projects: %+v", projects)
	}
	var listing agentapi.RemoteFilesOutput
	input := agentapi.RemoteFilesInput{PeerID: cfg.ID, RemoteProjectID: "visible"}
	if err := client.Call(ctx, agentapi.ListRemoteFiles, input, &listing); err != nil {
		t.Fatal(err)
	}
	if len(listing.Entries) != 2 || listing.Entries[0].Path != "build" || listing.Entries[1].Path != "visible.txt" {
		t.Fatalf("unexpected directory metadata: %+v", listing)
	}
	bulk := filepath.Join(remote, "bulk")
	if err := os.Mkdir(bulk, 0700); err != nil {
		t.Fatal(err)
	}
	for index := range agentapi.PageSize + 3 {
		if err := os.WriteFile(filepath.Join(bulk, fmt.Sprintf("%03d.txt", index)), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	input.Path = "bulk"
	seen := map[string]bool{}
	for range 2 {
		var page agentapi.RemoteFilesOutput
		if err := client.Call(ctx, agentapi.ListRemoteFiles, input, &page); err != nil {
			t.Fatalf("cursor %+v: %v", input.Cursor, err)
		}
		if len(page.Entries) > agentapi.PageSize {
			t.Fatalf("oversized page: %d", len(page.Entries))
		}
		for _, entry := range page.Entries {
			if seen[entry.Path] {
				t.Fatalf("duplicate entry: %s", entry.Path)
			}
			seen[entry.Path] = true
		}
		input.Cursor = page.NextCursor
	}
	if len(seen) != agentapi.PageSize+3 || input.Cursor != nil {
		t.Fatalf("pagination returned %d entries, next cursor = %+v", len(seen), input.Cursor)
	}
	input.Path = "build/private/subdirectory"
	checkError(client.Call(ctx, agentapi.ListRemoteFiles, input, &listing), "PATH_DENIED")
	input.Path, input.RemoteProjectID = "", "hidden"
	checkError(client.Call(ctx, agentapi.ListRemoteFiles, input, &listing), "SCOPE_DENIED")
	checkError(client.Call(ctx, agentapi.ListProjects, agentapi.ProjectsInput{PeerID: "unpaired"}, &projects), "SCOPE_DENIED")
	wantMetrics := agentapi.MetricsOutput{CPUPercent: 25, MemoryUsed: 512, MemoryTotal: 1024, DiskUsed: 30, DiskTotal: 300, NetworkRxPerSec: 12, NetworkTxPerSec: 8}
	var metrics agentapi.MetricsOutput
	if err := client.Call(ctx, agentapi.HostMetrics, agentapi.MetricsInput{PeerID: cfg.ID}, &metrics); err != nil || metrics != wantMetrics {
		t.Fatalf("metrics = %+v, err = %v", metrics, err)
	}
	a.mu.Lock()
	focused := a.peer != nil || a.preview != nil
	a.mu.Unlock()
	if focused {
		t.Fatal("a query changed the desktop's active peer or preview")
	}
	if err := a.Action(Command{Action: "forget-peer", Address: address}); err != nil {
		t.Fatal(err)
	}
	checkError(client.Call(ctx, agentapi.ListProjects, agentapi.ProjectsInput{PeerID: cfg.ID}, &projects), "SCOPE_DENIED")
	settings.Enabled = false
	if err := a.Action(Command{Action: "agent-settings", Agent: settings}); err != nil {
		t.Fatal(err)
	}
	checkError(client.Call(ctx, agentapi.ListPeers, agentapi.PeersInput{}, &peers), "DESKTOP_RESTARTED")
	checkError(client.Call(ctx, agentapi.ListPeers, agentapi.PeersInput{}, &peers), "DESKTOP_NOT_RUNNING")
}
