package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	wr "github.com/wailsapp/wails/v2/pkg/runtime"

	"lanprojectsync/internal/engine"
	"lanprojectsync/internal/terminal"
)

func (a *App) Pick(kind string) (string, error) {
	if a.ctx == nil {
		return "", fmt.Errorf("请从桌面打开网页版以选择文件")
	}
	if kind == "file" {
		return wr.OpenFileDialog(a.ctx, wr.OpenDialogOptions{Title: "选择文件"})
	}
	return wr.OpenDirectoryDialog(a.ctx, wr.OpenDialogOptions{Title: "选择文件夹", CanCreateDirectories: true})
}

func (a *App) syncOptions() (fullCheck bool, parallel int) {
	a.service.Mu.Lock()
	defer a.service.Mu.Unlock()
	return a.cfg.FullCheck, a.cfg.Parallel
}

func (a *App) transferSettings() (parallel int, backup bool) {
	a.service.Mu.Lock()
	defer a.service.Mu.Unlock()
	return a.cfg.Parallel, a.cfg.BackupEnabled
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
	if cmd.Snapshot && kind != "project" {
		return fmt.Errorf("一致性快照仅支持项目同步")
	}
	if err := a.discardSnapshot(); err != nil {
		return err
	}
	state := prepareState{}
	defer func() {
		// If scanning or planning failed, do not leave an unreferenced shadow.
		if state.pendingSnapshot != nil {
			_ = engine.DeleteVSSSnapshot(state.pendingSnapshot.ID)
		}
		if state.pendingRemoteSnapshot != "" {
			q, cn := context.WithTimeout(context.Background(), 8*time.Second)
			_ = client.DeleteSourceSnapshot(q, state.pendingRemoteSnapshot)
			cn()
		}
	}()
	p := &Preview{ID: engine.ID(), Kind: kind, PID: cmd.Project, RID: cmd.Remote, Direction: direction, Client: client}
	var e error
	if kind == "file" || kind == "directory" {
		state, e = a.prepareStandalone(ctx, &cmd, kind, client, p, report)
	} else {
		state, e = a.prepareProject(ctx, &cmd, direction, client, peer, p, report)
	}
	if e != nil {
		return e
	}
	fullCheck, _ := a.syncOptions()
	quickPlan := p.Kind != "file" && p.Kind != "directory" && !fullCheck && client.Info.Capabilities["quick_sync"]
	plan, e := engine.BuildPlanModeSkipped(state.source, state.target, cmd.Selections, cmd.Mirror, quickPlan, state.sourceSkipped, state.targetSkipped)
	if e != nil {
		return e
	}
	if len(plan.Skipped) > 0 && !client.Info.Capabilities["skip_links"] {
		return fmt.Errorf("对端版本不支持链接跳过，请先更新两端软件")
	}
	if engine.SkippedNeedsV2(plan.Skipped) && !client.Info.Capabilities["skip_invalid_names"] {
		return fmt.Errorf("对端版本不支持无效 Windows 名称跳过，请先更新两端软件")
	}
	p.Plan = plan
	p.Metrics = engine.Summary(plan)
	p.Rows = previewRows(plan.Actions)
	p.RowCounts = countFileRows(p.Rows)
	p.Dirs = previewDirs(p.Rows)
	var unusedSnapshot *engine.VSSSnapshot
	var unusedRemoteSnapshot string
	if len(plan.Actions) == 0 && state.pendingSnapshot != nil {
		unusedSnapshot = state.pendingSnapshot
		state.pendingSnapshot = nil
		p.Snapshot = nil
		p.SourceRoot = ""
	}
	if len(plan.Actions) == 0 && state.pendingRemoteSnapshot != "" {
		unusedRemoteSnapshot = state.pendingRemoteSnapshot
		state.pendingRemoteSnapshot = ""
		p.RemoteSnapshot = ""
	}
	a.mu.Lock()
	a.preview = p
	if state.pendingRemoteSnapshot != "" {
		state.pendingRemoteSnapshot = ""
	}
	a.message = "请确认传输内容"
	if len(plan.Actions) == 0 {
		a.message = "所选内容已同步"
		if len(plan.Skipped) > 0 {
			a.message = "所选内容仅包含已跳过的链接、保留名称或无效路径"
		}
	} else if len(plan.Skipped) > 0 {
		a.message = fmt.Sprintf("请确认传输内容（已跳过 %d 项链接、保留名称或无效路径）", len(plan.Skipped))
	}
	if state.snapshotFallback {
		a.message += "（网络共享项目未使用一致性快照）"
	}
	a.mu.Unlock()
	if state.pendingSnapshot != nil {
		if err := a.addSnapshot(state.pendingSnapshot); err != nil {
			a.Log("保存快照记录失败：" + err.Error())
		}
		state.pendingSnapshot = nil
	}
	if unusedSnapshot != nil {
		if err := engine.DeleteVSSSnapshot(unusedSnapshot.ID); err != nil {
			a.Log("删除空快照失败：" + err.Error())
		}
	}
	if unusedRemoteSnapshot != "" {
		q, cn := context.WithTimeout(context.Background(), 8*time.Second)
		if err := client.DeleteSourceSnapshot(q, unusedRemoteSnapshot); err != nil {
			a.Log("删除对端空快照失败：" + err.Error())
		}
		cn()
	}
	if len(state.warnings) > 0 {
		limit := len(state.warnings)
		if limit > 10 {
			limit = 10
		}
		for _, name := range state.warnings[:limit] {
			a.Log("已跳过链接、保留名称或无效 Windows 路径：" + name)
		}
		if len(state.warnings) > limit {
			a.Log(fmt.Sprintf("已跳过 %d 项链接、保留名称或无效路径", len(state.warnings)))
		}
	}
	a.changed()
	return nil
}

