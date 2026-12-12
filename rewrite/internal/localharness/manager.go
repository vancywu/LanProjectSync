package localharness

import (
	"context"
	"crypto/rand"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"lanprojectsync/internal/taijiweb"
)

type ToolTrace struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Target  string `json:"target,omitempty"`
	Status  string `json:"status"`
	Summary string `json:"summary,omitempty"`
	Input   string `json:"input,omitempty"`
	Output  string `json:"output,omitempty"`
}

type TodoItem struct {
	ID      string `json:"id"`
	Content string `json:"content"`
	Status  string `json:"status"`
}

type Message struct {
	Role  string      `json:"role"`
	Text  string      `json:"text"`
	Files []string    `json:"files,omitempty"`
	Tools []ToolTrace `json:"tools,omitempty"`
}

type Approval struct {
	ID     string `json:"id"`
	Tool   string `json:"tool"`
	Target string `json:"target"`
	Detail string `json:"detail"`
}

type runtimeView struct {
	Node      bool   `json:"node"`
	Installed bool   `json:"installed"`
	Version   string `json:"version"`
}

type View struct {
	ConversationID string           `json:"conversationId"`
	Conversations  []Conversation   `json:"conversations"`
	SignedIn       bool             `json:"signedIn"`
	Models         []taijiweb.Model `json:"models"`
	Default        string           `json:"defaultModel"`
	Model          string           `json:"model"`
	Project        string           `json:"project"`
	ProjectID      string           `json:"projectId"`
	Operation      string           `json:"operation"`
	Status         string           `json:"status"`
	Error          string           `json:"error"`
	Messages       []Message        `json:"messages"`
	Approval       *Approval        `json:"approval"`
	Todos          []TodoItem       `json:"todos,omitempty"`
	MCP            MCPView          `json:"mcp"`
	Runtime        runtimeView      `json:"runtime"`
}

type Workspace struct {
	ID, Name, Root string
	Excluded       func(string) bool
	Current        func() bool
	MCPEnabled     func() bool
	MCPVersion     string
}

type webChat interface {
	NewConversation(ctx context.Context, model string) (int64, error)
	SetConversationModel(ctx context.Context, id int64, model string) error
	Send(ctx context.Context, id int64, system, prompt string, delta func(string) error) error
}

type agentMessage struct {
	Role    string
	Content string
}

type Manager struct {
	ctx     context.Context
	stop    context.CancelFunc
	data    string
	changed func()

	mu         sync.Mutex
	closed     bool
	view       View
	active     context.CancelFunc
	done       chan struct{}
	client     webChat
	workspace  Workspace
	webSession int64
	sdkSession string
	history    []agentMessage
	todos      []TodoItem
	mcp        *desktopMCP
	answer     chan bool
	recent     []savedConversation
}

func inspectRuntime() runtimeView {
	return runtimeView{Node: true, Installed: true, Version: "builtin"}
}

func New(parent context.Context, data string, changed func()) *Manager {
	ctx, stop := context.WithCancel(parent)
	return &Manager{ctx: ctx, stop: stop, data: data, changed: changed, view: View{Runtime: inspectRuntime()}}
}

func (m *Manager) View() View {
	m.mu.Lock()
	defer m.mu.Unlock()
	view := m.view
	view.ProjectID = m.workspace.ID
	view.Models = append([]taijiweb.Model{}, view.Models...)
	view.Messages = make([]Message, len(m.view.Messages))
	for i, msg := range m.view.Messages {
		view.Messages[i] = msg
		if len(msg.Files) > 0 {
			view.Messages[i].Files = append([]string{}, msg.Files...)
		}
		if len(msg.Tools) > 0 {
			view.Messages[i].Tools = append([]ToolTrace{}, msg.Tools...)
		}
	}
	view.Todos = append([]TodoItem{}, m.todos...)
	view.MCP.Tools = slices.Clone(view.MCP.Tools)
	view.MCP.Jobs = slices.Clone(view.MCP.Jobs)
	view.ConversationID = m.sdkSession
	view.Conversations = make([]Conversation, 0, len(m.recent)+1)
	if m.sdkSession != "" {
		view.Conversations = append(view.Conversations, m.currentConversationLocked())
	}
	for _, entry := range m.recent {
		view.Conversations = append(view.Conversations, entry.Conversation)
	}
	return view
}

func (m *Manager) Busy() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.view.Operation != ""
}

