package engine

import (
	"context"
	"crypto/hmac"
	"fmt"
	"time"
)

type ResumeReply struct {
	Grant     string   `json:"grant"`
	Completed []string `json:"completed"`
}

// ResumeRetention bounds how long a resumable job may sit without progress.
// The receiver owns a plan and staging area for each job, so explicit discard
// cannot be the only cleanup path.
const ResumeRetention = 7 * 24 * time.Hour

// Suspend keeps a transfer resumable when the sender cancels. A receiver-side
// rejection remains terminal and must use Cancel.
func (s *Service) Suspend(id, message string) bool {
	s.Mu.Lock()
	j := s.Jobs[id]
	if j == nil || Terminal(j.State) || !j.Resumable {
		s.Mu.Unlock()
		return false
	}
	switch j.State {
	case "approved", "transferring", "paused", "interrupted", "resume-waiting":
	default:
		s.Mu.Unlock()
		return false
	}
	s.Mu.Unlock()
	s.Interrupt(j, message)
	return true
}

// Interrupt keeps a transfer's stage, plan, verified files and
// large-file chunk markers alive for an explicit user resume. It is deliberately
// not terminal, so regular failure cleanup must not remove the stage.
func (s *Service) Interrupt(j *Job, message string) {
	if j == nil {
		return
	}
	s.Mu.Lock()
	if Terminal(j.State) || !j.Resumable {
		s.Mu.Unlock()
		return
	}
	j.State = "interrupted"
	j.Message = message
	j.Touched = time.Now()
	j.Cancel()
	if j.Busy == 0 && !j.Applying {
		s.releaseLocksLocked(j)
	}
	cancels := make([]context.CancelFunc, 0, len(j.Cancels))
	for _, cancel := range j.Cancels {
		cancels = append(cancels, cancel)
	}
	s.Mu.Unlock()
	for _, cancel := range cancels {
		cancel()
	}
	if err := s.persistInterrupted(j.ID); err != nil {
		s.emit("log", "保存续传状态失败："+err.Error())
	}
	s.emit("state", nil)
}

// ResumeJob issues a fresh grant for an interrupted job. It does not resend
// completed files; the caller filters the plan using Completed.
func (s *Service) DiscardInterrupted(id, grant string) error {
	s.Mu.Lock()
	j := s.Jobs[id]
	matches := j != nil && (hmac.Equal([]byte(grant), []byte(j.Grant)) ||
		(j.ResumeGrant != "" && hmac.Equal([]byte(grant), []byte(j.ResumeGrant))))
	state := ""
	if j != nil {
		state = j.State
	}
	s.Mu.Unlock()
	if !matches {
		return fmt.Errorf("续传已失效")
	}
	switch state {
	case "interrupted", "resume-waiting", "approved", "transferring", "paused":
		s.Finish(j, "cancelled", "用户放弃续传")
	case "cancelled", "complete", "failed", "rejected", "expired":
		// Already terminal; make repeated delete idempotent.
	default:
		return fmt.Errorf("续传已失效")
	}
	if err := s.removeInterrupted(id); err != nil {
		return fmt.Errorf("清理续传记录失败：%w", err)
	}
	return nil
}

