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
	Name    string
}

const (
	UpdateSourceLAN   = "lan"
	UpdateSourceGitee = "gitee"
)

var errCheckBusy = errors.New("正在检查或下载更新")

type PeerProvider interface {
	UpdateManifest(string) ([]byte, bool)
	ReadUpdateChunk(string, string, int) ([]byte, error)
}

type Preferences struct {
	AutoCheck    bool `json:"auto_check"`
	AutoDownload bool `json:"auto_download"`
}

type View struct {
	CurrentVersion string      `json:"current_version"`
	LatestVersion  string      `json:"latest_version"`
	Source         string      `json:"source,omitempty"`
	SourceName     string      `json:"source_name,omitempty"`
	GiteeVersion   string      `json:"gitee_version,omitempty"`
	GiteeSequence  uint64      `json:"gitee_sequence,omitempty"`
	GiteeAvailable bool        `json:"gitee_available"`
	Downgrade      bool        `json:"downgrade"`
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
	verified   VerifiedManifest
	assetURL   string
	peers      []PeerSource
	source     string
	sourceName string
}

type partialState struct {
	Digest string `json:"digest"`
	Chunks []bool `json:"chunks"`
}

type Manager struct {
	mu          sync.Mutex
	data        string
	product     string
	asset       string
	manifest    string
	current     string
	sequence    uint64
	key         []byte
	peers       func() []PeerSource
	changed     func()
	view        View
	candidate   *candidate
	gitee       *candidate
	local       *VerifiedManifest
	localPath   string
	partialPath string
	statePath   string
	readyPath   string
	chunkReady  []bool
	cancel      context.CancelFunc
	checkCancel context.CancelFunc
	checkID     uint64
	checkAgain  bool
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
	return NewArtifactManager(data, ProductID, DefaultAssetName(), DefaultManifestName(), current, sequence, publicKey, peers, changed)
}

func NewArtifactManager(data, product, asset, manifestName, current, sequence, publicKey string, peers func() []PeerSource, changed func()) *Manager {
	seq, _ := strconv.ParseUint(sequence, 10, 64)
	var key []byte
	if publicKey != "" {
		decoded, err := base64.StdEncoding.DecodeString(publicKey)
		if err == nil {
			key, _ = ParsePublicKey(decoded)
		}
	}
	rootName := "updates"
	if product != ProductID {
		rootName = product + "-updates"
	}
	root := filepath.Join(data, rootName)
	_ = os.MkdirAll(root, 0700)
	m := &Manager{data: root, product: product, asset: asset, manifest: manifestName, current: current, sequence: seq, key: key, peers: peers, changed: changed}
	m.view = View{CurrentVersion: current, Status: "尚未检查", HasKey: len(key) == 32, Preferences: Preferences{AutoCheck: true}}
	m.loadPreferences()
	m.loadLocalManifest()
	return m
}

func (m *Manager) UseGitee(parent context.Context) error {
	m.mu.Lock()
	if m.gitee == nil {
		m.mu.Unlock()
		return errors.New("尚未获取 Gitee 正式版本信息")
	}
	if m.cancel != nil || m.checkCancel != nil {
		m.mu.Unlock()
		return errors.New("更新检查或下载正在进行")
	}
	g := *m.gitee
	verified, err := Verify(g.verified.Envelope, m.key, time.Now())
	if err != nil || verified.Manifest.Product != m.product {
		m.mu.Unlock()
		if err != nil {
			return err
		}
		return errors.New("更新产品不匹配")
	}
	g.source = UpdateSourceGitee
	g.sourceName = "Gitee"
	ctx, cancel := context.WithCancel(parent)
	m.checkCancel = cancel
	m.selectCandidateLocked(&g)
	m.view.LatestVersion = g.verified.Manifest.Version
	m.view.Notes = g.verified.Manifest.Notes
	m.view.Source = UpdateSourceGitee
	m.view.SourceName = "Gitee"
	m.view.Downgrade = g.verified.Manifest.Sequence < m.sequence
	m.view.Status = "已选择 Gitee 正式版"
	m.view.Error = ""
	m.mu.Unlock()
	err = m.preparePartial(&g)
	if err == nil {
		err = ctx.Err()
	}
	cancel()
	m.mu.Lock()
	m.checkCancel = nil
	autoDownload := m.view.Preferences.AutoDownload && !m.view.Downloaded
	if err != nil {
		m.view.Status = "Gitee 更新缓存初始化失败"
		m.view.Error = err.Error()
	}
	m.mu.Unlock()
	m.notify()
	defer m.checkAgainIfIdle(parent)
	if err != nil {
		return err
	}
	if autoDownload {
		return m.Download(parent)
	}
	return nil
}

