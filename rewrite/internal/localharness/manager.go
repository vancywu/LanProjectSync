package localharness

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"lanprojectsync/internal/taijiweb"
)

type Message struct {
	Role  string   `json:"role"`
	Text  string   `json:"text"`
	Files []string `json:"files,omitempty"`
}

type Approval struct {
	ID     string `json:"id"`
	Tool   string `json:"tool"`
	Target string `json:"target"`
	Detail string `json:"detail"`
}

type View struct {
	ConversationID string           `json:"conversationId"`
	Conversations  []Conversation   `json:"conversations"`
	SignedIn       bool             `json:"signedIn"`
	Models         []taijiweb.Model `json:"models"`
	Default        string           `json:"defaultModel"`
	Model          string           `json:"model"`
	Project        string           `json:"project"`
	Operation      string           `json:"operation"`
	Status         string           `json:"status"`
	Error          string           `json:"error"`
	Messages       []Message        `json:"messages"`
	Approval       *Approval        `json:"approval"`
	Runtime        runtimeView      `json:"runtime"`
}

type Workspace struct {
	ID, Name, Root, MCPExecutable string
	Excluded                      func(string) bool
	Current                       func() bool
}

type webChat interface {
	taijiweb.Completer
	NewConversation(ctx context.Context, model string) (int64, error)
	SetConversationModel(ctx context.Context, id int64, model string) error
	Send(ctx context.Context, id int64, system, prompt string, delta func(string) error) error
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
	resumable  bool
	runner     *runner
	answer     chan bool
	modelError error
	recent     []savedConversation
}

func New(parent context.Context, data string, changed func()) *Manager {
	ctx, stop := context.WithCancel(parent)
	return &Manager{ctx: ctx, stop: stop, data: data, changed: changed, view: View{Runtime: inspectRuntime(data)}}
}

func (m *Manager) View() View {
	m.mu.Lock()
	defer m.mu.Unlock()
	view := m.view
	view.Models = append([]taijiweb.Model{}, view.Models...)
	view.Messages = append([]Message{}, view.Messages...)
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
		if err == nil && ctx.Err() == nil {
			m.resetLocked()
			m.recent = nil
			m.client = client
			m.view.SignedIn = true
			m.view.Models = models.Models
			m.view.Default = models.Default
		}
		m.finishLocked(ctx, err)
		m.mu.Unlock()
		m.changed()
	}()
	return nil
}

func (m *Manager) Install() error {
	m.mu.Lock()
	ctx, err := m.beginLocked("install")
	m.mu.Unlock()
	if err != nil {
		return err
	}
	m.changed()
	go func() {
		err := installRuntime(ctx, m.data)
		state := inspectRuntime(m.data)
		m.mu.Lock()
		m.view.Runtime = state
		m.finishLocked(ctx, err)
		m.mu.Unlock()
		m.changed()
	}()
	return nil
}

