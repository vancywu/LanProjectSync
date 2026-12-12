package engine

import (
	"context"
	"crypto/hmac"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

var errPathInUse = errors.New("目标路径正在使用，请稍后重试")

func (s *Service) Request(req Request) (string, error) {
	return s.request(context.Background(), req)
}

func (s *Service) request(ctx context.Context, req Request) (string, error) {
	if req.Initiator != "" && req.Initiator != InitiatorAgent {
		return "", fmt.Errorf("申请来源无效")
	}
	if req.Kind == "" {
		req.Kind = "project"
	}
	if req.Initiator == InitiatorAgent && (req.RequestID == "" || req.RequesterID == "") {
		return "", fmt.Errorf("Harness 传输申请无效")
	}
	if req.AutoToken != "" && !validApprovalToken(req.AutoToken) {
		return "", fmt.Errorf("自动批准凭据无效")
	}
	if len(req.Requester) > 240 || len(req.RequesterID) > 64 || len(req.RequestID) > 32 || len(req.Project) > 128 || len(req.Kind) > 32 || len(req.Filename) > 1024 || len(req.Directory) > 1024 || len(req.PlanFormat) > 32 || len(req.Excludes) > 256 {
		return "", fmt.Errorf("申请信息过长")
	}
	for _, rule := range req.Excludes {
		if len(rule) > 512 {
			return "", fmt.Errorf("排除规则过长")
		}
	}
	if req.Direction != "push" && req.Direction != "pull" {
		return "", fmt.Errorf("方向无效")
	}
	if req.RequestID != "" && (len(req.RequestID) != 32 || strings.Trim(req.RequestID, "0123456789abcdef") != "") {
		return "", fmt.Errorf("申请编号无效")
	}
	incomingWeight := planEntryWeight(req.Plan)
	if req.PlanFormat == "compact-v1" {
		incomingWeight = int64(len(req.Plan.Source)+len(req.Plan.Target)) * 2
	}
	s.Mu.Lock()
	existing, existingErr := s.existingRequestLocked(req)
	preflightWeight := s.retainedPlanEntriesLocked()
	s.Mu.Unlock()
	if existing != "" || existingErr != nil {
		return existing, existingErr
	}
	if incomingWeight > maxPendingPlanEntries {
		return "", fmt.Errorf("待处理清单过大")
	}
	if preflightWeight+incomingWeight > maxPendingPlanEntries {
		return "", fmt.Errorf("待处理传输过多，请先完成或取消现有任务")
	}
	if e := normalizeWirePlan(&req.Plan); e != nil {
		return "", e
	}
	if req.PlanFormat == "compact-v1" {
		p, e := BuildPlanModeSkippedExcluded(req.Plan.Source, req.Plan.Target, req.Plan.Selections, req.Plan.Exclusions, req.Plan.Mirror, req.Plan.Quick, req.Plan.Skipped, req.Plan.Skipped)
		if e != nil {
			return "", e
		}
		req.Plan = p
	} else if req.PlanFormat != "" {
		return "", fmt.Errorf("不支持的清单格式")
	}
	if req.Fast && (req.Kind == "project" || req.Direction != "push") {
		return "", fmt.Errorf("快速发送请求无效")
	}
	if req.Plan.Quick && req.Kind != "project" {
		return "", fmt.Errorf("快速检查请求无效")
	}
	if e := ValidatePlan(req.Plan, req.Fast); e != nil {
		return "", e
	}
	if len(req.Plan.Actions) == 0 {
		return "", fmt.Errorf("无需同步")
	}
	root := ""
	if req.Kind == "project" {
		s.Mu.Lock()
		p, ok := s.Config.Projects[req.Project]
		s.Mu.Unlock()
		if !ok {
			return "", fmt.Errorf("对端项目不存在")
		}
		root = p.Path
		if e := s.RecoveryError(root); e != nil {
			return "", e
		}
		rules, e := MergeRules(p.Excludes, req.Excludes)
		if e != nil {
			return "", e
		}
		req.Excludes = rules
	} else {
		if (req.Kind != "single-file" && req.Kind != "single-directory") || req.Direction != "push" || req.Plan.Mirror || len(req.Plan.Selections) != 1 || len(req.Plan.Target) != 0 {
			return "", fmt.Errorf("发送请求无效")
		}
		name := req.Plan.Selections[0]
		if _, e := Relative(name); e != nil || strings.Contains(name, "/") {
			return "", fmt.Errorf("发送名称无效")
		}
		if req.Kind == "single-file" {
			if len(req.Plan.Source) != 1 || req.Plan.Source[name].Kind != "file" {
				return "", fmt.Errorf("单文件清单无效")
			}
			req.Filename = name
		} else {
			if req.Directory != name || req.Plan.Source[name].Kind != "dir" {
				return "", fmt.Errorf("目录清单无效")
			}
			for p := range req.Plan.Source {
				if p != name && !strings.HasPrefix(p, name+"/") {
					return "", fmt.Errorf("目录清单越界")
				}
			}
		}
		req.Excludes = []string{}
	}
	s.Mu.Lock()
	if id, err := s.existingRequestLocked(req); id != "" || err != nil {
		s.Mu.Unlock()
		return id, err
	}
	if err := ContextError(ctx); err != nil {
		s.Mu.Unlock()
		return "", err
	}
	if s.Reconfiguring {
		s.Mu.Unlock()
		return "", fmt.Errorf("设备正在配对，请稍后重试")
	}
	if s.retainedPlanEntriesLocked()+planEntryWeight(req.Plan) > maxPendingPlanEntries {
		s.Mu.Unlock()
		return "", fmt.Errorf("待处理传输过多，请先完成或取消现有任务")
	}
	count := 0
	for _, j := range s.Jobs {
		if !Terminal(j.State) {
			count++
		}
	}
	if count >= 20 {
		s.Mu.Unlock()
		return "", fmt.Errorf("待处理申请过多")
	}
	jobCtx, cancel := context.WithCancel(s.ctx)
	jobID := req.RequestID
	if req.Initiator != InitiatorAgent {
		jobID = ID()
	}
	resumableKind := req.Kind == "project" || req.Kind == "single-file" || req.Kind == "single-directory"
	j := &Job{ID: jobID, Req: req, State: "waiting", Message: "等待对端批准", Root: root, Created: Now(), Touched: time.Now(), Ctx: jobCtx, Cancel: cancel, Active: map[string]bool{}, RangeStates: map[string]*parallelChunkState{}, RangeActive: map[string]map[int64]bool{}, Cancels: map[string]context.CancelFunc{}, Verified: map[string]string{}, Copy: map[string]*Entry{}, Summary: Summary(req.Plan), Resumable: resumableKind && req.Resume && s.Config.ResumeEnabled}
	for i := range j.Req.Plan.Actions {
		a := &j.Req.Plan.Actions[i]
		if a.Op == "copy" {
			j.Copy[a.Path] = a.After
		}
	}
	s.Jobs[j.ID] = j
	automatic := s.autoAuthorizedLocked(req, root)
	j.AutoApproved = automatic
	s.Mu.Unlock()
	if automatic {
		s.emit("state", nil)
		go s.autoApprove(j)
		return j.ID, nil
	}
	s.Report(Progress{Phase: "approval"})
	s.emit("incoming", j.ID)
	return j.ID, nil
}

func (s *Service) existingRequestLocked(req Request) (string, error) {
	if req.Initiator == InitiatorAgent {
		return s.existingAgentRequestLocked(req)
	}
	if req.RequestID != "" {
		for _, job := range s.Jobs {
			if job.Req.Initiator == req.Initiator && job.Req.RequestID == req.RequestID && job.Req.RequesterID == req.RequesterID {
				return job.ID, nil
			}
		}
	}
	return "", nil
}

func (s *Service) existingAgentRequestLocked(req Request) (string, error) {
	if j := s.Jobs[req.RequestID]; j != nil {
		if j.Req.Initiator != InitiatorAgent || j.Req.RequesterID != req.RequesterID || j.Req.Project != req.Project || j.Req.Kind != req.Kind || j.Req.Direction != req.Direction {
			return "", fmt.Errorf("申请编号已被占用")
		}
		return j.ID, nil
	}
	for _, j := range s.Completed {
		if j.ID == req.RequestID {
			return "", fmt.Errorf("申请已结束")
		}
	}
	return "", nil
}

func (s *Service) autoApprove(j *Job) {
	waitingForPath := false
	for {
		err := s.approve(j.ID, "", true)
		if err == nil {
			return
		}
		if !errors.Is(err, errPathInUse) {
			s.Mu.Lock()
			waiting := j.State == "waiting"
			if waiting {
				j.AutoApproved = false
			}
			s.Mu.Unlock()
			if waiting {
				s.emit("incoming", j.ID)
			}
			return
		}
		if !waitingForPath {
			s.Mu.Lock()
			if j.State == "waiting" {
				j.Message = "自动批准等待所选路径释放"
			}
			s.Mu.Unlock()
			s.emit("state", nil)
			waitingForPath = true
		}
		select {
		case <-j.Ctx.Done():
			return
		case <-s.ctx.Done():
			return
		case <-time.After(500 * time.Millisecond):
		}
	}
}

func (s *Service) Status(id string) (map[string]any, error) {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	j := s.Jobs[id]
	if j == nil {
		return nil, fmt.Errorf("任务不存在")
	}
	// The requester polls status while it is applying a large pull locally.
	// During that phase the source side has no data requests and Busy is zero,
	// so without this heartbeat maintain() could cancel a healthy job as idle
	// just before its finish request arrives.
	if !Terminal(j.State) {
		j.Touched = time.Now()
	}
	out := map[string]any{"id": id, "state": j.State, "message": j.Message, "grant": j.Grant, "direction": j.Req.Direction, "project": j.Req.Project, "created": j.Created, "apply_progress": j.Progress, "paused_by": j.PausedBy, "auto_approved": j.AutoApproved}
	if j.Req.Initiator == InitiatorAgent {
		out["in_flight"] = j.Busy > 0 || j.Applying
	}
	if len(j.Results) > 0 {
		out["results"] = j.Results
	}
	if (j.State == "approved" || j.State == "paused") && j.Req.Kind != "project" {
		out["skip_paths"] = j.Skip
	}
	return out, nil
}

// SetPaused enforces that the actor who paused a job is the only actor who can
// resume it. A blank grant identifies the receiving device; a valid grant
// identifies the requester on the other device.
func (s *Service) SetPaused(id, actor, grant string, pause bool) error {
	s.Mu.Lock()
	j := s.Jobs[id]
	if j == nil || (j.State != "approved" && j.State != "transferring" && j.State != "paused") {
		s.Mu.Unlock()
		return fmt.Errorf("当前阶段不能暂停或继续")
	}
	if grant != "" {
		if !hmac.Equal([]byte(grant), []byte(j.Grant)) || j.Grant == "" {
			s.Mu.Unlock()
			return fmt.Errorf("传输授权已失效")
		}
		actor = j.Req.RequesterID
	} else if actor == "" || actor != s.Config.ID {
		s.Mu.Unlock()
		return fmt.Errorf("操作方无效")
	}
	if pause {
		if j.PausedBy != "" {
			if j.PausedBy == actor {
				s.Mu.Unlock()
				return nil
			}
			s.Mu.Unlock()
			return fmt.Errorf("对方已暂停，只能由暂停方继续")
		}
		j.PausedBy = actor
		j.State = "paused"
		j.Message = "传输已暂停"
		j.Touched = time.Now()
		cancels := make([]context.CancelFunc, 0, len(j.Cancels))
		for _, cancel := range j.Cancels {
			cancels = append(cancels, cancel)
		}
		s.Mu.Unlock()
		for _, cancel := range cancels {
			cancel()
		}
	} else {
		if j.PausedBy == "" {
			s.Mu.Unlock()
			return nil
		}
		if j.PausedBy != actor {
			s.Mu.Unlock()
			return fmt.Errorf("只有暂停的一方可以继续")
		}
		j.PausedBy = ""
		if j.Busy > 0 {
			j.State = "transferring"
		} else {
			j.State = "approved"
		}
		j.Message = "继续传输"
		j.Touched = time.Now()
		s.Mu.Unlock()
	}
	s.emit("state", nil)
	return nil
}

func (s *Service) FailAuthorized(id, grant, message string) error {
	s.Mu.Lock()
	j := s.Jobs[id]
	if j == nil || Terminal(j.State) || grant == "" || !hmac.Equal([]byte(grant), []byte(j.Grant)) {
		s.Mu.Unlock()
		return fmt.Errorf("传输授权已失效")
	}
	s.Mu.Unlock()
	message = strings.TrimSpace(message)
	if message == "" {
		message = "传输失败"
	}
	if len(message) > 512 {
		message = message[:512]
	}
	if j.Resumable {
		s.Interrupt(j, message)
		return nil
	}
	s.Finish(j, "failed", message)
	return nil
}

func (s *Service) trackRequest(j *Job, r *http.Request) (*http.Request, func()) {
	ctx, cancel := context.WithCancel(r.Context())
	id := ID()
	s.Mu.Lock()
	if j.Cancels == nil {
		j.Cancels = make(map[string]context.CancelFunc)
	}
	j.Cancels[id] = cancel
	paused := j.PausedBy != "" || Terminal(j.State)
	s.Mu.Unlock()
	if paused {
		cancel()
	}
	return r.WithContext(ctx), func() {
		cancel()
		s.Mu.Lock()
		delete(j.Cancels, id)
		s.Mu.Unlock()
	}
}

func (s *Service) PathLocks(root, name string) []string {
	target, _ := filepath.Abs(filepath.Join(root, filepath.FromSlash(name)))
	keys := []string{"@path:" + nativePathKey(target)}
	return keys
}

// PathLocksForSelections locks only the selected roots, removing descendants already covered by an ancestor.
func (s *Service) PathLocksForSelections(root string, selections []string) []string {
	if len(selections) == 0 {
		return s.PathLocks(root, "")
	}
	selected := make(map[string]struct{}, len(selections))
	for _, name := range selections {
		if name == "" {
			return s.PathLocks(root, "")
		}
		selected[name] = struct{}{}
	}
	locks := make([]string, 0, len(selected))
	for name := range selected {
		covered := false
		for parent := name; ; {
			separator := strings.LastIndexByte(parent, '/')
			if separator < 0 {
				break
			}
			parent = parent[:separator]
			if _, ok := selected[parent]; ok {
				covered = true
				break
			}
		}
		if !covered {
			locks = append(locks, s.PathLocks(root, name)...)
		}
	}
	return locks
}

// Caller holds Mu. Parent and child destinations cannot be written concurrently.
func (s *Service) PathLocked(key string) bool {
	if s.Locks[key] {
		return true
	}
	if !strings.HasPrefix(key, "@path:") {
		return false
	}
	path := strings.TrimPrefix(key, "@path:")
	for held := range s.Locks {
		if !strings.HasPrefix(held, "@path:") {
			continue
		}
		other := strings.TrimPrefix(held, "@path:")
		if strings.HasPrefix(path, other+string(os.PathSeparator)) || strings.HasPrefix(other, path+string(os.PathSeparator)) {
			return true
		}
	}
	return false
}

func (s *Service) releaseLocksLocked(j *Job) {
	for _, key := range j.Locks {
		delete(s.Locks, key)
	}
	j.Locks = nil
}

func (s *Service) Approve(id, destination string) error {
	return s.approve(id, destination, false)
}

func (s *Service) approve(id, destination string, automatic bool) error {
	s.Mu.Lock()
	j := s.Jobs[id]
	if j == nil || j.State != "waiting" {
		s.Mu.Unlock()
		return fmt.Errorf("申请已失效")
	}
	if automatic && !s.autoAuthorizedLocked(j.Req, j.Root) {
		s.Mu.Unlock()
		return fmt.Errorf("自动批准授权已失效")
	}
	standalone := j.Req.Kind != "project"
	locks := s.PathLocksForSelections(j.Root, j.Req.Plan.Selections)
	if standalone {
		abs, e := filepath.Abs(destination)
		if destination == "" || e != nil || rootValid(abs) != nil {
			s.Mu.Unlock()
			return fmt.Errorf("请选择有效保存位置")
		}
		j.Root = abs
		locks = s.PathLocks(j.Root, j.Req.Plan.Selections[0])
	}
	for _, key := range locks {
		if s.PathLocked(key) {
			s.Mu.Unlock()
			return errPathInUse
		}
	}
	for _, key := range locks {
		s.Locks[key] = true
	}
	j.Locks = locks
	j.State = "checking"
	j.BackupEnabled = s.Config.BackupEnabled
	j.Busy++ // Preparation owns the destination until all reads and staging work stop.
	s.Mu.Unlock()
	defer s.release(j, nil)
	report := func(p Progress) { p.TaskID = j.ID; s.Mu.Lock(); j.Progress = p; s.Mu.Unlock(); s.Report(p) }
	s.emit("state", nil)
	work := func() error {
		if e := s.RecoveryError(j.Root); e != nil {
			return e
		}
		if standalone {
			metadata := !j.BackupEnabled && j.Req.Fast
			current, skipped, e := ScanSelectedModeSkipped(j.Ctx, j.Root, j.Req.Plan.Selections[0], nil, s.Cache, report, metadata)
			if e != nil {
				return e
			}
			skipped = mergeSkipped(j.Req.Plan.Skipped, skipped)
			p, e := BuildPlanModeSkipped(j.Req.Plan.Source, current, j.Req.Plan.Selections, false, metadata, skipped, skipped)
			if e != nil {
				return e
			}
			if len(p.Actions) == 0 {
				if j.Req.Initiator != InitiatorAgent {
					return fmt.Errorf("目标内容相同，无需传输")
				}
				s.Mu.Lock()
				for _, action := range j.Req.Plan.Actions {
					j.Results = append(j.Results, ActionResult{Path: action.Path, Op: action.Op, State: ResultSkipped})
				}
				s.Mu.Unlock()
				s.Finish(j, "complete", "所选位置无需写入，已跳过全部发送项")
				return nil
			}
			var skip []string
			newCopy := map[string]*Entry{}
			for i := range p.Actions {
				a := &p.Actions[i]
				if a.Op == "copy" {
					newCopy[a.Path] = a.After
				}
			}
			if j.Req.Initiator == InitiatorAgent {
				mkdirs := make(map[string]bool)
				for _, action := range p.Actions {
					if action.Op == "mkdir" {
						mkdirs[action.Path] = true
					}
				}
				for _, action := range j.Req.Plan.Actions {
					if action.Op == "mkdir" && !mkdirs[action.Path] || action.Op == "copy" && newCopy[action.Path] == nil {
						skip = append(skip, action.Path)
					}
				}
			} else {
				for name, v := range p.Source {
					if v.Kind == "file" && newCopy[name] == nil {
						skip = append(skip, name)
					}
				}
			}
			s.Mu.Lock()
			j.Req.Plan = p
			j.Copy = newCopy
			j.Summary = Summary(p)
			j.Skip = skip
			s.Mu.Unlock()
		}
		if j.Req.Direction == "push" {
			if e := prepareBackup(j.Ctx, j.Root, j.Req.Plan, filepath.Join(s.Data, "backups", id), report, j.BackupEnabled); e != nil {
				return e
			}
			// Apply revalidates every target immediately before its journal write;
			// a second full-tree VerifyTarget walk here only doubled I/O.
			if e := createStage(s.Data, j.Root, id, j.Req.Plan); e != nil {
				return e
			}
		}
		if e := ContextError(j.Ctx); e != nil {
			return e
		}
		s.Mu.Lock()
		if j.Ctx.Err() != nil || Terminal(j.State) || j.State != "checking" {
			s.Mu.Unlock()
			return ErrCancelled
		}
		j.Grant = ID() + ID()
		j.Message = "已批准，等待传输"
		j.Touched = time.Now()
		record := interruptedRecord(j)
		s.Mu.Unlock()
		if j.Resumable {
			s.ResumeStoreMu.Lock()
			if e := s.writeInterruptedRecordLocked(record); e != nil {
				s.ResumeStoreMu.Unlock()
				return fmt.Errorf("保存续传状态失败：%w", e)
			}
			s.ResumeStoreMu.Unlock()
		}
		s.Mu.Lock()
		if j.Ctx.Err() != nil || Terminal(j.State) || j.State != "checking" {
			s.Mu.Unlock()
			return ErrCancelled
		}
		j.State = "approved"
		s.Mu.Unlock()
		s.emit("state", nil)
		return nil
	}()
	if work != nil {
		if j.Ctx.Err() != nil {
			s.Finish(j, "cancelled", ErrCancelled.Error())
		} else {
			s.Finish(j, "failed", work.Error())
		}
	}
	return work
}

func (s *Service) authorized(id, grant, direction string) (*Job, error) {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	j := s.Jobs[id]
	if j != nil && j.PausedBy != "" {
		return nil, ErrPaused
	}
	if j == nil || (j.State != "approved" && j.State != "transferring" && j.State != "applying") || j.Req.Direction != direction || grant == "" || !hmac.Equal([]byte(grant), []byte(j.Grant)) || j.Ctx.Err() != nil {
		return nil, fmt.Errorf("传输尚未批准或授权已失效")
	}
	j.Touched = time.Now()
	return j, nil
}
