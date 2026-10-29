package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const approvalWait = 5 * time.Minute

type runState struct {
	id        string
	convID    string
	cancel    context.CancelFunc
	done      chan struct{}
	step      int
	phase     string
	err       string
	approval  *Approval
	decision  chan approvalDecision
	lastCall  string
	lastCount int
}

type Manager struct {
	mu              sync.Mutex
	store           *Store
	cfg             Config
	key             string
	convs           map[string]*Conversation
	activeID        string
	workspaces      []Workspace
	activeWorkspace string
	roots           []Root
	skills          []Skill
	run             *runState
	sessionAllow    map[string]bool
	revision        int64
	notify          func()
	providerFactory func(Config, string) Provider
	web             *webBridge
	webProvider     *webProvider
	webFactory      func(Config) Provider
}

func New(dir string, roots []Root, notify func()) (*Manager, error) {
	store, err := NewStore(dir)
	if err != nil {
		return nil, err
	}
	cfg, loadErr := store.LoadConfig()
	if loadErr != nil {
		// A corrupt config is quarantined and defaults are safe to continue.
		cfg = DefaultConfig()
	}
	key, keyErr := store.LoadKey()
	if keyErr != nil {
		key = ""
	}
	convs, err := store.LoadConversations()
	if err != nil {
		convs = nil
	}
	workspaces, _ := store.LoadWorkspaces()
	m := &Manager{
		store:           store,
		cfg:             cfg,
		key:             key,
		convs:           map[string]*Conversation{},
		roots:           append([]Root(nil), roots...),
		sessionAllow:    map[string]bool{},
		notify:          notify,
		providerFactory: newHTTPProvider,
		web:             newWebBridge(store.dir),
	}
	for _, conv := range convs {
		m.convs[conv.ID] = conv
	}
	m.migrateWorkspacesLocked(workspaces)
	m.webProvider = newWebProvider(m.web, m.webBinding, m.saveWebBinding)
	m.web.Configure(cfg)
	if m.activeWorkspace != "" {
		m.ensureConversationLocked()
	}
	m.cfg.ActiveID = m.activeID
	m.skills = loadSkills(store.dir)
	_ = store.SaveConfig(m.cfg)
	return m, nil
}

func (m *Manager) SetRoots(roots []Root) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.roots = append([]Root(nil), roots...)
}

func (m *Manager) State() State {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.stateLocked()
}

func (m *Manager) stateLocked() State {
	convs := make([]ConversationSummary, 0, len(m.convs))
	for _, conv := range m.convs {
		convs = append(convs, ConversationSummary{ID: conv.ID, WorkspaceID: conv.WorkspaceID, Title: conv.Title, Created: conv.Created, Updated: conv.Updated, MessageCount: len(conv.Messages)})
	}
	sort.Slice(convs, func(i, j int) bool { return convs[i].Updated > convs[j].Updated })
	run := RunView{MaxSteps: m.cfg.MaxSteps}
	if m.run != nil {
		run.Running = m.run.cancel != nil
		run.Phase = m.run.phase
		run.Step = m.run.step
		run.Error = m.run.err
		if m.run.approval != nil {
			a := *m.run.approval
			run.Approval = &a
		}
	}
	usage := Usage{ContextBudget: m.cfg.ContextTokens}
	if conv := m.convs[m.activeID]; conv != nil {
		usage.MessageCount = len(conv.Messages)
		usage.Compacted = conv.Compacted
		usage.ContextUsed = conv.LastContextUsed
		usage.InputTokens = conv.InputTokens
		usage.OutputTokens = conv.OutputTokens
	}
	return State{
		Revision:        m.revision,
		Configured:      m.configuredLocked(),
		Config:          m.cfg.Public(m.key != "", keyHint(m.key)),
		Conversations:   convs,
		ActiveID:        m.activeID,
		Workspaces:      append([]Workspace{}, m.workspaces...),
		ActiveWorkspace: m.activeWorkspace,
		Run:             run,
		Usage:           usage,
		Roots:           append([]Root{}, m.roots...),
		Skills:          append([]Skill{}, m.skills...),
		Tools:           (&toolRuntime{root: m.cfg.Root, skillsDir: filepath.Join(m.store.dir, "skills"), cfg: m.cfg}).info(),
		Web:             m.webStatusLocked(),
	}
}

