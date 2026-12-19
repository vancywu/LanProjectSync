package localharness

import (
	"errors"
	"slices"
	"strings"
)

type Conversation struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	ProjectID string `json:"projectId,omitempty"`
}

type storedConversation struct {
	Conversation
	Model           string           `json:"model"`
	ProjectName     string           `json:"projectName,omitempty"`
	WebSession      int64            `json:"webSession,omitempty"`
	WebOwner        string           `json:"webOwner,omitempty"`
	Messages        []Message        `json:"messages,omitempty"`
	History         []agentMessage   `json:"context,omitempty"`
	Todos           []TodoItem       `json:"todos,omitempty"`
	ProjectProgress *ProjectProgress `json:"projectProgress,omitempty"`
}

type savedConversation struct {
	storedConversation
	workspace Workspace
	mcp       *desktopMCP
	mcpView   MCPView
}

func (m *Manager) currentConversationLocked() Conversation {
	title := "新对话"
	if len(m.view.Messages) > 0 {
		line, _, _ := strings.Cut(m.view.Messages[0].Text, "\n")
		preview := []rune(line)
		if len(preview) > 48 {
			line = string(preview[:48]) + "…"
		}
		if strings.TrimSpace(line) != "" {
			title = line
		}
	}
	return Conversation{ID: m.sdkSession, Title: title, ProjectID: m.workspace.ID}
}

func (m *Manager) activeConversationLocked() storedConversation {
	messages := m.view.Messages
	if len(messages) != 0 {
		last := messages[len(messages)-1]
		if last.Role == "assistant" && last.Text == "" && len(last.Tools) == 0 {
			messages = messages[:len(messages)-1]
		}
	}
	return storedConversation{
		Conversation: m.currentConversationLocked(),
		Model:        m.view.Model, ProjectName: m.workspace.Name, WebSession: m.webSession, WebOwner: m.webOwner,
		Messages: messages, History: m.history, Todos: m.todos, ProjectProgress: m.view.ProjectProgress,
	}
}

func (m *Manager) saveConversationLocked() {
	if m.sdkSession == "" || len(m.view.Messages) == 0 {
		return
	}
	m.recent = slices.Insert(m.recent, 0, savedConversation{
		storedConversation: m.activeConversationLocked(),
		workspace:          m.workspace, mcp: m.mcp, mcpView: m.view.MCP,
	})
	m.mcp = nil
}

func (m *Manager) restoreConversationLocked(conversation savedConversation) {
	workspace := conversation.workspace
	if id := conversation.ProjectID; id != "" && m.resolveWorkspace != nil {
		fresh, err := m.resolveWorkspace(id)
		if err == nil {
			workspace = fresh
		} else {
			workspace = Workspace{ID: id, Name: conversation.ProjectName}
		}
	} else if workspace.ID == "" {
		workspace.ID, workspace.Name = conversation.ProjectID, conversation.ProjectName
	}
	m.sdkSession, m.webSession, m.webOwner = conversation.ID, conversation.WebSession, conversation.WebOwner
	m.workspace = workspace
	m.view.Model, m.view.Project = conversation.Model, workspace.Name
	m.view.Messages, m.history, m.todos = conversation.Messages, conversation.History, conversation.Todos
	m.view.ProjectProgress = conversation.ProjectProgress
	if progress := m.view.ProjectProgress; progress != nil && progress.Running {
		m.view.ProjectProgress = &ProjectProgress{AnalysisOnly: progress.AnalysisOnly, Detail: "上次会话在运行中关闭。请核对最后的工具记录再继续。"}
		if n := len(m.view.Messages); n > 0 && m.view.Messages[n-1].Role == "assistant" {
			for i := range m.view.Messages[n-1].Tools {
				trace := &m.view.Messages[n-1].Tools[i]
				if trace.Status == "running" || trace.Status == "pending_approval" {
					trace.Status, trace.Summary = "interrupted", "上次操作未取得结果"
				}
			}
		}
	}
	m.mcp, m.view.MCP = conversation.mcp, conversation.mcpView
	m.reconcileModelLocked()
}

func (m *Manager) ResumeConversation(id string) error {
	m.mu.Lock()
	if m.closed || m.ctx.Err() != nil || m.view.Operation != "" {
		m.mu.Unlock()
		return errors.New("请在工作台空闲时切换会话")
	}
	if id == m.sdkSession {
		m.mu.Unlock()
		return nil
	}
	index := slices.IndexFunc(m.recent, func(item savedConversation) bool { return item.ID == id })
	if index < 0 {
		m.mu.Unlock()
		return errors.New("会话已不可用")
	}
	conversation := m.recent[index]
	m.recent = slices.Delete(m.recent, index, index+1)
	m.saveConversationLocked()
	oldMCP := m.resetLocked()
	m.restoreConversationLocked(conversation)
	m.saveHistoryLocked()
	m.mu.Unlock()
	oldMCP.close()
	m.changed()
	return nil
}

func (m *Manager) DeleteConversation(id string) error {
	m.mu.Lock()
	if m.closed || m.ctx.Err() != nil || m.view.Operation != "" {
		m.mu.Unlock()
		return errors.New("请在工作台空闲时删除会话")
	}
	if id == "" {
		m.mu.Unlock()
		return errors.New("请指定要删除的会话")
	}
	if id == m.sdkSession {
		oldMCP := m.resetLocked()
		m.saveHistoryLocked()
		m.mu.Unlock()
		oldMCP.close()
		m.changed()
		return nil
	}
	index := slices.IndexFunc(m.recent, func(item savedConversation) bool { return item.ID == id })
	if index < 0 {
		m.mu.Unlock()
		return errors.New("会话已不可用")
	}
	oldMCP := m.recent[index].mcp
	m.recent = slices.Delete(m.recent, index, index+1)
	m.saveHistoryLocked()
	m.mu.Unlock()
	oldMCP.close()
	m.changed()
	return nil
}

func (m *Manager) takeConversationsMCPLocked() []*desktopMCP {
	links := []*desktopMCP{m.mcp}
	for i := range m.recent {
		links = append(links, m.recent[i].mcp)
		m.recent[i].mcp = nil
	}
	m.mcp = nil
	return links
}
