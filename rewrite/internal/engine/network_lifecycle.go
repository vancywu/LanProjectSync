package engine

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"
)

func (s *Service) Commit(j *Job) error {
	s.Mu.Lock()
	if j.Busy > 0 || j.Applying {
		s.Mu.Unlock()
		return fmt.Errorf("文件仍在传输")
	}
	j.Applying = true
	j.State = "applying"
	j.Message = "正在校验并应用文件"
	s.Mu.Unlock()
	s.emit("state", nil)
	report := func(p Progress) { p.TaskID = j.ID; s.Mu.Lock(); j.Progress = p; s.Mu.Unlock(); s.Report(p) }
	verified := j.Verified
	_, failures, e := ApplyWithBackupPartial(j.Ctx, j.Root, s.Data, j.ID, j.Req.Plan, j.Req.Excludes, j.Req.Kind != "project", verified, s.Cache, report, j.BackupEnabled)
	s.Mu.Lock()
	j.Applying = false
	s.Mu.Unlock()
	if e != nil {
		// A resumable session must survive an interrupted apply the same way it
		// survives an interrupted transfer: keep the stage and journal so the
		// sender's recorded session can actually be resumed instead of falling
		// through to a terminal state that the history page reports as expired.
		msg := e.Error()
		if j.Ctx.Err() != nil {
			msg = ErrCancelled.Error()
		}
		if j.Resumable {
			s.Interrupt(j, msg)
		} else if j.Ctx.Err() != nil {
			s.Finish(j, "cancelled", ErrCancelled.Error())
		} else {
			s.Finish(j, "failed", e.Error())
		}
		return e
	}
	message := "同步完成"
	if j.BackupEnabled {
		message += "，旧版本已保留"
	}
	if n := failureCount(failures); n > 0 {
		message += fmt.Sprintf("，%d 个文件未应用（可能被占用或无权限），可在历史页重试", n)
	}
	if n := changedCount(failures); n > 0 {
		message += fmt.Sprintf("，%d 个文件在应用前已被修改，已跳过（未覆盖你的改动）", n)
	}
	if n := len(j.Req.Plan.Skipped); n > 0 {
		message += fmt.Sprintf("，跳过 %d 项链接/无效名称（未完全一致）", n)
	}
	s.Finish(j, "complete", message)
	return nil
}

func (s *Service) Finish(j *Job, state, message string) {
	s.Mu.Lock()
	if j == nil {
		s.Mu.Unlock()
		return
	}
	if Terminal(j.State) {
		busy := j.Busy > 0 || j.Applying
		root, id := j.Root, j.ID
		if !busy {
			s.releaseLocksLocked(j)
			j.Req.Plan = Plan{}
			j.Copy = nil
			j.SourceStamps = nil
			j.Verified = nil
			j.Active = nil
		}
		s.Mu.Unlock()
		if !busy {
			s.closeJobRanges(j)
		}
		if !busy && root != "" {
			cleanupStage(s.Data, root, id)
			folder := filepath.Join(s.Data, "backups", id)
			if _, err := os.Stat(filepath.Join(folder, "journal.json")); os.IsNotExist(err) {
				os.RemoveAll(folder)
			}
		}
		return
	}
	j.State = state
	j.Message = message
	j.Grant = ""
	j.Cancel()
	cancels := make([]context.CancelFunc, 0, len(j.Cancels))
	for _, cancel := range j.Cancels {
		cancels = append(cancels, cancel)
	}
	busy := j.Busy > 0 || j.Applying
	if !busy {
		s.releaseLocksLocked(j)
	}
	name := j.Req.Filename
	if j.Req.Kind == "single-directory" {
		name = j.Req.Directory
	}
	if j.Req.Kind == "project" {
		name = s.Config.Projects[j.Req.Project].Name
	}
	progress := j.Progress
	if Terminal(state) {
		// 终态记录会长期留在历史里；把进度标成 done，消费方就不会再把它
		// 当成进行中的任务（否则会停在 100%/99% 的进度条上）。
		progress.Phase = "done"
		progress.Speed = 0
	}
	record := JobView{ID: j.ID, Name: name, State: state, Message: message, Kind: j.Req.Kind, Direction: j.Req.Direction, Requester: j.Req.Requester, Created: j.Created, Summary: j.Summary, Progress: progress}
	found := false
	for i, v := range s.Completed {
		if v.ID == j.ID {
			s.Completed[i] = record
			found = true
			break
		}
	}
	if !found {
		s.Completed = append(s.Completed, record)
	}
	sort.Slice(s.Completed, func(i, j int) bool { return s.Completed[i].Created > s.Completed[j].Created })
	if len(s.Completed) > 100 {
		s.Completed = s.Completed[:100]
	}
	AtomicJSON(filepath.Join(s.Data, "incoming.json"), s.Completed)
	if !busy {
		j.Req.Plan = Plan{}
		j.Copy = nil
		j.SourceStamps = nil
		j.Verified = nil
		j.Active = nil
	}
	s.Mu.Unlock()
	if err := s.removeInterrupted(j.ID); err != nil {
		s.emit("log", "清理续传记录失败："+err.Error())
	}
	for _, cancel := range cancels {
		cancel()
	}
	if !busy {
		s.closeJobRanges(j)
	}
	if !busy && j.Root != "" {
		if !RetryExists(s.Data, j.ID) {
			cleanupStage(s.Data, j.Root, j.ID)
		}
		folder := filepath.Join(s.Data, "backups", j.ID)
		if _, err := os.Stat(filepath.Join(folder, "journal.json")); os.IsNotExist(err) {
			if !RetryExists(s.Data, j.ID) {
				os.RemoveAll(folder)
			}
		}
	}
	if !busy && j.SnapshotID != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		if err := s.deleteSourceSnapshot(ctx, j.SnapshotID); err != nil {
			s.emit("log", "清理任务快照失败："+err.Error())
		}
		cancel()
	}
	s.Report(Progress{Phase: "idle"})
	s.emit("state", nil)
}