// prepareState 保存 prepare 两个分支（单文件/单目录、项目同步）算出的清单与快照状态。
type prepareState struct {
	source                engine.Manifest
	target                engine.Manifest
	sourceSkipped         []string
	targetSkipped         []string
	warnings              []string
	snapshotFallback      bool
	pendingSnapshot       *engine.VSSSnapshot
	pendingRemoteSnapshot string
}

// prepareStandalone 处理单文件/单目录：扫描选中项并用文件夹名做前缀。
func (a *App) prepareStandalone(ctx context.Context, cmd *Command, kind string, client *engine.Client, p *Preview, report engine.Reporter) (prepareState, error) {
	var st prepareState
	var e error
	_, parallel := a.syncOptions()
	selected := cmd.Path
	if selected == "" {
		selected, e = a.Pick(kind)
		if e != nil {
			return st, e
		}
	}
	if selected == "" {
		return st, nil
	}
	selected, e = filepath.Abs(selected)
	if e != nil {
		return st, e
	}
	if a.overlapsData(selected) {
		return st, fmt.Errorf("请选择软件数据目录以外的内容")
	}
	name := filepath.Base(selected)
	if _, e = engine.Relative(name); e != nil {
		return st, e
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
			return st, e
		}
		entry := engine.Entry{Kind: "file", Size: fi.Size(), MTime: fi.ModTime().UnixNano()}
		if !client.Info.Capabilities["fast_send"] {
			hash, e := engine.Hash(ctx, selected)
			if e != nil {
				return st, e
			}
			entry.SHA = engine.HashPtr(hash)
		}
		st.source = engine.Manifest{name: entry}
	} else {
		children, skipped, e := engine.Scan(ctx, selected, nil, client.Info.Capabilities["fast_send"], parallel, a.cache, report)
		if e != nil {
			return st, e
		}
		// Standalone manifests are prefixed with the selected folder name;
		// skipped paths must use the same namespace for plan filtering.
		for i := range skipped {
			skipped[i] = name + "/" + skipped[i]
		}
		st.warnings = skipped
		st.sourceSkipped = skipped
		st.source = make(engine.Manifest, len(children)+1)
		st.source[name] = engine.Entry{Kind: "dir"}
		for path, v := range children {
			st.source[name+"/"+path] = v
		}
	}
	st.target = engine.Manifest{}
	cmd.Selections = []string{name}
	cmd.Mirror = false
	return st, nil
}

