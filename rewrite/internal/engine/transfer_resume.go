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

func (s *Service) ResumeJob(id, grant string) (ResumeReply, error) {
	s.Mu.Lock()
	j := s.Jobs[id]
	if j == nil || j.State != "interrupted" || j.Busy > 0 || !hmac.Equal([]byte(grant), []byte(j.Grant)) {
		s.Mu.Unlock()
		return ResumeReply{}, fmt.Errorf("续传已失效，请重新检查")
	}
	ctx, cancel := context.WithCancel(s.ctx)
	j.Ctx = ctx
	j.Cancel = cancel
	j.Grant = ID() + ID()
	j.State = "approved"
	j.Message = "继续传输"
	j.PausedBy = ""
	j.Touched = time.Now()
	completed := make([]string, 0, len(j.Verified))
	for name := range j.Verified {
		completed = append(completed, name)
	}
	reply := ResumeReply{Grant: j.Grant, Completed: completed}
	s.Mu.Unlock()
	s.removeInterrupted(id)
	s.emit("state", nil)
	return reply, nil
}
