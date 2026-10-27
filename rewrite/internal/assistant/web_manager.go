package assistant

import (
	"context"
	"errors"
)

// WebOpen starts the dedicated browser (if needed) and returns the current
// login/page status. It never sends a chat message.
func (m *Manager) WebOpen(ctx context.Context) (WebStatus, error) {
	m.mu.Lock()
	bridge := m.web
	m.mu.Unlock()
	if bridge == nil {
		return WebStatus{Message: "网页版会话未初始化"}, errors.New("网页版会话未初始化")
	}
	status, err := bridge.Open(ctx)
	m.bump()
	return status, err
}

// WebStatus refreshes the cached browser state without launching a browser.
func (m *Manager) WebStatus(ctx context.Context) (WebStatus, error) {
	m.mu.Lock()
	bridge := m.web
	m.mu.Unlock()
	if bridge == nil {
		return WebStatus{Message: "网页版会话未初始化"}, errors.New("网页版会话未初始化")
	}
	before := bridge.Status()
	status, err := bridge.Refresh(ctx)
	if status != before {
		m.bump()
	}
	return status, err
}
