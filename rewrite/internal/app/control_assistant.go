package app

import (
	"encoding/json"
	"net/http"

	"lanprojectsync/internal/assistant"
)

func (c *Control) apiAssistantState(w http.ResponseWriter, r *http.Request) {
	json.NewEncoder(w).Encode(c.app.AssistantState())
}

func (c *Control) apiAssistantConversation(w http.ResponseWriter, r *http.Request) {
	conv, err := c.app.AssistantConversation(r.URL.Query().Get("id"))
	controlResultValue(w, conv, err)
}

type assistantRequest struct {
	Action   string           `json:"action"`
	Text     string           `json:"text"`
	ID       string           `json:"id"`
	Name     string           `json:"name"`
	Path     string           `json:"path"`
	Allow    bool             `json:"allow"`
	Remember bool             `json:"remember"`
	Config   assistant.Config `json:"config"`
	APIKey   string           `json:"api_key"`
	ClearKey bool             `json:"clear_key"`
}

func (c *Control) apiAssistantAction(w http.ResponseWriter, r *http.Request) {
	var req assistantRequest
	if !controlDecode(w, r, &req) {
		return
	}
	switch req.Action {
	case "send":
		state, err := c.app.AssistantSend(req.Text)
		controlResultValue(w, state, err)
	case "new":
		state, err := c.app.AssistantNew()
		controlResultValue(w, state, err)
	case "workspace-create":
		state, err := c.app.AssistantWorkspaceCreate(req.Name, req.Path)
		controlResultValue(w, state, err)
	case "workspace-select":
		state, err := c.app.AssistantWorkspaceSelect(req.ID)
		controlResultValue(w, state, err)
	case "select":
		state, err := c.app.AssistantSelect(req.ID)
		controlResultValue(w, state, err)
	case "delete":
		state, err := c.app.AssistantDelete(req.ID)
		controlResultValue(w, state, err)
	case "save-config":
		state, err := c.app.AssistantSaveConfig(req.Config, req.APIKey, req.ClearKey)
		controlResultValue(w, state, err)
	case "stop":
		controlResult(w, c.app.AssistantStop())
	case "approve":
		controlResult(w, c.app.AssistantApprove(req.ID, req.Allow, req.Remember))
	case "test":
		result, err := c.app.AssistantTest(req.Config, req.APIKey)
		controlResultValue(w, result, err)
	case "web-open":
		status, err := c.app.AssistantWebOpen()
		controlResultValue(w, status, err)
	case "web-status":
		status, err := c.app.AssistantWebStatus()
		controlResultValue(w, status, err)
	case "web-interrupt-delay":
		c.app.AssistantWebInterrupt()
		controlResult(w, nil)
	default:
		http.Error(w, "不支持的操作", http.StatusBadRequest)
	}
}
