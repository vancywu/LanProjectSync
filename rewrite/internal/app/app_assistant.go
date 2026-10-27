package app

import (
	"context"
	"errors"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"lanprojectsync/internal/assistant"
	"lanprojectsync/internal/engine"
)

func assistantRoots(cfg engine.Config) []assistant.Root {
	roots := make([]assistant.Root, 0, len(cfg.Projects))
	for _, project := range cfg.Projects {
		if project.Path == "" {
			continue
		}
		name := strings.TrimSpace(project.Name)
		if name == "" {
			name = filepath.Base(project.Path)
		}
		roots = append(roots, assistant.Root{Name: name, Path: project.Path})
	}
	sort.Slice(roots, func(i, j int) bool {
		if roots[i].Name == roots[j].Name {
			return roots[i].Path < roots[j].Path
		}
		return roots[i].Name < roots[j].Name
	})
	return roots
}

func (a *App) assistantRootOptions() []assistant.Root {
	a.service.Mu.Lock()
	defer a.service.Mu.Unlock()
	return assistantRoots(a.cfg)
}

// AssistantState returns the lightweight assistant state. Conversation
// messages are fetched separately so the 700ms poll does not repeatedly send
// large transcripts over the Wails bridge.
func (a *App) AssistantState() assistant.State {
	if a.assistant == nil {
		return assistant.State{Tools: []assistant.ToolInfo{}, Roots: []assistant.Root{}, Skills: []assistant.Skill{}, Conversations: []assistant.ConversationSummary{}, Workspaces: []assistant.Workspace{}}
	}
	a.assistant.SetRoots(a.assistantRootOptions())
	return a.assistant.State()
}

func (a *App) AssistantConversation(id string) (assistant.Conversation, error) {
	if a.assistant == nil {
		return assistant.Conversation{}, errors.New("智能助手未初始化")
	}
	return a.assistant.Conversation(id)
}

func (a *App) AssistantSend(text string) (assistant.State, error) {
	if a.assistant == nil {
		return assistant.State{}, errors.New("智能助手未初始化")
	}
	a.assistant.SetRoots(a.assistantRootOptions())
	return a.assistant.Send(text)
}

func (a *App) AssistantStop() error {
	if a.assistant == nil {
		return errors.New("智能助手未初始化")
	}
	return a.assistant.Stop()
}

func (a *App) AssistantApprove(id string, allow, remember bool) error {
	if a.assistant == nil {
		return errors.New("智能助手未初始化")
	}
	return a.assistant.Approve(id, allow, remember)
}

func (a *App) AssistantWorkspaceCreate(name, path string) (assistant.State, error) {
	if a.assistant == nil {
		return assistant.State{}, errors.New("智能助手未初始化")
	}
	return a.assistant.CreateWorkspace(name, path)
}

func (a *App) AssistantWorkspaceSelect(id string) (assistant.State, error) {
	if a.assistant == nil {
		return assistant.State{}, errors.New("智能助手未初始化")
	}
	return a.assistant.SelectWorkspace(id)
}

func (a *App) AssistantNew() (assistant.State, error) {
	if a.assistant == nil {
		return assistant.State{}, errors.New("智能助手未初始化")
	}
	return a.assistant.New()
}

func (a *App) AssistantSelect(id string) (assistant.State, error) {
	if a.assistant == nil {
		return assistant.State{}, errors.New("智能助手未初始化")
	}
	return a.assistant.Select(id)
}

func (a *App) AssistantDelete(id string) (assistant.State, error) {
	if a.assistant == nil {
		return assistant.State{}, errors.New("智能助手未初始化")
	}
	return a.assistant.Delete(id)
}

func (a *App) AssistantSaveConfig(cfg assistant.Config, apiKey string, clearKey bool) (assistant.State, error) {
	if a.assistant == nil {
		return assistant.State{}, errors.New("智能助手未初始化")
	}
	return a.assistant.SaveConfig(cfg, apiKey, clearKey)
}

func (a *App) AssistantTest(cfg assistant.Config, apiKey string) (assistant.TestResult, error) {
	if a.assistant == nil {
		return assistant.TestResult{}, errors.New("智能助手未初始化")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	return a.assistant.TestConfig(ctx, cfg, apiKey)
}