// RequestResume turns an interrupted task into a waiting approval. The sender
// still needs the receiver to approve, so an old grant cannot silently restart
// a long transfer. The operation is idempotent across retries and across the
// approval race: a sender that lost the response may ask again while the task
// is already resume-waiting, approved, transferring, or paused. In those states
// the existing state is kept and the caller polls Status for the current grant.
// A pause is explicitly not terminal; deleting the sender's record here would
// force a new scan for a session that can still be resumed.
func (s *Service) RequestResume(id, grant string) error {
	s.ResumeStoreMu.Lock()
	s.Mu.Lock()
	j := s.Jobs[id]
	if j == nil {
		s.Mu.Unlock()
		s.ResumeStoreMu.Unlock()
		return fmt.Errorf("续传已失效，请重新检查")
	}
	matches := hmac.Equal([]byte(grant), []byte(j.Grant)) ||
		(j.ResumeGrant != "" && hmac.Equal([]byte(grant), []byte(j.ResumeGrant)))
	oldState, oldMessage, oldTouched := j.State, j.Message, j.Touched
	switch j.State {
	case "interrupted":
		if !matches {
			s.Mu.Unlock()
			s.ResumeStoreMu.Unlock()
			return fmt.Errorf("续传授权已失效")
		}
		j.State = "resume-waiting"
		j.Message = "等待对端同意续传"
		j.Touched = time.Now()
	case "resume-waiting", "approved", "transferring", "paused":
		if !matches {
			s.Mu.Unlock()
			s.ResumeStoreMu.Unlock()
			return fmt.Errorf("续传授权已失效")
		}
		// A pause is an arena state, not a terminal one. Keep the request
		// idempotent and let the sender observe the paused status with a
		// specific message instead of deleting its only resume record as
		// "gone".
		j.Touched = time.Now()
	default:
		s.Mu.Unlock()
		s.ResumeStoreMu.Unlock()
		return fmt.Errorf("续传已失效，请重新检查")
	}
	record := interruptedRecord(j)
	if err := s.writeInterruptedRecordLocked(record); err != nil {
		// A sender must not observe a wait/approve transition that will vanish
		// after this process restarts.
		j.State, j.Message, j.Touched = oldState, oldMessage, oldTouched
		s.Mu.Unlock()
		s.ResumeStoreMu.Unlock()
		return fmt.Errorf("保存续传状态失败：%w", err)
	}
	s.Mu.Unlock()
	s.ResumeStoreMu.Unlock()
	s.emit("state", nil)
	return nil
}

// ApproveResume is called by the receiving app after the user confirms. It
// issues a fresh grant but does not re-run approval stage preparation: the
// interrupted task already owns its plan and staging area.
func (s *Service) ApproveResume(id string) error {
	s.ResumeStoreMu.Lock()
	s.Mu.Lock()
	j := s.Jobs[id]
	if j == nil || j.State != "resume-waiting" {
		s.Mu.Unlock()
		s.ResumeStoreMu.Unlock()
		return fmt.Errorf("续传申请已失效")
	}
	if j.Busy > 0 || j.Applying {
		s.Mu.Unlock()
		s.ResumeStoreMu.Unlock()
		return fmt.Errorf("上一轮传输仍在结束，请稍后重试")
	}
	s.releaseLocksLocked(j)
	locks := s.PathLocksForSelections(j.Root, j.Req.Plan.Selections)
	for _, key := range locks {
		if s.PathLocked(key) {
			s.Mu.Unlock()
			s.ResumeStoreMu.Unlock()
			return errPathInUse
		}
	}
	for _, key := range locks {
		s.Locks[key] = true
	}
	j.Locks = locks
	oldCtx, oldCancel := j.Ctx, j.Cancel
	oldGrant, oldResumeGrant := j.Grant, j.ResumeGrant
	oldState, oldMessage, oldTouched, oldPausedBy := j.State, j.Message, j.Touched, j.PausedBy
	ctx, cancel := context.WithCancel(s.ctx)
	j.Ctx = ctx
	j.Cancel = cancel
	j.ResumeGrant = oldGrant
	j.Grant = ID() + ID()
	j.State = "approved"
	j.Message = "已同意续传"
	j.PausedBy = ""
	j.Touched = time.Now()
	// Persist the rotated grant before the sender can observe it. Holding the
	// state lock across one small per-job write also means a failed write can
	// roll back cleanly instead of leaving an approval that disappears on the
	// next restart.
	if err := s.writeInterruptedRecordLocked(interruptedRecord(j)); err != nil {
		s.releaseLocksLocked(j)
		cancel()
		j.Ctx, j.Cancel = oldCtx, oldCancel
		j.Grant, j.ResumeGrant = oldGrant, oldResumeGrant
		j.State, j.Message, j.Touched, j.PausedBy = oldState, oldMessage, oldTouched, oldPausedBy
		s.Mu.Unlock()
		s.ResumeStoreMu.Unlock()
		return fmt.Errorf("保存续传授权失败：%w", err)
	}
	s.Mu.Unlock()
	s.ResumeStoreMu.Unlock()
	s.emit("state", nil)
	return nil
}

