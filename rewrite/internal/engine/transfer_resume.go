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
// The receiver owns a plan, staging area and possibly a source snapshot for
// every such job, so explicit discard cannot be the only cleanup path.
const ResumeRetention = 7 * 24 * time.Hour

// Suspend keeps a snapshot transfer resumable when the sender cancels. A
// receiver-side rejection remains terminal and must use Cancel.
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

// Interrupt keeps a snapshot-backed transfer's stage, plan, verified files and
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
	oldCtx, oldCancel := j.Ctx, j.Cancel
	oldGrant, oldResumeGrant := j.Grant, j.ResumeGrant
	oldState, oldMessage, oldTouched := j.State, j.Message, j.Touched
	ctx, cancel := context.WithCancel(s.ctx)
	j.Ctx = ctx
	j.Cancel = cancel
	j.ResumeGrant = oldGrant
	j.Grant = ID() + ID()
	j.State = "approved"
	j.Message = "已同意续传"
	j.Touched = time.Now()
	// Persist the rotated grant before the sender can observe it. Holding the
	// state lock across one small per-job write also means a failed write can
	// roll back cleanly instead of leaving an approval that disappears on the
	// next restart.
	if err := s.writeInterruptedRecordLocked(interruptedRecord(j)); err != nil {
		cancel()
		j.Ctx, j.Cancel = oldCtx, oldCancel
		j.Grant, j.ResumeGrant = oldGrant, oldResumeGrant
		j.State, j.Message, j.Touched = oldState, oldMessage, oldTouched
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
	s.Mu.Lock()
	defer s.Mu.Unlock()
	j := s.Jobs[id]
	if j == nil || (j.State != "approved" && j.State != "transferring" && j.State != "paused") || !hmac.Equal([]byte(grant), []byte(j.Grant)) {
		return ResumeReply{}, fmt.Errorf("续传授权已失效")
	}
	completed := make([]string, 0, len(j.Verified))
	for name := range j.Verified {
		completed = append(completed, name)
	}
	return ResumeReply{Grant: j.Grant, Completed: completed}, nil
}
