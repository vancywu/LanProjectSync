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
	resumable  bool
	messages   []Message
}

func (m *Manager) currentConversationLocked() Conversation {
	title := "新对话"
	if len(m.view.Messages) > 0 {
		line, _, _ := strings.Cut(m.view.Messages[0].Text, "\n")
		preview := []rune(line)
		if len(preview) > 48 {
			line = string(preview[:48]) + "…"
		}
		title = line
	}
	return Conversation{ID: m.sdkSession, Title: title}
}

func (m *Manager) saveConversationLocked() {
	if m.sdkSession == "" || len(m.view.Messages) == 0 {
		return
	}
	m.recent = slices.Insert(m.recent, 0, savedConversation{
		Conversation: m.currentConversationLocked(), model: m.view.Model, workspace: m.workspace,
		webSession: m.webSession, resumable: m.resumable, messages: m.view.Messages,
	})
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
	previous := m.resetLocked()
	m.sdkSession, m.webSession = conversation.ID, conversation.webSession
	m.resumable, m.workspace = conversation.resumable, conversation.workspace
	m.view.Model, m.view.Project = conversation.model, conversation.workspace.Name
	m.view.Messages = conversation.messages
	m.mu.Unlock()
	if previous != nil {
		previous.close()
	}
	m.changed()
	return nil
}