// prepareProject 处理项目同步：解析规则、建立快照、并行扫描两端。
func (a *App) prepareProject(ctx context.Context, cmd *Command, direction string, client *engine.Client, peer *engine.Info, p *Preview, report engine.Reporter) (prepareState, error) {
	var st prepareState
	a.service.Mu.Lock()
	project, ok := a.cfg.Projects[cmd.Project]
	fullCheck, parallel := a.cfg.FullCheck, a.cfg.Parallel
	a.service.Mu.Unlock()
	if !ok {
		return st, fmt.Errorf("请选择本机项目")
	}
	var remote *engine.RemoteProject
	for i := range peer.Projects {
		if peer.Projects[i].ID == cmd.Remote {
			remote = &peer.Projects[i]
		}
	}
	if remote == nil {
		return st, fmt.Errorf("请选择对端项目")
	}
	if e := a.service.RecoveryError(project.Path); e != nil {
		return st, e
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
		return st, e
	}
	project.Excludes = rules
	p.Project = project
	p.Name = project.Name
	scanRoot := project.Path
	if cmd.Snapshot && direction == "pull" {
		if !client.Info.Capabilities["snapshot_vss"] {
			return st, fmt.Errorf("对端版本不支持一致性快照")
		}
		a.LogEvent("info", "snapshot.create_start", "remote source snapshot requested", map[string]any{"project": cmd.Project, "remote": cmd.Remote})
		snapshotID, snapshotErr := client.CreateSourceSnapshot(ctx, cmd.Remote)
		if snapshotErr != nil {
			if engine.VSSNetworkUnsupported(snapshotErr) {
				st.snapshotFallback = true
				a.LogEvent("warn", "snapshot.fallback", "remote project is on a network share; continuing without VSS", map[string]any{"project": cmd.Project, "remote": cmd.Remote})
			} else {
				a.LogEvent("error", "snapshot.create_failed", snapshotErr.Error(), map[string]any{"project": cmd.Project, "remote": cmd.Remote})
				return st, snapshotErr
			}
		} else {
			st.pendingRemoteSnapshot = snapshotID
			p.RemoteSnapshot = snapshotID
			a.LogEvent("info", "snapshot.created", "remote source snapshot created", map[string]any{"project": cmd.Project, "snapshot_id": snapshotID})
		}
	} else if cmd.Snapshot {
		a.LogEvent("info", "snapshot.create_start", "local snapshot requested", map[string]any{"project": cmd.Project})
		snapshot, snapshotErr := engine.CreateVSSSnapshotContext(ctx, project.Path)
		if snapshotErr != nil {
			if engine.VSSNetworkUnsupported(snapshotErr) {
				st.snapshotFallback = true
				a.LogEvent("warn", "snapshot.fallback", "local project is on a network share; continuing without VSS", map[string]any{"project": cmd.Project})
			} else {
				a.LogEvent("error", "snapshot.create_failed", snapshotErr.Error(), map[string]any{"project": cmd.Project})
				return st, snapshotErr
			}
		} else {
			st.pendingSnapshot = snapshot
			p.Snapshot = snapshot
			p.SourceRoot = snapshot.Root
			scanRoot = snapshot.Root
			a.LogEvent("info", "snapshot.created", "local snapshot created", map[string]any{"project": cmd.Project, "snapshot_id": snapshot.ID})
		}
	}
	quick := !fullCheck && client.Info.Capabilities["quick_sync"]
	snapshotKey := p.RemoteSnapshot
	if st.pendingSnapshot != nil {
		snapshotKey = st.pendingSnapshot.ID
	}
	key := fmt.Sprintf("%s|%s|%s|%t|%s", cmd.Project, cmd.Remote, client.Address, quick, snapshotKey)
	a.mu.Lock()
	cached := !cmd.Snapshot && cmd.Reuse && a.scanKey == key && a.local != nil && a.remote != nil
	local, remoteM := a.local, a.remote
	localSkipped, remoteSkipped := a.localSkipped, a.remoteSkipped
	a.mu.Unlock()
	if !cached {
		localSkipped, remoteSkipped = nil, nil
		var wg sync.WaitGroup
		wg.Add(2)
		var le, re error
		go func() {
			defer wg.Done()
			local, localSkipped, le = engine.Scan(ctx, scanRoot, rules, quick, parallel, a.cache, func(p engine.Progress) {
				if p.Phase == "complete" {
					p.Phase = "peer-wait"
				}
				report(p)
			})
		}()
		go func() {
			defer wg.Done()
			remoteM, remoteSkipped, re = client.ManifestSnapshot(ctx, cmd.Remote, rules, quick, p.RemoteSnapshot)
		}()
		wg.Wait()
		if le != nil {
			return st, le
		}
		if re != nil {
			return st, re
		}
		a.mu.Lock()
		a.scanKey = key
		a.local = local
		a.remote = remoteM
		a.localSkipped = localSkipped
		a.remoteSkipped = remoteSkipped
		a.mu.Unlock()
	}
	st.source, st.target = local, remoteM
	st.sourceSkipped, st.targetSkipped = localSkipped, remoteSkipped
	if direction == "pull" {
		st.source, st.target = st.target, st.source
		st.sourceSkipped, st.targetSkipped = st.targetSkipped, st.sourceSkipped
	}
	st.warnings = append(append([]string{}, localSkipped...), remoteSkipped...)
	if len(cmd.Selections) == 0 {
		cmd.Selections = []string{""}
	}
	return st, nil
}

// previewRows builds the confirmation list. A directory can be both an action
// (mkdir/delete) and a scope row used for "select whole folder". Merge those
// into one row so the review table never shows the same directory twice.
func previewRows(actions []engine.Action) []FileRow {
	rows := make([]FileRow, 0, len(actions))
	folderCounts := map[string]int{}
	dirRows := map[string]int{}
	for _, action := range actions {
		size := int64(0)
		kind := "file"
		if action.After != nil {
			size = action.After.Size
			kind = action.After.Kind
		} else if action.Before != nil {
			kind = action.Before.Kind
		}
		depth := strings.Count(action.Path, "/") + 1
		rows = append(rows, FileRow{
			Path:   action.Path,
			Op:     action.Op,
			Status: actionStatus(action),
			Size:   size,
			Kind:   kind,
			Depth:  depth,
		})
		if kind == "dir" {
			folderCounts[action.Path]++
			dirRows[action.Path] = len(rows) - 1
		}
		for parent := path.Dir(action.Path); parent != "." && parent != "/" && parent != ""; parent = path.Dir(parent) {
			folderCounts[parent]++
		}
	}
	for folder, count := range folderCounts {
		if index, ok := dirRows[folder]; ok {
			rows[index].Count = count
			continue
		}
		rows = append(rows, FileRow{Path: folder, Op: "scope", Kind: "dir", Depth: strings.Count(folder, "/") + 1, Count: count})
	}
	sort.Slice(rows, func(i, j int) bool { return pathLess(rows[i].Path, rows[j].Path) })
	return rows
}