func (s *Service) ResumeInfo(id, grant string) (ResumeReply, error) {
	return s.ResumeInfoContext(context.Background(), id, grant)
}

func (s *Service) ResumeInfoContext(ctx context.Context, id, grant string) (ResumeReply, error) {
	s.Mu.Lock()
	j := s.Jobs[id]
	if j == nil || (j.State != "approved" && j.State != "transferring" && j.State != "paused") || !hmac.Equal([]byte(grant), []byte(j.Grant)) {
		s.Mu.Unlock()
		return ResumeReply{}, fmt.Errorf("续传授权已失效")
	}
	rootPath, err := StageDir(j.Root, j.ID)
	if err != nil {
		s.Mu.Unlock()
		return ResumeReply{}, err
	}
	verified := make(map[string]string, len(j.Verified))
	copies := make(map[string]Entry, len(j.Verified))
	for name, stamp := range j.Verified {
		verified[name] = stamp
		if entry := j.Copy[name]; entry != nil {
			copies[name] = *entry
		}
	}
	activeGrant := j.Grant
	s.Mu.Unlock()
	if len(verified) == 0 {
		return ResumeReply{Grant: activeGrant, Completed: []string{}}, nil
	}

	stage, err := OpenSafeRoot(rootPath)
	if err != nil {
		return ResumeReply{}, fmt.Errorf("续传暂存目录不可用：%w", err)
	}
	defer stage.Close()
	completed := make([]string, 0, len(verified))
	refreshed := make(map[string]string)
	stale := make(map[string]string)
	for name, oldStamp := range verified {
		if err := ContextError(ctx); err != nil {
			return ResumeReply{}, err
		}
		entry, exists := copies[name]
		if !exists {
			stale[name] = oldStamp
			continue
		}
		stamp, stampErr := rootEntryIdentity(stage, name)
		if stampErr == nil && stamp == oldStamp {
			completed = append(completed, name)
			continue
		}
		if stampErr == nil && entry.SHA != nil {
			hash, hashErr := RootHash(ctx, stage, name)
			if hashErr != nil && ctx.Err() != nil {
				return ResumeReply{}, ContextError(ctx)
			}
			if hashErr == nil && hash == entry.Hash() {
				completed = append(completed, name)
				refreshed[name] = stamp
				continue
			}
		}
		stale[name] = oldStamp
	}

	if len(stale)+len(refreshed) > 0 {
		s.ResumeStoreMu.Lock()
		s.Mu.Lock()
		if s.Jobs[id] != j || !hmac.Equal([]byte(activeGrant), []byte(j.Grant)) || Terminal(j.State) {
			s.Mu.Unlock()
			s.ResumeStoreMu.Unlock()
			return ResumeReply{}, fmt.Errorf("续传授权已失效")
		}
		original := make(map[string]string, len(stale)+len(refreshed))
		for name, stamp := range stale {
			if j.Verified[name] == stamp {
				original[name] = stamp
				delete(j.Verified, name)
			}
		}
		for name, stamp := range refreshed {
			if current, ok := j.Verified[name]; ok && current == verified[name] {
				original[name] = current
				j.Verified[name] = stamp
			}
		}
		if j.Resumable && resumableStoreState(j.State) {
			if err := s.writeInterruptedRecordLocked(interruptedRecord(j)); err != nil {
				for name, stamp := range original {
					j.Verified[name] = stamp
				}
				s.Mu.Unlock()
				s.ResumeStoreMu.Unlock()
				return ResumeReply{}, fmt.Errorf("保存续传校验状态失败：%w", err)
			}
		}
		s.Mu.Unlock()
		s.ResumeStoreMu.Unlock()
	}
	return ResumeReply{Grant: activeGrant, Completed: completed}, nil
}