func (m *Manager) Conversation(id string) (Conversation, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if id == "" {
		id = m.activeID
	}
	conv := m.convs[id]
	if conv == nil {
		return Conversation{}, errors.New("会话不存在")
	}
	return cloneConversation(conv), nil
}

func (m *Manager) Send(text string) (State, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return m.State(), errors.New("请输入内容")
	}
	if len([]rune(text)) > 16000 {
		return m.State(), errors.New("单条消息最多 16000 个字符")
	}
	m.mu.Lock()
	if m.run != nil && m.run.cancel != nil {
		m.mu.Unlock()
		return m.State(), errors.New("助手正在执行，请先停止或等待完成")
	}
	if m.cfg.Mode == ModeAPI && strings.TrimSpace(m.key) == "" {
		m.mu.Unlock()
		return m.State(), errors.New("请先在助手设置中填写模型 API Key")
	}
	if m.cfg.Mode == ModeWeb && m.web == nil {
		m.mu.Unlock()
		return m.State(), errors.New("网页版会话未初始化")
	}
	if ws := m.workspaceByIDLocked(m.activeWorkspace); ws == nil {
		m.mu.Unlock()
		return m.State(), errors.New("请先新建或选择一个工作区")
	} else {
		m.cfg.Root = ws.Path
	}
	if conv := m.convs[m.activeID]; conv == nil || conv.WorkspaceID != m.activeWorkspace {
		m.ensureConversationLocked()
	}
	conv := m.convs[m.activeID]
	if conv == nil {
		m.mu.Unlock()
		return m.State(), errors.New("工作区内没有可用对话")
	}
	nowUnix := now()
	conv.Messages = append(conv.Messages, Message{ID: newID("m"), Role: RoleUser, Content: text, Created: nowUnix})
	if conv.Title == "" || conv.Title == "新对话" {
		conv.Title = trimTitle(text)
	}
	conv.Updated = nowUnix
	_ = m.store.SaveConversation(conv)
	m.cfg.ActiveID = m.activeID
	_ = m.store.SaveConfig(m.cfg)
	ctx, cancel := context.WithCancel(context.Background())
	run := &runState{id: newID("run"), convID: conv.ID, cancel: cancel, done: make(chan struct{}), phase: "thinking"}
	m.run = run
	m.revision++
	state := m.stateLocked()
	m.mu.Unlock()
	m.emit()
	go m.loop(ctx, run)
	return state, nil
}

func (m *Manager) New() (State, error) {
	m.mu.Lock()
	if m.run != nil && m.run.cancel != nil {
		m.mu.Unlock()
		return m.State(), errors.New("请先停止当前执行")
	}
	ws := m.workspaceByIDLocked(m.activeWorkspace)
	if ws == nil {
		m.mu.Unlock()
		return m.State(), errors.New("请先新建或选择一个工作区")
	}
	conv := &Conversation{ID: newID("conv"), WorkspaceID: ws.ID, Title: "新对话", Created: now(), Updated: now()}
	m.convs[conv.ID] = conv
	m.activeID = conv.ID
	m.cfg.ActiveID = conv.ID
	m.cfg.Root = ws.Path
	m.run = nil
	_ = m.store.SaveConversation(conv)
	_ = m.store.SaveConfig(m.cfg)
	m.revision++
	state := m.stateLocked()
	m.mu.Unlock()
	m.emit()
	return state, nil
}

