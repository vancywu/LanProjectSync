package updater

import (
	"context"
	"crypto/sha256"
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
	"strconv"
	"strings"
	"sync"
	"time"

	"lanprojectsync/internal/engine"
)

func (m *Manager) preparePartial(c *candidate) error {
	partial := filepath.Join(m.data, c.verified.Digest+".partial")
	statePath := filepath.Join(m.data, c.verified.Digest+".json")
	readyPath := filepath.Join(m.data, c.verified.Digest+"-"+m.asset)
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
	m.partialPath, m.statePath, m.readyPath, m.chunkReady = partial, statePath, "", chunks
	m.view.Downloaded, m.view.CanInstall = false, false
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
		if errors.Is(err, context.Canceled) {
			m.view.Status = "下载已停止，可继续"
			m.view.Error = ""
		} else if err != nil {
			m.view.Status = "下载失败，可重试"
			m.view.Error = err.Error()
		}
		m.mu.Unlock()
		m.notify()
		m.checkAgainIfIdle(parent)
	}()
	return nil
}

func (m *Manager) download(ctx context.Context, c *candidate) error {
	fallbackContext := ctx
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	m.mu.Lock()
	readyPath := m.readyPath
	partialPath, statePath := m.partialPath, m.statePath
	alreadyReady := readyPath != "" && m.view.CanInstall && m.view.Downloaded
	m.mu.Unlock()
	if alreadyReady {
		if _, err := os.Stat(readyPath); err == nil {
			m.mu.Lock()
			m.view.Status = "更新已下载，可安装"
			m.view.Error = ""
			m.mu.Unlock()
			return nil
		}
	}
	if alreadyReady || partialPath == "" || statePath == "" {
		if err := m.preparePartial(c); err != nil {
			return err
		}
		m.mu.Lock()
		alreadyReady = m.view.Downloaded
		partialPath, statePath = m.partialPath, m.statePath
		m.mu.Unlock()
		if alreadyReady {
			return nil
		}
	}
	f, err := os.OpenFile(partialPath, os.O_RDWR, 0600)
	if errors.Is(err, os.ErrNotExist) {
		if err := m.preparePartial(c); err != nil {
			return err
		}
		f, err = os.OpenFile(partialPath, os.O_RDWR, 0600)
	}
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
	full, err := hashFile(partialPath)
	if err != nil {
		return err
	}
	if !strings.EqualFold(full, c.verified.Manifest.SHA256) {
		return errors.Join(errors.New("更新文件整体校验失败"), m.preparePartial(c))
	}
	ready := filepath.Join(m.data, c.verified.Digest+"-"+m.asset)
	if err := os.Rename(partialPath, ready); err != nil {
		return err
	}
	_ = os.Remove(statePath)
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
	length, err := chunkLength(c.verified.Manifest, index)
	if err != nil {
		return err
	}
	peers := c.peers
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
			data, lastErr = client.UpdateChunk(peerCtx, m.product, c.verified.Digest, index, length)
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
	ready := append([]bool(nil), m.chunkReady...)
	ready[index] = true
	if err := engine.AtomicJSON(m.statePath, partialState{Digest: c.verified.Digest, Chunks: ready}); err != nil {
		m.mu.Unlock()
		return err
	}
	m.chunkReady = ready
	m.view.Progress += length
	m.view.Total = c.verified.Manifest.Size
	m.view.Status = fmt.Sprintf("正在下载更新 %d/%d", countReady(ready), len(ready))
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

func cleanupOtherCaches(root, keep, asset string, extraKeep ...string) error {
	keepSet := map[string]bool{}
	if keep != "" {
		keepSet[strings.ToLower(keep)] = true
	}
	for _, digest := range extraKeep {
		if digest != "" {
			keepSet[strings.ToLower(digest)] = true
		}
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		digest := ""
		for _, suffix := range []string{".partial", ".json", "-" + asset} {
			if strings.HasSuffix(name, suffix) {
				digest = strings.TrimSuffix(name, suffix)
				break
			}
		}
		if digest == "" || keepSet[strings.ToLower(digest)] || len(digest) != 64 {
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
