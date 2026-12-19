package localharness

import (
	"context"
	"fmt"
	"slices"
	"strings"
)

type ProjectProgress struct {
	Running      bool   `json:"running,omitempty"`
	AnalysisOnly bool   `json:"analysisOnly,omitempty"`
	Detail       string `json:"detail,omitempty"`
}

func (m *Manager) saveProjectProgress() {
	m.mu.Lock()
	m.saveHistoryLocked()
	m.mu.Unlock()
}

func (m *Manager) pauseProjectStage(detail string) {
	m.mu.Lock()
	if progress := m.view.ProjectProgress; progress != nil {
		m.view.ProjectProgress = &ProjectProgress{AnalysisOnly: progress.AnalysisOnly, Detail: detail}
		m.saveHistoryLocked()
	}
	m.mu.Unlock()
}

func (m *Manager) finishProjectStageLocked(ctx context.Context, err error) {
	progress := m.view.ProjectProgress
	if progress == nil {
		return
	}
	detail := ""
	switch {
	case ctx.Err() != nil:
		detail = "本轮已停止，可从已保存的结果继续。"
	case err != nil:
		detail = truncatePreview(err.Error(), 600)
	case !progress.Running:
		return
	case hasPendingTodos(m.todos):
		detail = "任务清单还有未完成的步骤。"
	}
	m.view.ProjectProgress = nil
	if detail != "" {
		m.view.ProjectProgress = &ProjectProgress{AnalysisOnly: progress.AnalysisOnly, Detail: detail}
	}
}

func hasPendingTodos(todos []TodoItem) bool {
	return slices.ContainsFunc(todos, func(todo TodoItem) bool { return todo.Status != "completed" })
}

// The latest two entries are the current request and its reply placeholder.
func (m *Manager) projectContinuityLocked() string {
	var context strings.Builder
	if progress := m.view.ProjectProgress; progress != nil && progress.Detail != "" {
		context.WriteString("上阶段状态：" + progress.Detail + "\n")
	}
	if len(m.view.Messages) < 3 {
		return context.String()
	}
	prior := m.view.Messages[:len(m.view.Messages)-2]
	if first := prior[0]; first.Role == "user" {
		context.WriteString("会话起始目标（本轮用户要求优先）：" + truncatePreview(first.Text, 2400) + "\n")
	}
	for index, msg := range slices.Backward(prior) {
		if msg.Role == "user" && !msg.Continuation {
			if index > 0 {
				context.WriteString("最近一次明确提出的任务：" + truncatePreview(msg.Text, 2400) + "\n")
			}
			break
		}
	}
	count := 0
	for _, msg := range slices.Backward(prior) {
		for _, trace := range slices.Backward(msg.Tools) {
			switch trace.Status {
			case "done", "error", "interrupted":
			default:
				continue
			}
			if count == 0 {
				context.WriteString("此前的本机工具记录（从近到远，作为历史证据；继续前核对当前状态，避免重复执行已完成的操作）：\n")
			}
			output := truncatePreview(trace.Output, 360)
			if trace.Name == "run_command" {
				output = commandPreview(trace.Output, 360)
			}
			fmt.Fprintf(&context, "- %s %s [%s] %s %s\n", trace.Name, truncatePreview(trace.Target, 200), trace.Status,
				truncatePreview(trace.Summary, 150), output)
			count++
			if count == 8 {
				return context.String()
			}
		}
	}
	return context.String()
}

func projectTodoContext(todos []TodoItem) string {
	var text strings.Builder
	for _, status := range []string{"in_progress", "pending", "completed"} {
		for _, item := range todos {
			if item.Status != status {
				continue
			}
			line := fmt.Sprintf("- %s [%s] %s\n", item.ID, item.Status, truncatePreview(item.Content, 300))
			if text.Len()+len(line) > 2400 {
				return "当前任务清单（节选，未完成项优先）：\n" + text.String()
			}
			text.WriteString(line)
		}
	}
	if text.Len() == 0 {
		return ""
	}
	return "当前任务清单：\n" + text.String()
}