func (m *Manager) Select(id string) (State, error) {
	m.mu.Lock()
	if m.run != nil && m.run.cancel != nil {
		m.mu.Unlock()
		return m.State(), errors.New("请先停止当前执行")
	}
	conv := m.convs[id]
	if conv == nil {
		m.mu.Unlock()
		return m.State(), errors.New("会话不存在")
	}
	ws := m.workspaceByIDLocked(conv.WorkspaceID)
	if ws == nil {
		m.mu.Unlock()
		return m.State(), errors.New("会话所属工作区不存在")
	}
	m.activeID = id
	m.activeWorkspace = ws.ID
	m.cfg.ActiveID = id
	m.cfg.ActiveWorkspace = ws.ID
	m.cfg.Root = ws.Path
	m.run = nil
	_ = m.store.SaveConfig(m.cfg)
	m.revision++
	state := m.stateLocked()
	m.mu.Unlock()
	m.emit()
	return state, nil
}

func (m *Manager) Delete(id string) (State, error) {
	m.mu.Lock()
	if m.run != nil && m.run.cancel != nil && m.run.convID == id {
		m.mu.Unlock()
		return m.State(), errors.New("请先停止当前对话")
	}
	if m.convs[id] == nil {
		m.mu.Unlock()
		return m.State(), errors.New("会话不存在")
	}
	delete(m.convs, id)
	_ = m.store.DeleteConversation(id)
	if m.activeID == id {
		m.activeID = m.newestIDInLocked(m.activeWorkspace)
		if m.activeID == "" && m.activeWorkspace != "" {
			m.ensureConversationLocked()
		}
		m.cfg.ActiveID = m.activeID
		_ = m.store.SaveConfig(m.cfg)
	}
	m.revision++
	state := m.stateLocked()
	m.mu.Unlock()
	m.emit()
	return state, nil
}

func (m *Manager) Stop() error {
	m.mu.Lock()
	if m.run == nil || m.run.cancel == nil {
		m.mu.Unlock()
		return errors.New("当前没有正在执行的助手任务")
	}
	if m.run.phase != "stopping" {
		m.run.phase = "stopping"
		m.revision++
	}
	cancel := m.run.cancel
	if m.run.approval != nil && m.run.decision != nil {
		select {
		case m.run.decision <- approvalDecision{}:
		default:
		}
	}
	m.mu.Unlock()
	cancel()
	m.emit()
	return nil
}

func (m *Manager) Approve(id string, allow, remember bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.run == nil || m.run.approval == nil || m.run.decision == nil {
		return errors.New("当前没有待确认的操作")
	}
	if id != "" && id != m.run.approval.ID {
		return errors.New("该确认请求已失效")
	}
	select {
	case m.run.decision <- approvalDecision{Allow: allow, Remember: remember}:
	default:
		return errors.New("该确认请求已处理")
	}
	m.run.approval = nil
	m.revision++
	return nil
}

func (m *Manager) SaveConfig(cfg Config, apiKey string, clearKey bool) (State, error) {
	// Saving from the UI is an explicit choice, including "turn upload off".
	cfg.WebFileUploadSet = true
	cfg.Normalize()
	if cfg.Mode == ModeAPI {
		if err := ValidateEndpoint(cfg.Endpoint); err != nil {
			return m.State(), err
		}
	}
	if !clearKey && len(strings.TrimSpace(apiKey)) > 16*1024 {
		return m.State(), errors.New("API Key 过长")
	}
	m.mu.Lock()
	if m.run != nil && m.run.cancel != nil {
		m.mu.Unlock()
		return m.State(), errors.New("请先停止当前任务，再修改助手设置")
	}
	// Workspaces own the directory boundary now. Ignore any stale root sent by
	// an older UI so saving settings cannot silently switch workspaces.
	cfg.Root = m.cfg.Root
	cfg.ActiveWorkspace = m.activeWorkspace
	oldCfg := m.cfg
	cfg.ActiveID = m.activeID
	if err := m.store.SaveConfig(cfg); err != nil {
		m.mu.Unlock()
		return m.State(), err
	}
	newKey := m.key
	if clearKey {
		newKey = ""
	} else if strings.TrimSpace(apiKey) != "" {
		newKey = strings.TrimSpace(apiKey)
	}
	if newKey != m.key {
		if err := m.store.SaveKey(newKey); err != nil {
			// Keep the on-disk config consistent with the old key if the key
			// write fails.
			_ = m.store.SaveConfig(oldCfg)
			m.mu.Unlock()
			return m.State(), err
		}
		m.key = newKey
	}
	m.cfg = cfg
	if m.web != nil {
		m.web.Configure(cfg)
	}
	m.skills = loadSkills(m.store.dir)
	m.revision++
	state := m.stateLocked()
	m.mu.Unlock()
	m.emit()
	return state, nil
}