func actionStatus(action engine.Action) string {
	switch action.Op {
	case "copy":
		if action.Before == nil {
			return "new"
		}
		return "overwrite"
	case "mkdir":
		return "new"
	case "delete":
		return "delete"
	default:
		return ""
	}
}

func countFileRows(rows []FileRow) FileStatusCounts {
	var counts FileStatusCounts
	for _, row := range rows {
		switch row.Status {
		case "new":
			counts.New++
		case "overwrite":
			counts.Overwrite++
		case "delete":
			counts.Delete++
		}
	}
	return counts
}

func normalizePreviewFilter(value string) string {
	return strings.ToLower(strings.TrimSpace(strings.ReplaceAll(value, "\\", "/")))
}

func previewDirs(rows []FileRow) []string {
	seen := map[string]struct{}{}
	for _, row := range rows {
		dir := row.Path
		if row.Kind != "dir" {
			dir = path.Dir(row.Path)
		}
		for dir != "." && dir != "/" && dir != "" {
			seen[dir] = struct{}{}
			dir = path.Dir(dir)
		}
	}
	dirs := make([]string, 0, len(seen))
	for dir := range seen {
		dirs = append(dirs, dir)
	}
	sort.Strings(dirs)
	if len(dirs) > 1000 {
		dirs = dirs[:1000]
	}
	return dirs
}

func previewRowMatches(row FileRow, terms []string, status, kind, dir string) bool {
	if status != "" && row.Status != status {
		return false
	}
	if kind != "" && row.Kind != kind {
		return false
	}
	if dir != "" {
		pathValue := strings.ToLower(row.Path)
		if pathValue != dir && !strings.HasPrefix(pathValue, dir+"/") {
			return false
		}
	}
	pathValue := strings.ToLower(row.Path)
	for _, term := range terms {
		if strings.ContainsAny(term, "*?[") {
			matched, err := path.Match(term, pathValue)
			if err == nil && matched {
				continue
			}
			matched, err = path.Match(term, path.Base(pathValue))
			if err == nil && matched {
				continue
			}
			return false
		}
		if !strings.Contains(pathValue, term) {
			return false
		}
	}
	return true
}

func filterPreviewRows(rows []FileRow, search, status, kind, dir string) []FileRow {
	status = strings.ToLower(strings.TrimSpace(status))
	kind = strings.ToLower(strings.TrimSpace(kind))
	dir = strings.TrimSuffix(normalizePreviewFilter(dir), "/")
	terms := strings.Fields(normalizePreviewFilter(search))
	if status == "" && kind == "" && dir == "" && len(terms) == 0 {
		return rows
	}
	out := make([]FileRow, 0, len(rows))
	for _, row := range rows {
		if previewRowMatches(row, terms, status, kind, dir) {
			out = append(out, row)
		}
	}
	return out
}

func (a *App) previewRowsFor(id string) ([]FileRow, FileStatusCounts, []string) {
	a.mu.Lock()
	if p := a.preview; p != nil && p.ID == id {
		rows := p.Rows
		counts := p.RowCounts
		dirs := p.Dirs
		if counts == (FileStatusCounts{}) {
			counts = countFileRows(rows)
		}
		a.mu.Unlock()
		return rows, counts, dirs
	}
	a.mu.Unlock()
	a.service.Mu.Lock()
	defer a.service.Mu.Unlock()
	j := a.service.Jobs[id]
	if j == nil {
		return nil, FileStatusCounts{}, nil
	}
	rows := previewRows(j.Req.Plan.Actions)
	return rows, countFileRows(rows), nil
}

// PreviewFiles returns a filtered page of the confirmation list. The old Files
// method is kept for bindings/peers that only need page zero; the desktop UI
// uses this method so search/filter/jump never has to load the whole plan.
func (a *App) PreviewFiles(id string, page int, search, status, kind, dir string) map[string]any {
	if page < 0 {
		page = 0
	}
	allRows, counts, dirs := a.previewRowsFor(id)
	filtered := filterPreviewRows(allRows, search, status, kind, dir)
	start := min(page*100, len(filtered))
	end := min(start+100, len(filtered))
	rows := append([]FileRow{}, filtered[start:end]...)
	if page != 0 || strings.TrimSpace(search) != "" || strings.TrimSpace(status) != "" || strings.TrimSpace(kind) != "" || strings.TrimSpace(dir) != "" {
		dirs = nil
	} else if dirs == nil {
		dirs = previewDirs(allRows)
	}
	return map[string]any{
		"rows":   rows,
		"total":  len(filtered),
		"all":    len(allRows),
		"page":   page,
		"counts": counts,
		"dirs":   dirs,
	}
}

