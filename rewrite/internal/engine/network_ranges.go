package engine

import (
	"fmt"
)

func (s *Service) reserve(j *Job, names []string) error {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	if j.PausedBy != "" {
		return ErrPaused
	}
	if j.Applying || j.Ctx.Err() != nil {
		return ErrCancelled
	}
	for _, name := range names {
		if j.Active[name] {
			return fmt.Errorf("文件正在传输")
		}
		if len(j.RangeActive[name]) > 0 {
			return fmt.Errorf("文件正在传输")
		}
	}
	for _, name := range names {
		j.Active[name] = true
	}
	j.Busy++
	j.State = "transferring"
	return nil
}

func (s *Service) reserveRange(j *Job, name string, offset int64) error {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	if j.PausedBy != "" {
		return ErrPaused
	}
	if j.Applying || j.Ctx.Err() != nil {
		return ErrCancelled
	}
	if j.Active[name] {
		return fmt.Errorf("文件正在以单路方式传输")
	}
	if j.RangeActive == nil {
		j.RangeActive = map[string]map[int64]bool{}
	}
	if j.RangeActive[name] == nil {
		j.RangeActive[name] = map[int64]bool{}
	}
	if j.RangeActive[name][offset] {
		return fmt.Errorf("文件分块正在传输")
	}
	j.RangeActive[name][offset] = true
	j.Busy++
	j.State = "transferring"
	return nil
}

func (s *Service) releaseRange(j *Job, name string, offset int64) {
	s.Mu.Lock()
	if chunks := j.RangeActive[name]; chunks != nil {
		delete(chunks, offset)
		if len(chunks) == 0 {
			delete(j.RangeActive, name)
		}
	}
	j.Busy--
	suspended := j.State == "interrupted" || j.State == "resume-waiting"
	idleSuspended := suspended && j.Busy == 0 && !j.Applying
	idleTerminal := Terminal(j.State) && j.Busy == 0 && !j.Applying
	finalState, finalMessage := j.State, j.Message
	if idleSuspended {
		s.releaseLocksLocked(j)
	}
	finish := j.Ctx.Err() != nil && j.Busy == 0 && !j.Applying && !suspended
	checkpoint := j.Ctx.Err() != nil && idleSuspended
	s.Mu.Unlock()
	if checkpoint {
		if err := s.persistInterrupted(j.ID); err != nil {
			s.emit("log", "保存续传状态失败："+err.Error())
		}
	}
	if finish {
		s.Finish(j, "cancelled", "操作已取消")
	} else if idleTerminal {
		s.Finish(j, finalState, finalMessage)
	}
}

func (s *Service) rangeState(j *Job, name string) *parallelChunkState {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	if j.RangeStates == nil {
		j.RangeStates = map[string]*parallelChunkState{}
	}
	state := j.RangeStates[name]
	if state == nil {
		state = &parallelChunkState{}
		j.RangeStates[name] = state
	}
	return state
}

func (s *Service) release(j *Job, names []string) {
	s.Mu.Lock()
	for _, name := range names {
		delete(j.Active, name)
	}
	j.Busy--
	suspended := j.State == "interrupted" || j.State == "resume-waiting"
	idleSuspended := suspended && j.Busy == 0 && !j.Applying
	idleTerminal := Terminal(j.State) && j.Busy == 0 && !j.Applying
	finalState, finalMessage := j.State, j.Message
	if idleSuspended {
		s.releaseLocksLocked(j)
	}
	finish := j.Ctx.Err() != nil && j.Busy == 0 && !j.Applying && !suspended
	checkpoint := j.Ctx.Err() != nil && idleSuspended
	s.Mu.Unlock()
	if checkpoint {
		if err := s.persistInterrupted(j.ID); err != nil {
			s.emit("log", "保存续传状态失败："+err.Error())
		}
	}
	if finish {
		s.Finish(j, "cancelled", "操作已取消")
	} else if idleTerminal {
		s.Finish(j, finalState, finalMessage)
	}
}
