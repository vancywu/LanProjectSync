package assistant

import (
	"fmt"
	"strings"
	"time"
)

// Role values used by the persisted transcript and the model wire format.
const (
	RoleUser      = "user"
	RoleAssistant = "assistant"
	RoleTool      = "tool"
	RoleNotice    = "notice"
)

// ApprovalMode controls when a tool needs a human decision.
const (
	ApprovalAsk      = "ask"
	ApprovalReadonly = "readonly"
	ApprovalAuto     = "auto"
)

// Provider modes. Web mode drives the DeepSeek web chat through Edge CDP;
// API mode calls an OpenAI-compatible endpoint with an API key.
const (
	ModeWeb = "web"
	ModeAPI = "api"
)

// Tool risk classes. Read tools are safe to auto-run; the other classes are
// side effects and therefore go through the approval path.
const (
	RiskRead    = "read"
	RiskWrite   = "write"
	RiskCommand = "command"
	RiskNetwork = "network"
)

// Config is the non-secret assistant configuration. The API key lives in a
// separate DPAPI-protected file and is never serialized with this struct.
type Config struct {
	Mode            string  `json:"mode"`
	Endpoint        string  `json:"endpoint"`
	Model           string  `json:"model"`
	Root            string  `json:"root"`
	MaxSteps        int     `json:"max_steps"`
	ContextTokens   int     `json:"context_tokens"`
	Temperature     float64 `json:"temperature"`
	ApprovalMode    string  `json:"approval_mode"`
	AllowNetwork    bool    `json:"allow_network"`
	AllowDangerous  bool    `json:"allow_dangerous"`
	CommandTimeout  int     `json:"command_timeout"`
	MaxOutput       int     `json:"max_output"`
	MaxTokens       int     `json:"max_tokens"`
	SystemPrompt    string  `json:"system_prompt"`
	ActiveID        string  `json:"active_id,omitempty"`
	ActiveWorkspace string  `json:"active_workspace,omitempty"`
}

func DefaultConfig() Config {
	return Config{
		Mode:           ModeWeb,
		Endpoint:       "https://api.deepseek.com",
		Model:          "deepseek-chat",
		MaxSteps:       12,
		ContextTokens:  48000,
		Temperature:    0.2,
		ApprovalMode:   ApprovalAsk,
		CommandTimeout: 60,
		MaxOutput:      24000,
		MaxTokens:      4096,
	}
}

// Normalize fills safe defaults and clamps user supplied numbers. It does not
// validate the endpoint or root; Validate does that with the filesystem.
func (c *Config) Normalize() {
	d := DefaultConfig()
	c.ActiveID = strings.TrimSpace(c.ActiveID)
	c.ActiveWorkspace = strings.TrimSpace(c.ActiveWorkspace)
	switch strings.TrimSpace(c.Mode) {
	case ModeAPI, ModeWeb:
		c.Mode = strings.TrimSpace(c.Mode)
	default:
		c.Mode = d.Mode
	}
	if strings.TrimSpace(c.Endpoint) == "" {
		c.Endpoint = d.Endpoint
	}
	c.Endpoint = strings.TrimSpace(c.Endpoint)
	if strings.TrimSpace(c.Model) == "" {
		c.Model = d.Model
	}
	c.Model = strings.TrimSpace(c.Model)
	c.Root = strings.TrimSpace(c.Root)
	if c.MaxSteps < 1 {
		c.MaxSteps = d.MaxSteps
	}
	if c.MaxSteps > 30 {
		c.MaxSteps = 30
	}
	if c.ContextTokens < 8000 {
		c.ContextTokens = d.ContextTokens
	}
	if c.ContextTokens > 128000 {
		c.ContextTokens = 128000
	}
	if c.Temperature < 0 {
		c.Temperature = 0
	}
	if c.Temperature > 1 {
		c.Temperature = 1
	}
	if c.CommandTimeout < 10 {
		c.CommandTimeout = d.CommandTimeout
	}
	if c.CommandTimeout > 300 {
		c.CommandTimeout = 300
	}
	if c.MaxOutput < 4000 {
		c.MaxOutput = d.MaxOutput
	}
	if c.MaxOutput > 64000 {
		c.MaxOutput = 64000
	}
	if c.MaxTokens < 256 {
		c.MaxTokens = d.MaxTokens
	}
	if c.MaxTokens > 8192 {
		c.MaxTokens = 8192
	}
	switch c.ApprovalMode {
	case ApprovalAsk, ApprovalReadonly, ApprovalAuto:
	default:
		c.ApprovalMode = d.ApprovalMode
	}
	if len([]rune(c.SystemPrompt)) > 8000 {
		c.SystemPrompt = string([]rune(c.SystemPrompt)[:8000])
	}
}

// PublicConfig is what the UI receives. It deliberately contains no secret.
type PublicConfig struct {
	Mode           string  `json:"mode"`
	Endpoint       string  `json:"endpoint"`
	Model          string  `json:"model"`
	Root           string  `json:"root"`
	MaxSteps       int     `json:"max_steps"`
	ContextTokens  int     `json:"context_tokens"`
	Temperature    float64 `json:"temperature"`
	ApprovalMode   string  `json:"approval_mode"`
	AllowNetwork   bool    `json:"allow_network"`
	AllowDangerous bool    `json:"allow_dangerous"`
	CommandTimeout int     `json:"command_timeout"`
	MaxOutput      int     `json:"max_output"`
	MaxTokens      int     `json:"max_tokens"`
	SystemPrompt   string  `json:"system_prompt"`
	HasKey         bool    `json:"has_key"`
	KeyHint        string  `json:"key_hint"`
}