func (a *App) Files(id string, page int) map[string]any {
	return a.PreviewFiles(id, page, "", "", "", "")
}

func isResumeGone(err error) bool {
	if err == nil {
		return false
	}
	message := err.Error()
	return strings.Contains(message, "续传已失效") ||
		strings.Contains(message, "续传授权已失效") ||
		strings.Contains(message, "任务不存在")
}

// resumePeerMatches prevents a resume record from being sent to whichever
// peer happens to be connected now. Job IDs and grants are scoped to the
// original receiver; sending them to another receiver can look like a terminal
// job and trigger the stale-record cleanup path.
func resumePeerMatches(client *engine.Client, resume TransferResume) bool {
	if client == nil {
		return false
	}
	if resume.PeerID != "" {
		return client.Info.ID == resume.PeerID
	}
	if resume.PeerAddress != "" {
		// Compatibility for records written before PeerID was added.
		return strings.EqualFold(strings.TrimSpace(client.Address), strings.TrimSpace(resume.PeerAddress))
	}
	return true
}

func resumePeerMismatch(resume TransferResume) error {
	peer := resume.PeerAddress
	if peer == "" {
		peer = resume.PeerID
	}
	if peer == "" {
		peer = "原设备"
	}
	return fmt.Errorf("该续传会话属于设备 %s，请先连接原设备后再继续", peer)
}

// pausedResumeError tells the user which side has to resume first. On a push
// the remote receiver owns the pause; on a pull the remote sender does.
func pausedResumeError(direction, message string) error {
	target := "接收端"
	if direction == "pull" {
		target = "发送端"
	}
	if message != "" && message != "传输已暂停" {
		return fmt.Errorf("对端已暂停续传：%s；请在%s恢复后重试", message, target)
	}
	return fmt.Errorf("对端已暂停续传，请在%s恢复后重试", target)
}

