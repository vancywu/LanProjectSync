package app

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"time"

	wr "github.com/wailsapp/wails/v2/pkg/runtime"

	"lanprojectsync/internal/campus"
	"lanprojectsync/internal/engine"
	netbirdclient "lanprojectsync/internal/netbird"
)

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

// Logs returns a snapshot of the activity log on demand. Logs are deliberately
// excluded from State because they change often and would otherwise be copied
// into every 250ms state event.
func (a *App) Logs() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make([]string, len(a.logs))
	copy(out, a.logs)
	return out
}

func (a *App) events(ctx context.Context) {
	timer := time.NewTimer(time.Hour)
	if !timer.Stop() {
		<-timer.C
	}
	defer timer.Stop()
	var timerC <-chan time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-a.notify:
			if timerC == nil {
				timer.Reset(250 * time.Millisecond)
				timerC = timer.C
			}
		case <-timerC:
			timerC = nil
			draining := true
			for draining {
				select {
				case <-a.notify:
				default:
					draining = false
				}
			}
			state := a.State()
			if a.ctx != nil && !a.silent {
				wr.EventsEmit(a.ctx, "state", state)
			}
			a.hubMu.Lock()
			if len(a.subscribers) > 0 {
				raw, _ := json.Marshal(state)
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
			p = a.trackProgress(p)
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
			if a.service != nil && p.TaskID != "" {
				a.service.Mu.Lock()
				if j, ok := a.service.Jobs[p.TaskID]; ok {
					j.Progress = p
				}
				a.service.Mu.Unlock()
			}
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
		p, ok := value.(engine.Peer)
		if !ok {
			return
		}
		a.mu.Lock()
		can := a.client == nil && !a.busy
		autoCheck := a.updates != nil && a.updates.Preferences().AutoCheck
		a.mu.Unlock()
		if can {
			a.background("正在连接设备", func(ctx context.Context) error { return a.connect(ctx, p.Address, false, p.Session) })
		}
		// The initial update check may run before LAN discovery has populated
		// peers. Re-check when a peer becomes available so a local newer
		// release gets a chance without waiting for the next daily timer.
		if autoCheck && a.updates != nil {
			go func() { _ = a.updates.Check(a.task) }()
		}
	case "peer-disconnected":
		p, ok := value.(engine.Peer)
		if !ok {
			return
		}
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
	a.mu.Lock()
	if time.Since(a.historyAt) < 2*time.Second {
		a.mu.Unlock()
		return
	}
	a.historyAt = time.Now()
	a.mu.Unlock()
	history := engine.Backups(a.data, a.legacy)
	a.mu.Lock()
	a.history = history
	a.mu.Unlock()
	a.changed()
}

func (a *App) State() map[string]any {
	var networkView campus.View
	if a.networkAuth != nil {
		networkView = a.networkAuth.View()
	}
	var netbirdView netbirdclient.View
	if a.netbird != nil {
		netbirdView = a.netbird.View()
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.service.Mu.Lock()
	defer a.service.Mu.Unlock()
	projects := []map[string]any{}
	for id, p := range a.cfg.Projects {
		projects = append(projects, map[string]any{"id": id, "name": p.Name, "path": p.Path, "excludes": p.Excludes, "file_write": p.FileWrite})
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
	ownPort := a.service.Port()
	ownAddress := fmt.Sprintf("127.0.0.1:%d", ownPort)
	for _, p := range a.service.Peers {
		if p.ID == a.cfg.ID || (p.Port == ownPort && p.Name == a.cfg.Name) {
			continue
		}
		// Unverified peers that have not been seen recently are ghosts from
		// earlier discovery sweeps; hide them so the overview only shows
		// devices that are actually reachable or already paired.
		if !p.Verified && engine.Now()-p.Seen > 30 {
			continue
		}
		p.Favorite = a.favorite(p)
		if engine.Now()-p.Seen > 12 {
			p.Connected = false
		}
		connected := false
		if _, ok := a.links[p.ID]; ok {
			connected = true
		} else {
			for _, link := range a.links {
				if link.client.Address == p.Address {
					connected = true
					break
				}
			}
		}
		p.Connected = connected
		devices = append(devices, p)
		addresses[p.Address] = true
		seenIDs[p.ID] = true
	}
	for _, addr := range a.cfg.Peers {
		if a.cfg.DeviceIDs[addr] == a.cfg.ID || addr == ownAddress {
			continue
		}
		if !addresses[addr] && !seenIDs[a.cfg.DeviceIDs[addr]] {
			name := a.cfg.DeviceNames[addr]
			if name == "" {
				name = addr
			}
			connected := false
			for _, link := range a.links {
				if link.client.Address == addr {
					connected = true
					break
				}
			}
			p := engine.Peer{Address: addr, Name: name, Connected: connected}
			p.Favorite = a.favorite(p)
			devices = append(devices, p)
		}
	}
	connections := []map[string]any{}
	for _, link := range a.links {
		connections = append(connections, map[string]any{"id": link.info.ID, "name": link.info.Name, "address": link.client.Address, "projects": link.info.Projects})
	}
	sort.Slice(connections, func(i, j int) bool {
		return fmt.Sprint(connections[i]["name"]) < fmt.Sprint(connections[j]["name"])
	})
	sort.Slice(devices, func(i, j int) bool {
		if devices[i].Favorite != devices[j].Favorite {
			return devices[i].Favorite
		}
		if devices[i].Connected != devices[j].Connected {
			return devices[i].Connected
		}
		return devices[i].Name < devices[j].Name
	})
	jobs := make([]engine.JobView, 0, len(a.service.Completed)+len(a.outgoing)+len(a.service.Jobs))
	jobs = append(jobs, a.service.Completed...)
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
		preview = PreviewView{ID: p.ID, Kind: p.Kind, Name: p.Name, Summary: p.Metrics, Count: len(p.Plan.Actions)}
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
	autoSync := a.autoViewsLocked(time.Now())
	conflicts := append([]ConflictRecord(nil), a.conflicts...)
	if len(conflicts) > 200 {
		conflicts = conflicts[len(conflicts)-200:]
	}
	if time.Since(a.retriesAt) > 5*time.Second {
		a.retries = engine.ListRetryViews(a.data)
		a.retriesAt = time.Now()
	}
	var ayakaleafView any = map[string]any{}
	if a.ayakaleaf != nil {
		ayakaleafView = a.ayakaleaf.View()
	}
	return map[string]any{"id": a.cfg.ID, "name": a.cfg.Name, "projects": projects, "devices": devices, "connections": connections, "peer": a.peer, "busy": a.busy, "receiving": receiving || a.service.Scanning > 0 || a.pending && time.Since(a.progressSeen) < 20*time.Second, "message": a.message, "error": a.errorText, "progress": a.progress, "preview": preview, "jobs": jobs, "active_job": activeJob, "backups": a.history, "conflicts": conflicts, "retries": a.retries, "auto_sync": autoSync, "parallel": a.cfg.Parallel, "full_check": a.cfg.FullCheck, "backup_enabled": a.cfg.BackupEnabled, "snapshot_enabled": a.cfg.SnapshotEnabled, "resume_enabled": a.cfg.ResumeEnabled, "code": a.cfg.Code, "fingerprint": a.service.Fingerprint, "port": a.service.Port(), "version": a.build.Version, "update": a.updates.View(), "mappings": mappings, "pairing": a.pairing, "terminal": a.terminals.Local(), "sync_authorizations": syncAuthorizations, "network_auth": networkView, "netbird": netbirdView, "snapshot": a.snapshotView(), "snapshot_available": true, "snapshot_storage": a.snapshotStorageView(), "resumes": a.resumeViews(), "file_transfer": a.fileTransferView(), "ayakaleaf": ayakaleafView, "remote_desktop_auth": a.remoteDesktopAuthView()}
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
	p = a.trackProgress(p)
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
			job.Progress = p
			a.outgoing[a.transferID] = job
		}
	}
	a.mu.Unlock()
	a.changed()
}

// trackProgress derives an ETA from per-phase timing so it works uniformly for check,
// transfer and apply, which each use different progress scales. The rate only advances
// once at least 100 ms has elapsed since the last sample, then is exponentially smoothed
// to avoid jitter on bursty updates. Call with a.mu held.
func (a *App) trackProgress(p engine.Progress) engine.Progress {
	if p.Phase != "" && p.Total > 0 {
		now := time.Now()
		if p.Phase == a.progPhase {
			dt := now.Sub(a.progLastTime).Seconds()
			if dt >= 0.1 {
				instRate := float64(p.Done-a.progLastDone) / dt
				if instRate > 0 {
					if a.progRate == 0 {
						a.progRate = instRate
					} else {
						a.progRate = 0.7*a.progRate + 0.3*instRate
					}
				}
				a.progLastTime = now
				a.progLastDone = p.Done
			}
		} else {
			a.progPhase = p.Phase
			a.progLastDone = p.Done
			a.progLastTime = now
			a.progRate = 0
		}
		if a.progRate > 0 && p.Total > p.Done {
			p.ETA = float64(p.Total-p.Done) / a.progRate
		} else {
			p.ETA = 0
		}
	} else {
		a.progPhase = ""
		a.progRate = 0
		p.ETA = 0
	}
	return p
}

func (a *App) beginTask(label string) (context.Context, context.CancelFunc, error) {
	a.mu.Lock()
	if a.busy {
		a.mu.Unlock()
		return nil, nil, fmt.Errorf("当前任务尚未结束")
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
	return ctx, cancel, nil
}

func (a *App) endTask(label string, e error) {
	a.mu.Lock()
	a.busy = false
	a.cancel = nil
	a.pending = false
	a.retriesAt = time.Time{}
	if e != nil {
		a.errorText = e.Error()
		a.message = "操作未完成"
	} else if a.message == label {
		a.message = "操作完成"
	}
	released := false
	if e == nil && a.transferID == "" {
		// Manifests can contain millions of entries. Keeping them after the
		// operation only speeds up an explicit re-scope, which is rare compared
		// with the memory cost of retaining both sides.
		released = a.local != nil || a.remote != nil
		a.local = nil
		a.remote = nil
		a.localSkipped = nil
		a.remoteSkipped = nil
		a.scanKey = ""
	}
	a.mu.Unlock()
	if released {
		// Return the large manifest arenas to the runtime promptly instead of
		// waiting for the next heap goal.
		go runtime.GC()
	}
	if e != nil {
		a.Log(e.Error())
	}
	a.refreshHistory()
	a.changed()
}

func (a *App) background(label string, fn func(context.Context) error) error {
	ctx, cancel, err := a.beginTask(label)
	if err != nil {
		return err
	}
	go func() {
		e := fn(ctx)
		a.endTask(label, e)
		cancel()
	}()
	return nil
}

// runTask is the synchronous counterpart used by the auto-sync scheduler. The
// ordinary background helper starts the function and returns before it has
// actually run, which would mark scheduled jobs complete immediately.
func (a *App) runTask(label string, fn func(context.Context) error) error {
	ctx, cancel, err := a.beginTask(label)
	if err != nil {
		return err
	}
	defer cancel()
	e := fn(ctx)
	a.endTask(label, e)
	return e
}
