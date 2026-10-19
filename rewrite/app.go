package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	wr "github.com/wailsapp/wails/v2/pkg/runtime"
	"lanprojectsync/internal/campus"
	"lanprojectsync/internal/engine"
	"lanprojectsync/internal/terminal"
	"lanprojectsync/internal/updater"
	"net"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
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
	Client     *engine.Client
	Rows       []FileRow
	Metrics    engine.Metrics
}
type FileRow struct {
	Path  string `json:"path"`
	Op    string `json:"op"`
	Size  int64  `json:"size"`
	Kind  string `json:"kind"`
	Count int    `json:"count,omitempty"`
	Depth int    `json:"depth,omitempty"`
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
	message            string
	errorText          string
	data               string
	legacy             string
	cfg                engine.Config
	cache              *engine.Cache
	service            *engine.Service
	client             *engine.Client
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
	scanKey            string
	local              engine.Manifest
	remote             engine.Manifest
	logs               []string
	history            []engine.BackupRecord
	notify             chan struct{}
	hubMu              sync.Mutex
	subscribers        map[chan []byte]bool
	control            *Control
	stop               context.CancelFunc
	silent             bool
	pending            bool
	args               Args
	progressSeen       time.Time
	updates            *updater.Manager
	terminals          *terminal.Manager
	terminalVault      *terminal.Vault
	networkAuth        *campus.Manager
	terminalConnMu     sync.Mutex
	terminalConnection *engine.Client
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

func NewApp(args Args) (*App, error) {
	local := os.Getenv("LOCALAPPDATA")
	if local == "" {
		local, _ = os.UserHomeDir()
	}
	data := args.Data
	legacy := ""
	if data == "" {
		data = filepath.Join(local, "LanProjectSync-Go")
		legacy = filepath.Join(local, "LanProjectSync")
	}
	data, _ = filepath.Abs(data)
	if e := validDataRoot(data); e != nil {
		return nil, e
	}
	if e := os.MkdirAll(data, 0700); e != nil {
		return nil, e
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
	a := &App{outgoing: map[string]engine.JobView{}, data: data, legacy: legacy, cfg: cfg, cache: cache, notify: make(chan struct{}, 1), subscribers: map[chan []byte]bool{}, args: args}
	a.networkAuth = campus.New(data)
	ctx, stop := context.WithCancel(context.Background())
	a.task = ctx
	a.stop = stop
	a.networkAuth.Start(ctx, a.changed)
	s, e := engine.NewService(data, &a.cfg, cache, cfg.Port, !args.NoDiscovery, a.onEngine)
	if e != nil {
		cache.Close()
		return nil, e
	}
	s.Legacy = legacy
	a.service = s
	if e = a.initTerminals(); e != nil {
		s.Close()
		cache.Close()
		return nil, e
	}
	a.updates = updater.NewManager(data, appVersion, releaseSequence, updatePublicKey, func() []updater.PeerSource {
		s.Mu.Lock()
		peers := make([]engine.Peer, 0, len(s.Peers))
		for _, peer := range s.Peers {
			peers = append(peers, peer)
		}
		code := a.cfg.Code
		s.Mu.Unlock()
		return updater.Sources(peers, code)
	}, a.changed)
	s.Updates = a.updates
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
	if raw, err := os.ReadFile(filepath.Join(data, "outgoing.json")); err == nil {
		json.Unmarshal(raw, &a.outgoing)
	}
	if a.outgoing == nil {
		a.outgoing = map[string]engine.JobView{}
	}
	go a.events(ctx)
	go a.heartbeat(ctx)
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
func (a *App) Log(text string) {
	a.mu.Lock()
	a.logs = append(a.logs, time.Now().Format("15:04:05")+"  "+text)
	if len(a.logs) > 200 {
		a.logs = a.logs[len(a.logs)-200:]
	}
	a.mu.Unlock()
	a.diskMu.Lock()
	logPath := filepath.Join(a.data, "activity.log")
	if fi, err := os.Stat(logPath); err == nil && fi.Size() > 4<<20 {
		os.Remove(logPath + ".1")
		os.Rename(logPath, logPath+".1")
	}
	if f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600); err == nil {
		fmt.Fprintln(f, time.Now().Format(time.RFC3339)+" "+text)
		f.Close()
	}
	a.diskMu.Unlock()
	a.changed()
}
func (a *App) events(ctx context.Context) {
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	dirty := false
	for {
		select {
		case <-ctx.Done():
			return
		case <-a.notify:
			dirty = true
		case <-ticker.C:
			if !dirty {
				continue
			}
			dirty = false
			state := a.State()
			if a.ctx != nil && !a.silent {
				wr.EventsEmit(a.ctx, "state", state)
			}
			raw, _ := json.Marshal(state)
			a.hubMu.Lock()
			for channel := range a.subscribers {
				select {
				case channel <- raw:
				default:
					select {
					case <-channel:
					default:
					}
					select {
					case channel <- raw:
					default:
					}
				}
			}
			a.hubMu.Unlock()
		}
	}
}
func (a *App) onEngine(kind string, value any) {
	switch kind {
	case "progress", "peer-progress":
		if p, ok := value.(engine.Progress); ok {
			blocked := false
			activeJob := false
			if kind == "peer-progress" && a.service != nil {
				a.service.Mu.Lock()
				blocked = a.service.Scanning > 0
				for _, j := range a.service.Jobs {
					if j.State == "checking" || j.State == "applying" {
						blocked = true
					}
					if j.State == "checking" || j.State == "approved" || j.State == "transferring" || j.State == "applying" || j.State == "paused" {
						activeJob = true
					}
				}
				a.service.Mu.Unlock()
			} else if kind == "progress" && a.service != nil {
				a.service.Mu.Lock()
				for id, j := range a.service.Jobs {
					if j.State == "checking" || j.State == "approved" || j.State == "transferring" || j.State == "applying" || j.State == "paused" {
						if p.TaskID == id {
							activeJob = true
							break
						}
					}
				}
				a.service.Mu.Unlock()
			}
			lifecycle := p.Phase == "idle" || p.Phase == "complete"
			visible := engine.ShareableProgress(p.Phase)
			a.mu.Lock()
			if kind == "progress" && (!a.busy || !activeJob) {
				a.progress = p
				a.progressSeen = time.Now()
				a.pending = visible && activeJob
			} else if lifecycle {
				a.pending = false
				a.progressSeen = time.Now()
				if !a.busy && !blocked {
					a.progress = p
				}
			} else if visible && activeJob && !a.busy && !blocked {
				a.progress = p
				a.progressSeen = time.Now()
				a.pending = true
			}
			a.mu.Unlock()
			if kind == "progress" || lifecycle || visible && activeJob && !blocked {
				a.changed()
			}
		}
	case "state", "incoming":
		go a.refreshHistory()
		a.changed()
	case "devices":
		a.changed()
	case "log":
		a.Log(fmt.Sprint(value))
	case "peer-connected":
		p := value.(engine.Peer)
		a.mu.Lock()
		can := a.client == nil && !a.busy
		a.mu.Unlock()
		if can {
			a.background("正在连接设备", func(ctx context.Context) error { return a.connect(ctx, p.Address, false, p.Session) })
		}
	case "peer-disconnected":
		p := value.(engine.Peer)
		a.mu.Lock()
		same := a.peer != nil && a.peer.ID == p.ID && (!p.Connected)
		a.service.Mu.Lock()
		current := a.service.Peers[p.ID]
		a.service.Mu.Unlock()
		if current.Connected {
			same = false
		}
		generation := a.generation
		a.mu.Unlock()
		if same {
			a.disconnectGeneration(generation)
		}
	}
}
func (a *App) refreshHistory() {
	history := engine.Backups(a.data, a.legacy)
	a.mu.Lock()
	a.history = history
	a.mu.Unlock()
	a.changed()
}
func (a *App) save() error { return engine.AtomicJSON(filepath.Join(a.data, "settings.json"), a.cfg) }
func (a *App) State() map[string]any {
	var networkView campus.View
	if a.networkAuth != nil {
		networkView = a.networkAuth.View()
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.service.Mu.Lock()
	defer a.service.Mu.Unlock()
	projects := []map[string]any{}
	for id, p := range a.cfg.Projects {
		projects = append(projects, map[string]any{"id": id, "name": p.Name, "path": p.Path, "excludes": p.Excludes})
	}
	sort.Slice(projects, func(i, j int) bool {
		if projects[i]["name"] == projects[j]["name"] {
			return fmt.Sprint(projects[i]["id"]) < fmt.Sprint(projects[j]["id"])
		}
		return fmt.Sprint(projects[i]["name"]) < fmt.Sprint(projects[j]["name"])
	})
	devices := []engine.Peer{}
	addresses := map[string]bool{}
	seenIDs := map[string]bool{}
	for _, p := range a.service.Peers {
		p.Favorite = a.favorite(p)
		if engine.Now()-p.Seen > 12 {
			p.Connected = false
		}
		p.Connected = a.peer != nil && (p.ID == a.peer.ID || p.Address == a.address)
		devices = append(devices, p)
		addresses[p.Address] = true
		seenIDs[p.ID] = true
	}
	for _, addr := range a.cfg.Peers {
		if !addresses[addr] && !seenIDs[a.cfg.DeviceIDs[addr]] {
			name := a.cfg.DeviceNames[addr]
			if name == "" {
				name = addr
			}
			p := engine.Peer{Address: addr, Name: name, Connected: a.peer != nil && a.address == addr}
			p.Favorite = a.favorite(p)
			devices = append(devices, p)
		}
	}
	sort.Slice(devices, func(i, j int) bool {
		if devices[i].Favorite != devices[j].Favorite {
			return devices[i].Favorite
		}
		if devices[i].Connected != devices[j].Connected {
			return devices[i].Connected
		}
		return devices[i].Name < devices[j].Name
	})
	jobs := append([]engine.JobView{}, a.service.Completed...)
	for _, job := range a.outgoing {
		if job.ID == a.transferID && a.transferCtl != nil {
			job.PausedBy = a.transferCtl.PausedBy()
			job.CanResume = job.PausedBy == a.cfg.ID
			if job.PausedBy != "" {
				job.State = "paused"
			} else if job.State == "paused" {
				job.State = "transferring"
			}
		}
		jobs = append(jobs, job)
	}
	receiving := false
	for _, j := range a.service.Jobs {
		if engine.Terminal(j.State) {
			continue
		}
		name := j.Req.Filename
		if j.Req.Kind == "single-directory" {
			name = j.Req.Directory
		}
		if j.Req.Kind == "project" {
			name = a.cfg.Projects[j.Req.Project].Name
		}
		jobs = append(jobs, engine.JobView{ID: j.ID, Name: name, State: j.State, Message: j.Message, Kind: j.Req.Kind, Direction: j.Req.Direction, Requester: j.Req.Requester, Created: j.Created, Summary: j.Summary, Progress: j.Progress, PausedBy: j.PausedBy, CanResume: j.PausedBy == a.cfg.ID, CanAuthorize: j.Req.Kind == "project" && len(j.Req.AutoToken) == 64 && j.Req.RequesterID != "", AutoApproved: j.AutoApproved})
		if j.State == "checking" || j.State == "approved" || j.State == "transferring" || j.State == "applying" || j.State == "paused" {
			receiving = true
		}
	}
	sort.Slice(jobs, func(i, j int) bool { return jobs[i].Created > jobs[j].Created })
	if len(jobs) > 100 {
		jobs = jobs[:100]
	}
	var preview any
	if a.preview != nil {
		p := a.preview
		preview = PreviewView{p.ID, p.Kind, p.Name, p.Metrics, len(p.Rows)}
	}
	mappings := map[string]string{}
	if a.peer != nil {
		for pid, rid := range a.cfg.Mappings[a.peer.ID] {
			mappings[pid] = rid
		}
	}
	var activeJob any
	if a.transferID != "" {
		pausedBy := ""
		if a.transferCtl != nil {
			pausedBy = a.transferCtl.PausedBy()
		}
		activeJob = map[string]any{"id": a.transferID, "paused_by": pausedBy, "can_resume": pausedBy == a.cfg.ID}
	}
	syncAuthorizations := []map[string]string{}
	for _, g := range a.cfg.SyncAuthorizations {
		if p, ok := a.cfg.Projects[g.Project]; ok {
			syncAuthorizations = append(syncAuthorizations, map[string]string{"id": g.ID, "name": g.Name, "project": p.Name})
		}
	}
	sort.Slice(syncAuthorizations, func(i, j int) bool { return syncAuthorizations[i]["id"] < syncAuthorizations[j]["id"] })
	return map[string]any{"name": a.cfg.Name, "projects": projects, "devices": devices, "peer": a.peer, "busy": a.busy, "receiving": receiving || a.service.Scanning > 0 || a.pending && time.Since(a.progressSeen) < 20*time.Second, "message": a.message, "error": a.errorText, "progress": a.progress, "preview": preview, "jobs": jobs, "active_job": activeJob, "backups": a.history, "parallel": a.cfg.Parallel, "full_check": a.cfg.FullCheck, "backup_enabled": a.cfg.BackupEnabled, "code": a.cfg.Code, "logs": a.logs, "port": a.service.Port(), "version": appVersion, "update": a.updates.View(), "mappings": mappings, "pairing": a.pairing, "terminal": a.terminals.Local(), "sync_authorizations": syncAuthorizations, "network_auth": networkView}
}
func (a *App) favorite(p engine.Peer) bool {
	for _, value := range a.cfg.Favorites {
		if value == p.Address || p.ID != "" && value == "id:"+p.ID {
			return true
		}
	}
	return false
}
func (a *App) report(p engine.Progress) {
	a.mu.Lock()
	a.progress = p
	if a.transferID != "" {
		if job, ok := a.outgoing[a.transferID]; ok {
			if p.Phase == "apply" {
				job.State = "applying"
				job.Message = "正在应用变更"
			} else if p.Phase == "transfer" && job.State != "paused" {
				job.State = "transferring"
				job.Message = "正在传输"
			}
			a.outgoing[a.transferID] = job
		}
	}
	a.mu.Unlock()
	a.changed()
}
func (a *App) background(label string, fn func(context.Context) error) error {
	a.mu.Lock()
	if a.busy {
		a.mu.Unlock()
		return fmt.Errorf("当前任务尚未结束")
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.cancel = cancel
	a.busy = true
	a.errorText = ""
	a.message = label
	a.progress = engine.Progress{Phase: "walk"}
	if label == "正在连接设备" {
		a.progress.Phase = "connect"
	}
	if label == "正在配对设备" {
		a.progress.Phase = "pair"
	}
	a.mu.Unlock()
	a.changed()
	go func() {
		e := fn(ctx)
		a.mu.Lock()
		a.busy = false
		a.cancel = nil
		a.pending = false
		if e != nil {
			a.errorText = e.Error()
			a.message = "操作未完成"
		} else if a.message == label {
			a.message = "操作完成"
		}
		a.mu.Unlock()
		if e != nil {
			a.Log(e.Error())
		}
		a.refreshHistory()
		a.changed()
		cancel()
	}()
	return nil
}
func (a *App) identity(session string, announce, active bool) map[string]any {
	a.service.Mu.Lock()
	defer a.service.Mu.Unlock()
	return map[string]any{"id": a.cfg.ID, "name": a.cfg.Name, "port": a.service.Port(), "announce": announce, "session": session, "connected": active}
}
func (a *App) connect(ctx context.Context, address string, announce bool, session string) error {
	if session == "" {
		session = engine.ID()
	}
	client := engine.NewClient(address, a.cfg.Code)
	q, cn := context.WithTimeout(ctx, 10*time.Second)
	defer cn()
	info, e := client.Connect(q, a.identity(session, announce, true))
	if e != nil && announce && errors.Is(e, engine.ErrPairingRequired) {
		a.mu.Lock()
		name := address
		a.service.Mu.Lock()
		for _, peer := range a.service.Peers {
			if peer.Address == client.Address {
				name = peer.Name
				break
			}
		}
		a.service.Mu.Unlock()
		a.pairing = &Pairing{ID: engine.ID(), Address: client.Address, Name: name}
		a.mu.Unlock()
		a.changed()
	}
	if e != nil {
		client.Close()
		return e
	}
	if info.ID == a.cfg.ID {
		client.Close()
		return fmt.Errorf("请选择另一台设备")
	}
	a.disconnect(true)
	a.mu.Lock()
	a.client = client
	a.pairing = nil
	a.peer = &info
	a.address = client.Address
	a.session = session
	a.lastSeen = time.Now()
	a.generation++
	a.preview = nil
	a.scanKey = ""
	a.service.Mu.Lock()
	host, portText, _ := net.SplitHostPort(client.Address)
	port, _ := strconv.Atoi(portText)
	p := a.service.Peers[info.ID]
	p.ID = info.ID
	p.Name = info.Name
	p.Host = host
	p.Port = port
	p.Address = client.Address
	p.Seen = engine.Now()
	p.ConnectionSeen = engine.Now()
	p.Session = session
	p.Connected = true
	p.Verified = true
	a.service.Peers[info.ID] = p
	a.cfg.DeviceNames[client.Address] = info.Name
	a.cfg.DeviceIDs[client.Address] = info.ID
	for i, value := range a.cfg.Favorites {
		if value == client.Address {
			a.cfg.Favorites[i] = "id:" + info.ID
		}
	}
	found := false
	for _, p := range a.cfg.Peers {
		if p == client.Address {
			found = true
		}
	}
	if !found {
		a.cfg.Peers = append(a.cfg.Peers, client.Address)
	}
	a.save()
	a.service.Mu.Unlock()
	a.message = "已连接 " + info.Name
	a.mu.Unlock()
	a.changed()
	return nil
}
func (a *App) disconnect(notify bool) {
	a.mu.Lock()
	client, session := a.client, a.session
	a.client = nil
	a.peer = nil
	a.session = ""
	a.preview = nil
	a.scanKey = ""
	a.generation++
	a.mu.Unlock()
	if client != nil && notify {
		identity := a.identity(session, false, false)
		go func() {
			ctx, cn := context.WithTimeout(context.Background(), 3*time.Second)
			defer cn()
			client.Call(ctx, "GET", "/info", identity, nil, "")
			client.Close()
		}()
	}
	a.changed()
}
func (a *App) heartbeat(ctx context.Context) {
	ticker := time.NewTicker(4 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			a.mu.Lock()
			client, session, generation := a.client, a.session, a.generation
			a.mu.Unlock()
			if client == nil {
				continue
			}
			probe := engine.NewClient(client.Address, a.cfg.Code)
			probe.Fingerprint = client.Pin()
			q, cn := context.WithTimeout(ctx, 3*time.Second)
			info, e := probe.Connect(q, a.identity(session, false, true))
			cn()
			probe.Close()
			a.mu.Lock()
			disconnect := false
			if a.generation == generation {
				if e == nil {
					a.lastSeen = time.Now()
					a.peer = &info
					a.service.Mu.Lock()
					p := a.service.Peers[info.ID]
					p.Seen = engine.Now()
					p.ConnectionSeen = engine.Now()
					p.Connected = true
					a.service.Peers[info.ID] = p
					a.service.Mu.Unlock()
					a.changed()
				} else {
					disconnect = time.Since(a.lastSeen) > 12*time.Second
				}
			}
			a.mu.Unlock()
			if disconnect {
				a.disconnect(false)
				a.Log("连接已断开")
			}
		}
	}
}
func (a *App) relay(ctx context.Context, client *engine.Client, phase string, share bool, taskIDs ...string) (engine.Reporter, func()) {
	task := engine.ID()
	if len(taskIDs) > 0 {
		task = taskIDs[0]
	}
	mu := sync.Mutex{}
	latest := engine.Progress{TaskID: task, Phase: phase}
	relayCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	started := time.Now()
	go func() {
		defer close(done)
		peer := engine.NewClient(client.Address, a.cfg.Code)
		peer.Fingerprint = client.Pin()
		defer peer.Close()
		lastRemote := float64(0)
		ticker := time.NewTicker(500 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-relayCtx.Done():
				if share {
					q, cn := context.WithTimeout(context.Background(), 2*time.Second)
					peer.Call(q, "POST", "/progress", engine.Progress{TaskID: task, Phase: "idle"}, nil, "")
					cn()
				}
				return
			case <-ticker.C:
				peer.BindTransferPaths(client.CurrentTransferPaths())
				if !client.Info.Capabilities["phase_progress"] {
					continue
				}
				mu.Lock()
				value := latest
				mu.Unlock()
				q, cn := context.WithTimeout(relayCtx, 2*time.Second)
				if share && engine.ShareableProgress(value.Phase) {
					peer.Call(q, "POST", "/progress", value, nil, "")
				}
				var remote engine.Progress
				if peer.Call(q, "GET", "/progress?task="+url.QueryEscape(task), nil, &remote, "") == nil && engine.ShareableProgress(remote.Phase) && remote.Updated > lastRemote && remote.Age <= time.Since(started).Seconds()+2 {
					lastRemote = remote.Updated
					a.report(remote)
				}
				cn()
			}
		}
	}()
	report := func(p engine.Progress) { p.TaskID = task; mu.Lock(); latest = p; mu.Unlock(); a.report(p) }
	return report, func() {
		cancel()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
		}
	}
}
func (a *App) Pick(kind string) (string, error) {
	if a.ctx == nil {
		return "", fmt.Errorf("请从桌面打开网页版以选择文件")
	}
	if kind == "file" {
		return wr.OpenFileDialog(a.ctx, wr.OpenDialogOptions{Title: "选择文件"})
	}
	return wr.OpenDirectoryDialog(a.ctx, wr.OpenDialogOptions{Title: "选择文件夹", CanCreateDirectories: true})
}

type Command struct {
	Campus        *campus.Command `json:"campus,omitempty"`
	AuthorizeSync bool            `json:"authorize_sync"`
	Action        string          `json:"action"`
	Address       string          `json:"address"`
	ID            string          `json:"id"`
	Kind          string          `json:"kind"`
	Project       string          `json:"project"`
	Remote        string          `json:"remote"`
	Direction     string          `json:"direction"`
	Mirror        bool            `json:"mirror"`
	Selections    []string        `json:"selections"`
	Reuse         bool            `json:"reuse"`
	Path          string          `json:"path"`
	Name          string          `json:"name"`
	Code          string          `json:"code"`
	Parallel      int             `json:"parallel"`
	BackupEnabled bool            `json:"backup_enabled"`
	FullCheck     bool            `json:"full_check"`
	Port          int             `json:"port"`
	Rules         []string        `json:"rules"`
	AutoCheck     bool            `json:"auto_check"`
	AutoDownload  bool            `json:"auto_download"`
}

func (a *App) Action(cmd Command) error {
	switch cmd.Action {
	case "network":
		if cmd.Campus == nil {
			return fmt.Errorf("网络操作无效")
		}
		err := a.networkAuth.Action(*cmd.Campus)
		a.changed()
		return err
	case "revoke-sync-authorization":
		err := a.service.RevokeSyncAuthorization(cmd.ID)
		a.changed()
		return err
	case "check-updates":
		go func() { _ = a.updates.Check(a.task) }()
		return nil
	case "download-update":
		return a.updates.Download(a.task)
	case "cancel-update":
		a.updates.Cancel()
		return nil
	case "update-preferences":
		if err := a.updates.SetPreferences(updater.Preferences{AutoCheck: cmd.AutoCheck, AutoDownload: cmd.AutoDownload}); err != nil {
			return err
		}
		if cmd.AutoCheck {
			go func() { _ = a.updates.Check(a.task) }()
		}
		if cmd.AutoDownload {
			view := a.updates.View()
			if view.Available && !view.Downloaded {
				return a.updates.Download(a.task)
			}
		}
		return nil
	case "install-update":
		for _, session := range a.terminals.Local().Sessions {
			if session.State == "running" {
				return fmt.Errorf("请先结束本机托管的终端再安装更新")
			}
		}
		if err := a.idle(); err != nil {
			return err
		}
		path, sha, err := a.updates.ReadyInfo()
		if err != nil {
			return err
		}
		if err := updater.LaunchInstall(path, sha, a.data, os.Getpid()); err != nil {
			return err
		}
		if a.ctx != nil {
			wr.Quit(a.ctx)
		} else {
			a.stop()
		}
		return nil
	case "cancel":
		a.mu.Lock()
		if a.cancel != nil {
			a.cancel()
		}
		a.mu.Unlock()
		a.service.Mu.Lock()
		ids := []string{}
		for id, j := range a.service.Jobs {
			if j.State == "checking" || j.State == "transferring" || j.State == "applying" || j.State == "approved" || j.State == "paused" {
				ids = append(ids, id)
			}
		}
		a.service.Mu.Unlock()
		for _, id := range ids {
			a.service.Cancel(id, false)
		}
		return nil
	case "reject", "cancel-job":
		a.service.Cancel(cmd.ID, cmd.Action == "reject")
		return nil
	case "pause-job", "resume-job":
		pause := cmd.Action == "pause-job"
		if err := a.service.SetPaused(cmd.ID, a.cfg.ID, "", pause); err != nil {
			return err
		}
		return nil
	case "pause-transfer", "resume-transfer":
		a.mu.Lock()
		id, client, control, grant := a.transferID, a.client, a.transferCtl, a.transferGrant
		a.mu.Unlock()
		if id == "" || client == nil || control == nil || grant == "" {
			return fmt.Errorf("当前没有可控制的传输")
		}
		pause := cmd.Action == "pause-transfer"
		route := "/resume"
		if pause {
			route = "/pause"
		}
		q, cn := context.WithTimeout(context.Background(), 8*time.Second)
		err := client.Call(q, "POST", "/jobs/"+id+route, nil, nil, grant)
		cn()
		if err != nil {
			return err
		}
		if pause {
			err = control.Pause(a.cfg.ID)
		} else {
			err = control.Resume(a.cfg.ID)
		}
		if err != nil {
			return err
		}
		a.mu.Lock()
		if view, ok := a.outgoing[id]; ok {
			if pause {
				view.State = "paused"
				view.PausedBy = a.cfg.ID
				view.CanResume = true
			} else {
				view.State = "transferring"
				view.PausedBy = ""
				view.CanResume = false
			}
			a.outgoing[id] = view
		}
		a.mu.Unlock()
		a.changed()
		return nil
	case "cancel-transfer":
		a.mu.Lock()
		cancel := a.cancel
		a.mu.Unlock()
		if cancel == nil {
			return fmt.Errorf("当前没有进行中的传输")
		}
		cancel()
		return nil
	case "cancel-pairing":
		a.mu.Lock()
		a.pairing = nil
		if !a.busy {
			a.errorText = ""
		}
		a.mu.Unlock()
		a.changed()
		return nil
	case "pair-connect":
		if err := a.idle(); err != nil {
			return err
		}
		return a.background("正在配对设备", func(ctx context.Context) error { return a.pairConnect(ctx, cmd) })
	case "connect":
		return a.background("正在连接设备", func(ctx context.Context) error { return a.connect(ctx, cmd.Address, true, "") })
	case "disconnect":
		a.mu.Lock()
		busy := a.busy
		a.mu.Unlock()
		if busy {
			return fmt.Errorf("请先结束当前任务")
		}
		a.disconnect(true)
		return nil
	case "prepare":
		return a.background("正在检查文件", func(ctx context.Context) error { return a.prepare(ctx, cmd) })
	case "send":
		return a.background("正在申请批准", func(ctx context.Context) error { return a.submit(ctx, cmd.ID) })
	case "approve":
		if _, loaded := a.approvals.LoadOrStore(cmd.ID, true); loaded {
			return nil
		}
		approve := func() error {
			a.service.Mu.Lock()
			j := a.service.Jobs[cmd.ID]
			a.service.Mu.Unlock()
			if j == nil {
				return fmt.Errorf("申请不存在")
			}
			dest := cmd.Path
			if j.Req.Kind != "project" && dest == "" {
				var e error
				a.approvalPicker.Lock()
				dest, e = a.Pick("directory")
				a.approvalPicker.Unlock()
				if e != nil {
					return e
				}
				if dest == "" {
					return nil
				}
			}
			if dest != "" && a.overlapsData(dest) {
				return fmt.Errorf("请选择软件数据目录以外的位置")
			}
			if cmd.AuthorizeSync {
				if err := a.service.AuthorizeSync(cmd.ID); err != nil {
					return err
				}
			}
			return a.service.Approve(cmd.ID, dest)
		}
		go func() {
			defer a.approvals.Delete(cmd.ID)
			if err := approve(); err != nil {
				a.Log(err.Error())
				a.mu.Lock()
				a.errorText = err.Error()
				a.mu.Unlock()
			}
			a.changed()
		}()
		return nil
	case "add-project":
		return a.background("选择项目文件夹", func(ctx context.Context) error {
			selected := cmd.Path
			if selected == "" {
				var e error
				selected, e = a.Pick("directory")
				if e != nil {
					return e
				}
			}
			if selected == "" {
				return nil
			}
			abs, e := filepath.Abs(selected)
			if e != nil {
				return e
			}
			if a.overlapsData(abs) {
				return fmt.Errorf("项目不能包含软件数据目录")
			}
			if e := engine.ValidateRoot(abs); e != nil {
				return e
			}
			info, e := os.Stat(abs)
			if e != nil || !info.IsDir() {
				return fmt.Errorf("项目路径无效")
			}
			a.service.Mu.Lock()
			defer a.service.Mu.Unlock()
			for _, p := range a.cfg.Projects {
				if engine.SameRoot(p.Path, abs) {
					return fmt.Errorf("该项目已添加")
				}
			}
			a.cfg.Projects[engine.ID()] = engine.Project{Name: filepath.Base(abs), Path: abs, Excludes: []string{}}
			return a.save()
		})
	case "favorite":
		a.service.Mu.Lock()
		key := cmd.Address
		for _, p := range a.service.Peers {
			if p.Address == cmd.Address {
				key = "id:" + p.ID
			}
		}
		remove := false
		out := []string{}
		for _, v := range a.cfg.Favorites {
			if v == key || v == cmd.Address {
				remove = true
			} else {
				out = append(out, v)
			}
		}
		if !remove {
			out = append(out, key)
		}
		a.cfg.Favorites = out
		e := a.save()
		a.service.Mu.Unlock()
		a.changed()
		return e
	case "clear-logs":
		// Log cleanup is a small local operation and is safe during transfers;
		// Log and cleanup serialize through diskMu.
		return a.manage(context.Background(), cmd)
	case "settings", "remove-project", "project-settings", "clear-backups", "restore", "reset-data":
		if e := a.idle(); e != nil {
			return e
		}
		return a.background("正在处理", func(ctx context.Context) error { return a.manage(ctx, cmd) })
	case "quit":
		if e := a.idle(); e != nil {
			return e
		}
		if a.ctx != nil {
			wr.Quit(a.ctx)
		} else {
			a.stop()
		}
		return nil
	case "copy-code":
		if a.ctx == nil {
			return fmt.Errorf("复制失败，请手动复制")
		}
		return wr.ClipboardSetText(a.ctx, a.cfg.Code)
	case "open-browser":
		return a.OpenBrowser()
	}
	return fmt.Errorf("操作无效")
}
func (a *App) idle() error {
	a.mu.Lock()
	busy := a.busy
	a.mu.Unlock()
	if busy {
		return fmt.Errorf("当前任务尚未结束")
	}
	a.service.Mu.Lock()
	defer a.service.Mu.Unlock()
	if len(a.service.Locks) > 0 {
		return fmt.Errorf("项目正在使用")
	}
	for _, j := range a.service.Jobs {
		if !engine.Terminal(j.State) {
			return fmt.Errorf("请先处理待审批申请")
		}
	}
	return nil
}
func (a *App) manage(ctx context.Context, cmd Command) error {
	switch cmd.Action {
	case "settings":
		if strings.TrimSpace(cmd.Name) == "" || len([]rune(cmd.Name)) > 80 || len(cmd.Code) < 16 || len(cmd.Code) > 128 || cmd.Parallel < 1 || cmd.Parallel > 16 {
			return fmt.Errorf("设置无效")
		}
		port := cmd.Port
		if port == 0 {
			port = a.cfg.Port
		}
		if port < 1024 || port > 65535 {
			return fmt.Errorf("端口无效")
		}
		old := a.cfg
		restart := strings.TrimSpace(cmd.Code) != old.Code || port != old.Port
		if restart {
			a.disconnect(true)
			a.service.Close()
		}
		a.service.Mu.Lock()
		a.cfg.Name = strings.TrimSpace(cmd.Name)
		a.cfg.Code = strings.TrimSpace(cmd.Code)
		a.cfg.Parallel = cmd.Parallel
		a.cfg.FullCheck = cmd.FullCheck
		a.cfg.BackupEnabled = cmd.BackupEnabled
		a.cfg.Port = port
		a.cfg.Custom = true
		a.service.Mu.Unlock()
		if restart {
			replacement, err := engine.NewService(a.data, &a.cfg, a.cache, port, !a.args.NoDiscovery, a.onEngine)
			if err != nil {
				a.cfg = old
				restored, recovery := engine.NewService(a.data, &a.cfg, a.cache, old.Port, !a.args.NoDiscovery, a.onEngine)
				if recovery != nil {
					return fmt.Errorf("保存失败，重启软件后重试：%w", recovery)
				}
				restored.Legacy = a.legacy
				restored.SetTerminal(a.terminals)
				a.mu.Lock()
				a.service = restored
				a.mu.Unlock()
				return fmt.Errorf("端口不可用，已保留原设置：%w", err)
			}
			replacement.Legacy = a.legacy
			replacement.SetTerminal(a.terminals)
			a.mu.Lock()
			a.service = replacement
			a.mu.Unlock()
		}
		if err := a.save(); err != nil {
			return err
		}

	case "remove-project":
		a.service.Mu.Lock()
		delete(a.cfg.Projects, cmd.ID)
		for key, g := range a.cfg.SyncAuthorizations {
			if g.Project == cmd.ID {
				delete(a.cfg.SyncAuthorizations, key)
			}
		}
		e := a.save()
		a.service.Mu.Unlock()
		if e != nil {
			return e
		}
	case "project-settings":
		rules, e := engine.MergeRules(cmd.Rules)
		if e != nil {
			return e
		}
		a.service.Mu.Lock()
		p, ok := a.cfg.Projects[cmd.ID]
		if !ok {
			a.service.Mu.Unlock()
			return fmt.Errorf("项目不存在")
		}
		p.Excludes = rules
		if cmd.Name != "" {
			p.Name = strings.TrimSpace(cmd.Name)
		}
		a.cfg.Projects[cmd.ID] = p
		e = a.save()
		a.service.Mu.Unlock()
		if e != nil {
			return e
		}
	case "clear-backups":
		root := ""
		if cmd.Project != "" {
			p, ok := a.cfg.Projects[cmd.Project]
			if !ok {
				return fmt.Errorf("项目已移除")
			}
			root = p.Path
		}
		if e := engine.CleanBackups(a.data, root); e != nil {
			return e
		}
		if a.legacy != "" {
			return engine.CleanBackups(a.legacy, root)
		}
		return nil
	case "clear-logs":
		a.diskMu.Lock()
		for _, base := range []string{a.data, a.legacy} {
			if base == "" {
				continue
			}
			for _, suffix := range []string{"activity.log", "activity.log.1"} {
				if err := os.Remove(filepath.Join(base, suffix)); err != nil && !os.IsNotExist(err) {
					a.diskMu.Unlock()
					return err
				}
			}
		}
		a.mu.Lock()
		a.logs = []string{}
		a.mu.Unlock()
		a.diskMu.Unlock()
		a.changed()
		return nil
	case "restore":
		a.mu.Lock()
		records := append([]engine.BackupRecord{}, a.history...)
		a.mu.Unlock()
		for _, b := range records {
			if b.ID == cmd.ID {
				_, e := engine.Restore(ctx, b.Record, false, a.report)
				return e
			}
		}
		return fmt.Errorf("备份不存在")
	case "reset-data":
		if e := a.networkAuth.RemoveSchedule(); e != nil {
			return e
		}
		if e := validDataRoot(a.data); e != nil {
			return e
		}
		a.terminals.Close()
		a.disconnect(true)
		a.service.Close()
		a.cache.Close()
		entries, e := os.ReadDir(a.data)
		if e != nil {
			return e
		}
		for _, entry := range entries {
			if e = os.RemoveAll(filepath.Join(a.data, entry.Name())); e != nil {
				return e
			}
		}
		cfg, e := engine.LoadConfig(a.data, "")
		if e != nil {
			return e
		}
		if a.args.Port != 0 {
			cfg.Port = a.args.Port
		}
		cache, e := engine.OpenCache(a.data)
		if e != nil {
			return e
		}
		s, e := engine.NewService(a.data, &cfg, cache, cfg.Port, !a.args.NoDiscovery, a.onEngine)
		if e != nil {
			cache.Close()
			return e
		}
		a.mu.Lock()
		a.cfg = cfg
		s.Config = &a.cfg
		a.cache = cache
		a.service = s
		s.Legacy = a.legacy
		a.outgoing = map[string]engine.JobView{}
		a.history = nil
		a.logs = []string{}
		a.preview = nil
		a.scanKey = ""
		a.mu.Unlock()
		if e := a.initTerminals(); e != nil {
			return e
		}
		a.networkAuth.Reload()
	}
	a.mu.Lock()
	a.preview = nil
	a.scanKey = ""
	a.mu.Unlock()
	return nil
}
func (a *App) prepare(ctx context.Context, cmd Command) error {
	a.mu.Lock()
	client, peer := a.client, a.peer
	a.mu.Unlock()
	if client == nil || peer == nil {
		return fmt.Errorf("请先连接设备")
	}
	report, finish := a.relay(ctx, client, "walk", false)
	defer finish()
	kind := cmd.Kind
	if kind == "" {
		kind = "project"
	}
	direction := cmd.Direction
	if direction == "" {
		direction = "push"
	}
	if direction != "push" && direction != "pull" {
		return fmt.Errorf("同步方向无效")
	}
	p := &Preview{ID: engine.ID(), Kind: kind, PID: cmd.Project, RID: cmd.Remote, Direction: direction, Client: client}
	var source, target engine.Manifest
	var e error
	warnings := []string{}
	if kind == "file" || kind == "directory" {
		selected := cmd.Path
		if selected == "" {
			selected, e = a.Pick(kind)
			if e != nil {
				return e
			}
		}
		if selected == "" {
			return nil
		}
		selected, e = filepath.Abs(selected)
		if e != nil {
			return e
		}
		if a.overlapsData(selected) {
			return fmt.Errorf("请选择软件数据目录以外的内容")
		}
		name := filepath.Base(selected)
		if _, e = engine.Relative(name); e != nil {
			return e
		}
		p.SourcePath = selected
		p.Name = name
		p.Project = engine.Project{Path: filepath.Dir(selected), Excludes: []string{}}
		p.Direction = "push"
		p.PID = ""
		p.RID = ""
		if kind == "file" {
			fi, e := os.Stat(selected)
			if e != nil {
				return e
			}
			entry := engine.Entry{Kind: "file", Size: fi.Size(), MTime: fi.ModTime().UnixNano()}
			if !client.Info.Capabilities["fast_send"] {
				hash, e := engine.Hash(ctx, selected)
				if e != nil {
					return e
				}
				entry.SHA = engine.HashPtr(hash)
			}
			source = engine.Manifest{name: entry}
		} else {
			children, skipped, e := engine.Scan(ctx, selected, nil, client.Info.Capabilities["fast_send"], a.cfg.Parallel, a.cache, report)
			if e != nil {
				return e
			}
			warnings = skipped
			source = engine.Manifest{name: engine.Entry{Kind: "dir"}}
			for path, v := range children {
				source[name+"/"+path] = v
			}
		}
		target = engine.Manifest{}
		cmd.Selections = []string{name}
		cmd.Mirror = false
	} else {
		a.service.Mu.Lock()
		project, ok := a.cfg.Projects[cmd.Project]
		a.service.Mu.Unlock()
		if !ok {
			return fmt.Errorf("请选择本机项目")
		}
		var remote *engine.RemoteProject
		for i := range peer.Projects {
			if peer.Projects[i].ID == cmd.Remote {
				remote = &peer.Projects[i]
			}
		}
		if remote == nil {
			return fmt.Errorf("请选择对端项目")
		}
		if e := a.service.RecoveryError(project.Path); e != nil {
			return e
		}
		a.service.Mu.Lock()
		mapping := a.cfg.Mappings[peer.ID]
		if mapping == nil {
			mapping = map[string]string{}
		}
		mapping[cmd.Project] = cmd.Remote
		a.cfg.Mappings[peer.ID] = mapping
		a.save()
		a.service.Mu.Unlock()
		rules, e := engine.MergeRules(project.Excludes, remote.Excludes)
		if e != nil {
			return e
		}
		project.Excludes = rules
		p.Project = project
		p.Name = project.Name
		quick := !a.cfg.FullCheck && client.Info.Capabilities["quick_sync"]
		key := fmt.Sprintf("%s|%s|%s|%t", cmd.Project, cmd.Remote, client.Address, quick)
		a.mu.Lock()
		cached := cmd.Reuse && a.scanKey == key && a.local != nil && a.remote != nil
		local, remoteM := a.local, a.remote
		a.mu.Unlock()
		if !cached {
			var wg sync.WaitGroup
			wg.Add(2)
			var le, re error
			go func() {
				defer wg.Done()
				local, warnings, le = engine.Scan(ctx, project.Path, rules, quick, a.cfg.Parallel, a.cache, func(p engine.Progress) {
					if p.Phase == "complete" {
						p.Phase = "peer-wait"
					}
					report(p)
				})
			}()
			go func() { defer wg.Done(); remoteM, _, re = client.ManifestMode(ctx, cmd.Remote, rules, quick) }()
			wg.Wait()
			if le != nil {
				return le
			}
			if re != nil {
				return re
			}
			a.mu.Lock()
			a.scanKey = key
			a.local = local
			a.remote = remoteM
			a.mu.Unlock()
		}
		source, target = local, remoteM
		if direction == "pull" {
			source, target = target, source
		}
		if len(cmd.Selections) == 0 {
			cmd.Selections = []string{""}
		}
	}
	quickPlan := p.Kind != "file" && p.Kind != "directory" && !a.cfg.FullCheck && client.Info.Capabilities["quick_sync"]
	plan, e := engine.BuildPlanMode(source, target, cmd.Selections, cmd.Mirror, quickPlan)
	if e != nil {
		return e
	}
	p.Plan = plan
	p.Metrics = engine.Summary(plan)
	rows := map[string]FileRow{}
	folderCounts := map[string]int{}
	for _, action := range plan.Actions {
		size := int64(0)
		kind := "file"
		if action.After != nil {
			size = action.After.Size
			kind = action.After.Kind
		} else if action.Before != nil {
			kind = action.Before.Kind
		}
		depth := strings.Count(action.Path, "/") + 1
		rows[action.Path] = FileRow{Path: action.Path, Op: action.Op, Size: size, Kind: kind, Depth: depth}
		if kind == "dir" {
			folderCounts[action.Path]++
		}
		for parent := path.Dir(action.Path); parent != "."; parent = path.Dir(parent) {
			folderCounts[parent]++
			if _, exists := rows[parent]; !exists {
				rows[parent] = FileRow{Path: parent, Op: "scope", Kind: "dir", Depth: strings.Count(parent, "/") + 1}
			}
		}
	}
	for folder, count := range folderCounts {
		row := rows[folder]
		row.Count = count
		rows[folder] = row
	}
	for _, row := range rows {
		p.Rows = append(p.Rows, row)
	}
	// Use a low separator sort key so each directory stays before its descendants.
	keys := make(map[string]string, len(p.Rows))
	for _, row := range p.Rows {
		keys[row.Path] = strings.ReplaceAll(row.Path, "/", "\x00")
	}
	sort.Slice(p.Rows, func(i, j int) bool { return keys[p.Rows[i].Path] < keys[p.Rows[j].Path] })
	a.mu.Lock()
	a.preview = p
	a.message = "请确认传输内容"
	if len(plan.Actions) == 0 {
		a.message = "所选内容已同步"
	}
	a.mu.Unlock()
	for _, name := range warnings {
		a.Log("已跳过 Windows 保留名称：" + name)
	}
	a.changed()
	return nil
}
func (a *App) Files(id string, page int) map[string]any {
	if page < 0 {
		page = 0
	}
	a.mu.Lock()
	p := a.preview
	if p != nil && p.ID == id {
		start := min(page*100, len(p.Rows))
		end := min(start+100, len(p.Rows))
		rows := append([]FileRow{}, p.Rows[start:end]...)
		a.mu.Unlock()
		return map[string]any{"rows": rows, "total": len(p.Rows)}
	}
	a.mu.Unlock()
	a.service.Mu.Lock()
	defer a.service.Mu.Unlock()
	j := a.service.Jobs[id]
	if j == nil {
		return map[string]any{"rows": []FileRow{}, "total": 0}
	}
	start := min(page*100, len(j.Req.Plan.Actions))
	end := min(start+100, len(j.Req.Plan.Actions))
	rows := []FileRow{}
	for _, v := range j.Req.Plan.Actions[start:end] {
		size := int64(0)
		if v.After != nil {
			size = v.After.Size
		}
		kind := "file"
		if v.After != nil {
			kind = v.After.Kind
		} else if v.Before != nil {
			kind = v.Before.Kind
		}
		rows = append(rows, FileRow{Path: v.Path, Op: v.Op, Size: size, Kind: kind})
	}
	return map[string]any{"rows": rows, "total": len(j.Req.Plan.Actions)}
}
func (a *App) submit(ctx context.Context, id string) error {
	a.mu.Lock()
	p := a.preview
	if p == nil || p.ID != id || p.Client != a.client {
		a.mu.Unlock()
		return fmt.Errorf("预览已失效，请重新检查")
	}
	a.mu.Unlock()
	if len(p.Plan.Actions) == 0 {
		return fmt.Errorf("无需同步")
	}
	requestID := engine.ID()
	report, finish := a.relay(ctx, p.Client, "request", true, requestID)
	defer finish()
	a.service.Mu.Lock()
	locks := append([]string{p.PID}, a.service.PathLocks(p.Project.Path, "")...)
	if p.SourcePath != "" {
		locks = a.service.PathLocks(p.Project.Path, filepath.Base(p.SourcePath))
	}
	for _, key := range locks {
		if a.service.PathLocked(key) {
			a.service.Mu.Unlock()
			return fmt.Errorf("项目正在使用")
		}
	}
	for _, key := range locks {
		a.service.Locks[key] = true
	}
	a.service.Mu.Unlock()
	defer func() {
		a.service.Mu.Lock()
		for _, key := range locks {
			delete(a.service.Locks, key)
		}
		a.service.Mu.Unlock()
	}()
	req := engine.Request{Kind: "project", Direction: p.Direction, Project: p.RID, Requester: a.cfg.Name, RequesterID: a.cfg.ID, RequestID: requestID, Plan: p.Plan, Excludes: p.Project.Excludes}
	if p.Kind != "file" && p.Kind != "directory" && p.Client.Info.Capabilities["auto_approval"] {
		a.mu.Lock()
		vault := a.terminalVault
		a.mu.Unlock()
		if vault == nil {
			vault, _ = terminal.OpenVault(a.data)
		}
		if vault != nil {
			req.AutoToken, _ = vault.Get("sync:" + p.Client.Pin())
		}
	}
	if p.Kind == "file" {
		req.Kind = "single-file"
		req.Filename = p.Name
		req.Fast = p.Client.Info.Capabilities["fast_send"]
	} else if p.Kind == "directory" {
		req.Kind = "single-directory"
		req.Directory = p.Name
		req.Fast = p.Client.Info.Capabilities["fast_send"]
	}
	var response struct {
		ID string `json:"id"`
	}
	var e error
	for i := 0; i < 3; i++ {
		e = p.Client.Call(ctx, "POST", "/jobs", req, &response, "")
		if e == nil {
			break
		}
		if ctx.Err() != nil {
			return engine.ErrCancelled
		}
		time.Sleep(time.Duration(i+1) * 250 * time.Millisecond)
	}
	if e != nil {
		return e
	}
	out := engine.JobView{ID: response.ID, Name: p.Name, Kind: req.Kind, Direction: p.Direction, Requester: a.cfg.Name, Created: engine.Now(), Summary: p.Metrics, State: "waiting", Outgoing: true}
	transferCtl := engine.NewTransferControl()
	a.mu.Lock()
	a.outgoing[out.ID] = out
	a.transferID = out.ID
	a.transferCtl = transferCtl
	a.transferGrant = ""
	a.mu.Unlock()
	a.changed()
	failed := true
	cancelled := false
	defer func() {
		a.mu.Lock()
		out.State = "complete"
		out.Message = "已完成"
		if failed {
			if cancelled || ctx.Err() != nil || errors.Is(ctx.Err(), context.Canceled) {
				out.State = "cancelled"
				out.Message = "已取消"
			} else {
				out.State = "failed"
				out.Message = "传输未完成"
			}
		}
		a.outgoing[out.ID] = out
		if a.transferID == out.ID {
			a.transferID = ""
			a.transferCtl = nil
			a.transferGrant = ""
		}
		saved := map[string]engine.JobView{}
		for id, v := range a.outgoing {
			if engine.Terminal(v.State) {
				saved[id] = v
			}
		}
		a.mu.Unlock()
		a.diskMu.Lock()
		engine.AtomicJSON(filepath.Join(a.data, "outgoing.json"), saved)
		a.diskMu.Unlock()
		a.changed()
		if failed {
			q, cn := context.WithTimeout(context.Background(), 5*time.Second)
			defer cn()
			p.Client.Call(q, "POST", "/jobs/"+response.ID+"/cancel", nil, nil, "")
		}
	}()
	report(engine.Progress{Phase: "approval"})
	deadline := time.Now().Add(610 * time.Second)
	var state engine.Status
	for time.Now().Before(deadline) {
		if e = engine.ContextError(ctx); e != nil {
			return e
		}
		if e = p.Client.Call(ctx, "GET", "/jobs/"+response.ID, nil, &state, ""); e != nil {
			return e
		}
		if state.State == "approved" || state.State == "paused" {
			break
		}
		if engine.Terminal(state.State) {
			return fmt.Errorf("%s", state.Message)
		}
		select {
		case <-ctx.Done():
			return engine.ErrCancelled
		case <-time.After(time.Second):
		}
	}
	if state.State != "approved" && state.State != "paused" {
		return fmt.Errorf("等待对端批准超时")
	}
	out.State = "approved"
	out.Message = "对方已批准"
	a.mu.Lock()
	a.outgoing[out.ID] = out
	a.transferGrant = state.Grant
	transferCtl.Observe(state.PausedBy)
	a.mu.Unlock()
	a.changed()
	plan := p.Plan
	if p.Kind == "directory" && len(state.Skip) > 0 {
		skipped := map[string]bool{}
		for _, path := range state.Skip {
			skipped[path] = true
		}
		actions := []engine.Action{}
		for _, v := range plan.Actions {
			if v.Op != "copy" || !skipped[v.Path] {
				actions = append(actions, v)
			}
		}
		plan.Actions = actions
	}
	out.State = "transferring"
	out.Message = "正在传输"
	a.mu.Lock()
	a.outgoing[out.ID] = out
	a.mu.Unlock()
	a.changed()
	result, e := engine.TransferControlled(ctx, p.Client, response.ID, p.Project.Path, a.data, plan, p.Direction, state.Grant, p.Project.Excludes, a.cfg.Parallel, a.cache, transferCtl, report, engine.TransferOptions{BackupEnabled: a.cfg.BackupEnabled})
	if e != nil {
		cancelled = errors.Is(e, engine.ErrCancelled)
		return e
	}
	failed = false
	a.mu.Lock()
	a.message = result.Message
	a.preview = nil
	a.scanKey = ""
	a.mu.Unlock()
	return nil
}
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
	busy := a.busy
	a.mu.Unlock()
	a.service.Mu.Lock()
	pending := []string{}
	for id, j := range a.service.Jobs {
		if !engine.Terminal(j.State) {
			pending = append(pending, id)
		}
	}
	a.service.Mu.Unlock()
	terminalRunning := false
	for _, session := range a.terminals.Local().Sessions {
		if session.State == "running" {
			terminalRunning = true
			break
		}
	}
	if !busy && len(pending) == 0 && !terminalRunning {
		return false
	}
	message := "取消当前任务并关闭"
	if terminalRunning {
		message = "关闭会停止本机托管的终端和训练"
	}
	choice, err := wr.MessageDialog(ctx, wr.MessageDialogOptions{Type: wr.QuestionDialog, Title: "关闭软件", Message: message, Buttons: []string{"Yes", "No"}, DefaultButton: "No", CancelButton: "No"})
	if err != nil || choice != "Yes" {
		return true
	}
	a.mu.Lock()
	if a.cancel != nil {
		a.cancel()
	}
	a.mu.Unlock()
	for _, id := range pending {
		a.service.Cancel(id, false)
	}
	a.Log("正在取消任务")
	go func() {
		ticker := time.NewTicker(100 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-a.task.Done():
				return
			case <-ticker.C:
				if a.idle() == nil {
					wr.Quit(ctx)
					return
				}
			}
		}
	}()
	return true
}

