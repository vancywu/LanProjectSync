package localharness

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"lanprojectsync/internal/engine"
	"lanprojectsync/internal/terminal"
	"lanprojectsync/internal/webchat"
)

type webLogin struct {
	Account  string         `json:"account"`
	Identity string         `json:"identity"`
	Token    string         `json:"token,omitempty"`
	Proxy    string         `json:"proxy,omitempty"`
	Models   webchat.Models `json:"models"`
}

type assistantCredentials struct {
	Web         webLogin `json:"web"`
	DeepSeekKey string   `json:"deepSeekKey,omitempty"`
}

func (m *Manager) loadCredentials() error {
	body, err := terminal.ReadProtectedFile(filepath.Join(m.data, "assistant-credentials.dat"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil || json.Unmarshal(body, &m.credentials) != nil {
		m.credentials = assistantCredentials{}
		return errors.New("无法读取本机保存的助手凭据，请重新登录或配置 API Key")
	}
	if m.credentials.DeepSeekKey != "" {
		m.executor = newDeepSeekClient(m.credentials.DeepSeekKey)
	}
	login := m.credentials.Web
	if login.Token == "" {
		return nil
	}
	client, err := webchat.RestoreSession(login.Proxy, login.Token)
	if err != nil {
		return fmt.Errorf("恢复网页登录失败：%w", err)
	}
	m.activateWebLocked(client, login.Models)
	return nil
}

func (m *Manager) writeCredentialsLocked(next assistantCredentials) error {
	body, err := json.Marshal(next)
	if err == nil {
		err = terminal.WriteProtectedFile(filepath.Join(m.data, "assistant-credentials.dat"), body)
	}
	if err != nil {
		return fmt.Errorf("保存助手凭据失败：%w", err)
	}
	m.credentials = next
	return nil
}

func (m *Manager) saveWebLoginLocked(client *webchat.Client, account, proxy string, models webchat.Models) error {
	next := m.credentials
	id := next.Web.Identity
	if id == "" || next.Web.Account != account {
		id = rand.Text()
	}
	next.Web = webLogin{Account: account, Identity: id, Token: client.SessionToken(), Proxy: proxy, Models: models}
	return m.writeCredentialsLocked(next)
}

func (m *Manager) clearWebTokenLocked() error {
	if m.credentials.Web.Token == "" {
		return nil
	}
	next := m.credentials
	next.Web.Token = ""
	return m.writeCredentialsLocked(next)
}

type conversationHistory struct {
	Active *storedConversation  `json:"active,omitempty"`
	Recent []storedConversation `json:"recent,omitempty"`
}

func (m *Manager) loadHistory() error {
	body, err := os.ReadFile(filepath.Join(m.data, "assistant-conversations.json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var state conversationHistory
	if err := json.Unmarshal(body, &state); err != nil {
		return err
	}
	for _, conversation := range state.Recent {
		m.recent = append(m.recent, savedConversation{storedConversation: conversation})
	}
	if state.Active != nil {
		m.restoreConversationLocked(savedConversation{storedConversation: *state.Active})
	}
	return nil
}

func (m *Manager) saveHistoryLocked() {
	if m.historyLoadFailed {
		return
	}
	state := conversationHistory{Recent: make([]storedConversation, 0, len(m.recent))}
	if m.sdkSession != "" {
		active := m.activeConversationLocked()
		state.Active = &active
	}
	for _, conversation := range m.recent {
		state.Recent = append(state.Recent, conversation.storedConversation)
	}
	m.view.StorageError = ""
	if err := engine.AtomicJSON(filepath.Join(m.data, "assistant-conversations.json"), state); err != nil {
		m.view.StorageError = "保存本地会话失败：" + err.Error()
	}
}
