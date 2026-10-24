package updater

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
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
	type manifestCandidate struct {
		path string
		raw  []byte
	}
	paths := []string{filepath.Join(m.data, shareManifestName)}
	var candidates []manifestCandidate
	for _, path := range paths {
		if raw, readErr := os.ReadFile(path); readErr == nil {
			candidates = append(candidates, manifestCandidate{path: path, raw: raw})
		}
	}
	if m.product == FrontendProductID {
		activePath := filepath.Join(filepath.Dir(m.data), "frontend", "current.json")
		if stored, readErr := os.ReadFile(activePath); readErr == nil && len(stored) <= MaxManifest*2 {
			var activation struct {
				Manifest string `json:"manifest"`
			}
			if json.Unmarshal(stored, &activation) == nil {
				if raw, decodeErr := base64.StdEncoding.DecodeString(activation.Manifest); decodeErr == nil {
					candidates = append(candidates, manifestCandidate{path: activePath, raw: raw})
				}
			}
		}
	}
	sidecar := filepath.Join(filepath.Dir(exe), m.manifest)
	if raw, readErr := os.ReadFile(sidecar); readErr == nil {
		candidates = append(candidates, manifestCandidate{path: sidecar, raw: raw})
	}
	for _, candidate := range candidates {
		raw := candidate.raw
		if len(raw) == 0 || len(raw) > MaxManifest {
			continue
		}
		verified, verifyErr := VerifyInstalled(raw, m.key)
		if verifyErr != nil || verified.Manifest.Product != m.product {
			continue
		}
		if verified.Manifest.Version != m.current || verified.Manifest.Sequence != m.sequence {
			continue
		}
		assetPaths := []string{filepath.Join(m.data, verified.Digest+"-"+m.asset), filepath.Join(filepath.Dir(exe), m.asset)}
		if m.product == FrontendProductID {
			assetPaths = append([]string{filepath.Join(filepath.Dir(m.data), "frontend", "bundles", verified.Digest+"-"+m.asset)}, assetPaths...)
		}
		if m.product == ProductID {
			assetPaths = append([]string{exe}, assetPaths...)
		}
		assetPath := ""
		for _, path := range assetPaths {
			if manifestMatchesFile(path, verified.Manifest) {
				assetPath = path
				break
			}
		}
		if assetPath == "" {
			continue
		}
		m.local = &verified
		m.localPath = assetPath
		if candidate.path != filepath.Join(m.data, shareManifestName) {
			_ = os.WriteFile(filepath.Join(m.data, shareManifestName), raw, 0600)
		}
		return
	}
}

func manifestMatchesExecutable(exe string, manifest Manifest) bool {
	return manifestMatchesFile(exe, manifest)
}

func manifestMatchesFile(exe string, manifest Manifest) bool {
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
