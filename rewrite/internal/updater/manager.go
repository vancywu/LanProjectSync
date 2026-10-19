package updater

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"lanprojectsync/internal/engine"
)

type PeerSource struct {
	Address string
	Code    string
}

type PeerProvider interface {
	UpdateManifest() ([]byte, bool)
	ReadUpdateChunk(string, int) ([]byte, error)
}

type Preferences struct {
	AutoCheck    bool `json:"auto_check"`
	AutoDownload bool `json:"auto_download"`
}

type View struct {
	CurrentVersion string      `json:"current_version"`
	LatestVersion  string      `json:"latest_version"`
	Available      bool        `json:"available"`
	Status         string      `json:"status"`
	Error          string      `json:"error"`
	Notes          string      `json:"notes"`
	Progress       int64       `json:"progress"`
	Total          int64       `json:"total"`
	Downloaded     bool        `json:"downloaded"`
	CanInstall     bool        `json:"can_install"`
	HasKey         bool        `json:"has_key"`
	LastChecked    int64       `json:"last_checked"`
	Preferences    Preferences `json:"preferences"`
}

type candidate struct {
	verified VerifiedManifest
	assetURL string
	peers    []PeerSource
}

type partialState struct {
	Digest string `json:"digest"`
	Chunks []bool `json:"chunks"`
}

type Manager struct {
	mu          sync.Mutex
	data        string
	current     string
	sequence    uint64
	key         []byte
	peers       func() []PeerSource
	changed     func()
	view        View
	candidate   *candidate
	partialPath string
	statePath   string
	readyPath   string
	chunkReady  []bool
	provider    PeerProvider
	cancel      context.CancelFunc
	checkCancel context.CancelFunc
	checkID     uint64
	started     bool
}

var updateHTTPClient = &http.Client{
	Timeout: 3 * time.Minute,
	Transport: &http.Transport{
		Proxy: http.ProxyFromEnvironment, MaxIdleConns: 32, MaxIdleConnsPerHost: 8,
		IdleConnTimeout: 90 * time.Second, TLSHandshakeTimeout: 15 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second, ExpectContinueTimeout: time.Second,
	},
}

func NewManager(data, current, sequence, publicKey string, peers func() []PeerSource, changed func()) *Manager {
	seq, _ := strconv.ParseUint(sequence, 10, 64)
	var key []byte
	if publicKey != "" {
		decoded, err := base64.StdEncoding.DecodeString(publicKey)
		if err == nil {
			key, _ = ParsePublicKey(decoded)
		}
	}
	root := filepath.Join(data, "updates")
	_ = os.MkdirAll(root, 0700)
	m := &Manager{data: root, current: current, sequence: seq, key: key, peers: peers, changed: changed}
	m.view = View{CurrentVersion: current, Status: "尚未检查", HasKey: len(key) == 32, Preferences: Preferences{AutoCheck: true}}
	m.loadPreferences()
	return m
}

func (m *Manager) SetProvider(provider PeerProvider) {
	m.mu.Lock()
	m.provider = provider
	m.mu.Unlock()
}

func (m *Manager) View() View {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.view
}

func (m *Manager) Preferences() Preferences {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.view.Preferences
}

func (m *Manager) SetPreferences(p Preferences) error {
	m.mu.Lock()
	m.view.Preferences = p
	m.mu.Unlock()
	if err := engine.AtomicJSON(filepath.Join(m.data, "preferences.json"), p); err != nil {
		return err
	}
	m.notify()
	return nil
}

func (m *Manager) loadPreferences() {
	var p Preferences
	if raw, err := os.ReadFile(filepath.Join(m.data, "preferences.json")); err == nil && json.Unmarshal(raw, &p) == nil {
		m.view.Preferences = p
	}
}

func (m *Manager) Start(ctx context.Context) {
	m.mu.Lock()
	if m.started {
		m.mu.Unlock()
		return
	}
	m.started = true
	auto := m.view.Preferences.AutoCheck
	m.mu.Unlock()
	go func() {
		if auto {
			_ = m.Check(ctx)
		}
		ticker := time.NewTicker(24 * time.Hour)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if m.Preferences().AutoCheck {
					_ = m.Check(ctx)
				}
			}
		}
	}()
}

