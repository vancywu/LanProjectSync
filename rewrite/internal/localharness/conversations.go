package localharness

import (
	"errors"
	"slices"
	"strings"
)

type Conversation struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

type savedConversation struct {
	Conversation
	model      string
	workspace  Workspace
	webSession int64
	messages   []Message
	history    []agentMessage
	todos      []TodoItem
	mcp        *desktopMCP
	mcpView    MCPView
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
	return Conversation{ID: m.sdkSession, Title: title}
}

func (m *Manager) saveConversationLocked() {
	if m.sdkSession == "" || len(m.view.Messages) == 0 {
		return
	}
	msgs := make([]Message, len(m.view.Messages))
	for i, msg := range m.view.Messages {
		msgs[i] = msg
		if len(msg.Files) > 0 {
			msgs[i].Files = append([]string{}, msg.Files...)
		}
		if len(msg.Tools) > 0 {
			msgs[i].Tools = append([]ToolTrace{}, msg.Tools...)
		}
	}
	m.recent = slices.Insert(m.recent, 0, savedConversation{
		Conversation: m.currentConversationLocked(),
		model:        m.view.Model,
		workspace:    m.workspace,
		webSession:   m.webSession,
		messages:     msgs,
		history:      slices.Clone(m.history),
		todos:        slices.Clone(m.todos),
		mcp:          m.mcp,
		mcpView:      m.view.MCP,
	})
	m.mcp = nil
}

func (m *Manager) ResumeConversation(id string) error {
	m.mu.Lock()
	if m.closed || m.ctx.Err() != nil || m.client == nil || m.view.Operation != "" {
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
	m.sdkSession, m.webSession = conversation.ID, conversation.webSession
	m.workspace = conversation.workspace
	m.view.Model, m.view.Project = conversation.model, conversation.workspace.Name
	m.view.Messages = conversation.messages
	m.history = slices.Clone(conversation.history)
	m.todos = slices.Clone(conversation.todos)
	m.mcp, m.view.MCP = conversation.mcp, conversation.mcpView
	m.mu.Unlock()
	oldMCP.close()
	m.changed()
	return nil
}

func (m *Manager) DeleteConversation(id string) error {
	m.mu.Lock()
	if m.closed || m.ctx.Err() != nil || m.client == nil || m.view.Operation != "" {
		m.mu.Unlock()
		return errors.New("请在工作台空闲时删除会话")
	}
	if id == "" {
		m.mu.Unlock()
		return errors.New("请指定要删除的会话")
	}
	if id == m.sdkSession {
		oldMCP := m.resetLocked()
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
	m.mu.Unlock()
	oldMCP.close()
	m.changed()
	return nil
}

func (m *Manager) takeConversationsMCPLocked() []*desktopMCP {
	links := []*desktopMCP{m.mcp}
	for _, conversation := range m.recent {
		links = append(links, conversation.mcp)
	}
	m.mcp, m.recent = nil, nil
	return links
}
