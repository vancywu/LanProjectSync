package engine

import (
	"crypto/hmac"
	"encoding/hex"
	"fmt"
	"path/filepath"
)

type SyncAuthorization struct {
	ID        string `json:"id"`
	Device    string `json:"device"`
	Name      string `json:"name"`
	Project   string `json:"project"`
	Root      string `json:"root"`
	TokenHash string `json:"token_hash"`
}

func validApprovalToken(token string) bool {
	b, e := hex.DecodeString(token)
	return e == nil && len(b) == 32
}
func (req Request) CanAuthorizeSync() bool {
	return req.Initiator != InitiatorAgent && req.Kind == "project" && req.RequesterID != "" && validApprovalToken(req.AutoToken)
}

func (s *Service) autoAuthorizedLocked(req Request, root string) bool {
	if !req.CanAuthorizeSync() {
		return false
	}
	project, exists := s.Config.Projects[req.Project]
	if !exists || filepath.Clean(project.Path) != filepath.Clean(root) {
		return false
	}
	hash := Digest([]byte(req.AutoToken))
	for _, g := range s.Config.SyncAuthorizations {
		if g.Device == req.RequesterID && g.Project == req.Project && filepath.Clean(g.Root) == filepath.Clean(root) && hmac.Equal([]byte(g.TokenHash), []byte(hash)) {
			return true
		}
	}
	return false
}

// Local approval only: this method is never exposed as a LAN operation.
func (s *Service) AuthorizeSync(id string) error {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	j := s.Jobs[id]
	if j == nil || j.State != "waiting" || !j.Req.CanAuthorizeSync() {
		return fmt.Errorf("此申请无法保存自动批准授权，请两端使用新版")
	}
	p, ok := s.Config.Projects[j.Req.Project]
	if !ok || filepath.Clean(p.Path) != filepath.Clean(j.Root) {
		return fmt.Errorf("项目已变化，请重新申请")
	}
	old := s.Config.SyncAuthorizations
	updated := map[string]SyncAuthorization{}
	for key, g := range old {
		if g.Project != j.Req.Project || g.Device != j.Req.RequesterID {
			updated[key] = g
		}
	}
	grant := SyncAuthorization{ID: ID(), Device: j.Req.RequesterID, Name: j.Req.Requester, Project: j.Req.Project, Root: j.Root, TokenHash: Digest([]byte(j.Req.AutoToken))}
	updated[grant.ID] = grant
	s.Config.SyncAuthorizations = updated
	if err := AtomicJSON(filepath.Join(s.Data, "settings.json"), s.Config); err != nil {
		s.Config.SyncAuthorizations = old
		return err
	}
	return nil
}
func (s *Service) RevokeSyncAuthorization(id string) error {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	g, ok := s.Config.SyncAuthorizations[id]
	if !ok {
		return fmt.Errorf("授权不存在")
	}
	delete(s.Config.SyncAuthorizations, id)
	if err := AtomicJSON(filepath.Join(s.Data, "settings.json"), s.Config); err != nil {
		s.Config.SyncAuthorizations[id] = g
		return err
	}
	return nil
}