func (m *Manager) Test(ctx context.Context) (TestResult, error) {
	m.mu.Lock()
	cfg := m.cfg
	key := m.key
	m.mu.Unlock()
	return m.TestConfig(ctx, cfg, key)
}

// TestConfig tests an unsaved form value. An empty apiKey reuses the stored
// key so the user can test endpoint/model changes without re-entering it.
func (m *Manager) TestConfig(ctx context.Context, cfg Config, apiKey string) (TestResult, error) {
	cfg.Normalize()
	if cfg.Mode == ModeWeb {
		if m.web == nil {
			return TestResult{}, errors.New("网页版会话未初始化")
		}
		status, err := m.web.Open(ctx)
		if err != nil {
			return TestResult{Web: status}, err
		}
		if !status.Ready {
			return TestResult{Web: status}, errors.New(status.Message)
		}
		return TestResult{OK: true, Model: "DeepSeek 网页版", Reply: "网页版已就绪", Web: status}, nil
	}
	if err := ValidateEndpoint(cfg.Endpoint); err != nil {
		return TestResult{}, err
	}
	m.mu.Lock()
	key := m.key
	factory := m.providerFactory
	m.mu.Unlock()
	if strings.TrimSpace(apiKey) != "" {
		key = strings.TrimSpace(apiKey)
	}
	if key == "" {
		return TestResult{}, errors.New("请先填写 API Key")
	}
	provider := factory(cfg, key)
	start := time.Now()
	resp, err := provider.Chat(ctx, ChatRequest{
		Model: cfg.Model,
		Messages: []ChatMessage{
			{Role: "system", Content: "你是连通性测试助手。只回复 OK。"},
			{Role: "user", Content: "请只回复 OK"},
		},
		Temperature: 0,
		MaxTokens:   16,
	})
	if err != nil {
		return TestResult{}, err
	}
	return TestResult{OK: true, Model: cfg.Model, Latency: time.Since(start).Milliseconds(), Reply: truncateText(resp.Content, 120)}, nil
}

func (m *Manager) Close() {
	m.mu.Lock()
	run := m.run
	if run != nil && run.cancel != nil {
		run.cancel()
	}
	m.mu.Unlock()
	if run != nil {
		select {
		case <-run.done:
		case <-time.After(3 * time.Second):
		}
	}
	if m.web != nil {
		m.web.Close()
	}
}

func (m *Manager) emit() {
	if m.notify != nil {
		m.notify()
	}
}

func (m *Manager) bump() {
	m.mu.Lock()
	m.revision++
	m.mu.Unlock()
	m.emit()
}

func (m *Manager) setPhase(run *runState, phase string, step int) {
	m.mu.Lock()
	if m.run == run {
		run.phase = phase
		run.step = step
		m.revision++
	}
	m.mu.Unlock()
	m.emit()
}

func (m *Manager) tools() *toolRuntime {
	m.mu.Lock()
	defer m.mu.Unlock()
	return &toolRuntime{root: m.cfg.Root, skillsDir: filepath.Join(m.store.dir, "skills"), cfg: m.cfg}
}

