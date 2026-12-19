package app

import (
	"errors"
	"path/filepath"
	"slices"

	"lanprojectsync/internal/engine"
	"lanprojectsync/internal/localharness"
	"lanprojectsync/internal/webchat"
)

type AssistantCommand struct {
	ConversationID string         `json:"conversationId"`
	Action         string         `json:"action"`
	Account        string         `json:"account"`
	Password       string         `json:"password"`
	APIKey         string         `json:"apiKey"`
	Proxy          string         `json:"proxy"`
	Model          string         `json:"model"`
	Project        string         `json:"project"`
	Text           string         `json:"text"`
	AnalysisOnly   bool           `json:"analysisOnly"`
	Thinking       *bool          `json:"thinking"`
	Effort         string         `json:"reasoningEffort"`
	Files          []webchat.File `json:"files"`
	ApprovalID     string         `json:"approvalId"`
	Allow          bool           `json:"allow"`
	JobID          string         `json:"jobId"`
}

func (a *App) AssistantState() localharness.View {
	return a.assistant.View()
}

func (a *App) Assistant(cmd AssistantCommand) error {
	switch cmd.Action {
	case "login":
		return a.assistant.SignIn(cmd.Account, cmd.Password, cmd.Proxy)
	case "logout":
		return a.assistant.SignOut()
	case "configure-deepseek":
		return a.assistant.ConfigureDeepSeek(cmd.APIKey)
	case "install":
		return a.assistant.Install()
	case "open":
		if cmd.Project == "" {
			return a.assistant.Open(cmd.Model, localharness.Workspace{})
		}
		workspace, err := a.assistantWorkspace(cmd.Project)
		if err != nil {
			return err
		}
		return a.assistant.Open(cmd.Model, workspace)
	case "switch-model":
		return a.assistant.SwitchModel(cmd.Model)
	case "resume":
		return a.assistant.ResumeConversation(cmd.ConversationID)
	case "delete":
		return a.assistant.DeleteConversation(cmd.ConversationID)
	case "send":
		return a.assistant.SendTurn(cmd.Text, webchat.TurnOptions{Thinking: cmd.Thinking, Effort: cmd.Effort, Files: cmd.Files}, cmd.AnalysisOnly)
	case "continue-project":
		return a.assistant.ContinueProject(webchat.TurnOptions{Thinking: cmd.Thinking, Effort: cmd.Effort}, cmd.AnalysisOnly)
	case "stop":
		a.assistant.Stop()
		return nil
	case "approve":
		return a.assistant.Decide(cmd.ApprovalID, cmd.Allow)
	case "check-mcp":
		return a.assistant.InspectMCP(cmd.JobID)
	case "cancel-mcp-job":
		return a.assistant.CancelMCPJob(cmd.JobID)
	default:
		return errors.New("未知的智能助手操作")
	}
}

func (a *App) assistantProject(id string) (engine.Project, []string, bool) {
	a.service.Mu.Lock()
	defer a.service.Mu.Unlock()
	project, ok := a.cfg.Projects[id]
	excludes := append(slices.Clone(project.Excludes), a.cfg.Agent.Excludes...)
	return project, excludes, ok
}

func (a *App) assistantWorkspace(id string) (localharness.Workspace, error) {
	project, excludes, ok := a.assistantProject(id)
	if !ok {
		return localharness.Workspace{}, errors.New("请选择本机项目")
	}
	root, err := filepath.EvalSymlinks(project.Path)
	if err != nil || !filepath.IsAbs(root) || a.overlapsData(root) {
		return localharness.Workspace{}, errors.New("项目目录不可用")
	}
	return localharness.Workspace{
		ID: id, Name: project.Name, Root: root,
		MCPVersion: a.build.Version,
		MCPEnabled: func() bool {
			a.service.Mu.Lock()
			defer a.service.Mu.Unlock()
			return a.cfg.Agent.Enabled
		},
		Excluded: func(name string) bool { return agentExcludedPath(name, excludes) },
		Current: func() bool {
			current, currentExcludes, exists := a.assistantProject(id)
			return exists && current.Path == project.Path && slices.Equal(excludes, currentExcludes)
		},
	}, nil
}
