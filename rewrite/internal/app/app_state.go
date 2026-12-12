package app

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"time"

	wr "github.com/wailsapp/wails/v2/pkg/runtime"

	"lanprojectsync/internal/engine"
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
	var assistantRevision uint64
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
				if next := a.assistantRevision.Load(); next != assistantRevision {
					assistantRevision = next
					wr.EventsEmit(a.ctx, "assistant:changed", next)
				}
			}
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
		a.captureIncomingResult()
		go a.refreshHistory()
		a.changed()
	case "devices":
		a.adoptDiscoveredAddresses()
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
		// Queue a check when LAN discovery adds a peer so the initial update
		// check cannot hide a local release behind the busy state.
		if autoCheck && a.updates != nil {
			a.updates.CheckSoon(a.task)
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
	a.refreshRetryViewsAsync()
	netbirdView := a.netbird.View()
	terminalView := a.localTerminalView()
	a.agentMu.Lock()
	agentRunning, agentError := a.agentServer != nil, a.agentError
	a.agentMu.Unlock()
	agentConfirmation, agentActive := a.agentActivity()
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
	devices := a.devicesLocked()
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
		jobs = append(jobs, engine.JobView{ID: j.ID, Name: name, State: j.State, Message: j.Message, Kind: j.Req.Kind, Direction: j.Req.Direction, Requester: j.Req.Requester, Initiator: j.Req.Initiator, Created: j.Created, Summary: j.Summary, Progress: j.Progress, PausedBy: j.PausedBy, CanResume: j.PausedBy == a.cfg.ID, CanAuthorize: j.Req.CanAuthorizeSync(), AutoApproved: j.AutoApproved})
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
	agentView := map[string]any{"settings": a.cfg.Agent, "running": agentRunning, "error": agentError, "confirmation": agentConfirmation, "active": agentActive, "launch": a.agentLaunch}
	return map[string]any{"id": a.cfg.ID, "name": a.cfg.Name, "platform": runtime.GOOS, "projects": projects, "devices": devices, "connections": connections, "peer": a.peer, "busy": a.busy, "receiving": receiving || a.service.Scanning > 0 || a.pending && time.Since(a.progressSeen) < 20*time.Second, "message": a.message, "error": a.errorText, "progress": a.progress, "preview": preview, "jobs": jobs, "active_job": activeJob, "backups": a.history, "conflicts": conflicts, "retries": a.retries, "auto_sync": autoSync, "parallel": a.cfg.Parallel, "full_check": a.cfg.FullCheck, "backup_enabled": a.cfg.BackupEnabled, "resume_enabled": a.cfg.ResumeEnabled, "code": a.cfg.Code, "fingerprint": a.service.Fingerprint, "port": a.service.Port(), "version": a.build.Version, "update": a.updates.View(), "update_notice": a.updateNotice, "mappings": mappings, "pairing": a.pairing, "terminal": terminalView, "sync_authorizations": syncAuthorizations, "netbird": netbirdView, "transfer_result": a.resultViewLocked(), "acl_repair": a.aclRepairViewLocked(), "resumes": a.resumeViews(), "file_transfer": a.fileTransferView(), "agent": agentView}
}

// refreshRetryViewsAsync keeps retry-record disk reads out of State's global
// locks. State is emitted several times per second, so a slow disk must not
// block device discovery, transfers, or unrelated UI state updates.
func (a *App) refreshRetryViewsAsync() {
	a.refreshRetryViewsAsyncWith(engine.ListRetryViews)
}

func (a *App) refreshRetryViewsAsyncWith(load func(string) []engine.RetryView) {
	a.mu.Lock()
	stale := time.Since(a.retriesAt) > 5*time.Second
	a.mu.Unlock()
	if !stale || !a.retryRefreshMu.TryLock() {
		return
	}
	go func() {
		defer a.retryRefreshMu.Unlock()
		a.mu.Lock()
		if time.Since(a.retriesAt) <= 5*time.Second {
			a.mu.Unlock()
			return
		}
		revision := a.retryRevision
		data := a.data
		a.mu.Unlock()

		retries := load(data)

		a.mu.Lock()
		updated := a.retryRevision == revision
		if updated {
			a.retries = retries
			a.retriesAt = time.Now()
		}
		a.mu.Unlock()
		if updated {
			a.changed()
		}
	}()
}