func (m *Manager) Check(parent context.Context) error {
	m.mu.Lock()
	if !m.view.HasKey {
		m.view.Status = "未配置更新签名密钥"
		m.view.Error = "此版本尚未嵌入发布验签公钥"
		m.view.LastChecked = time.Now().Unix()
		m.mu.Unlock()
		m.notify()
		return errors.New("此版本尚未嵌入发布验签公钥")
	}
	if m.cancel != nil || m.checkCancel != nil {
		m.mu.Unlock()
		return errors.New("正在检查或下载更新")
	}
	ctx, cancel := context.WithTimeout(parent, 45*time.Second)
	m.checkID++
	checkID := m.checkID
	m.checkCancel = cancel
	m.view.Status = "正在检查更新"
	m.view.Error = ""
	m.mu.Unlock()
	m.notify()
	defer func() {
		cancel()
		m.mu.Lock()
		if m.checkID == checkID {
			m.checkCancel = nil
		}
		m.mu.Unlock()
	}()

	peers := []PeerSource{}
	if m.peers != nil {
		peers = m.peers()
	}
	type result struct {
		verified VerifiedManifest
		assetURL string
		peer     *PeerSource
		err      error
	}
	results := make(chan result, len(peers)+1)
	go func() {
		envelope, assetURL, err := discoverRelease(ctx, &http.Client{Timeout: 20 * time.Second})
		if err != nil {
			results <- result{err: err}
			return
		}
		v, err := Verify(envelope, m.key, time.Now())
		results <- result{verified: v, assetURL: assetURL, err: err}
	}()
	for _, p := range peers {
		peer := p
		go func() {
			address := peer.Address
			if _, _, err := net.SplitHostPort(address); err != nil {
				address = net.JoinHostPort(address, strconv.Itoa(engine.Port))
			}
			client := engine.NewClient(address, peer.Code)
			defer client.Close()
			envelope, err := client.UpdateManifest(ctx)
			if err != nil {
				results <- result{err: err}
				return
			}
			v, err := Verify(envelope, m.key, time.Now())
			results <- result{verified: v, peer: &peer, err: err}
		}()
	}
	var best *candidate
	var failures []string
	resultCount := len(peers) + 1
	for i := 0; i < resultCount; i++ {
		select {
		case <-ctx.Done():
			m.setError("检查更新已取消", ctx.Err())
			return ctx.Err()
		case r := <-results:
			if r.err != nil {
				failures = append(failures, r.err.Error())
				continue
			}
			if r.verified.Manifest.Sequence <= m.sequence {
				continue
			}
			if best == nil || r.verified.Manifest.Sequence > best.verified.Manifest.Sequence {
				best = &candidate{verified: r.verified, assetURL: r.assetURL}
			}
			if best != nil && r.verified.Digest == best.verified.Digest {
				if r.assetURL != "" {
					best.assetURL = r.assetURL
				}
				if r.peer != nil {
					best.peers = append(best.peers, *r.peer)
				}
			}
		}
	}
	if best == nil {
		m.mu.Lock()
		m.candidate = nil
		m.view.Available = false
		m.view.LatestVersion = ""
		m.view.Notes = ""
		m.view.Progress, m.view.Total = 0, 0
		m.view.Downloaded, m.view.CanInstall = false, false
		m.view.LastChecked = time.Now().Unix()
		m.view.Status = "已是最新版本"
		m.view.Error = ""
		for _, failure := range failures {
			if failure != ErrNoRelease.Error() && failure != "对端没有可分享的更新" && failure != "此设备没有可分享的更新" {
				m.view.Status = "暂时无法检查更新"
				m.view.Error = failure
				break
			}
		}
		m.mu.Unlock()
		m.notify()
		return nil
	}
	if err := cleanupOtherCaches(m.data, best.verified.Digest); err != nil {
		m.setError("清理旧更新缓存失败", err)
		return err
	}
	m.mu.Lock()
	m.candidate = best
	m.view.Available = true
	m.view.LatestVersion = best.verified.Manifest.Version
	m.view.Notes = best.verified.Manifest.Notes
	m.view.Total = best.verified.Manifest.Size
	m.view.Progress = 0
	m.view.Downloaded = false
	m.view.CanInstall = false
	m.view.Status = "发现新版本"
	m.view.Error = ""
	m.view.LastChecked = time.Now().Unix()
	autoDownload := m.view.Preferences.AutoDownload
	m.mu.Unlock()
	if err := m.preparePartial(best); err != nil {
		m.setError("更新缓存初始化失败", err)
		return err
	}
	m.notify()
	m.mu.Lock()
	alreadyDownloaded := m.view.Downloaded
	m.mu.Unlock()
	if autoDownload && !alreadyDownloaded {
		m.mu.Lock()
		if m.checkID == checkID {
			m.checkCancel = nil
		}
		m.mu.Unlock()
		cancel()
		return m.Download(parent)
	}
	return nil
}