func (m *Manager) SignIn(account, password, proxy string, agree bool) error {
	if !agree || strings.TrimSpace(account) == "" || password == "" {
		return errors.New("请填写网页账号和密码，并确认已阅读网页的用户协议和隐私政策")
	}
	m.mu.Lock()
	if m.client != nil {
		m.mu.Unlock()
		return errors.New("请先退出已登录的网页账号")
	}
	ctx, err := m.beginLocked("login")
	m.mu.Unlock()
	if err != nil {
		return err
	}
	m.changed()
	go func() {
		request, cancel := context.WithTimeout(ctx, 50*time.Second)
		defer cancel()
		client, err := taijiweb.SignInWithProxy(request, strings.TrimSpace(account), password, strings.TrimSpace(proxy))
		var models taijiweb.Models
		if err == nil {
			models, err = client.Models(request)
		}
		m.mu.Lock()
		var oldMCP []*desktopMCP
		if err == nil && ctx.Err() == nil {
			oldMCP = m.takeConversationsMCPLocked()
			m.resetLocked()
			m.client = client
			m.view.SignedIn = true
			m.view.Models = models.Models
			m.view.Default = models.Default
		}
		m.finishLocked(ctx, err)
		m.mu.Unlock()
		for _, link := range oldMCP {
			link.close()
		}
		m.changed()
	}()
	return nil
}

func (m *Manager) Install() error {
	m.mu.Lock()
	if m.closed || m.ctx.Err() != nil {
		m.mu.Unlock()
		return errors.New("工作台已关闭")
	}
	m.view.Runtime = inspectRuntime()
	m.mu.Unlock()
	m.changed()
	return nil
}

func (m *Manager) Open(model string, workspace Workspace) error {
	m.mu.Lock()
	if m.closed || m.ctx.Err() != nil || m.view.Operation != "" || m.client == nil {
		m.mu.Unlock()
		return errors.New("请在登录且工作台空闲时开始对话")
	}
	if model == "" {
		model = m.view.Default
	}
	if !m.modelAvailableLocked(model) {
		m.mu.Unlock()
		return errors.New("请选择网页账号可用的模型")
	}
	m.saveConversationLocked()
	oldMCP := m.resetLocked()
	m.view.Runtime = inspectRuntime()
	m.view.Model = model
	m.view.Project = workspace.Name
	m.workspace = workspace
	m.sdkSession = rand.Text()
	m.mu.Unlock()
	oldMCP.close()
	m.changed()
	return nil
}

func (m *Manager) modelAvailableLocked(model string) bool {
	return model != "" && (model == m.view.Default || slices.ContainsFunc(m.view.Models, func(choice taijiweb.Model) bool {
		return choice.ID == model
	}))
}

func (m *Manager) SwitchModel(model string) error {
	m.mu.Lock()
	client, id, isProject := m.client, m.webSession, m.workspace.Root != ""
	if client == nil || m.view.Model == "" {
		m.mu.Unlock()
		return errors.New("请先开始对话")
	}
	if !m.modelAvailableLocked(model) {
		m.mu.Unlock()
		return errors.New("请选择网页账号可用的模型")
	}
	if model == m.view.Model {
		m.mu.Unlock()
		return nil
	}
	ctx, err := m.beginLocked("model")
	m.mu.Unlock()
	if err != nil {
		return err
	}
	m.changed()
	go func() {
		var err error
		if !isProject && id != 0 {
			request, cancel := context.WithTimeout(ctx, 40*time.Second)
			err = client.SetConversationModel(request, id, model)
			cancel()
		}
		m.mu.Lock()
		if err == nil && ctx.Err() == nil {
			m.view.Model = model
		}
		m.finishLocked(ctx, err)
		m.mu.Unlock()
		m.changed()
	}()
	return nil
}

func (m *Manager) SignOut() error {
	m.mu.Lock()
	if m.view.Operation != "" {
		m.mu.Unlock()
		return errors.New("请先结束当前操作")
	}
	oldMCP := m.takeConversationsMCPLocked()
	m.resetLocked()
	m.client = nil
	m.view.SignedIn = false
	m.view.Models = nil
	m.view.Default = ""
	m.mu.Unlock()
	for _, link := range oldMCP {
		link.close()
	}
	m.changed()
	return nil
}

func (m *Manager) Send(text string) error {
	return m.SendTurn(text, taijiweb.TurnOptions{})
}

func (m *Manager) SendTurn(text string, options taijiweb.TurnOptions) error {
	text = strings.TrimSpace(text)
	if text == "" && len(options.Files) > 0 {
		text = "请查看附件。"
	}
	if text == "" || len(text) > 128<<10 {
		return errors.New("请输入消息，单条消息最多 128 KiB")
	}
	m.mu.Lock()
	if m.client == nil || m.view.Model == "" {
		m.mu.Unlock()
		return errors.New("请先开始对话")
	}
	var capabilities taijiweb.Capabilities
	for _, model := range m.view.Models {
		if model.ID == m.view.Model {
			capabilities = model.Attr.Capabilities
			break
		}
	}
	names, err := validateTurn(options, capabilities)
	if err != nil {
		m.mu.Unlock()
		return err
	}
	ctx, err := m.beginLocked("send")
	if err != nil {
		m.mu.Unlock()
		return err
	}
	m.view.Messages = append(m.view.Messages, Message{Role: "user", Text: text, Files: names}, Message{Role: "assistant"})
	client, model, workspace := m.client, m.view.Model, m.workspace
	m.mu.Unlock()
	m.changed()
	go m.send(ctx, client, model, capabilities, workspace, text, options)
	return nil
}