func (a *App) resumeTransfer(ctx context.Context, id string) error {
	a.mu.Lock()
	client := a.client
	var resume TransferResume
	found := false
	for _, candidate := range a.resumes {
		if candidate.ID == id {
			resume = candidate
			found = true
			break
		}
	}
	a.mu.Unlock()
	if !found || client == nil {
		return fmt.Errorf("续传会话不存在或设备未连接")
	}
	if !resumePeerMatches(client, resume) {
		return resumePeerMismatch(resume)
	}
	if !client.Info.Capabilities["snapshot_vss"] {
		return fmt.Errorf("对端版本不支持一致性快照续传，请先把两台设备升级到同一版本")
	}
	a.LogEvent("info", "transfer.resume_start", "resume requested", map[string]any{"job_id": id, "direction": resume.Direction, "project": resume.Project})
	if resume.Direction == "push" {
		if resume.Snapshot == nil {
			return fmt.Errorf("快照续传记录无效")
		}
		if info, err := os.Stat(resume.Snapshot.Root); err != nil || !info.IsDir() {
			if removeErr := a.dropResumeAndArtifacts(resume, client, true); removeErr != nil {
				a.Log("清理源快照失效的续传记录失败：" + removeErr.Error())
			}
			return fmt.Errorf("源快照已不可用，已清理本地续传记录；请重新检查并开始新的同步")
		}
	} else if resume.Direction == "pull" {
		if resume.RemoteSnapshot == "" {
			return fmt.Errorf("对端源快照记录无效")
		}
		if info, err := os.Stat(resume.SourceRoot); err != nil || !info.IsDir() {
			return fmt.Errorf("本地项目目录不可用")
		}
	} else {
		return fmt.Errorf("续传方向无效")
	}
	var reply engine.ResumeReply
	if err := client.Call(ctx, "POST", "/jobs/"+id+"/resume-request", nil, nil, resume.Grant); err != nil {
		if isResumeGone(err) {
			// A record left by a terminal/removed peer job otherwise stays in
			// the history forever and every retry only produces a delete
			// prompt. Remove the pointer first, then cascade local stage and
			// snapshot cleanup.
			if removeErr := a.dropResumeAndArtifacts(resume, client, true); removeErr != nil {
				a.Log("清理失效续传记录失败：" + removeErr.Error())
			}
			return fmt.Errorf("对端续传会话已失效，已清理本地记录；请重新检查并开始新的同步")
		}
		return err
	}
	var state engine.Status
	approved := false
	deadline := time.Now().Add(10 * time.Minute)
	for time.Now().Before(deadline) {
		if err := client.Call(ctx, "GET", "/jobs/"+id, nil, &state, ""); err != nil {
			if isResumeGone(err) {
				if removeErr := a.dropResumeAndArtifacts(resume, client, true); removeErr != nil {
					a.Log("清理失效续传记录失败：" + removeErr.Error())
				}
				return fmt.Errorf("对端续传会话已失效，已清理本地记录；请重新检查并开始新的同步")
			}
			return err
		}
		switch state.State {
		case "approved", "transferring":
			approved = true
		case "resume-waiting":
			select {
			case <-ctx.Done():
				return engine.ContextError(ctx)
			case <-time.After(time.Second):
			}
			continue
		case "paused":
			// Pausing is not terminal: keep the local record and grant so the
			// user can click continue after the receiving side resumes. Do not
			// let this fall into the generic "异常状态" branch, which made the
			// saved session look unusable.
			return pausedResumeError(resume.Direction, state.Message)
		case "cancelled", "rejected", "expired", "failed":
			if removeErr := a.dropResumeAndArtifacts(resume, client, true); removeErr != nil {
				a.Log("清理已结束的续传记录失败：" + removeErr.Error())
			}
			if state.Message != "" {
				return fmt.Errorf("%s", state.Message)
			}
			return fmt.Errorf("对端未同意续传")
		default:
			return fmt.Errorf("续传状态异常")
		}
		break
	}
	if !approved {
		return fmt.Errorf("等待对端同意续传超时")
	}
	if state.Grant == "" {
		return fmt.Errorf("等待对端同意续传超时")
	}
	if err := client.Call(ctx, "POST", "/jobs/"+id+"/resume-info", nil, &reply, state.Grant); err != nil {
		if isResumeGone(err) {
			if removeErr := a.dropResumeAndArtifacts(resume, client, true); removeErr != nil {
				a.Log("清理失效续传记录失败：" + removeErr.Error())
			}
			return fmt.Errorf("对端续传会话已失效，已清理本地记录；请重新检查并开始新的同步")
		}
		return err
	}
	completed := make(map[string]bool, len(reply.Completed))
	for _, name := range reply.Completed {
		completed[name] = true
	}
	if resume.Direction == "pull" {
		localCompleted, completedErr := engine.CompletedStaged(ctx, resume.SourceRoot, id, &resume.Plan)
		if completedErr != nil {
			return completedErr
		}
		for name := range localCompleted {
			completed[name] = true
		}
	}
	remaining := resume.Plan
	remaining.Actions = make([]engine.Action, 0, len(resume.Plan.Actions))
	for _, action := range resume.Plan.Actions {
		if !completed[action.Path] {
			remaining.Actions = append(remaining.Actions, action)
		}
	}
	resume.Grant = reply.Grant
	resume.Touched = engine.Now()
	if err := a.upsertResume(resume); err != nil {
		a.Log("更新续传记录失败：" + err.Error())
	}
	ctl := engine.NewTransferControl()
	a.mu.Lock()
	a.transferID = id
	a.transferCtl = ctl
	a.transferGrant = reply.Grant
	a.mu.Unlock()
	a.changed()
	report, finish := a.relay(ctx, client, "transfer", false)
	defer finish()
	parallel, backup := a.transferSettings()
	result, err := engine.TransferControlled(ctx, client, id, resume.SourceRoot, a.data, remaining, resume.Direction, reply.Grant, resume.Rules, parallel, a.cache, ctl, report, engine.TransferOptions{
		BackupEnabled: backup,
		KeepStage:     resume.Direction == "pull",
		ApplyPlan: func() *engine.Plan {
			if resume.Direction == "pull" {
				return &resume.Plan
			}
			return nil
		}(),
	})
	a.mu.Lock()
	if a.transferID == id {
		a.transferID = ""
		a.transferCtl = nil
		a.transferGrant = ""
	}
	a.mu.Unlock()
	if err != nil {
		return err
	}
	if err := a.removeResume(id); err != nil {
		a.Log("清理续传记录失败：" + err.Error())
	} else if resume.Direction == "push" && resume.Snapshot != nil {
		if err := a.discardSnapshotID(resume.Snapshot.ID); err != nil {
			a.Log("续传完成但删除快照失败：" + err.Error())
		}
	} else if resume.Direction == "pull" {
		engine.CleanupTransferStage(a.data, resume.SourceRoot, id)
		q, cn := context.WithTimeout(context.Background(), 8*time.Second)
		if err := client.DeleteSourceSnapshot(q, resume.RemoteSnapshot); err != nil {
			a.Log("续传完成但删除对端快照失败：" + err.Error())
		}
		cn()
	}
	a.mu.Lock()
	a.message = result.Message
	a.mu.Unlock()
	a.LogEvent("info", "transfer.resume_complete", "resume completed", map[string]any{"job_id": id, "direction": resume.Direction, "project": resume.Project})
	a.changed()
	return nil
}