func (a *App) shutdown(ctx context.Context) {
	a.closeTerminalConnection()
	a.terminals.Close()
	a.disconnect(true)
	a.stop()
	if a.control != nil {
		a.control.Close()
	}
	a.service.Close()
	a.cache.Close()
}
func (a *App) Address() string { return net.JoinHostPort("127.0.0.1", strconv.Itoa(a.service.Port())) }

func validDataRoot(data string) error {
	abs, e := filepath.Abs(data)
	if e != nil {
		return e
	}
	home, _ := os.UserHomeDir()
	cwd, _ := os.Getwd()
	protected := []string{filepath.VolumeName(abs) + string(os.PathSeparator), home, cwd, os.Getenv("WINDIR"), os.Getenv("LOCALAPPDATA")}
	for _, p := range protected {
		if p == "" {
			continue
		}
		rel, e := filepath.Rel(abs, p)
		if e == nil && (rel == "." || rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator))) {
			return fmt.Errorf("软件数据目录与系统或工作目录重叠")
		}
	}
	return nil
}

func (a *App) disconnectGeneration(generation int) {
	a.mu.Lock()
	if a.generation == generation {
		a.client = nil
		a.peer = nil
		a.session = ""
		a.preview = nil
		a.scanKey = ""
		a.generation++
	}
	a.mu.Unlock()
	a.changed()
}

