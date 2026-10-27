package engine

import (
	"errors"
	"time"
)

func (s *Service) rememberNonce(nonce string, now time.Time) error {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	if _, exists := s.Nonces[nonce]; exists {
		return errors.New("拒绝重复请求")
	}
	if len(s.Nonces) >= maxRememberedNonces {
		// Reclaim expired nonces before rejecting: the periodic maintain pass
		// runs every 30 seconds, so a burst could otherwise wedge every peer.
		s.pruneNoncesLocked(now)
		if len(s.Nonces) >= maxRememberedNonces {
			return errors.New("请求过于频繁，请稍后重试")
		}
	}
	s.Nonces[nonce] = now
	return nil
}

func (s *Service) pruneNoncesLocked(now time.Time) {
	for nonce, created := range s.Nonces {
		if now.Sub(created) > nonceLifetime {
			delete(s.Nonces, nonce)
		}
	}
}

func (s *Service) authBlocked(host string, now time.Time) bool {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	f, ok := s.AuthFailures[host]
	if !ok {
		return false
	}
	if f.BlockedUntil.After(now) {
		return true
	}
	if now.Sub(f.Started) > authFailureWindow {
		delete(s.AuthFailures, host)
	}
	return false
}

func (s *Service) recordAuthFailure(host string, now time.Time) {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	if s.AuthFailures == nil {
		s.AuthFailures = make(map[string]authFailure)
	}
	f, ok := s.AuthFailures[host]
	if !ok || now.Sub(f.Started) > authFailureWindow {
		if len(s.AuthFailures) >= maxAuthFailureHosts {
			for address, previous := range s.AuthFailures {
				if now.Sub(previous.Started) > authFailureWindow && !previous.BlockedUntil.After(now) {
					delete(s.AuthFailures, address)
				}
			}
			if len(s.AuthFailures) >= maxAuthFailureHosts {
				return
			}
		}
		f = authFailure{Started: now}
	}
	f.Count++
	if f.Count >= maxAuthFailures {
		f.BlockedUntil = now.Add(authBlockDuration)
	}
	s.AuthFailures[host] = f
}

func (s *Service) clearAuthFailure(host string) {
	s.Mu.Lock()
	delete(s.AuthFailures, host)
	s.Mu.Unlock()
}

func (s *Service) pruneAuthFailuresLocked(now time.Time) {
	for host, failure := range s.AuthFailures {
		if now.Sub(failure.Started) > authFailureWindow && !failure.BlockedUntil.After(now) {
			delete(s.AuthFailures, host)
		}
	}
}