// ClearHistory removes completed transfer records while preserving active
// jobs, project files, backups, and logs. It persists the empty incoming
// history so a restart does not restore it.
func (s *Service) ClearHistory() error {
	s.Mu.Lock()
	old := s.Completed
	s.Completed = []JobView{}
	removed := map[string]*Job{}
	for id, j := range s.Jobs {
		if Terminal(j.State) && j.Busy == 0 && !j.Applying {
			removed[id] = j
			delete(s.Jobs, id)
		}
	}
	err := AtomicJSON(filepath.Join(s.Data, "incoming.json"), s.Completed)
	if err != nil {
		s.Completed = old
		for id, j := range removed {
			s.Jobs[id] = j
		}
		s.Mu.Unlock()
		return err
	}
	s.Mu.Unlock()
	s.emit("state", nil)
	return nil
}

func (s *Service) Cancel(id string, reject bool) {
	s.Mu.Lock()
	j := s.Jobs[id]
	if j == nil || Terminal(j.State) {
		s.Mu.Unlock()
		return
	}
	j.Cancel()
	cancels := make([]context.CancelFunc, 0, len(j.Cancels))
	for _, cancel := range j.Cancels {
		cancels = append(cancels, cancel)
	}
	can := j.Busy == 0 && !j.Applying && j.State != "checking"
	s.Mu.Unlock()
	for _, cancel := range cancels {
		cancel()
	}
	if can {
		state := "cancelled"
		if reject {
			state = "rejected"
		}
		s.Finish(j, state, "操作已取消")
	}
}

// resumableIdleExpired reports whether a resumable job has been idle long
// enough to reclaim its plan, stage and snapshot. Busy/applying jobs and jobs
// with no touched timestamp are never expired by this path.
func resumableIdleExpired(j *Job, now time.Time) bool {
	if j == nil || !j.Resumable || j.Busy != 0 || j.Applying || j.Touched.IsZero() {
		return false
	}
	if !resumableStoreState(j.State) {
		return false
	}
	return now.Sub(j.Touched) >= ResumeRetention
}

func (s *Service) maintain() {
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()
	lastDevicePulse := time.Now()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-ticker.C:
			now := time.Now()
			s.Mu.Lock()
			devicesChanged := false
			expired := []*Job{}
			expiredResumable := []*Job{}
			s.pruneNoncesLocked(now)
			s.pruneAuthFailuresLocked(now)
			for id, j := range s.Jobs {
				if Terminal(j.State) && j.Busy == 0 && !j.Applying && now.Sub(j.Touched) > 30*time.Minute {
					delete(s.Jobs, id)
					continue
				}
				// A resumable job can legitimately sit through a reconnect or
				// an approval decision. Keep it, but reclaim it after a bounded
				// idle period instead of retaining its plan/stage/snapshot
				// forever when the other side disappears.
				if resumableIdleExpired(j, now) {
					expiredResumable = append(expiredResumable, j)
					continue
				}
				if !Terminal(j.State) && !j.Applying && j.Busy == 0 && now.Sub(j.Touched) > 10*time.Minute &&
					(!j.Resumable || !resumableStoreState(j.State)) {
					expired = append(expired, j)
				}
			}
			for id, p := range s.Peers {
				if Now()-p.ConnectionSeen > 12 && p.Connected {
					p.Connected = false
					s.Peers[id] = p
					devicesChanged = true
					go s.emit("peer-disconnected", p)
				}
			}
			s.Mu.Unlock()
			for _, j := range expired {
				s.Cancel(j.ID, false)
			}
			for _, j := range expiredResumable {
				s.Finish(j, "expired", "续传会话超过 7 天未活动，已自动结束并清理")
			}
			if devicesChanged || time.Since(lastDevicePulse) >= 15*time.Second {
				s.emit("devices", nil)
				lastDevicePulse = time.Now()
			}
		}
	}
}

// Stop admitting requests while changing a shared key; active work is never cancelled.
func (s *Service) BeginReconfigure() error {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	if s.Reconfiguring || s.Scanning > 0 || len(s.Locks) > 0 {
		return fmt.Errorf("请先结束当前任务")
	}
	for _, job := range s.Jobs {
		if !Terminal(job.State) {
			return fmt.Errorf("请先处理待审批申请")
		}
	}
	s.Reconfiguring = true
	return nil
}

func (s *Service) EndReconfigure() { s.Mu.Lock(); s.Reconfiguring = false; s.Mu.Unlock() }
