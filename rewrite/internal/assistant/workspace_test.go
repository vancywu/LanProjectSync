package assistant

import (
	"path/filepath"
	"testing"
)

func TestWorkspaceCreateAndConversationIsolation(t *testing.T) {
	rootA := t.TempDir()
	rootB := t.TempDir()
	m, err := New(t.TempDir(), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(m.State().Workspaces) != 0 {
		t.Fatal("new assistant should start without workspaces")
	}
	if _, err := m.New(); err == nil {
		t.Fatal("creating a conversation without a workspace should fail")
	}
	state, err := m.CreateWorkspace("A", rootA)
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Workspaces) != 1 || state.ActiveWorkspace != state.Workspaces[0].ID {
		t.Fatalf("workspace was not selected: %+v", state)
	}
	if state.Workspaces[0].Name != "A" || state.Workspaces[0].Path != rootA {
		t.Fatalf("unexpected workspace: %+v", state.Workspaces[0])
	}
	first := state.ActiveID
	conv, err := m.Conversation(first)
	if err != nil || conv.WorkspaceID != state.ActiveWorkspace {
		t.Fatalf("conversation not bound to workspace: %+v %v", conv, err)
	}
	secondState, err := m.New()
	if err != nil {
		t.Fatal(err)
	}
	if secondState.ActiveID == first {
		t.Fatal("new conversation should get a new id")
	}
	stateB, err := m.CreateWorkspace("B", rootB)
	if err != nil {
		t.Fatal(err)
	}
	if stateB.ActiveWorkspace == state.ActiveWorkspace {
		t.Fatal("second workspace did not become active")
	}
	if len(stateB.Conversations) < 3 {
		t.Fatalf("conversations from both workspaces should remain: %+v", stateB.Conversations)
	}
	selected, err := m.Select(first)
	if err != nil {
		t.Fatal(err)
	}
	if selected.ActiveWorkspace != state.ActiveWorkspace || selected.ActiveID != first {
		t.Fatalf("selecting a conversation should select its workspace: %+v", selected)
	}
	if selected.Config.Root != rootA {
		t.Fatalf("active root not switched: %q", selected.Config.Root)
	}

	reopened, err := New(m.store.dir, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	restored := reopened.State()
	if len(restored.Workspaces) != 2 || restored.ActiveWorkspace != state.ActiveWorkspace {
		t.Fatalf("workspaces were not persisted: %+v", restored)
	}
	if _, err := reopened.Conversation(first); err != nil {
		t.Fatalf("conversation lost after reopen: %v", err)
	}
}

func TestWorkspaceMigratesLegacyRoot(t *testing.T) {
	dataDir := t.TempDir()
	root := t.TempDir()
	store, err := NewStore(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	cfg := DefaultConfig()
	cfg.Mode = ModeAPI
	cfg.Root = root
	cfg.ActiveID = "conv-legacy"
	if err := store.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	legacy := &Conversation{ID: "conv-legacy", Title: "旧对话", Created: 1, Updated: 2}
	if err := store.SaveConversation(legacy); err != nil {
		t.Fatal(err)
	}
	m, err := New(dataDir, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	state := m.State()
	if len(state.Workspaces) != 1 {
		t.Fatalf("legacy root should become one workspace: %+v", state.Workspaces)
	}
	ws := state.Workspaces[0]
	if ws.Path != root || state.ActiveWorkspace != ws.ID {
		t.Fatalf("legacy root not migrated: %+v", state)
	}
	conv, err := m.Conversation("conv-legacy")
	if err != nil || conv.WorkspaceID != ws.ID {
		t.Fatalf("legacy conversation not assigned: %+v %v", conv, err)
	}
	if state.Config.Root != root {
		t.Fatalf("active root not restored: %q", state.Config.Root)
	}
}

func TestWorkspaceRejectsInvalidAndDuplicatePaths(t *testing.T) {
	m, err := New(t.TempDir(), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.CreateWorkspace("bad", filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("missing directory should be rejected")
	}
	root := t.TempDir()
	first, err := m.CreateWorkspace("first", root)
	if err != nil {
		t.Fatal(err)
	}
	second, err := m.CreateWorkspace("duplicate", root)
	if err != nil {
		t.Fatal(err)
	}
	if len(second.Workspaces) != 1 || second.ActiveWorkspace != first.ActiveWorkspace {
		t.Fatalf("duplicate path should select the existing workspace: %+v", second)
	}
	// The filesystem boundary is the active workspace, not a stale root sent
	// by the settings form.
	other := t.TempDir()
	cfg := m.cfg
	cfg.Root = other
	if _, err := m.SaveConfig(cfg, "", false); err != nil {
		t.Fatal(err)
	}
	if got := m.State().Config.Root; got != root {
		t.Fatalf("settings changed the active workspace root: %q", got)
	}
}
