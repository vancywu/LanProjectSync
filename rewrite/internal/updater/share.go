package updater

import (
	"errors"
	"os"
	"sort"

	"lanprojectsync/internal/engine"
)

func (m *Manager) UpdateManifest() ([]byte, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.candidate == nil {
		return nil, false
	}
	return append([]byte(nil), m.candidate.verified.Envelope...), true
}

func (m *Manager) ReadUpdateChunk(digest string, index int) ([]byte, error) {
	m.mu.Lock()
	if m.candidate == nil || digest != m.candidate.verified.Digest || index < 0 || index >= len(m.chunkReady) || !m.chunkReady[index] {
		m.mu.Unlock()
		return nil, errors.New("该更新分块尚未就绪")
	}
	c := m.candidate
	path := m.partialPath
	if m.view.Downloaded {
		path = m.readyPath
	}
	m.mu.Unlock()
	length, err := chunkLength(c.verified.Manifest, index)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data := make([]byte, length)
	if _, err := f.ReadAt(data, int64(index)*ChunkSize); err != nil {
		return nil, err
	}
	if !verifyChunk(data, c.verified.Manifest.Chunks[index]) {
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
			out = append(out, PeerSource{Address: p.Address, Code: code})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Address < out[j].Address })
	return out
}
