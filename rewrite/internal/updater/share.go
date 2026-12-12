package updater

import (
	"errors"
	"os"
	"sort"

	"lanprojectsync/internal/engine"
)

func (m *Manager) UpdateManifest(product string) ([]byte, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if product != m.product {
		return nil, false
	}
	// Never advertise a partially downloaded candidate: a LAN client would
	// receive a manifest whose remaining chunks this host cannot serve.
	if m.candidate != nil && m.candidateReadyLocked() {
		return append([]byte(nil), m.candidate.verified.Envelope...), true
	}
	if m.local != nil {
		return append([]byte(nil), m.local.Envelope...), true
	}
	return nil, false
}

func (m *Manager) candidateReadyLocked() bool {
	if m.candidate == nil {
		return false
	}
	if m.view.Downloaded {
		return true
	}
	if len(m.chunkReady) != len(m.candidate.verified.Manifest.Chunks) {
		return false
	}
	for _, ready := range m.chunkReady {
		if !ready {
			return false
		}
	}
	return true
}

func (m *Manager) ReadUpdateChunk(product, digest string, index int) ([]byte, error) {
	m.mu.Lock()
	if product != m.product {
		m.mu.Unlock()
		return nil, errors.New("该更新产品不存在")
	}
	c := m.candidate
	path := ""
	var manifest Manifest
	if c != nil && c.verified.Digest == digest && index >= 0 && index < len(m.chunkReady) {
		if m.view.Downloaded {
			path = m.readyPath
		} else if m.chunkReady[index] {
			path = m.partialPath
		}
		manifest = c.verified.Manifest
	}
	if path == "" && m.local != nil && m.local.Digest == digest {
		path = m.localPath
		manifest = m.local.Manifest
	}
	m.mu.Unlock()
	if path == "" {
		return nil, errors.New("该更新分块尚未就绪")
	}
	data, err := readManifestChunk(path, manifest, index)
	if err != nil {
		return nil, errors.New("本地更新分块校验失败")
	}
	return data, nil
}

func (m *Manager) Cancel() {
	m.mu.Lock()
	cancel, checkCancel := m.cancel, m.checkCancel
	m.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if checkCancel != nil {
		checkCancel()
	}
}

func (m *Manager) ReadyPath() (string, error) {
	path, _, err := m.ReadyArtifact()
	return path, err
}

func (m *Manager) ReadyInfo() (string, string, error) {
	path, verified, err := m.ReadyArtifact()
	return path, verified.Manifest.SHA256, err
}

func (m *Manager) ReadyArtifact() (string, VerifiedManifest, error) {
	m.mu.Lock()
	if !m.view.CanInstall || m.readyPath == "" || m.candidate == nil || m.candidate.verified.Manifest.Product != m.product {
		m.mu.Unlock()
		return "", VerifiedManifest{}, errors.New("更新文件尚未准备好")
	}
	path, verified := m.readyPath, m.candidate.verified
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) || (err == nil && (!info.Mode().IsRegular() || info.Size() != verified.Manifest.Size)) {
		m.selectCandidateLocked(m.candidate)
		m.view.Status = "更新文件缺失或不完整，请重新下载"
		m.mu.Unlock()
		m.notify()
		return "", VerifiedManifest{}, errors.New("更新文件缺失或不完整，请重新下载")
	}
	m.mu.Unlock()
	if err != nil {
		return "", VerifiedManifest{}, err
	}
	return path, verified, nil
}

func (m *Manager) MarkInstalled() {
	m.mu.Lock()
	if m.candidate != nil && m.readyPath != "" {
		verified := m.candidate.verified
		m.local = &verified
		m.localPath = m.readyPath
		m.candidate = nil
		m.chunkReady = nil
		m.partialPath = ""
		m.statePath = ""
		m.readyPath = ""
		m.current = verified.Manifest.Version
		m.sequence = verified.Manifest.Sequence
		m.view.CurrentVersion = m.current
		m.view.Available = false
		m.view.Downloaded = false
		m.view.CanInstall = false
		m.view.Status = "界面资源已更新，可重新加载界面"
		m.view.Error = ""
	}
	local := m.local
	m.mu.Unlock()
	if local != nil {
		m.persistShareManifest(*local)
	}
	m.notify()
}

func (m *Manager) setError(status string, err error) {
	m.mu.Lock()
	m.view.Status = status
	m.view.Error = err.Error()
	m.mu.Unlock()
	m.notify()
}

func (m *Manager) notify() {
	if m.changed != nil {
		m.changed()
	}
}

func Sources(peers []engine.Peer, code string) []PeerSource {
	out := make([]PeerSource, 0, len(peers))
	for _, p := range peers {
		if p.Verified && engine.Now()-p.Seen < 30 && p.Address != "" {
			out = append(out, PeerSource{Address: p.Address, Code: code, Name: p.Name})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Address < out[j].Address })
	return out
}