func (m *Manager) selectCandidateLocked(c *candidate) {
	m.candidate = c
	m.partialPath, m.statePath, m.readyPath, m.chunkReady = "", "", "", nil
	m.view.Available = c != nil
	m.view.Downloaded, m.view.CanInstall = false, false
	m.view.Progress, m.view.Total = 0, 0
	if c != nil {
		m.view.Total = c.verified.Manifest.Size
	}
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
		ticker := time.NewTicker(30 * time.Minute)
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

func (m *Manager) CheckSoon(parent context.Context) {
	m.mu.Lock()
	if m.checkCancel != nil || m.cancel != nil {
		m.checkAgain = true
		m.mu.Unlock()
		return
	}
	m.mu.Unlock()
	go func() {
		if err := m.Check(parent); errors.Is(err, errCheckBusy) {
			m.mu.Lock()
			m.checkAgain = true
			m.mu.Unlock()
			m.checkAgainIfIdle(parent)
		}
	}()
}

func (m *Manager) checkAgainIfIdle(parent context.Context) {
	m.mu.Lock()
	run := m.checkAgain && m.checkCancel == nil && m.cancel == nil
	if run {
		m.checkAgain = false
	}
	m.mu.Unlock()
	if run {
		go func() { _ = m.Check(parent) }()
	}
}

type updateResult struct {
	verified VerifiedManifest
	assetURL string
	peer     *PeerSource
	source   string
	err      error
}

// discoverCandidates 并发询问 Gitee 与所有 LAN 对端，收集通过验签的候选。
// 单个来源失败只记入 failures，不影响其他来源；整体取消才返回错误。
func (m *Manager) discoverCandidates(ctx context.Context) ([]*candidate, *candidate, []string, error) {
	peers := []PeerSource{}
	if m.peers != nil {
		peers = m.peers()
	}
	results := make(chan updateResult, len(peers)+1)
	go func() {
		giteeCtx, giteeCancel := context.WithTimeout(ctx, 8*time.Second)
		envelope, assetURL, err := discoverRelease(giteeCtx, &http.Client{Timeout: 8 * time.Second}, m.manifest, m.asset)
		giteeCancel()
		if err != nil {
			results <- updateResult{err: err}
			return
		}
		v, err := Verify(envelope, m.key, time.Now())
		if err == nil && v.Manifest.Product != m.product {
			err = errors.New("更新产品不匹配")
		}
		results <- updateResult{verified: v, assetURL: assetURL, source: UpdateSourceGitee, err: err}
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
			peerCtx, peerCancel := context.WithTimeout(ctx, 8*time.Second)
			envelope, err := client.UpdateManifest(peerCtx, m.product)
			peerCancel()
			if err != nil {
				results <- updateResult{err: err}
				return
			}
			v, err := Verify(envelope, m.key, time.Now())
			if err == nil && v.Manifest.Product != m.product {
				err = errors.New("更新产品不匹配")
			}
			results <- updateResult{verified: v, peer: &peer, source: UpdateSourceLAN, err: err}
		}()
	}
	var lanCandidates []*candidate
	var giteeCandidate *candidate
	var failures []string
	resultCount := len(peers) + 1
	for i := 0; i < resultCount; i++ {
		select {
		case <-ctx.Done():
			m.setError("检查更新已取消", ctx.Err())
			return nil, nil, nil, ctx.Err()
		case r := <-results:
			if r.err != nil {
				if r.source != UpdateSourceLAN || !errors.Is(r.err, errPlatformMismatch) {
					failures = append(failures, r.err.Error())
				}
				continue
			}
			c := &candidate{verified: r.verified, assetURL: r.assetURL, source: r.source}
			if r.peer != nil {
				c.peers = append(c.peers, *r.peer)
				c.sourceName = r.peer.Name
				if c.sourceName == "" {
					c.sourceName = r.peer.Address
				}
				lanCandidates = append(lanCandidates, c)
			} else {
				giteeCandidate = c
			}
		}
	}
	return lanCandidates, giteeCandidate, failures, nil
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
		return errCheckBusy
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
		m.checkAgainIfIdle(parent)
	}()

	lanCandidates, giteeCandidate, failures, discoverErr := m.discoverCandidates(ctx)
	if discoverErr != nil {
		m.setError("更新检查未完成", discoverErr)
		return discoverErr
	}
	best := chooseCandidate(lanCandidates, giteeCandidate, m.sequence)
	if giteeCandidate != nil {
		var installed *VerifiedManifest
		m.mu.Lock()
		m.gitee = giteeCandidate
		if m.local == nil && giteeCandidate.verified.Manifest.Version == m.current &&
			giteeCandidate.verified.Manifest.Sequence == m.sequence {
			if exe, err := os.Executable(); err == nil {
				exe, _ = filepath.Abs(exe)
				if manifestMatchesExecutable(exe, giteeCandidate.verified.Manifest) {
					installed = &giteeCandidate.verified
					m.local = installed
					m.localPath = exe
				}
			}
		}
		m.mu.Unlock()
		if installed != nil {
			m.persistShareManifest(*installed)
		}
	}
	if best == nil {
		m.mu.Lock()
		m.selectCandidateLocked(nil)
		m.view.Downgrade = false
		m.view.Source = ""
		m.view.SourceName = ""
		m.view.LatestVersion = ""
		m.view.Notes = ""
		m.view.LastChecked = time.Now().Unix()
		m.view.Status = "已是最新版本"
		m.view.Error = ""
		m.view.GiteeAvailable = false
		m.view.GiteeVersion = ""
		m.view.GiteeSequence = 0
		if m.gitee != nil {
			gm := m.gitee.verified.Manifest
			m.view.GiteeVersion = gm.Version
			m.view.GiteeSequence = gm.Sequence
			m.view.GiteeAvailable = gm.Sequence < m.sequence
			if m.view.GiteeAvailable {
				m.view.Status = "已是较新版本，可回退到 Gitee 正式版"
			}
		}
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
	var localDigest string
	m.mu.Lock()
	if m.local != nil {
		localDigest = m.local.Digest
	}
	m.mu.Unlock()
	if err := cleanupOtherCaches(m.data, best.verified.Digest, m.asset, localDigest); err != nil {
		m.setError("清理旧更新缓存失败", err)
		return err
	}
	m.mu.Lock()
	m.selectCandidateLocked(best)
	m.view.Downgrade = best.verified.Manifest.Sequence < m.sequence
	m.view.Source = best.source
	m.view.SourceName = best.sourceName
	m.view.LatestVersion = best.verified.Manifest.Version
	m.view.Notes = best.verified.Manifest.Notes
	m.view.Status = "发现新版本"
	m.view.Error = ""
	m.view.LastChecked = time.Now().Unix()
	m.view.GiteeAvailable = false
	m.view.GiteeVersion = ""
	m.view.GiteeSequence = 0
	if m.gitee != nil {
		gm := m.gitee.verified.Manifest
		m.view.GiteeVersion = gm.Version
		m.view.GiteeSequence = gm.Sequence
		m.view.GiteeAvailable = gm.Version != m.current || gm.Sequence != m.sequence || gm.SHA256 != best.verified.Manifest.SHA256
	}
	if best.source == UpdateSourceLAN {
		m.view.Status = "发现局域网新版本"
	} else {
		m.view.Status = "发现 Gitee 新版本"
	}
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

// chooseCandidate applies the source policy: a LAN release is preferred for
// the same sequence as Gitee (and is preferred when it is actually newer),
// while a genuinely newer Gitee release wins. LAN mirrors of the selected
// digest are attached so downloads start on the local network.
func chooseCandidate(lanCandidates []*candidate, gitee *candidate, current uint64) *candidate {
	var best *candidate
	for _, c := range lanCandidates {
		if c.verified.Manifest.Sequence <= current {
			continue
		}
		if best == nil || c.verified.Manifest.Sequence > best.verified.Manifest.Sequence {
			best = c
		} else if c.verified.Manifest.Sequence == best.verified.Manifest.Sequence && c.verified.Digest == best.verified.Digest {
			best.peers = append(best.peers, c.peers...)
		}
	}
	if gitee != nil && gitee.verified.Manifest.Sequence > current &&
		(best == nil || gitee.verified.Manifest.Sequence > best.verified.Manifest.Sequence) {
		best = gitee
	}
	if best == nil {
		return nil
	}
	// Work on a copy so attaching LAN mirrors never mutates the Gitee fallback
	// record into a LAN source.
	selected := *best
	best = &selected
	if gitee != nil && gitee.verified.Digest == best.verified.Digest && best.assetURL == "" {
		best.assetURL = gitee.assetURL
	}
	for _, c := range lanCandidates {
		if c.verified.Digest != best.verified.Digest {
			continue
		}
		best.peers = append(best.peers, c.peers...)
		if best.source != UpdateSourceLAN {
			best.source = UpdateSourceLAN
			best.sourceName = c.sourceName
		}
	}
	seenPeers := map[string]bool{}
	unique := best.peers[:0]
	for _, peer := range best.peers {
		if seenPeers[peer.Address] {
			continue
		}
		seenPeers[peer.Address] = true
		unique = append(unique, peer)
	}
	best.peers = unique
	return best
}
