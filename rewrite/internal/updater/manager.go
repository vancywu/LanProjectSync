package updater

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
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

func (m *Manager) preparePartial(c *candidate) error {
	partial := filepath.Join(m.data, c.verified.Digest+".partial")
	statePath := filepath.Join(m.data, c.verified.Digest+".json")
	readyPath := filepath.Join(m.data, c.verified.Digest+"-"+AssetName)
	chunks := make([]bool, len(c.verified.Manifest.Chunks))
	if hash, err := hashFile(readyPath); err == nil && strings.EqualFold(hash, c.verified.Manifest.SHA256) {
		for i := range chunks {
			chunks[i] = true
		}
		m.mu.Lock()
		m.partialPath, m.statePath, m.readyPath, m.chunkReady = partial, statePath, readyPath, chunks
		m.view.Progress, m.view.Total = c.verified.Manifest.Size, c.verified.Manifest.Size
		m.view.Downloaded, m.view.CanInstall = true, true
		m.view.Status = "更新已下载，等待安装"
		m.mu.Unlock()
		return nil
	}
	var saved partialState
	if raw, err := os.ReadFile(statePath); err == nil && json.Unmarshal(raw, &saved) == nil && saved.Digest == c.verified.Digest && len(saved.Chunks) == len(chunks) {
		chunks = saved.Chunks
	}
	f, err := os.OpenFile(partial, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := f.Truncate(c.verified.Manifest.Size); err != nil {
		return err
	}
	buf := make([]byte, ChunkSize)
	for i, yes := range chunks {
		if !yes {
			continue
		}
		length, _ := chunkLength(c.verified.Manifest, i)
		if _, err := f.ReadAt(buf[:length], int64(i)*ChunkSize); err != nil {
			chunks[i] = false
			continue
		}
		sum := sha256.Sum256(buf[:length])
		if !strings.EqualFold(hex.EncodeToString(sum[:]), c.verified.Manifest.Chunks[i]) {
			chunks[i] = false
		}
	}
	state := partialState{Digest: c.verified.Digest, Chunks: chunks}
	if err := engine.AtomicJSON(statePath, state); err != nil {
		return err
	}
	m.mu.Lock()
	m.partialPath, m.statePath, m.chunkReady = partial, statePath, chunks
	m.view.Progress = 0
	for i, ready := range chunks {
		if ready {
			length, _ := chunkLength(c.verified.Manifest, i)
			m.view.Progress += length
		}
	}
	m.view.Total = c.verified.Manifest.Size
	m.mu.Unlock()
	return nil
}

func (m *Manager) Download(parent context.Context) error {
	m.mu.Lock()
	if m.candidate == nil || !m.view.Available {
		m.mu.Unlock()
		return errors.New("没有可下载的更新")
	}
	if m.cancel != nil || m.checkCancel != nil {
		m.mu.Unlock()
		return errors.New("更新任务正在运行")
	}
	ctx, cancel := context.WithCancel(parent)
	m.cancel = cancel
	c := m.candidate
	m.view.Status = "正在下载更新"
	m.view.Error = ""
	m.mu.Unlock()
	m.notify()
	go func() {
		err := m.download(ctx, c)
		cancel()
		m.mu.Lock()
		m.cancel = nil
		if err != nil && !errors.Is(err, context.Canceled) {
			m.view.Status = "下载失败，可重试"
			m.view.Error = err.Error()
		}
		m.mu.Unlock()
		m.notify()
	}()
	return nil
}

func (m *Manager) download(ctx context.Context, c *candidate) error {
	fallbackContext := ctx
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if m.partialPath == "" || m.statePath == "" {
		if err := m.preparePartial(c); err != nil {
			return err
		}
	}
	f, err := os.OpenFile(m.partialPath, os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	work := make(chan int)
	var missing []int
	m.mu.Lock()
	for i, ready := range m.chunkReady {
		if !ready {
			missing = append(missing, i)
		}
	}
	m.mu.Unlock()
	results := make(chan error, len(missing))
	peerClients := make(map[string]*engine.Client, len(c.peers))
	for _, peer := range c.peers {
		address := peer.Address
		if _, _, err := net.SplitHostPort(address); err != nil {
			address = net.JoinHostPort(address, strconv.Itoa(engine.Port))
		}
		if peerClients[address] == nil {
			peerClients[address] = engine.NewClient(address, peer.Code)
		}
	}
	defer func() {
		for _, client := range peerClients {
			client.Close()
		}
	}()
	var workers sync.WaitGroup
	for w := 0; w < 4; w++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for i := range work {
				if err := m.downloadChunk(ctx, c, f, i, peerClients); err != nil {
					results <- err
					continue
				}
				results <- nil
			}
		}()
	}
	go func() {
		defer close(work)
		for _, i := range missing {
			select {
			case work <- i:
			case <-ctx.Done():
				return
			}
		}
	}()
waitChunks:
	for range missing {
		select {
		case <-ctx.Done():
			cancel()
			workers.Wait()
			return ctx.Err()
		case err := <-results:
			if err != nil {
				cancel()
				workers.Wait()
				if errors.Is(err, errRangeIgnored) {
					if err = m.downloadFull(fallbackContext, c, f); err != nil {
						return err
					}
					break waitChunks
				}
				return err
			}
		}
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	full, err := hashFile(m.partialPath)
	if err != nil {
		return err
	}
	if !strings.EqualFold(full, c.verified.Manifest.SHA256) {
		return errors.New("更新文件整体校验失败")
	}
	ready := filepath.Join(m.data, c.verified.Digest+"-"+AssetName)
	if err := os.Rename(m.partialPath, ready); err != nil {
		return err
	}
	_ = os.Remove(m.statePath)
	m.mu.Lock()
	m.readyPath = ready
	m.view.Progress = c.verified.Manifest.Size
	m.view.Total = c.verified.Manifest.Size
	m.view.Downloaded = true
	m.view.CanInstall = true
	m.view.Status = "更新已下载，等待安装"
	m.mu.Unlock()
	m.notify()
	return nil
}

func (m *Manager) downloadChunk(ctx context.Context, c *candidate, f *os.File, index int, peerClients map[string]*engine.Client) error {
	m.mu.Lock()
	chunks := append([]bool(nil), m.chunkReady...)
	peers := append([]PeerSource(nil), c.peers...)
	m.mu.Unlock()
	if index < 0 || index >= len(chunks) {
		return errors.New("更新分块序号无效")
	}
	length, _ := chunkLength(c.verified.Manifest, index)
	offset := int64(index) * ChunkSize
	var data []byte
	var lastErr error
	for offset := range peers {
		peer := peers[(index+offset)%len(peers)]
		address := peer.Address
		if _, _, err := net.SplitHostPort(address); err != nil {
			address = net.JoinHostPort(address, strconv.Itoa(engine.Port))
		}
		client := peerClients[address]
		if client == nil {
			continue
		}
		for retry := 0; retry < 3; retry++ {
			peerCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
			data, lastErr = client.UpdateChunk(peerCtx, c.verified.Digest, index, length)
			cancel()
			if lastErr == nil && verifyChunk(data, c.verified.Manifest.Chunks[index]) {
				break
			}
			data = nil
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if retry < 2 {
				timer := time.NewTimer(350 * time.Millisecond)
				select {
				case <-ctx.Done():
					timer.Stop()
					return ctx.Err()
				case <-timer.C:
				}
			}
		}
		if data != nil {
			break
		}
	}
	if data == nil && c.assetURL != "" {
		fetchCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		data, lastErr = fetchRange(fetchCtx, c.assetURL, offset, length)
		cancel()
	}
	if data == nil {
		if lastErr == nil {
			lastErr = errors.New("没有可用的更新来源")
		}
		return lastErr
	}
	if int64(len(data)) != length || !verifyChunk(data, c.verified.Manifest.Chunks[index]) {
		return errors.New("更新分块校验失败")
	}
	if _, err := f.WriteAt(data, offset); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	return m.recordChunk(c, index, length)
}

func (m *Manager) recordChunk(c *candidate, index int, length int64) error {
	m.mu.Lock()
	if m.chunkReady[index] {
		m.mu.Unlock()
		return nil
	}
	m.chunkReady[index] = true
	ready := append([]bool(nil), m.chunkReady...)
	statePath := m.statePath
	m.view.Progress += length
	m.view.Total = c.verified.Manifest.Size
	m.view.Status = fmt.Sprintf("正在下载更新 %d/%d", countReady(ready), len(ready))
	if err := engine.AtomicJSON(statePath, partialState{Digest: c.verified.Digest, Chunks: ready}); err != nil {
		m.mu.Unlock()
		return err
	}
	m.mu.Unlock()
	m.notify()
	return nil
}

var errRangeIgnored = errors.New("更新源返回完整文件")

// A CDN may ignore Range and send HTTP 200. Download once, stream through the
// signed chunk hashes, and persist verified progress without loading the EXE into RAM.
func (m *Manager) downloadFull(ctx context.Context, c *candidate, f *os.File) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Minute)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, c.assetURL, nil)
	if err != nil {
		return err
	}
	request.Header.Set("User-Agent", "LanProjectSync-Updater")
	request.Header.Set("Accept-Encoding", "identity")
	client := *updateHTTPClient
	client.Timeout = 0 // Whole EXE duration differs from a single chunk request.
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	manifest := c.verified.Manifest
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("更新文件下载失败（HTTP %d）", response.StatusCode)
	}
	if response.ContentLength >= 0 && response.ContentLength != manifest.Size {
		return errors.New("更新文件长度不匹配，下载地址可能返回了网页")
	}
	m.mu.Lock()
	m.view.Status = "正在下载更新（完整文件模式）"
	m.mu.Unlock()
	m.notify()
	buffer := make([]byte, ChunkSize)
	for i := range manifest.Chunks {
		if err := ctx.Err(); err != nil {
			return err
		}
		length, err := chunkLength(manifest, i)
		if err != nil {
			return err
		}
		data := buffer[:int(length)]
		if _, err = io.ReadFull(response.Body, data); err != nil {
			return fmt.Errorf("更新文件下载中断：%w", err)
		}
		if !verifyChunk(data, manifest.Chunks[i]) {
			return errors.New("更新分块校验失败，下载地址可能返回了网页或错误文件")
		}
		m.mu.Lock()
		ready := m.chunkReady[i]
		m.mu.Unlock()
		if !ready {
			if _, err = f.WriteAt(data, int64(i)*ChunkSize); err != nil {
				return err
			}
			if err = f.Sync(); err != nil {
				return err
			}
			if err = m.recordChunk(c, i, length); err != nil {
				return err
			}
		}
	}
	var extra [1]byte
	if n, err := io.ReadFull(response.Body, extra[:]); n != 0 || err != io.EOF {
		return errors.New("更新文件长度不匹配")
	}
	return nil
}