func (m *Manager) loop(ctx context.Context, run *runState) {
	defer close(run.done)
	for step := 0; step < m.maxSteps(); step++ {
		if ctx.Err() != nil {
			m.finish(run, "stopped", "已停止本轮执行")
			return
		}
		m.setPhase(run, "thinking", step+1)
		req, err := m.buildRequest(ctx, run)
		if err != nil {
			m.finish(run, "error", err.Error())
			return
		}
		provider := m.provider()
		resp, err := provider.Chat(ctx, req)
		if err != nil {
			if ctx.Err() != nil {
				m.finish(run, "stopped", "已停止本轮执行")
				return
			}
			m.finish(run, "error", "模型调用失败："+err.Error())
			return
		}
		assistant := Message{ID: newID("m"), Role: RoleAssistant, Content: resp.Content, Reasoning: resp.Reasoning, ToolCalls: resp.ToolCalls, Created: now()}
		if len(resp.ToolCalls) == 0 && strings.TrimSpace(resp.Content) == "" {
			assistant.Content = "（模型没有返回文本，请换一种问法或检查模型配置）"
			assistant.Error = true
		}
		m.appendMessage(run.convID, assistant, resp.InputTokens, resp.OutputTokens)
		if len(resp.ToolCalls) == 0 {
			m.finish(run, "done", "")
			return
		}
		for _, call := range resp.ToolCalls {
			if ctx.Err() != nil {
				m.finish(run, "stopped", "已停止本轮执行")
				return
			}
			signature := call.Name + "\x00" + call.Arguments
			if run.lastCall == signature {
				run.lastCount++
			} else {
				run.lastCall = signature
				run.lastCount = 1
			}
			if run.lastCount > 2 {
				m.appendTool(run.convID, call, "检测到同一工具和参数已连续调用两次；为避免死循环，本次没有执行。请换一种做法或先总结当前结果。", true)
				continue
			}
			risk := m.tools().riskOf(call.Name)
			needs, deny := m.approvalFor(run, call, risk)
			if deny != "" {
				m.appendTool(run.convID, call, "已拒绝："+deny, true)
				continue
			}
			if needs {
				if !m.ask(ctx, run, call, risk) {
					m.appendTool(run.convID, call, "用户拒绝了该操作", true)
					continue
				}
			}
			m.setPhase(run, "tool", step+1)
			out, isErr := m.tools().execute(ctx, call)
			// Save the full (already capped by the tool runner) output before
			// shortening the transcript copy. The web provider can attach this
			// file to the DeepSeek message instead of pasting the whole result.
			artifact := m.saveToolArtifact(run.convID, out)
			if len(out) > m.maxOutput() {
				out = truncateBytes(out, m.maxOutput()) + "\n…（工具输出已截断）"
			}
			m.appendToolWithArtifact(run.convID, call, out, isErr, artifact)
		}
	}
	m.finish(run, "error", fmt.Sprintf("已达到单轮最多 %d 步工具调用上限；请让助手总结当前结果或继续提问", m.maxSteps()))
}

func (m *Manager) buildRequest(ctx context.Context, run *runState) (ChatRequest, error) {
	m.mu.Lock()
	conv := m.convs[run.convID]
	if conv == nil {
		m.mu.Unlock()
		return ChatRequest{}, errors.New("会话已不存在")
	}
	cfg := m.cfg
	skills := append([]Skill(nil), m.skills...)
	summary := conv.Summary
	through := conv.SummaryThrough
	messages := cloneMessages(conv.Messages)
	m.mu.Unlock()
	system := buildSystemPrompt(cfg, cfg.Root, skills, summary, 0)
	trimmed := trimContext(messages, system, cfg.ContextTokens)
	if len(trimmed.Dropped) > through {
		newDropped := trimmed.Dropped[through:]
		provider := m.provider()
		if cfg.Mode == ModeAPI && len(newDropped) > 0 {
			nextSummary, err := m.summarize(ctx, provider, cfg, summary, newDropped)
			if err == nil && strings.TrimSpace(nextSummary) != "" {
				m.mu.Lock()
				if conv = m.convs[run.convID]; conv != nil {
					conv.Summary = nextSummary
					conv.SummaryThrough = len(trimmed.Dropped)
					conv.Compacted += len(newDropped)
					_ = m.store.SaveConversation(conv)
				}
				m.mu.Unlock()
				summary = nextSummary
				through = len(trimmed.Dropped)
				system = buildSystemPrompt(cfg, cfg.Root, skills, summary, 0)
			}
		}
	}
	notice := 0
	if len(trimmed.Dropped) > 0 {
		notice = len(trimmed.Dropped)
	}
	if summary != "" || notice > 0 {
		system = buildSystemPrompt(cfg, cfg.Root, skills, summary, notice)
	}
	m.mu.Lock()
	if conv = m.convs[run.convID]; conv != nil {
		conv.LastContextUsed = estimateMessages(trimmed.Messages) + estimateTokens(system)
		m.revision++
	}
	m.mu.Unlock()
	wire := wireMessages(trimmed.Messages)
	m.mu.Lock()
	maxTokens := m.cfg.MaxTokens
	model := m.cfg.Model
	temp := m.cfg.Temperature
	m.mu.Unlock()
	return ChatRequest{Model: model, SessionKey: run.convID, AutoHandoffTurns: cfg.WebAutoHandoffTurns, Messages: append([]ChatMessage{{Role: "system", Content: system}}, wire...), Tools: m.tools().wireSpecs(), Temperature: temp, MaxTokens: maxTokens}, nil
}

