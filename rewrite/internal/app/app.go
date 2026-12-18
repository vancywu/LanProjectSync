package app

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	wr "github.com/wailsapp/wails/v2/pkg/runtime"

	"lanprojectsync/internal/agentapi"
	"lanprojectsync/internal/engine"
	"lanprojectsync/internal/localharness"
	netbirdclient "lanprojectsync/internal/netbird"
	"lanprojectsync/internal/papilot"
	"lanprojectsync/internal/terminal"
	"lanprojectsync/internal/updater"
)

type Preview struct {
	ID         string
	Kind       string
	Name       string
	Plan       engine.Plan
	Project    engine.Project
	PID        string
	RID        string
	Direction  string
	SourcePath string
	SourceRoot string
	Client     *engine.Client
	Metrics    engine.Metrics
}
type FileRow struct {
	Path   string `json:"path"`
	Op     string `json:"op"`
	Status string `json:"status,omitempty"`
	Result string `json:"result,omitempty"`
	Error  string `json:"error,omitempty"`
	Size   int64  `json:"size"`
	Kind   string `json:"kind"`
	Count  int    `json:"count,omitempty"`
	Depth  int    `json:"depth,omitempty"`
}
type FileStatusCounts struct {
	New       int `json:"new"`
	Overwrite int `json:"overwrite"`
	Delete    int `json:"delete"`
}
type PreviewView struct {
	ID      string         `json:"id"`
	Kind    string         `json:"kind"`
	Name    string         `json:"name"`
	Summary engine.Metrics `json:"summary"`
	Count   int            `json:"count"`
}
type Pairing struct {
	ID      string `json:"id"`
	Address string `json:"address"`
	Name    string `json:"name"`
}

type TransferResume struct {
	SchemaVersion      int             `json:"schema_version,omitempty"`
	ID                 string          `json:"id"`
	Kind               string          `json:"kind,omitempty"`
	Initiator          string          `json:"initiator,omitempty"`
	PeerID             string          `json:"peer_id"`
	PeerAddress        string          `json:"peer_address"`
	Project            string          `json:"project"`
	Remote             string          `json:"remote"`
	Direction          string          `json:"direction"`
	Grant              string          `json:"grant"`
	SourceRoot         string          `json:"source_root"`
	Plan               engine.Plan     `json:"plan"`
	DestinationSkipped []engine.Action `json:"destination_skipped,omitempty"`
	Rules              []string        `json:"rules,omitempty"`
	Created            float64         `json:"created"`
	Touched            float64         `json:"touched,omitempty"`
}

type App struct {
	approvals             sync.Map
	approvalPicker        sync.Mutex
	pairing               *Pairing
	diskMu                sync.Mutex
	outgoing              map[string]engine.JobView
	mu                    sync.Mutex
	ctx                   context.Context
	task                  context.Context
	cancel                context.CancelFunc
	busy                  bool
	quitting              bool
	detachTerminalsOnExit bool
	message               string
	errorText             string
	data                  string
	legacy                string
	cfg                   engine.Config
	cache                 *engine.Cache
	service               *engine.Service
	client                *engine.Client
	links                 map[string]*peerLink
	transferID            string
	transferCtl           *engine.TransferControl
	transferGrant         string
	peer                  *engine.Info
	address               string
	session               string
	lastSeen              time.Time
	generation            int
	progress              engine.Progress
	progPhase             string
	progLastDone          int64
	progLastTime          time.Time
	progRate              float64
	preview               *Preview
	previewCacheMu        sync.Mutex
	previewCacheID        string
	previewCacheRows      []FileRow
	previewCacheCounts    FileStatusCounts
	lastResult            *TransferResult
	reportedResults       map[string]bool
	aclRepair             aclRepairState
	aclCandidates         []engine.ACLCandidate
	fileTransferMu        sync.Mutex
	fileTransfer          FileTransfer
	fileTransferCancel    context.CancelFunc
	fileProgressAt        time.Time
	fileSpeedAt           time.Time
	fileSpeedDone         int64
	scanKey               string
	local                 engine.Manifest
	remote                engine.Manifest
	localSkipped          []string
	remoteSkipped         []string
	logs                  []string
	history               []engine.BackupRecord
	historyAt             time.Time
	notify                chan struct{}
	stop                  context.CancelFunc
	build                 Build
	silent                bool
	pending               bool
	args                  Args
	progressSeen          time.Time
	updates               *updater.Manager
	updateNotice          *UpdateNoticeView
	frontendAssets        *frontendAssetFS
	terminals             *terminal.Manager
	terminalVault         *terminal.Vault
	terminalMu            sync.Mutex
	terminalConnMu        sync.Mutex
	terminalConnection    *engine.Client
	terminalPeers         map[string]*terminalPeer
	autoMu                sync.Mutex
	autoRunning           bool
	autoWatchers          map[string]*autoWatcher
	autoPending           map[string]*time.Timer
	autoSuppress          map[string]time.Time
	conflicts             []ConflictRecord
	retries               []engine.RetryView
	retriesAt             time.Time
	retryRefreshMu        sync.Mutex
	retryRevision         uint64
	resumes               []TransferResume
	resumeFile            string
	netbird               *netbirdclient.Manager
	papilot               *papilot.Manager
	agentMu               sync.Mutex
	agentServer           *agentapi.Server
	agentError            string
	agentLaunch           *agentLaunchConfig
	agentPreviewMu        sync.Mutex
	agentPreview          *agentPreviewJob
	agentTransfers        map[*agentapi.Session]map[string]*agentTransferJob
	activeAgentTransfer   *agentTransferJob
	assistant             *localharness.Manager
	assistantRevision     atomic.Uint64
}

