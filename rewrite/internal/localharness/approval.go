package localharness

import (
	"context"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"lanprojectsync/internal/engine"
)

const generalStoreToolPrefix = "mcp__generalstore__"

func (w Workspace) file(name string) (string, error) {
	var err error
	if filepath.IsAbs(name) {
		name, err = filepath.Rel(w.Root, name)
		if err != nil {
			return "", errors.New("文件位于项目目录之外")
		}
	}
	rel, err := engine.Relative(strings.TrimPrefix(filepath.ToSlash(name), "./"))
	if err != nil || engine.InternalPath(rel) || w.Excluded != nil && w.Excluded(rel) {
		return "", errors.New("文件不在当前项目的可访问范围内")
	}
	root, err := os.OpenRoot(w.Root)
	if err != nil {
		return "", err
	}
	defer root.Close()
	if _, err := engine.RootSafe(root, rel); err != nil {
		return "", err
	}
	return rel, nil
}

func (w Workspace) dir(name string) (string, error) {
	trimmed := filepath.ToSlash(name)
	if filepath.IsAbs(name) {
		relPath, err := filepath.Rel(w.Root, name)
		if err != nil {
			return "", errors.New("目录位于项目目录之外")
		}
		trimmed = filepath.ToSlash(relPath)
	} else {
		trimmed = strings.TrimSuffix(strings.TrimPrefix(trimmed, "./"), "/")
	}
	if trimmed == "" || trimmed == "." {
		return "", nil
	}
	rel, err := engine.Relative(trimmed)
	if err != nil || engine.InternalPath(rel) || (w.Excluded != nil && w.Excluded(rel)) {
		return "", errors.New("目录不在当前项目的可访问范围内")
	}
	root, err := os.OpenRoot(w.Root)
	if err != nil {
		return "", err
	}
	defer root.Close()
	if _, err := engine.RootSafe(root, rel); err != nil {
		return "", err
	}
	return rel, nil
}

func (m *Manager) ask(ctx context.Context, tool, target, detail string) bool {
	m.mu.Lock()
	if ctx.Err() != nil || m.view.Operation != "send" || m.view.Approval != nil {
		m.mu.Unlock()
		return false
	}
	req := &Approval{ID: rand.Text(), Tool: tool, Target: target, Detail: detail}
	answer := make(chan bool, 1)
	m.view.Approval, m.answer = req, answer
	m.view.Status = "等待操作确认"
	m.saveHistoryLocked()
	m.mu.Unlock()
	m.changed()
	var allowed bool
	select {
	case allowed = <-answer:
	case <-ctx.Done():
	case <-m.ctx.Done():
	}
	m.mu.Lock()
	m.view.Approval, m.answer = nil, nil
	m.mu.Unlock()
	m.changed()
	return allowed && ctx.Err() == nil && m.ctx.Err() == nil
}

func (m *Manager) Decide(id string, allow bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.view.Approval == nil || m.view.Approval.ID != id {
		return errors.New("此确认请求已结束")
	}
	select {
	case m.answer <- allow:
		return nil
	default:
		return errors.New("此确认请求已处理")
	}
}
