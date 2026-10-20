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
	s.persistInterrupted()
	s.emit("state", nil)
}

// ResumeJob issues a fresh grant for an interrupted job. It does not resend
// completed files; the caller filters the plan using Completed.
func (s *Service) DiscardInterrupted(id, grant string) error {
	s.Mu.Lock()
	j := s.Jobs[id]
	ok := j != nil && j.State == "interrupted" && hmac.Equal([]byte(grant), []byte(j.Grant))
	s.Mu.Unlock()
	if !ok {
		return fmt.Errorf("续传已失效")
	}
	s.Finish(j, "cancelled", "用户放弃续传")
	s.removeInterrupted(id)
	return nil
}

// RequestResume turns an interrupted task into a waiting approval. The sender
// still needs the receiver to approve, so an old grant cannot silently restart
// a long transfer.
func (s *Service) RequestResume(id, grant string) error {
	s.Mu.Lock()
	j := s.Jobs[id]
	if j == nil || j.State != "interrupted" || !hmac.Equal([]byte(grant), []byte(j.Grant)) {
		s.Mu.Unlock()
		return fmt.Errorf("续传已失效，请重新检查")
	}
	j.State = "resume-waiting"
	j.Message = "等待对端同意续传"
	j.Touched = time.Now()
	s.Mu.Unlock()
	s.emit("state", nil)
	return nil
}

// ApproveResume is called by the receiving app after the user confirms. It
// issues a fresh grant but does not re-run approval stage preparation: the
// interrupted task already owns its plan and staging area.
func (s *Service) ApproveResume(id string) error {
	s.Mu.Lock()
	j := s.Jobs[id]
	if j == nil || j.State != "resume-waiting" {
		s.Mu.Unlock()
		return fmt.Errorf("续传申请已失效")
	}
	ctx, cancel := context.WithCancel(s.ctx)
	j.Ctx = ctx
	j.Cancel = cancel
	j.Grant = ID() + ID()
	j.State = "approved"
	j.Message = "已同意续传"
	j.Touched = time.Now()
	s.Mu.Unlock()
	s.emit("state", nil)
	return nil
}

func (s *Service) ResumeInfo(id, grant string) (ResumeReply, error) {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	j := s.Jobs[id]
	if j == nil || (j.State != "approved" && j.State != "transferring") || !hmac.Equal([]byte(grant), []byte(j.Grant)) {
		return ResumeReply{}, fmt.Errorf("续传授权已失效")
	}
	completed := make([]string, 0, len(j.Verified))
	for name := range j.Verified {
		completed = append(completed, name)
	}
	return ResumeReply{Grant: j.Grant, Completed: completed}, nil
}