// invalidateRetryViewsLocked marks the disk-backed retry summary as stale.
// Callers must hold a.mu. The revision prevents a slower refresh from
// overwriting a newer retry/discard operation.
func (a *App) invalidateRetryViewsLocked() {
	a.retriesAt = time.Time{}
	a.retryRevision++
}

const (
	// A discovered device is fresh while its announcements keep arriving every
	// few seconds. Older entries must not override a working saved address.
	peerSeenFreshSeconds = 12.0
	// Strangers that stop announcing are hidden quickly; they are only offered
	// while a pairing opportunity is actually happening. This matches the
	// overview's online window, so a stale stranger becomes invisible instead
	// of lingering as an offline "ghost".
	unverifiedPeerGraceSeconds = 14.0
	// A saved address is replaced only after the device has announced the same
	// new address for this long, so multi-homed flapping cannot rewrite it.
	savedPeerAdoptSeconds = 15.0
)

// adoptDiscoveredAddresses moves a saved device to an address that discovery
// has reported consistently. Without this a DHCP change kept the old address in
// settings.json, so reconnecting after the device went offline dialed a dead IP
// and the overview looked like it had two versions of the same device.
func (a *App) adoptDiscoveredAddresses() {
	now := engine.Now()
	a.service.Mu.Lock()
	changed := false
	for _, peer := range a.service.Peers {
		if !peer.Verified || peer.ID == "" || peer.ID == a.cfg.ID || peer.Address == "" {
			continue
		}
		if peer.AddressSeen <= 0 || now-peer.AddressSeen < savedPeerAdoptSeconds {
			continue
		}
		for _, address := range a.cfg.Peers {
			if address == peer.Address || a.cfg.DeviceIDs[address] != peer.ID {
				continue
			}
			if a.cfg.SavePeer(peer.Address, peer.ID, peer.Name, peer.Seen) {
				changed = true
			}
			break
		}
	}
	if changed {
		_ = a.save()
	}
	a.service.Mu.Unlock()
	if changed {
		a.changed()
	}
}

// devicesLocked merges live discovery with the saved device list. It keeps one
// row per device: an address that a device used before (old DHCP lease, other
// adapter, previous install) can no longer appear next to the current one.
// Caller holds a.mu and a.service.Mu.
func (a *App) devicesLocked() []engine.Peer {
	devices := make([]engine.Peer, 0, len(a.service.Peers)+len(a.cfg.Peers))
	addresses := map[string]bool{}
	seenIDs := map[string]bool{}
	now := engine.Now()
	for _, p := range a.service.Peers {
		if p.ID == "" || p.ID == a.cfg.ID || engine.IsLocalHost(p.Host) {
			continue
		}
		// Unverified peers that have not been seen recently are leftovers from
		// earlier discovery sweeps; hide them so the overview only offers a
		// pairing to devices that are actually announcing right now.
		if !p.Verified && now-p.Seen > unverifiedPeerGraceSeconds {
			continue
		}
		p.Favorite = a.favorite(p)
		p.Connected = a.connectedLocked(p.ID, p.Address)
		devices = append(devices, p)
		addresses[p.Address] = true
		seenIDs[p.ID] = true
	}
	// A manually added address can be connected before discovery sees it.
	for id, link := range a.links {
		if link == nil || id == a.cfg.ID || seenIDs[id] {
			continue
		}
		address := link.client.Address
		if addresses[address] {
			seenIDs[id] = true
			continue
		}
		host, portText, _ := net.SplitHostPort(address)
		port, _ := strconv.Atoi(portText)
		p := engine.Peer{ID: id, Name: link.info.Name, Host: host, Port: port, Address: address, Seen: now, Verified: true, Connected: true, ConnectionSeen: now}
		p.Favorite = a.favorite(p)
		devices = append(devices, p)
		addresses[address] = true
		seenIDs[id] = true
	}
	// Saved devices that are not currently discovered stay listed as one row
	// per device, with their last successful contact instead of a fake "never
	// connected" timestamp. Pick the newest saved address per device so a
	// config that still contains history cannot add a second offline row.
	bestSaved := map[string]string{}
	for _, address := range a.cfg.Peers {
		id := a.cfg.DeviceIDs[address]
		if id == "" {
			continue
		}
		if current, ok := bestSaved[id]; !ok || a.cfg.PeerSeen[address] >= a.cfg.PeerSeen[current] {
			bestSaved[id] = address
		}
	}
	for _, address := range a.cfg.Peers {
		if addresses[address] {
			continue
		}
		id := a.cfg.DeviceIDs[address]
		if id == a.cfg.ID || (id != "" && seenIDs[id]) {
			continue
		}
		if id != "" && bestSaved[id] != address {
			continue
		}
		host, portText, _ := net.SplitHostPort(address)
		if engine.IsLocalHost(host) {
			continue
		}
		port, _ := strconv.Atoi(portText)
		if id == "" && a.cfg.PeerPins[address] == "" {
			continue
		}
		name := a.cfg.DeviceNames[address]
		if name == "" {
			name = address
		}
		p := engine.Peer{ID: id, Name: name, Host: host, Port: port, Address: address, Seen: a.cfg.PeerSeen[address], Verified: true, Connected: a.connectedLocked(id, address)}
		p.Favorite = a.favorite(p)
		devices = append(devices, p)
		addresses[address] = true
		if id != "" {
			seenIDs[id] = true
		}
	}
	return devices
}