func (a *App) discardTransferSession(ctx context.Context, id string) error {
	a.mu.Lock()
	client := a.client
	var resume TransferResume
	found := false
	for _, candidate := range a.resumes {
		if candidate.ID == id {
			resume = candidate
			found = true
			break
		}
	}
	a.mu.Unlock()
	if !found {
		return nil
	}
	samePeer := client != nil && resumePeerMatches(client, resume)
	if client != nil && !samePeer {
		// Do not delete the local pointer while connected to another device:
		// the original receiver keeps the resumable job and stage indefinitely,
		// and the user would lose the only record that can clean it up.
		return resumePeerMismatch(resume)
	}
	if samePeer {
		q, cn := context.WithTimeout(ctx, 8*time.Second)
		_ = client.Call(q, "POST", "/jobs/"+id+"/discard", nil, nil, resume.Grant)
		cn()
	}
	if err := a.removeResume(id); err != nil {
		return err
	}
	if resume.Snapshot != nil {
		if err := a.discardSnapshotID(resume.Snapshot.ID); err != nil {
			return err
		}
	}
	if resume.Direction == "pull" {
		engine.CleanupTransferStage(a.data, resume.SourceRoot, id)
		if samePeer {
			q, cn := context.WithTimeout(context.Background(), 8*time.Second)
			if err := client.DeleteSourceSnapshot(q, resume.RemoteSnapshot); err != nil {
				a.Log("删除对端快照失败：" + err.Error())
			}
			cn()
		}
	}
	if !samePeer {
		a.Log("未连接续传会话的原设备；已清理本地记录，对端暂存区保留")
	}
	a.mu.Lock()
	if samePeer {
		a.message = "已放弃续传"
	} else {
		a.message = "已清理本地续传记录；未连接原设备，对端暂存区未清理"
	}
	a.mu.Unlock()
	a.changed()
	return nil
}

// lockPreviewPaths 占住这次预览涉及的路径，返回释放函数。
func (a *App) lockPreviewPaths(p *Preview) (func(), error) {
	a.service.Mu.Lock()
	locks := append([]string{p.PID}, a.service.PathLocks(p.Project.Path, "")...)
	if p.SourcePath != "" {
		locks = a.service.PathLocks(p.Project.Path, filepath.Base(p.SourcePath))
	}
	for _, key := range locks {
		if a.service.PathLocked(key) {
			a.service.Mu.Unlock()
			return nil, fmt.Errorf("项目正在使用")
		}
	}
	for _, key := range locks {
		a.service.Locks[key] = true
	}
	a.service.Mu.Unlock()
	return func() {
		a.service.Mu.Lock()
		for _, key := range locks {
			delete(a.service.Locks, key)
		}
		a.service.Mu.Unlock()
	}, nil
}

// waitApproval 轮询对端作业状态，直到批准/暂停或超时。
func waitApproval(ctx context.Context, c *engine.Client, jobID string) (engine.Status, error) {
	deadline := time.Now().Add(610 * time.Second)
	var state engine.Status
	var e error
	for time.Now().Before(deadline) {
		if e = engine.ContextError(ctx); e != nil {
			return state, e
		}
		if e = c.Call(ctx, "GET", "/jobs/"+jobID, nil, &state, ""); e != nil {
			return state, e
		}
		if state.State == "approved" || state.State == "paused" {
			break
		}
		if engine.Terminal(state.State) {
			return state, fmt.Errorf("%s", state.Message)
		}
		select {
		case <-ctx.Done():
			return state, engine.ErrCancelled
		case <-time.After(time.Second):
		}
	}
	if state.State != "approved" && state.State != "paused" {
		return state, fmt.Errorf("等待对端批准超时")
	}
	return state, nil
}