func (m *Manager) Open(model string, workspace Workspace) error {
	state := inspectRuntime(m.data)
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
	if workspace.Root != "" && (!state.Node || !state.Installed) {
		m.mu.Unlock()
		return errors.New("请先安装 DeepSeek Harness")
	}
	m.saveConversationLocked()
	previous := m.resetLocked()
	m.view.Runtime = state
	m.view.Model = model
	m.view.Project = workspace.Name
	m.workspace = workspace
	m.sdkSession = rand.Text()
	m.mu.Unlock()
	if previous != nil {
		previous.close()
	}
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
	client, id := m.client, m.webSession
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
		if id != 0 {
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
	old := m.resetLocked()
	m.recent = nil
	m.client = nil
	m.view.SignedIn = false
	m.view.Models = nil
	m.view.Default = ""
	m.mu.Unlock()
	if old != nil {
		old.close()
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
	go m.send(taijiweb.WithTurnOptions(ctx, options), client, model, workspace, text)
	return nil
}

func (m *Manager) send(ctx context.Context, client webChat, model string, workspace Workspace, text string) {
	var err error
	if workspace.Root == "" {
		err = m.sendWeb(ctx, client, model, text)
	} else {
		err = m.sendAgent(ctx, client, workspace, text)
	}

	m.mu.Lock()
	if messages := m.view.Messages; len(messages) > 0 && messages[len(messages)-1].Text == "" {
		m.view.Messages = messages[:len(messages)-1]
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

func (m *Manager) sendAgent(ctx context.Context, client webChat, workspace Workspace, text string) error {
	m.mu.Lock()
	active, session, resume := m.runner, m.sdkSession, m.resumable
	m.mu.Unlock()
	if active != nil {
		select {
		case <-active.sdk.done:
			active.close()
			m.mu.Lock()
			m.runner = nil
			m.mu.Unlock()
			active = nil
		default:
		}
	}
	if active == nil {
		readyCtx, cancel := context.WithTimeout(ctx, 18*time.Second)
		defer cancel()
		bridge := taijiweb.ToolBridge{
			ProjectID: workspace.ID,
			Allows:    func(name string) bool { return workspace.allows(name) },
			Authorize: func(toolCtx context.Context, name string, args json.RawMessage) error {
				return m.authorizeTool(toolCtx, workspace, name, args)
			},
			Text: m.addText,
			OnError: func(err error) {
				m.mu.Lock()
				defer m.mu.Unlock()
				m.modelError = err
				if errors.Is(err, taijiweb.ErrSignIn) {
					m.client = nil
					m.view.SignedIn = false
				}
			},
		}
		var err error
		active, err = startRunner(m.ctx, readyCtx, runnerConfig{
			Data: m.data, Project: workspace.Root, MCPExecutable: workspace.MCPExecutable,
		}, client, m.selectedModel, session, resume, bridge, func(toolCtx context.Context, tool, reason string) bool {
			return workspace.allows(tool) && m.ask(toolCtx, tool, workspace.Name, reason)
		})
		if err != nil {
			return err
		}
		m.mu.Lock()
		m.runner = active
		m.mu.Unlock()
	}
	accepted, idle, err := active.turn(ctx, text)
	m.mu.Lock()
	m.resumable = m.resumable || accepted
	expired := m.client == nil
	modelError := m.modelError
	if !idle || expired {
		m.runner = nil
	}
	m.mu.Unlock()
	if !idle || expired {
		active.close()
	}
	if expired {
		return taijiweb.ErrSignIn
	}
	if modelError != nil {
		return modelError
	}
	return err
}

func (m *Manager) selectedModel() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.view.Model
}

func (m *Manager) addText(ctx context.Context, fragment string) {
	m.mu.Lock()
	if ctx.Err() == nil && len(m.view.Messages) > 0 && m.view.Operation == "send" {
		m.view.Messages[len(m.view.Messages)-1].Text += fragment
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
	active := m.runner
	m.runner = nil
	m.mu.Unlock()
	if active != nil {
		active.close()
	}
}

func (m *Manager) beginLocked(operation string) (context.Context, error) {
	if m.closed || m.ctx.Err() != nil || m.view.Operation != "" {
		return nil, errors.New("AI 工作台正在处理其他操作")
	}
	ctx, cancel := context.WithCancel(m.ctx)
	m.active = cancel
	m.done = make(chan struct{})
	m.view.Operation = operation
	m.view.Error, m.view.Status = "", ""
	m.modelError = nil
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
		m.view.Error = err.Error()
	}
	m.active()
	m.active = nil
	close(m.done)
	m.done = nil
	m.view.Operation = ""
}

func (m *Manager) resetLocked() *runner {
	old := m.runner
	m.runner = nil
	m.workspace = Workspace{}
	m.webSession = 0
	m.sdkSession = ""
	m.resumable = false
	m.view.Model, m.view.Project = "", ""
	m.view.Messages = nil
	m.view.Status, m.view.Error = "", ""
	return old
}
