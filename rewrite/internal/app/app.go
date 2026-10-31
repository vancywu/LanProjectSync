package app

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	wr "github.com/wailsapp/wails/v2/pkg/runtime"

	"lanprojectsync/internal/assistant"
	"lanprojectsync/internal/ayakaleaf"
	"lanprojectsync/internal/campus"
	"lanprojectsync/internal/engine"
	netbirdclient "lanprojectsync/internal/netbird"
	"lanprojectsync/internal/terminal"
	"lanprojectsync/internal/updater"
)

type Preview struct {
	ID             string
	Kind           string
	Name           string
	Plan           engine.Plan
	Project        engine.Project
	PID            string
	RID            string
	Direction      string
	SourcePath     string
	SourceRoot     string
	Snapshot       *engine.VSSSnapshot
	RemoteSnapshot string
	Client         *engine.Client
	Rows           []FileRow
	RowCounts      FileStatusCounts
	Dirs           []string
	Metrics        engine.Metrics
}
type FileRow struct {
	Path   string `json:"path"`
	Op     string `json:"op"`
	Status string `json:"status,omitempty"`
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
	SchemaVersion  int                 `json:"schema_version,omitempty"`
	ID             string              `json:"id"`
	PeerID         string              `json:"peer_id"`
	PeerAddress    string              `json:"peer_address"`
	Project        string              `json:"project"`
	Remote         string              `json:"remote"`
	Direction      string              `json:"direction"`
	Grant          string              `json:"grant"`
	SourceRoot     string              `json:"source_root"`
	Plan           engine.Plan         `json:"plan"`
	Rules          []string            `json:"rules,omitempty"`
	Snapshot       *engine.VSSSnapshot `json:"snapshot,omitempty"`
	RemoteSnapshot string              `json:"remote_snapshot,omitempty"`
	Created        float64             `json:"created"`
	Touched        float64             `json:"touched,omitempty"`
}

type App struct {
	approvals          sync.Map
	approvalPicker     sync.Mutex
	pairing            *Pairing
	diskMu             sync.Mutex
	outgoing           map[string]engine.JobView
	mu                 sync.Mutex
	ctx                context.Context
	task               context.Context
	cancel             context.CancelFunc
	busy               bool
	quitting           bool
	message            string
	errorText          string
	data               string
	legacy             string
	cfg                engine.Config
	cache              *engine.Cache
	service            *engine.Service
	client             *engine.Client
	links              map[string]*peerLink
	transferID         string
	transferCtl        *engine.TransferControl
	transferGrant      string
	peer               *engine.Info
	address            string
	session            string
	lastSeen           time.Time
	generation         int
	progress           engine.Progress
	preview            *Preview
	snapshot           *engine.VSSSnapshot
	snapshots          []engine.VSSSnapshot
	snapshotFile       string
	snapshotStorage    engine.VSSStorageSummary
	snapshotStorageAt  time.Time
	snapshotQueryMu    sync.Mutex
	snapshotQuerying   bool
	fileTransferMu     sync.Mutex
	fileTransfer       FileTransfer
	fileTransferCancel context.CancelFunc
	fileProgressAt     time.Time
	fileSpeedAt        time.Time
	fileSpeedDone      int64
	scanKey            string
	local              engine.Manifest
	remote             engine.Manifest
	localSkipped       []string
	remoteSkipped      []string
	logs               []string
	history            []engine.BackupRecord
	historyAt          time.Time
	notify             chan struct{}
	hubMu              sync.Mutex
	subscribers        map[chan []byte]bool
	control            *Control
	stop               context.CancelFunc
	build              Build
	silent             bool
	pending            bool
	args               Args
	progressSeen       time.Time
	updates            *updater.Manager
	frontendUpdates    *updater.Manager
	frontendAssets     *frontendAssetFS
	frontendVersion    string
	frontendSequence   string
	frontendReload     bool
	terminals          *terminal.Manager
	terminalVault      *terminal.Vault
	networkAuth        *campus.Manager
	terminalConnMu     sync.Mutex
	terminalConnection *engine.Client
	terminalPeers      map[string]*terminalPeer
	autoMu             sync.Mutex
	autoRunning        bool
	autoWatchers       map[string]context.CancelFunc
	autoPending        map[string]*time.Timer
	autoSuppress       map[string]time.Time
	conflicts          []ConflictRecord
	retries            []engine.RetryView
	retriesAt          time.Time
	resumes            []TransferResume
	resumeFile         string
	assistant          *assistant.Manager
	ayakaleaf          *ayakaleaf.Manager
	netbird            *netbirdclient.Manager
	remoteDesktop      remoteDesktopRuntime
}

