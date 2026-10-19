package updater

import (
	"errors"
	"sort"

	"lanprojectsync/internal/engine"
)

func (m *Manager) UpdateManifest() ([]byte, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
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

func (m *Manager) ReadUpdateChunk(digest string, index int) ([]byte, error) {
	m.mu.Lock()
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
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.view.CanInstall || m.readyPath == "" {
		return "", errors.New("更新文件尚未准备好")
	}
	return m.readyPath, nil
}

func (m *Manager) ReadyInfo() (string, string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.view.CanInstall || m.readyPath == "" || m.candidate == nil {
		return "", "", errors.New("更新文件尚未准备好")
	}
	return m.readyPath, m.candidate.verified.Manifest.SHA256, nil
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