func (m *Manager) summarize(ctx context.Context, provider Provider, cfg Config, prior string, dropped []Message) (string, error) {
	sctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	var prompt strings.Builder
	prompt.WriteString("请把下面的对话压缩成给同一助手继续工作的摘要。保留：用户目标、已确认的约束、关键文件路径、已执行的修改、工具结果中的事实、失败与待办。不要编造，不要保留寒暄。用简体中文，最多 1200 字。\n\n")
	if strings.TrimSpace(prior) != "" {
		prompt.WriteString("已有摘要：\n")
		prompt.WriteString(prior)
		prompt.WriteString("\n\n新增内容：\n")
	}
	prompt.WriteString(transcriptForSummary(dropped, 16000))
	resp, err := provider.Chat(sctx, ChatRequest{
		Model: cfg.Model,
		Messages: []ChatMessage{
			{Role: "system", Content: "你是严谨的上下文压缩器。只输出摘要正文。"},
			{Role: "user", Content: prompt.String()},
		},
		Temperature: 0,
		MaxTokens:   1200,
	})
	if err != nil {
		return "", err
	}
	return truncateText(resp.Content, 6000), nil
}

func (m *Manager) provider() Provider {
	m.mu.Lock()
	cfg, key, factory := m.cfg, m.key, m.providerFactory
	webFactory, webProvider := m.webFactory, m.webProvider
	m.mu.Unlock()
	if cfg.Mode == ModeWeb {
		if webFactory != nil {
			return webFactory(cfg)
		}
		if webProvider != nil {
			return webProvider
		}
		return ProviderFunc(func(context.Context, ChatRequest) (ChatResponse, error) {
			return ChatResponse{}, errors.New("网页版会话未初始化")
		})
	}
	return factory(cfg, key)
}

func (m *Manager) configuredLocked() bool {
	if m.workspaceByIDLocked(m.activeWorkspace) == nil {
		return false
	}
	if m.cfg.Mode == ModeWeb {
		return true
	}
	return strings.TrimSpace(m.key) != ""
}

func (m *Manager) webStatusLocked() WebStatus {
	if m.web == nil {
		return WebStatus{Message: "网页版会话未初始化"}
	}
	return m.web.Status()
}

// webBinding returns a copy of the active conversation's persisted web
// binding. The provider only needs identity, never the live conversation.
// InterruptWebDelay skips the remaining pacing countdown for the next send.
// The bridge is the only component that knows the current timer.
func (m *Manager) InterruptWebDelay() {
	m.mu.Lock()
	bridge := m.web
	m.mu.Unlock()
	if bridge != nil {
		bridge.InterruptDelay()
	}
}

func (m *Manager) webBinding(convID string) *WebBinding {
	m.mu.Lock()
	defer m.mu.Unlock()
	conv := m.convs[convID]
	if conv == nil || conv.Web == nil {
		return nil
	}
	binding := *conv.Web
	return &binding
}

// saveWebBinding persists the binding with the conversation so a restart can
// resume the same DeepSeek thread instead of opening a new one.
func (m *Manager) saveWebBinding(convID string, binding WebBinding) {
	m.mu.Lock()
	conv := m.convs[convID]
	if conv == nil {
		m.mu.Unlock()
		return
	}
	if binding.State == "" {
		binding.State = "active"
	}
	conv.Web = &binding
	_ = m.store.SaveConversation(conv)
	m.revision++
	m.mu.Unlock()
	m.emit()
}

