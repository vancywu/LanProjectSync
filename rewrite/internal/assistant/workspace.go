package assistant

import (
	"errors"
	"strings"
)

// migrateWorkspacesLocked upgrades pre-workspace data. Older builds stored one
// root in config.json and no workspace id on conversations; that root becomes a
// normal workspace so existing conversations remain usable.
func (m *Manager) migrateWorkspacesLocked(loaded []Workspace) {
	m.workspaces = append([]Workspace(nil), loaded...)
	root := strings.TrimSpace(m.cfg.Root)
	if root != "" && workspaceByPath(m.workspaces, root) == nil && len(m.workspaces) < maxWorkspaces {
		if abs, err := validateWorkspacePath(root); err == nil {
			ws := Workspace{
				ID:      newID("ws"),
				Name:    cleanWorkspaceName("", abs),
				Path:    abs,
				Created: now(),
				Updated: now(),
			}
			m.workspaces = append(m.workspaces, ws)
		}
	}
	if len(m.workspaces) > 0 {
		active := ""
		if ws := workspaceByID(m.workspaces, m.cfg.ActiveWorkspace); ws != nil {
			active = ws.ID
		}
		if active == "" && root != "" {
			if ws := workspaceByPath(m.workspaces, root); ws != nil {
				active = ws.ID
			}
		}
		if active == "" {
			if conv := m.convs[m.cfg.ActiveID]; conv != nil && workspaceByID(m.workspaces, conv.WorkspaceID) != nil {
				active = conv.WorkspaceID
			}
		}
		if active == "" {
			active = m.workspaces[0].ID
		}
		m.activeWorkspace = active
	}
	// A conversation without a workspace is assigned to the active workspace.
	// Workspaces are directory boundaries, so there is no useful unbound mode.
	for _, conv := range m.convs {
		if workspaceByID(m.workspaces, conv.WorkspaceID) == nil {
			conv.WorkspaceID = m.activeWorkspace
			_ = m.store.SaveConversation(conv)
		}
	}
	if m.activeWorkspace != "" {
		m.cfg.Root = m.workspaceByIDLocked(m.activeWorkspace).Path
		m.cfg.ActiveWorkspace = m.activeWorkspace
	} else {
		m.cfg.Root = ""
		m.cfg.ActiveWorkspace = ""
	}
	// Prefer the conversation that was active before the upgrade when it lives
	// in the active workspace. Otherwise select the newest one.
	if m.activeWorkspace == "" {
		m.activeID = ""
	} else if conv := m.convs[m.cfg.ActiveID]; conv != nil && conv.WorkspaceID == m.activeWorkspace {
		m.activeID = conv.ID
	} else {
		m.activeID = m.newestIDInLocked(m.activeWorkspace)
	}
	m.cfg.ActiveID = m.activeID
	if len(m.workspaces) > 0 {
		_ = m.store.SaveWorkspaces(m.workspaces)
	}
}

func (m *Manager) workspaceByIDLocked(id string) *Workspace {
	return workspaceByID(m.workspaces, id)
}

func (m *Manager) newestIDInLocked(workspaceID string) string {
	var newest *Conversation
	for _, conv := range m.convs {
		if workspaceID != "" && conv.WorkspaceID != workspaceID {
			continue
		}
		if newest == nil || conv.Updated > newest.Updated {
			newest = conv
		}
	}
	if newest == nil {
		return ""
	}
	return newest.ID
}

// ensureConversationLocked guarantees that the active workspace has an active
// conversation. It is called after selecting or creating a workspace.
func (m *Manager) ensureConversationLocked() {
	if m.activeWorkspace == "" {
		m.activeID = ""
		m.cfg.ActiveID = ""
		return
	}
	if conv := m.convs[m.activeID]; conv != nil && conv.WorkspaceID == m.activeWorkspace {
		m.cfg.ActiveID = m.activeID
		return
	}
	m.activeID = m.newestIDInLocked(m.activeWorkspace)
	if m.activeID != "" {
		m.cfg.ActiveID = m.activeID
		return
	}
	conv := &Conversation{
		ID:          newID("conv"),
		WorkspaceID: m.activeWorkspace,
		Title:       "新对话",
		Created:     now(),
		Updated:     now(),
	}
	m.convs[conv.ID] = conv
	m.activeID = conv.ID
	m.cfg.ActiveID = conv.ID
	_ = m.store.SaveConversation(conv)
}

func (m *Manager) finishWorkspaceLocked() (State, error) {
	m.revision++
	state := m.stateLocked()
	m.mu.Unlock()
	m.emit()
	return state, nil
}

// CreateWorkspace binds a local directory and immediately creates a
// conversation inside it. The UI's setup flow is therefore a single action.
func (m *Manager) CreateWorkspace(name, path string) (State, error) {
	abs, err := validateWorkspacePath(path)
	if err != nil {
		return m.State(), err
	}
	m.mu.Lock()
	if m.run != nil && m.run.cancel != nil {
		m.mu.Unlock()
		return m.State(), errors.New("请先停止当前任务，再切换工作区")
	}
	if existing := workspaceByPath(m.workspaces, abs); existing != nil {
		m.activeWorkspace = existing.ID
		m.cfg.Root = existing.Path
		m.cfg.ActiveWorkspace = existing.ID
		m.ensureConversationLocked()
		_ = m.store.SaveConfig(m.cfg)
		return m.finishWorkspaceLocked()
	}
	if len(m.workspaces) >= maxWorkspaces {
		m.mu.Unlock()
		return m.State(), errors.New("工作区数量已达上限")
	}
	firstWorkspace := len(m.workspaces) == 0
	ws := Workspace{
		ID:      newID("ws"),
		Name:    cleanWorkspaceName(name, abs),
		Path:    abs,
		Created: now(),
		Updated: now(),
	}
	m.workspaces = append(m.workspaces, ws)
	if firstWorkspace {
		// Upgrade path: conversations created before workspaces existed have no
		// workspace id. The first workspace adopts them so their history is not
		// stranded when an old install had no configured root.
		for _, conv := range m.convs {
			if conv.WorkspaceID == "" {
				conv.WorkspaceID = ws.ID
				_ = m.store.SaveConversation(conv)
			}
		}
	}
	m.activeWorkspace = ws.ID
	m.cfg.Root = ws.Path
	m.cfg.ActiveWorkspace = ws.ID
	m.ensureConversationLocked()
	if err := m.store.SaveWorkspaces(m.workspaces); err != nil {
		m.mu.Unlock()
		return m.State(), err
	}
	_ = m.store.SaveConfig(m.cfg)
	return m.finishWorkspaceLocked()
}

// SelectWorkspace switches the active directory. Picking a workspace also
// picks its newest conversation (or creates one when the workspace is empty).
func (m *Manager) SelectWorkspace(id string) (State, error) {
	m.mu.Lock()
	if m.run != nil && m.run.cancel != nil {
		m.mu.Unlock()
		return m.State(), errors.New("请先停止当前任务，再切换工作区")
	}
	ws := m.workspaceByIDLocked(id)
	if ws == nil {
		m.mu.Unlock()
		return m.State(), errors.New("工作区不存在")
	}
	m.activeWorkspace = ws.ID
	m.cfg.Root = ws.Path
	m.cfg.ActiveWorkspace = ws.ID
	m.ensureConversationLocked()
	_ = m.store.SaveConfig(m.cfg)
	return m.finishWorkspaceLocked()
}