func (c Config) Public(hasKey bool, keyHint string) PublicConfig {
	return PublicConfig{
		Mode:           c.Mode,
		Endpoint:       c.Endpoint,
		Model:          c.Model,
		Root:           c.Root,
		MaxSteps:       c.MaxSteps,
		ContextTokens:  c.ContextTokens,
		Temperature:    c.Temperature,
		ApprovalMode:   c.ApprovalMode,
		AllowNetwork:   c.AllowNetwork,
		AllowDangerous: c.AllowDangerous,
		CommandTimeout: c.CommandTimeout,
		MaxOutput:      c.MaxOutput,
		MaxTokens:      c.MaxTokens,
		SystemPrompt:   c.SystemPrompt,
		HasKey:         hasKey,
		KeyHint:        keyHint,
	}
}

type ToolCall struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type Message struct {
	ID         string     `json:"id"`
	Role       string     `json:"role"`
	Content    string     `json:"content,omitempty"`
	Reasoning  string     `json:"reasoning,omitempty"`
	ToolCalls  []ToolCall `json:"tool_calls,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
	Name       string     `json:"name,omitempty"`
	Error      bool       `json:"error,omitempty"`
	Created    int64      `json:"created"`
}

type Conversation struct {
	ID              string    `json:"id"`
	WorkspaceID     string    `json:"workspace_id,omitempty"`
	Title           string    `json:"title"`
	Created         int64     `json:"created"`
	Updated         int64     `json:"updated"`
	Messages        []Message `json:"messages"`
	Summary         string    `json:"summary,omitempty"`
	SummaryThrough  int       `json:"summary_through,omitempty"`
	Compacted       int       `json:"compacted,omitempty"`
	LastContextUsed int       `json:"last_context_used,omitempty"`
	InputTokens     int       `json:"input_tokens,omitempty"`
	OutputTokens    int       `json:"output_tokens,omitempty"`
}

type ConversationSummary struct {
	ID           string `json:"id"`
	WorkspaceID  string `json:"workspace_id"`
	Title        string `json:"title"`
	Created      int64  `json:"created"`
	Updated      int64  `json:"updated"`
	MessageCount int    `json:"message_count"`
}

type Usage struct {
	InputTokens   int `json:"input_tokens"`
	OutputTokens  int `json:"output_tokens"`
	ContextUsed   int `json:"context_used"`
	ContextBudget int `json:"context_budget"`
	MessageCount  int `json:"message_count"`
	Compacted     int `json:"compacted"`
}

type Approval struct {
	ID        string `json:"id"`
	Tool      string `json:"tool"`
	Risk      string `json:"risk"`
	Summary   string `json:"summary"`
	Arguments string `json:"arguments"`
	Reason    string `json:"reason"`
	Created   int64  `json:"created"`
}

type RunView struct {
	Running  bool      `json:"running"`
	Phase    string    `json:"phase"`
	Step     int       `json:"step"`
	MaxSteps int       `json:"max_steps"`
	Error    string    `json:"error,omitempty"`
	Approval *Approval `json:"approval,omitempty"`
}

type Root struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

// Workspace is a local directory bound by the user. Conversations belong to a
// workspace; the workspace path is the filesystem boundary for assistant tools.
type Workspace struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Path    string `json:"path"`
	Created int64  `json:"created"`
	Updated int64  `json:"updated"`
}

type Skill struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

type ToolInfo struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Risk        string `json:"risk"`
}

// WebStatus is the cached state of the dedicated DeepSeek browser session.
// It deliberately contains no cookies or tokens.
type WebStatus struct {
	Running       bool   `json:"running"`
	Ready         bool   `json:"ready"`
	LoginRequired bool   `json:"login_required"`
	Browser       string `json:"browser,omitempty"`
	URL           string `json:"url,omitempty"`
	Message       string `json:"message"`
}

type State struct {
	Revision        int64                 `json:"revision"`
	Configured      bool                  `json:"configured"`
	Config          PublicConfig          `json:"config"`
	Conversations   []ConversationSummary `json:"conversations"`
	ActiveID        string                `json:"active_id"`
	Workspaces      []Workspace           `json:"workspaces"`
	ActiveWorkspace string                `json:"active_workspace"`
	Run             RunView               `json:"run"`
	Usage           Usage                 `json:"usage"`
	Roots           []Root                `json:"roots"`
	Skills          []Skill               `json:"skills"`
	Tools           []ToolInfo            `json:"tools"`
	Web             WebStatus             `json:"web"`
}

type TestResult struct {
	OK      bool      `json:"ok"`
	Model   string    `json:"model"`
	Latency int64     `json:"latency_ms"`
	Reply   string    `json:"reply,omitempty"`
	Web     WebStatus `json:"web,omitempty"`
}

func now() int64 { return time.Now().Unix() }

func newID(prefix string) string {
	return fmt.Sprintf("%s-%d-%s", prefix, time.Now().UnixNano(), randToken(6))
}

func trimTitle(text string) string {
	text = strings.TrimSpace(strings.Join(strings.Fields(text), " "))
	if text == "" {
		return "新对话"
	}
	r := []rune(text)
	if len(r) > 38 {
		return string(r[:38]) + "…"
	}
	return text
}