func (m *Manager) ask(ctx context.Context, run *runState, call ToolCall, risk string) bool {
	approval := &Approval{
		ID: newID("approval"), Tool: call.Name, Risk: risk,
		Summary: approvalSummary(call), Arguments: call.Arguments,
		Reason: m.approvalReason(risk, risk == RiskCommand && m.isDangerous(call)), Created: now(),
	}
	decision := make(chan approvalDecision, 1)
	m.mu.Lock()
	if m.run != run || run.cancel == nil {
		m.mu.Unlock()
		return false
	}
	run.approval = approval
	run.decision = decision
	run.phase = "approval"
	m.revision++
	m.mu.Unlock()
	m.emit()
	timer := time.NewTimer(approvalWait)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		m.clearApproval(run)
		return false
	case <-timer.C:
		m.clearApproval(run)
		return false
	case result := <-decision:
		m.clearApproval(run)
		if !result.Allow {
			return false
		}
		// A session grant is intentionally limited to read-only network access.
		// Remembering a command or write would turn one confirmation into
		// unlimited side effects, which defeats the per-action approval model.
		if result.Remember && risk == RiskNetwork {
			m.mu.Lock()
			m.sessionAllow[call.Name] = true
			m.mu.Unlock()
		}
		return true
	}
}

func (m *Manager) clearApproval(run *runState) {
	m.mu.Lock()
	if m.run == run {
		run.approval = nil
		run.decision = nil
		if run.phase == "approval" {
			run.phase = "tool"
		}
		m.revision++
	}
	m.mu.Unlock()
	m.emit()
}

func (m *Manager) isDangerous(call ToolCall) bool {
	args := map[string]any{}
	_ = json.Unmarshal([]byte(call.Arguments), &args)
	d, _ := m.tools().dangerous(stringArg(args, "command"))
	return d
}

func (m *Manager) appendMessage(convID string, msg Message, inputTokens, outputTokens int) {
	m.mu.Lock()
	conv := m.convs[convID]
	if conv == nil {
		m.mu.Unlock()
		return
	}
	conv.Messages = append(conv.Messages, msg)
	conv.Updated = now()
	if inputTokens > 0 {
		conv.InputTokens += inputTokens
	}
	if outputTokens > 0 {
		conv.OutputTokens += outputTokens
	}
	_ = m.store.SaveConversation(conv)
	m.revision++
	m.mu.Unlock()
	m.emit()
}

func (m *Manager) appendTool(convID string, call ToolCall, result string, isErr bool) {
	m.appendToolWithArtifact(convID, call, result, isErr, "")
}

func (m *Manager) appendToolWithArtifact(convID string, call ToolCall, result string, isErr bool, artifact string) {
	msg := Message{ID: newID("m"), Role: RoleTool, Content: result, ToolCallID: call.ID, Name: call.Name, ArtifactPath: artifact, Error: isErr, Created: now()}
	m.appendMessage(convID, msg, 0, 0)
}

// saveToolArtifact persists a long tool output under the assistant data
// directory so the web bridge can upload it as an attachment. It returns an
// empty path when the feature is off, the output is short, or the write fails;
// the caller then falls back to the existing head/tail prompt.
func (m *Manager) saveToolArtifact(convID, output string) string {
	m.mu.Lock()
	cfg := m.cfg
	dir := filepath.Join(m.store.dir, "outbox", convID)
	m.mu.Unlock()
	if cfg.Mode != ModeWeb || !cfg.WebFileUpload {
		return ""
	}
	if cfg.WebLongOutputRunes < 500 {
		return ""
	}
	if len([]rune(output)) <= cfg.WebLongOutputRunes {
		return ""
	}
	if err := ensureDir(dir); err != nil {
		return ""
	}
	path := filepath.Join(dir, newID("out")+".txt")
	if err := writeAtomic(path, []byte(output)); err != nil {
		return ""
	}
	return path
}

