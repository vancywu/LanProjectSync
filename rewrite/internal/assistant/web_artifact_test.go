package assistant

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWebFileUploadDefaultsOnForOldConfig(t *testing.T) {
	cfg := Config{}
	cfg.Normalize()
	if !cfg.WebFileUpload {
		t.Fatal("old config without the upload field should default to enabled")
	}
	cfg.WebFileUploadSet = true
	cfg.WebFileUpload = false
	cfg.Normalize()
	if cfg.WebFileUpload {
		t.Fatal("an explicit off choice must survive normalization")
	}
}

func TestWebModeLongToolOutputCreatesArtifact(t *testing.T) {
	m, root := testManager(t)
	big := strings.Repeat("A", 1200)
	if err := os.WriteFile(filepath.Join(root, "big.txt"), []byte(big), 0o600); err != nil {
		t.Fatal(err)
	}
	m.cfg.Mode = ModeWeb
	m.cfg.WebFileUpload = true
	m.cfg.WebLongOutputRunes = 500
	m.cfg.MaxSteps = 4
	calls := 0
	m.webFactory = func(Config) Provider {
		return ProviderFunc(func(_ context.Context, _ ChatRequest) (ChatResponse, error) {
			calls++
			if calls == 1 {
				return ChatResponse{ToolCalls: []ToolCall{{ID: "call-1", Name: "read_file", Arguments: `{"path":"big.txt"}`}}}, nil
			}
			return ChatResponse{Content: "done"}, nil
		})
	}
	if _, err := m.Send("read the big file"); err != nil {
		t.Fatal(err)
	}
	state := waitIdle(t, m)
	if state.Run.Error != "" {
		t.Fatalf("unexpected run error: %s", state.Run.Error)
	}
	conv, err := m.Conversation(state.ActiveID)
	if err != nil {
		t.Fatal(err)
	}
	var artifact string
	for _, message := range conv.Messages {
		if message.Role == RoleTool {
			artifact = message.ArtifactPath
			break
		}
	}
	if artifact == "" {
		t.Fatal("long web tool output did not create an artifact path")
	}
	data, err := os.ReadFile(artifact)
	if err != nil {
		t.Fatalf("artifact is unreadable: %v", err)
	}
	if !strings.Contains(string(data), big[:100]) {
		t.Fatal("artifact does not contain the full tool output")
	}
	if !strings.HasPrefix(artifact, m.store.dir) {
		t.Fatalf("artifact escaped the assistant data directory: %s", artifact)
	}
}