// Build 是构建期注入的版本信息。留在 main 包里是因为 -ldflags -X 只能改
// main 的变量；这里用值传递，App 不再直接读主包全局量。
type Build struct {
	Version   string
	Sequence  string
	PublicKey string
}

type Args struct {
	Data              string
	Port              int
	NoDiscovery       bool
	SelfTest          string
	Smoke             bool
	UpdateHealthFile  string
	ApplyUpdateHelper string
}

func NewApp(args Args, build Build, base fs.FS) (*App, error) {
	local := legacyBaseDir()
	data := args.Data
	var e error
	legacy := ""
	useDefaultData := data == ""
	var legacyDirs []string
	if useDefaultData {
		data, e = DefaultDataDir()
		if e != nil {
			return nil, e
		}
		legacyDirs = safeLegacyDataDirs(data, legacyDataDirs(local))
	}
	data, e = filepath.Abs(data)
	if e != nil {
		return nil, e
	}
	if e := validDataRoot(data); e != nil {
		return nil, e
	}
	if e := checkAyakaleafRetired(data, legacyDirs); e != nil {
		return nil, e
	}
	migrationPending := false
	if useDefaultData {
		migrationPending, e = prepareLegacyData(data, legacyDirs)
		if e != nil {
			return nil, fmt.Errorf("兼容旧版数据目录失败；旧目录仍保留：%w", e)
		}
	}
	if e := os.MkdirAll(data, 0700); e != nil {
		return nil, e
	}
	retiredNetworkCleanup := cleanupRetiredNetworkAuth(data, legacyDirs)
	if base == nil {
		base = emptyFS{}
	}
	baseAssets, e := fs.Sub(base, "frontend/dist")
	if e != nil {
		return nil, e
	}
	assetFS := newFrontendAssetFS(baseAssets)
	if installedFrontend := installedFrontendDir(); installedFrontend != "" {
		_ = assetFS.SetRoot(installedFrontend)
	}
	engine.CleanupStaleStages(data)
	cfg, e := engine.LoadConfig(data, legacy)
	if e != nil {
		return nil, e
	}
	if args.Port != 0 {
		cfg.Port = args.Port
	}
	cache, e := engine.OpenCache(data)
	if e != nil {
		return nil, e
	}
	a := &App{outgoing: map[string]engine.JobView{}, data: data, legacy: legacy, cfg: cfg, cache: cache, notify: make(chan struct{}, 1), args: args, build: build, retries: []engine.RetryView{}, frontendAssets: assetFS, links: map[string]*peerLink{},
		autoWatchers: map[string]*autoWatcher{}, autoPending: map[string]*time.Timer{}, autoSuppress: map[string]time.Time{}}
	if executable, err := os.Executable(); err == nil {
		a.agentLaunch = &agentLaunchConfig{Command: executable, Args: []string{"--mcp", "--data", data}}
	}
	a.papilot = papilot.NewManager(filepath.Join(data, "integrations", "papilot"))
	if removed := cleanupLegacySnapshots(data); len(removed) > 0 {
		a.Log("已清理旧版暂存副本记录：" + strings.Join(removed, "、"))
	}
	a.loadConflicts()
	a.retries = engine.ListRetryViews(data)
	a.retriesAt = time.Now()
	a.resumeFile = filepath.Join(data, "transfer-resumes.json")
	a.loadResumes()
	migrationNotice := ""
	ctx, stop := context.WithCancel(context.Background())
	a.task = ctx
	a.stop = stop
	if e = a.initTerminals(); e != nil {
		a.stop()
		cache.Close()
		return nil, e
	}
	s, e := engine.NewService(data, &a.cfg, cache, cfg.Port, !args.NoDiscovery, a.onEngine)
	if e != nil {
		if tm := a.terminalManager(); tm != nil {
			tm.Detach()
		}
		a.stop()
		cache.Close()
		return nil, e
	}
	if migrationPending {
		if err := cleanupLegacyData(local, data, legacyDirs); err != nil {
			migrationNotice = "数据已迁移，但有旧版目录未能清理：" + err.Error()
		} else {
			migrationNotice = "旧版数据已迁移到 GeneralStore，旧版目录已清理"
		}
	}
	s.Legacy = legacy
	a.service = s
	s.SetTerminal(a.terminalManager())
	s.SetMetrics(hostMetrics{})
	a.netbird = netbirdclient.New(data, a.changed)
	a.assistant = localharness.New(ctx, data, func() {
		a.assistantRevision.Add(1)
		a.changed()
	}, a.assistantWorkspace)
	peers := func() []updater.PeerSource {
		a.mu.Lock()
		svc := a.service
		a.mu.Unlock()
		if svc == nil {
			svc = s
		}
		svc.Mu.Lock()
		peers := make([]engine.Peer, 0, len(svc.Peers))
		for _, peer := range svc.Peers {
			peers = append(peers, peer)
		}
		code := svc.Config.Code
		svc.Mu.Unlock()
		return updater.Sources(peers, code)
	}
	a.updates = updater.NewManager(data, build.Version, build.Sequence, build.PublicKey, peers, a.changed)
	s.Updates = a
	a.updates.Start(ctx)
	a.history = engine.Backups(data, legacy)
	a.logs = []string{"Go 同步内核已就绪"}
	if raw, err := os.ReadFile(filepath.Join(data, "activity.log")); err == nil {
		lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
		if len(lines) > 200 {
			lines = lines[len(lines)-200:]
		}
		a.logs = append(lines, "Go 同步内核已就绪")
	}
	if migrationNotice != "" {
		a.logs = append(a.logs, migrationNotice)
	}
	a.logs = append(a.logs, retiredNetworkCleanup...)
	if raw, err := os.ReadFile(filepath.Join(data, "outgoing.json")); err == nil {
		if unmarshalErr := json.Unmarshal(raw, &a.outgoing); unmarshalErr != nil {
			a.outgoing = map[string]engine.JobView{}
			a.quarantineCorruptStore(filepath.Join(data, "outgoing.json"), unmarshalErr.Error())
		}
	}
	if a.outgoing == nil {
		a.outgoing = map[string]engine.JobView{}
	}
	go a.events(ctx)
	go a.heartbeat(ctx)
	go a.probeSavedPeers(ctx)
	go a.terminalPeerJanitor(ctx)
	go a.autoSyncLoop(ctx)
	return a, nil
}
func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	a.loadUpdateNotice()
	if err := a.refreshAgent(); err != nil {
		a.Log(err.Error())
	}
	a.changed()
}
func (a *App) changed() {
	select {
	case a.notify <- struct{}{}:
	default:
	}
}