// autoApprovalToken 取出上次保存的对端审批令牌（如果有）。
func (a *App) autoApprovalToken(p *Preview) string {
	var token string
	a.mu.Lock()
	vault := a.terminalVault
	a.mu.Unlock()
	if vault == nil {
		vault, _ = terminal.OpenVault(a.data)
	}
	if vault != nil {
		token, _ = vault.Get("sync:" + p.Client.Pin())
	}
	return token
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
	unlockPaths, lockErr := a.lockPreviewPaths(p)
	if lockErr != nil {
		return lockErr
	}
	defer unlockPaths()
	a.service.Mu.Lock()
	requester, requesterID := a.cfg.Name, a.cfg.ID
	a.service.Mu.Unlock()
	req := engine.Request{Kind: "project", Direction: p.Direction, Project: p.RID, Requester: requester, RequesterID: requesterID, RequestID: requestID, Plan: p.Plan, Excludes: p.Project.Excludes, Snapshot: p.Snapshot != nil || p.RemoteSnapshot != "", SnapshotID: p.RemoteSnapshot}
	if p.Kind != "file" && p.Kind != "directory" && p.Client.Info.Capabilities["auto_approval"] {
		req.AutoToken = a.autoApprovalToken(p)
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
	out := engine.JobView{ID: response.ID, Name: p.Name, Kind: req.Kind, Direction: p.Direction, Requester: requester, Created: engine.Now(), Summary: p.Metrics, State: "waiting", Outgoing: true}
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
	transferStarted := time.Now()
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
		level, event := "info", "transfer.complete"
		if out.State == "failed" {
			level, event = "error", "transfer.failed"
		}
		if out.State == "cancelled" {
			level, event = "warn", "transfer.cancelled"
		}
		a.logJobEvent(level, event, out.Message, out.ID, p.PID, p.Direction, out.State, transferStarted, nil)
		if failed {
			if !cancelled && (p.Snapshot != nil || p.RemoteSnapshot != "") {
				// Keep the remote stage and grant so an explicit resume can reuse it.
				a.changed()
				return
			}
			q, cn := context.WithTimeout(context.Background(), 5*time.Second)
			defer cn()
			p.Client.Call(q, "POST", "/jobs/"+response.ID+"/cancel", nil, nil, "")
		}
	}()
	report(engine.Progress{Phase: "approval"})
	state, approveErr := waitApproval(ctx, p.Client, response.ID)
	if approveErr != nil {
		return approveErr
	}
	out.State = "approved"
	out.Message = "对方已批准"
	a.mu.Lock()
	a.outgoing[out.ID] = out
	a.transferGrant = state.Grant
	transferCtl.Observe(state.PausedBy)
	a.mu.Unlock()
	a.changed()
	if p.Direction == "push" && p.Snapshot != nil || p.Direction == "pull" && p.RemoteSnapshot != "" {
		sourceRoot := p.SourceRoot
		if p.Direction == "pull" {
			sourceRoot = p.Project.Path
		}
		if err := a.upsertResume(TransferResume{
			SchemaVersion: 1,
			ID:            response.ID, PeerID: p.Client.Info.ID, PeerAddress: p.Client.Address,
			Project: p.PID, Remote: p.RID, Direction: p.Direction,
			Grant: state.Grant, SourceRoot: sourceRoot, Plan: p.Plan,
			Rules:    p.Project.Excludes,
			Snapshot: p.Snapshot, RemoteSnapshot: p.RemoteSnapshot, Created: engine.Now(), Touched: engine.Now(),
		}); err != nil {
			a.Log("保存续传记录失败：" + err.Error())
		}
	}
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
	sourceRoot := p.Project.Path
	if p.Direction == "push" && p.SourceRoot != "" {
		sourceRoot = p.SourceRoot
	}
	parallel, backup := a.transferSettings()
	result, e := engine.TransferControlled(ctx, p.Client, response.ID, sourceRoot, a.data, plan, p.Direction, state.Grant, p.Project.Excludes, parallel, a.cache, transferCtl, report, engine.TransferOptions{BackupEnabled: backup, KeepStage: p.Direction == "pull" && p.RemoteSnapshot != ""})
	if e != nil {
		cancelled = errors.Is(e, engine.ErrCancelled)
		return e
	}
	failed = false
	if p.Direction == "push" && p.Snapshot != nil {
		if err := a.removeResume(response.ID); err != nil {
			a.Log("清理续传记录失败：" + err.Error())
		} else if err := a.discardSnapshot(); err != nil {
			a.Log("传输完成但删除快照失败：" + err.Error())
		}
	}
	if p.Direction == "pull" && p.RemoteSnapshot != "" {
		if err := a.removeResume(response.ID); err != nil {
			a.Log("清理续传记录失败：" + err.Error())
		} else {
			engine.CleanupTransferStage(a.data, p.Project.Path, response.ID)
			q, cn := context.WithTimeout(context.Background(), 8*time.Second)
			if err := p.Client.DeleteSourceSnapshot(q, p.RemoteSnapshot); err != nil {
				a.Log("传输完成但删除对端快照失败：" + err.Error())
			}
			cn()
		}
	}
	a.mu.Lock()
	a.message = result.Message
	a.preview = nil
	a.scanKey = ""
	a.mu.Unlock()
	return nil
}

// pathLess orders paths segment by segment without allocating normalized keys.
// A directory always sorts before its descendants, and a subtree stays
// contiguous, which is what the review table expects.
func pathLess(a, b string) bool {
	for a != "" && b != "" {
		ai, bi := strings.IndexByte(a, '/'), strings.IndexByte(b, '/')
		as, bs := a, b
		if ai >= 0 {
			as = a[:ai]
		}
		if bi >= 0 {
			bs = b[:bi]
		}
		if as != bs {
			return as < bs
		}
		if ai < 0 || bi < 0 {
			return ai < 0 && bi >= 0
		}
		a, b = a[ai+1:], b[bi+1:]
	}
	return a < b
}