// Build 是构建期注入的版本信息。留在 main 包里是因为 -ldflags -X 只能改
// main 的变量；这里用值传递，App 不再直接读主包全局量。
type Build struct {
	Version          string
	Sequence         string
	PublicKey        string
	FrontendVersion  string
	FrontendSequence string
}

type Args struct {
	Data              string
	Port              int
	NoDiscovery       bool
	SelfTest          string
	Web               bool
	Serve             bool
	Smoke             bool
	Ready             string
	UpdateHealthFile  string
	ApplyUpdateHelper string
}

func NewApp(args Args, build Build, base fs.FS) (*App, error) {
	local := os.Getenv("LOCALAPPDATA")
	if local == "" {
		local, _ = os.UserHomeDir()
	}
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
	if base == nil {
		base = emptyFS{}
	}
	baseAssets, e := fs.Sub(base, "frontend/dist")
	if e != nil {
		return nil, e
	}
	assetFS := newFrontendAssetFS(baseAssets)
	if executable, err := os.Executable(); err == nil {
		if resolved, resolveErr := filepath.EvalSymlinks(executable); resolveErr == nil {
			executable = resolved
		}
		installedFrontend := filepath.Join(filepath.Dir(executable), "frontend", "dist")
		if valid, _ := validFrontendRoot(installedFrontend); valid {
			_ = assetFS.SetRoot(installedFrontend)
		}
	}
	activeFrontendVersion, activeFrontendSequence, _ := loadFrontendActivation(data, build.PublicKey, build.FrontendVersion, build.FrontendSequence, assetFS)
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
	a := &App{outgoing: map[string]engine.JobView{}, data: data, legacy: legacy, cfg: cfg, cache: cache, notify: make(chan struct{}, 1), subscribers: map[chan []byte]bool{}, args: args, retries: []engine.RetryView{}, frontendAssets: assetFS, frontendVersion: activeFrontendVersion, frontendSequence: activeFrontendSequence, links: map[string]*peerLink{},
		autoWatchers: map[string]context.CancelFunc{}, autoPending: map[string]*time.Timer{}, autoSuppress: map[string]time.Time{}}
	a.remoteDesktop = newRemoteDesktopRuntime(filepath.Join(data, "remote-desktop"), a.emitRemoteDesktopEvent)
	asst, e := assistant.New(filepath.Join(data, "assistant"), assistantRoots(cfg), a.changed)
	if e != nil {
		cache.Close()
		return nil, fmt.Errorf("初始化智能助手失败：%w", e)
	}
	a.assistant = asst
	a.loadConflicts()
	a.retries = engine.ListRetryViews(data)
	a.retriesAt = time.Now()
	a.snapshotFile = filepath.Join(data, "pending-snapshots.json")
	a.loadSnapshots()
	a.resumeFile = filepath.Join(data, "transfer-resumes.json")
	a.loadResumes()
	a.networkAuth = campus.New(data)
	migrationNotice := ""
	migrationCleanupReady := false
	if migrationPending {
		executable, err := os.Executable()
		if err == nil {
			err = campus.RelocateScheduledTask(legacyDirs, data, executable)
		}
		if err != nil {
			migrationNotice = "网络认证定时任务未能切换到 GeneralStore；仍存在的旧目录暂不清理，已迁入的数据保留在新目录：" + err.Error()
		} else {
			migrationCleanupReady = true
		}
	}
	ctx, stop := context.WithCancel(context.Background())
	a.task = ctx
	a.stop = stop
	a.networkAuth.Start(ctx, a.changed)
	a.ayakaleaf = ayakaleaf.New(data, a.changed)
	s, e := engine.NewService(data, &a.cfg, cache, cfg.Port, !args.NoDiscovery, a.onEngine)
	if e != nil {
		cache.Close()
		return nil, e
	}
	if migrationPending && migrationCleanupReady {
		if err := cleanupLegacyData(local, data, legacyDirs); err != nil {
			migrationNotice = "数据已迁移，但有旧版目录未能清理：" + err.Error()
		} else {
			migrationNotice = "旧版数据已迁移到 GeneralStore，旧版目录已清理"
		}
	}
	s.Legacy = legacy
	a.service = s
	a.netbird = netbirdclient.New(data, a.changed)
	if e = a.initTerminals(); e != nil {
		s.Close()
		cache.Close()
		return nil, e
	}
	peers := func() []updater.PeerSource {
		s.Mu.Lock()
		peers := make([]engine.Peer, 0, len(s.Peers))
		for _, peer := range s.Peers {
			peers = append(peers, peer)
		}
		code := a.cfg.Code
		s.Mu.Unlock()
		return updater.Sources(peers, code)
	}
	a.updates = updater.NewManager(data, build.Version, build.Sequence, build.PublicKey, peers, a.changed)
	a.frontendUpdates = updater.NewArtifactManager(data, updater.FrontendProductID, updater.FrontendAssetName, "frontend-manifest.json", a.frontendVersion, a.frontendSequence, build.PublicKey, peers, a.changed)
	s.Updates = a
	a.updates.Start(ctx)
	a.frontendUpdates.Start(ctx)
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
	go a.terminalPeerJanitor(ctx)
	go a.autoSyncLoop(ctx)
	go func() {
		storageCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		a.refreshSnapshotStorage(storageCtx)
	}()
	a.ayakaleaf.Start(ctx)
	return a, nil
}
func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	if a.args.UpdateHealthFile != "" {
		_ = os.WriteFile(a.args.UpdateHealthFile, []byte(time.Now().UTC().Format(time.RFC3339Nano)), 0600)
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

func (a *App) OpenBrowser() error {
	if a.control == nil {
		control, e := NewControl(a)
		if e != nil {
			return e
		}
		a.control = control
	}
	if a.ctx != nil {
		wr.BrowserOpenURL(a.ctx, a.control.URL)
	}
	return nil
}
func (a *App) beforeClose(ctx context.Context) bool {
	a.mu.Lock()
	if a.quitting {
		a.mu.Unlock()
		return false
	}
	busy := a.busy
	a.mu.Unlock()
	if a.ayakaleaf != nil && a.ayakaleaf.Busy() {
		state := a.ayakaleaf.View()
		_, _ = wr.MessageDialog(ctx, wr.MessageDialogOptions{
			Type: wr.InfoDialog, Title: "Ayakaleaf Pro 正在处理",
			Message: state.Operation + "，请等待当前操作完成后再退出",
			Buttons: []string{"OK"}, DefaultButton: "OK",
		})
		return true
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
	if a.terminals != nil {
		for _, session := range a.terminals.Local().Sessions {
			if session.State != "running" {
				continue
			}
			hosted++
			if name := strings.TrimSpace(session.Name); name != "" && len(names) < 3 {
				names = append(names, name)
			}
		}
	}
	transfers := len(pending)
	if busy {
		transfers++
	}
	if transfers == 0 && hosted == 0 {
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
	message := fmt.Sprintf("本机有 %s 正在运行\n\n选择“是”：全部终止并退出（未完成的传输会取消）\n选择“否”：返回程序", strings.Join(parts, "、"))
	choice, err := wr.MessageDialog(ctx, wr.MessageDialogOptions{Type: wr.QuestionDialog, Title: "退出 GeneralStore", Message: message, Buttons: []string{"Yes", "No"}, DefaultButton: "No", CancelButton: "No"})
	if err != nil || choice != "Yes" {
		return true
	}

	a.mu.Lock()
	a.quitting = true
	if a.cancel != nil {
		a.cancel()
	}
	a.mu.Unlock()

	// End every locally hosted terminal before quitting. Remote clients must not
	// be able to keep this process alive, and the previous implementation left
	// these sessions running forever, so Qt/Wails re-entered this handler and the
	// window never closed.
	if a.terminals != nil {
		go a.terminals.EndAllLocal()
	}
	for _, id := range pending {
		a.service.Cancel(id, false)
	}
	a.Log("正在终止任务并退出")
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
	if a.remoteDesktop != nil {
		a.remoteDesktop.Close()
	}
	if a.assistant != nil {
		a.assistant.Close()
	}
	a.closeTerminalConnection()
	a.terminals.Close()
	a.disconnectAll(true)
	if a.netbird != nil {
		a.netbird.Close()
	}
	a.stop()
	if a.control != nil {
		a.control.Close()
	}
	a.service.Close()
	a.cache.Close()
}
func (a *App) Address() string { return net.JoinHostPort("127.0.0.1", strconv.Itoa(a.service.Port())) }