func fetchRange(ctx context.Context, assetURL string, offset, length int64) ([]byte, error) {
	parsed, err := url.Parse(assetURL)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" {
		return nil, errors.New("更新下载地址无效")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, assetURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", offset, offset+length-1))
	req.Header.Set("User-Agent", "LanProjectSync-Updater")
	req.Header.Set("Accept-Encoding", "identity")
	res, err := updateHTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusOK {
		return nil, errRangeIgnored
	}
	if res.StatusCode != http.StatusPartialContent {
		return nil, fmt.Errorf("更新源不支持分块续传（HTTP %d）", res.StatusCode)
	}
	if header := res.Header.Get("Content-Range"); header != "" {
		var start, end, total int64
		if _, err := fmt.Sscanf(header, "bytes %d-%d/%d", &start, &end, &total); err != nil || start != offset || end != offset+length-1 || total <= end {
			return nil, errors.New("更新分块范围不匹配")
		}
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, length+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) != length {
		return nil, errors.New("更新分块长度不匹配")
	}
	return data, nil
}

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

func verifyChunk(data []byte, expected string) bool {
	sum := sha256.Sum256(data)
	return strings.EqualFold(hex.EncodeToString(sum[:]), expected)
}
func countReady(items []bool) int {
	n := 0
	for _, yes := range items {
		if yes {
			n++
		}
	}
	return n
}
func hashFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func cleanupOtherCaches(root, keep string) error {
	entries, err := os.ReadDir(root)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		digest := ""
		for _, suffix := range []string{".partial", ".json", "-" + AssetName} {
			if strings.HasSuffix(name, suffix) {
				digest = strings.TrimSuffix(name, suffix)
				break
			}
		}
		if digest == "" || digest == keep || len(digest) != 64 {
			continue
		}
		if _, err := hex.DecodeString(digest); err != nil {
			continue
		}
		if err := os.Remove(filepath.Join(root, name)); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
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
