package app

import (
	"context"
	"errors"
	"time"

	"lanprojectsync/internal/assistant"
)

// AssistantWebOpen opens the dedicated DeepSeek browser session. The user
// logs in there; the app never asks for the account password or stores
// cookies outside that browser profile.
func (a *App) AssistantWebOpen() (assistant.WebStatus, error) {
	if a.assistant == nil {
		return assistant.WebStatus{}, errors.New("智能助手未初始化")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	return a.assistant.WebOpen(ctx)
}

// AssistantWebInterrupt skips a pacing countdown so the user can send now.
func (a *App) AssistantWebInterrupt() {
	if a.assistant != nil {
		a.assistant.InterruptWebDelay()
	}
}

func (a *App) AssistantWebStatus() (assistant.WebStatus, error) {
	if a.assistant == nil {
		return assistant.WebStatus{}, errors.New("智能助手未初始化")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return a.assistant.WebStatus(ctx)
}
