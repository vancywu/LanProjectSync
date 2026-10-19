package updater

import (
	"os"
	"path/filepath"
	"strings"
	"time"
)

const shareManifestName = "share-manifest.json"

// loadLocalManifest lets this host advertise the exact signed release it is
// currently running. Without this, a newer host that has no pending candidate
// cannot act as a LAN update source at all. The sidecar next to the executable
// is produced by the release tooling; after any successful updater install we
// also persist the manifest in the data directory.
func (m *Manager) loadLocalManifest() {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	exe, err = filepath.Abs(exe)
	if err != nil {
		return
	}
	candidates := []string{
		filepath.Join(m.data, shareManifestName),
		filepath.Join(filepath.Dir(exe), "update-manifest.json"),
	}
	for _, path := range candidates {
		raw, readErr := os.ReadFile(path)
		if readErr != nil || len(raw) == 0 || len(raw) > MaxManifest {
			continue
		}
		verified, verifyErr := Verify(raw, m.key, time.Now())
		if verifyErr != nil || !manifestMatchesExecutable(exe, verified.Manifest) {
			continue
		}
		if verified.Manifest.Version != m.current || verified.Manifest.Sequence != m.sequence {
			continue
		}
		m.local = &verified
		m.localPath = exe
		if path != candidates[0] {
			_ = os.WriteFile(candidates[0], raw, 0600)
		}
		return
	}
}

func manifestMatchesExecutable(exe string, manifest Manifest) bool {
	info, err := os.Stat(exe)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	if manifest.Size != 0 && info.Size() != manifest.Size {
		return false
	}
	if manifest.SHA256 == "" {
		return true
	}
	hash, err := hashFile(exe)
	return err == nil && strings.EqualFold(hash, manifest.SHA256)
}

func (m *Manager) persistShareManifest(verified VerifiedManifest) {
	if len(verified.Envelope) == 0 {
		return
	}
	_ = os.MkdirAll(m.data, 0700)
	_ = os.WriteFile(filepath.Join(m.data, shareManifestName), verified.Envelope, 0600)
}

func (m *Manager) sharesCurrentExecutable() bool {
	return m.local != nil && m.localPath != ""
}

func (m *Manager) localChunk(digest string, index int) ([]byte, error) {
	if m.local == nil || m.local.Digest != digest || m.localPath == "" {
		return nil, os.ErrNotExist
	}
	return readManifestChunk(m.localPath, m.local.Manifest, index)
}

func readManifestChunk(path string, manifest Manifest, index int) ([]byte, error) {
	length, err := chunkLength(manifest, index)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data := make([]byte, length)
	if _, err := f.ReadAt(data, int64(index)*manifest.ChunkSize); err != nil {
		return nil, err
	}
	if !verifyChunk(data, manifest.Chunks[index]) {
		return nil, os.ErrInvalid
	}
	return data, nil
}

func sameManifest(a, b Manifest) bool {
	return a.Product == b.Product && a.Version == b.Version && a.Sequence == b.Sequence &&
		strings.EqualFold(a.SHA256, b.SHA256) && a.Size == b.Size
}