func (m *Manager) send(ctx context.Context, client webChat, model string, capabilities taijiweb.Capabilities, workspace Workspace, text string, options taijiweb.TurnOptions) {
	var err error
	if workspace.Root == "" {
		err = m.sendWeb(taijiweb.WithTurnOptions(ctx, options), client, model, text)
	} else {
		err = m.sendProjectTurn(ctx, client, model, capabilities, workspace, text, options)
	}

	m.mu.Lock()
	if messages := m.view.Messages; len(messages) > 0 {
		last := messages[len(messages)-1]
		if last.Role == "assistant" && last.Text == "" && len(last.Tools) == 0 {
			m.view.Messages = messages[:len(messages)-1]
		}
	}
	m.finishLocked(ctx, err)
	m.mu.Unlock()
	m.changed()
}

func (m *Manager) sendWeb(ctx context.Context, client webChat, model, text string) error {
	m.mu.Lock()
	id := m.webSession
	m.mu.Unlock()
	if id == 0 {
		var err error
		id, err = client.NewConversation(ctx, model)
		if err != nil {
			return err
		}
		m.mu.Lock()
		m.webSession = id
		m.mu.Unlock()
	}
	return client.Send(ctx, id, "", text, func(fragment string) error {
		m.addText(ctx, fragment)
		return ctx.Err()
	})
}

func (m *Manager) setStatus(ctx context.Context, status string) {
	m.mu.Lock()
	if ctx.Err() == nil && m.view.Operation == "send" {
		m.view.Status = status
	}
	m.mu.Unlock()
	m.changed()
}

func (m *Manager) addText(ctx context.Context, fragment string) {
	if fragment == "" {
		return
	}
	m.mu.Lock()
	if ctx.Err() == nil && len(m.view.Messages) > 0 && m.view.Operation == "send" {
		m.view.Messages[len(m.view.Messages)-1].Text += fragment
	}
	m.mu.Unlock()
	m.changed()
}

func (m *Manager) upsertToolTrace(ctx context.Context, trace ToolTrace) {
	m.mu.Lock()
	if (ctx.Err() == nil || trace.Status != "running") && len(m.view.Messages) > 0 && m.view.Operation == "send" {
		last := &m.view.Messages[len(m.view.Messages)-1]
		idx := slices.IndexFunc(last.Tools, func(item ToolTrace) bool { return item.ID == trace.ID })
		if idx >= 0 {
			last.Tools[idx] = trace
		} else {
			last.Tools = append(last.Tools, trace)
		}
	}
	m.mu.Unlock()
	m.changed()
}

func (m *Manager) Stop() {
	m.mu.Lock()
	if m.active != nil {
		m.active()
	}
	m.mu.Unlock()
}

func (m *Manager) Close(ctx context.Context) {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true
	if m.active != nil {
		m.active()
	}
	done := m.done
	m.mu.Unlock()
	defer m.stop()
	if done != nil {
		select {
		case <-done:
		case <-ctx.Done():
		}
	}
	m.mu.Lock()
	links := m.takeConversationsMCPLocked()
	m.mu.Unlock()
	for _, link := range links {
		link.close()
	}
}

func (m *Manager) beginLocked(operation string) (context.Context, error) {
	if m.closed || m.ctx.Err() != nil || m.view.Operation != "" {
		return nil, errors.New("智能助手正在处理其他操作")
	}
	ctx, cancel := context.WithCancel(m.ctx)
	m.active = cancel
	m.done = make(chan struct{})
	m.view.Operation = operation
	m.view.Error, m.view.Status = "", ""
	return ctx, nil
}

func (m *Manager) finishLocked(ctx context.Context, err error) {
	if errors.Is(err, taijiweb.ErrSignIn) {
		m.client = nil
		m.view.SignedIn = false
	}
	if ctx.Err() != nil {
		m.view.Status = "已停止"
	} else if err != nil {
		m.view.Status = ""
		m.view.Error = err.Error()
	} else {
		m.view.Status = ""
	}
	m.active()
	m.active = nil
	close(m.done)
	m.done = nil
	m.view.Operation = ""
}

func (m *Manager) resetLocked() *desktopMCP {
	oldMCP := m.mcp
	m.mcp = nil
	m.view.MCP = MCPView{}
	m.workspace = Workspace{}
	m.webSession = 0
	m.sdkSession = ""
	m.history = nil
	m.todos = nil
	m.view.Model, m.view.Project = "", ""
	m.view.Messages = nil
	m.view.Todos = nil
	m.view.Status, m.view.Error = "", ""
	return oldMCP
}