func (m *Manager) finish(run *runState, phase, errText string) {
	m.mu.Lock()
	if m.run != run {
		m.mu.Unlock()
		return
	}
	if run.cancel != nil {
		run.cancel()
	}
	run.cancel = nil
	run.phase = phase
	run.err = errText
	run.approval = nil
	run.decision = nil
	if errText != "" {
		if conv := m.convs[run.convID]; conv != nil {
			msg := Message{ID: newID("m"), Role: RoleNotice, Content: errText, Error: phase == "error", Created: now()}
			conv.Messages = append(conv.Messages, msg)
			conv.Updated = now()
			_ = m.store.SaveConversation(conv)
		}
	}
	m.revision++
	m.mu.Unlock()
	m.emit()
}

func (m *Manager) maxSteps() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cfg.MaxSteps < 1 {
		return 12
	}
	return m.cfg.MaxSteps
}

func (m *Manager) maxOutput() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cfg.MaxOutput < 1000 {
		return 24000
	}
	return m.cfg.MaxOutput
}

func wireMessages(messages []Message) []ChatMessage {
	// A stop can land between the assistant tool-call message and its tool
	// results. Providers reject a tool call without a matching result, so keep
	// only calls that have a result in the persisted transcript.
	results := map[string]bool{}
	for _, msg := range messages {
		if msg.Role == RoleTool && msg.ToolCallID != "" {
			results[msg.ToolCallID] = true
		}
	}
	out := make([]ChatMessage, 0, len(messages))
	pending := map[string]bool{}
	for _, msg := range messages {
		switch msg.Role {
		case RoleUser:
			if len(pending) > 0 {
				// A new user turn cannot complete an earlier tool call. Strip the
				// unresolved calls (and an empty assistant placeholder) so the
				// request remains valid.
				for i := len(out) - 1; i >= 0; i-- {
					if out[i].Role != RoleAssistant {
						continue
					}
					out[i].ToolCalls = nil
					if strings.TrimSpace(out[i].Content) == "" {
						out = append(out[:i], out[i+1:]...)
					}
					break
				}
			}
			pending = map[string]bool{}
			out = append(out, ChatMessage{ID: msg.ID, Role: msg.Role, Content: msg.Content})
		case RoleAssistant:
			calls := make([]ToolCall, 0, len(msg.ToolCalls))
			for _, call := range msg.ToolCalls {
				if results[call.ID] {
					calls = append(calls, call)
				}
			}
			if len(calls) == 0 && strings.TrimSpace(msg.Content) == "" {
				continue
			}
			pending = map[string]bool{}
			for _, call := range calls {
				pending[call.ID] = true
			}
			out = append(out, ChatMessage{ID: msg.ID, Role: msg.Role, Content: msg.Content, ToolCalls: calls})
		case RoleTool:
			if !pending[msg.ToolCallID] {
				continue
			}
			delete(pending, msg.ToolCallID)
			out = append(out, ChatMessage{ID: msg.ID, Role: msg.Role, Content: msg.Content, ToolCallID: msg.ToolCallID, Name: msg.Name, ArtifactPath: msg.ArtifactPath})
		}
	}
	return out
}

func cloneConversation(conv *Conversation) Conversation {
	out := *conv
	out.Messages = cloneMessages(conv.Messages)
	if conv.Web != nil {
		binding := *conv.Web
		out.Web = &binding
	}
	return out
}

func keyHint(key string) string {
	key = strings.TrimSpace(key)
	if key == "" {
		return ""
	}
	if len(key) <= 6 {
		return "已保存"
	}
	return key[:3] + "…" + key[len(key)-3:]
}

func loadSkills(dir string) []Skill {
	entries, err := os.ReadDir(filepath.Join(dir, "skills"))
	if err != nil {
		return nil
	}
	var out []Skill
	for _, entry := range entries {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		desc := skillDescription(filepath.Join(dir, "skills", entry.Name(), "SKILL.md"))
		if desc == "" {
			desc = "（无描述）"
		}
		out = append(out, Skill{Name: entry.Name(), Description: desc})
		if len(out) >= 40 {
			break
		}
	}
	return out
}