func (a *App) save() error { return engine.AtomicJSON(filepath.Join(a.data, "settings.json"), a.cfg) }

func (a *App) beforeClose(ctx context.Context) bool {
	a.mu.Lock()
	if a.quitting {
		a.mu.Unlock()
		return false
	}
	busy := a.busy
	a.mu.Unlock()
	papilotActive, papilotUnknown := false, false
	papilotOperation := ""
	if a.papilot != nil {
		papilotStatus := a.papilot.Status()
		papilotOperation = papilotStatus.Operation
		papilotActive = papilotOperation != ""
		if papilotStatus.Running {
			papilotBusy, err := a.papilot.Busy(ctx)
			papilotActive = papilotActive || papilotBusy
			papilotUnknown = err != nil
			papilotActive = papilotActive || papilotUnknown
		}
	}
	a.service.Mu.Lock()
	pending := []string{}
	for id, j := range a.service.Jobs {
		if !engine.Terminal(j.State) {
			pending = append(pending, id)
		}
	}
	a.service.Mu.Unlock()

	hosted := 0
	names := []string{}
	for _, session := range a.localTerminalView().Sessions {
		if session.State != "running" {
			continue
		}
		hosted++
		if name := strings.TrimSpace(session.Name); name != "" && len(names) < 3 {
			names = append(names, name)
		}
	}
	transfers := len(pending)
	if busy {
		transfers++
	}
	if a.fileTransferView().Active {
		transfers++
	}
	if transfers == 0 && hosted == 0 && !papilotActive {
		return false
	}

	parts := []string{}
	if hosted > 0 {
		part := fmt.Sprintf("%d 个托管终端", hosted)
		if len(names) > 0 {
			part += "（" + strings.Join(names, "、") + "）"
		}
		parts = append(parts, part)
	}
	if transfers > 0 {
		parts = append(parts, fmt.Sprintf("%d 个传输任务", transfers))
	}
	if papilotActive {
		if papilotUnknown {
			parts = append(parts, "无法确认 Papilot 是否有活动任务")
		} else if papilotOperation != "" {
			parts = append(parts, "Papilot 正在执行管理操作")
		} else {
			parts = append(parts, "Papilot 正在处理写作任务")
		}
	}
	papilotNotice := ""
	if papilotActive {
		if papilotUnknown {
			papilotNotice = "\n\n无法确认 Papilot 任务状态。退出会停止 Papilot 服务。"
		} else if papilotOperation != "" {
			papilotNotice = "\n\n退出会取消 Papilot 管理操作并停止服务。"
		} else {
			papilotNotice = "\n\n退出会停止 Papilot 服务，当前写作任务可能中断。"
		}
	}
	tm := a.terminalManager()
	canPreserve := hosted > 0 && tm != nil && !tm.HasInProcessRunning()
	preserveTerminals := false
	if canPreserve {
		var message string
		if transfers > 0 {
			message = fmt.Sprintf("本机有 %s 正在运行\n\n选择“是”：停止传输并退出（后台保持终端运行，下次打开自动接管）\n选择“否”：停止传输并结束全部托管终端后退出\n选择“取消”：返回程序%s", strings.Join(parts, "、"), papilotNotice)
		} else {
			message = fmt.Sprintf("本机有 %s 正在运行\n\n选择“是”：退出界面并在后台保持终端运行（下次打开自动接管）\n选择“否”：结束全部托管终端并退出\n选择“取消”：返回程序%s", strings.Join(parts, "、"), papilotNotice)
		}
		choice, err := wr.MessageDialog(ctx, wr.MessageDialogOptions{
			Type:          wr.QuestionDialog,
			Title:         "退出 GeneralStore",
			Message:       message,
			Buttons:       []string{"Yes", "No", "Cancel"},
			DefaultButton: "Yes",
			CancelButton:  "Cancel",
		})
		if err != nil || (choice != "Yes" && choice != "No") {
			return true
		}
		preserveTerminals = choice == "Yes"
	} else {
		message := fmt.Sprintf("本机有 %s 正在运行\n\n选择“是”：停止任务并退出（已启用续传的任务保留进度）\n选择“否”：返回程序%s", strings.Join(parts, "、"), papilotNotice)
		choice, err := wr.MessageDialog(ctx, wr.MessageDialogOptions{Type: wr.QuestionDialog, Title: "退出 GeneralStore", Message: message, Buttons: []string{"Yes", "No"}, DefaultButton: "No", CancelButton: "No"})
		if err != nil || choice != "Yes" {
			return true
		}
	}

	a.mu.Lock()
	a.quitting = true
	a.detachTerminalsOnExit = preserveTerminals
	if a.cancel != nil {
		a.cancel()
	}
	a.mu.Unlock()
	a.CancelFileTransfer()

	if !preserveTerminals {
		// End locally hosted terminals when the user chose not to keep them running.
		go func() {
			if tm != nil {
				tm.EndAllLocal()
			}
		}()
	}
	for _, id := range pending {
		if !a.service.Suspend(id, "程序已关闭，可从历史继续") {
			a.service.Cancel(id, false)
		}
	}
	if preserveTerminals {
		a.Log("正在退出界面，本机独立托管的终端将继续在后台运行")
	} else {
		a.Log("正在终止任务并退出")
	}
	go func() {
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			if a.idle() == nil {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		wr.Quit(ctx)
	}()
	return true
}

func (a *App) shutdown(ctx context.Context) {
	if a.assistant != nil {
		a.assistant.Close(ctx)
	}
	a.stopAgent()
	if a.papilot != nil {
		if err := a.papilot.Close(ctx); err != nil {
			a.Log("停止 Papilot 服务失败：" + err.Error())
		}
	}
	a.closeTerminalConnection()
	a.mu.Lock()
	detachTerminals := a.detachTerminalsOnExit
	a.mu.Unlock()
	if tm := a.terminalManager(); tm != nil {
		if detachTerminals {
			tm.Detach()
		} else {
			tm.Close()
		}
	}
	a.disconnectAll(true)
	a.netbird.Close()
	a.stop()
	a.service.Close()
	a.cache.Close()
}
