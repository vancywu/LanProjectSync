package localharness

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"lanprojectsync/internal/engine"
)

const generalStoreToolPrefix = "mcp__generalstore__"

func (w Workspace) allows(name string) bool {
	switch name {
	case "read", "write", "edit":
		return true
	case generalStoreToolPrefix + "gs_list_peers", generalStoreToolPrefix + "gs_list_projects",
		generalStoreToolPrefix + "gs_list_remote_files", generalStoreToolPrefix + "gs_host_metrics",
		generalStoreToolPrefix + "gs_sync_preview", generalStoreToolPrefix + "gs_sync_execute",
		generalStoreToolPrefix + "gs_send", generalStoreToolPrefix + "gs_job_status", generalStoreToolPrefix + "gs_job_cancel":
		return w.MCPExecutable != ""
	default:
		return false
	}
}

func (m *Manager) authorizeTool(ctx context.Context, workspace Workspace, name string, args json.RawMessage) error {
	if workspace.Current != nil && !workspace.Current() {
		return errors.New("项目配置已变更，请重新选择项目")
	}
	if strings.HasPrefix(name, generalStoreToolPrefix) {
		if name == generalStoreToolPrefix+"gs_send" || name == generalStoreToolPrefix+"gs_sync_preview" {
			var input struct {
				Project string `json:"local_project_id"`
			}
			if json.Unmarshal(args, &input) != nil || input.Project != workspace.ID {
				return errors.New("请使用当前项目 ID 发起同步或发送")
			}
		}
		return nil
	}
	var input struct {
		Path string `json:"file_path"`
	}
	if !workspace.allows(name) || json.Unmarshal(args, &input) != nil {
		return errors.New("无效的文件操作")
	}
	nameInProject, err := workspace.file(input.Path)
	if err != nil {
		return err
	}
	if name == "read" {
		m.mu.Lock()
		m.view.Status = "读取 " + nameInProject
		m.mu.Unlock()
		m.changed()
		return nil
	}
	if !m.ask(ctx, name, nameInProject, string(args)) {
		return errors.New("用户取消了文件修改")
	}
	if workspace.Current != nil && !workspace.Current() {
		return errors.New("项目配置已变更，请重新选择项目")
	}
	return nil
}

func (w Workspace) file(name string) (string, error) {
	var err error
	if filepath.IsAbs(name) {
		name, err = filepath.Rel(w.Root, name)
		if err != nil {
			return "", errors.New("文件位于项目目录之外")
		}
	}
	rel, err := engine.Relative(filepath.ToSlash(name))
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

func (m *Manager) ask(ctx context.Context, tool, target, detail string) bool {
	m.mu.Lock()
	if m.view.Operation != "send" || m.view.Approval != nil {
		m.mu.Unlock()
		return false
	}
	req := &Approval{ID: rand.Text(), Tool: tool, Target: target, Detail: detail}
	answer := make(chan bool, 1)
	m.view.Approval, m.answer = req, answer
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