// connectedLocked reports whether this app currently holds a link to the
// device, either by device id or by the address the link dialed.
func (a *App) connectedLocked(id, address string) bool {
	if id != "" {
		if _, ok := a.links[id]; ok {
			return true
		}
	}
	if address != "" {
		for _, link := range a.links {
			if link != nil && link.client.Address == address {
				return true
			}
		}
	}
	return false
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

func monotonicProgressPhase(phase string) bool {
	return phase == "transfer" || phase == "verify" || phase == "apply"
}

// trackProgress derives an ETA from per-phase timing so it works uniformly for check,
// transfer and apply, which each use different progress scales. The rate only advances
// once at least 100 ms has elapsed since the last sample, then is exponentially smoothed
// to avoid jitter on bursty updates. Call with a.mu held.
func (a *App) trackProgress(p engine.Progress) engine.Progress {
	if monotonicProgressPhase(p.Phase) &&
		p.Phase == a.progress.Phase &&
		p.TaskID == a.progress.TaskID &&
		p.Total > 0 && p.Total == a.progress.Total &&
		p.Done < a.progress.Done {
		p.Done = a.progress.Done
		if p.Speed <= 0 && a.progress.Speed > 0 {
			p.Speed = a.progress.Speed
		}
	}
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
		rate := a.progRate
		if p.Phase == "transfer" && p.Speed > 0 {
			rate = p.Speed
		}
		if rate > 0 && p.Total > p.Done {
			p.ETA = float64(p.Total-p.Done) / rate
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

func (a *App) clearManifestCacheLocked() bool {
	released := a.local != nil || a.remote != nil
	a.local = nil
	a.remote = nil
	a.localSkipped = nil
	a.remoteSkipped = nil
	a.scanKey = ""
	return released
}

func (a *App) endTask(label string, e error) {
	a.mu.Lock()
	a.busy = false
	a.cancel = nil
	a.pending = false
	a.invalidateRetryViewsLocked()
	if e != nil {
		a.errorText = e.Error()
		a.message = "操作未完成"
	} else if a.message == label {
		a.message = "操作完成"
	}
	released := false
	if e == nil && a.transferID == "" && a.preview == nil {
		// Manifests can contain millions of entries. Release them once the active
		// preview and transfer are finished, while keeping them intact while the
		// user reviews or re-scopes the open preview dialog.
		released = a.clearManifestCacheLocked()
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