func (a *App) overlapsData(root string) bool {
	for _, data := range []string{a.data, a.legacy} {
		if data == "" {
			continue
		}
		left, _ := filepath.Abs(root)
		right, _ := filepath.Abs(data)
		left = strings.ToLower(filepath.Clean(left))
		right = strings.ToLower(filepath.Clean(right))
		if left == right || strings.HasPrefix(left, right+string(os.PathSeparator)) || strings.HasPrefix(right, left+string(os.PathSeparator)) {
			return true
		}
	}
	return false
}

func (a *App) pairConnect(ctx context.Context, cmd Command) error {
	a.mu.Lock()
	pending := a.pairing
	a.mu.Unlock()
	if pending == nil || pending.ID != cmd.ID || pending.Address != cmd.Address {
		return fmt.Errorf("请重新选择设备")
	}
	code := strings.TrimSpace(cmd.Code)
	if len(code) < 16 || len(code) > 128 {
		return fmt.Errorf("请输入完整的配对码")
	}
	// Verify possession of the entered key before changing anything on this machine.
	probe := engine.NewClient(pending.Address, code)
	defer probe.Close()
	q, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	info, err := probe.Connect(q, nil)
	if errors.Is(err, engine.ErrPairingRequired) {
		return fmt.Errorf("配对码不正确")
	}
	if err != nil {
		return err
	}
	if info.ID == a.cfg.ID {
		return fmt.Errorf("请选择另一台设备")
	}
	if err = engine.ContextError(ctx); err != nil {
		return err
	}
	oldService := a.service
	if err = oldService.BeginReconfigure(); err != nil {
		return err
	}
	defer oldService.EndReconfigure()
	a.service.Mu.Lock()
	name, parallel, port, fullCheck, backup := a.cfg.Name, a.cfg.Parallel, a.cfg.Port, a.cfg.FullCheck, a.cfg.BackupEnabled
	a.service.Mu.Unlock()
	if err = a.manage(ctx, Command{Action: "settings", Name: name, Code: code, Parallel: parallel, Port: port, FullCheck: fullCheck, BackupEnabled: backup}); err != nil {
		return err
	}
	return a.connect(ctx, pending.Address, true, "")
}
