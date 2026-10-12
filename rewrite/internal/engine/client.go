package engine

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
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
)

type Client struct {
	Address     string
	Key         []byte
	HTTP        *http.Client
	Transport   *http.Transport
	mu          sync.Mutex
	Fingerprint string
	Info        Info
}

func NewClient(address, code string) *Client {
	address = strings.TrimSpace(address)
	if !strings.Contains(address, ":") {
		address = net.JoinHostPort(address, strconv.Itoa(Port))
	}
	c := &Client{Address: address, Key: Key(code)}
	tr := &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS12}, DisableCompression: true, MaxIdleConns: 32, MaxIdleConnsPerHost: 20, IdleConnTimeout: 120 * time.Second, ResponseHeaderTimeout: 30 * time.Minute}
	tr.TLSClientConfig.VerifyConnection = func(state tls.ConnectionState) error {
		c.mu.Lock()
		pin := c.Fingerprint
		c.mu.Unlock()
		if pin != "" && (len(state.PeerCertificates) == 0 || Digest(state.PeerCertificates[0].Raw) != pin) {
			return fmt.Errorf("设备证书已变化，请重新连接")
		}
		return nil
	}
	c.Transport = tr
	c.HTTP = &http.Client{Transport: tr, Timeout: 30 * time.Minute}
	return c
}
func (c *Client) Pin() string { c.mu.Lock(); defer c.mu.Unlock(); return c.Fingerprint }
func (c *Client) Close()      { c.Transport.CloseIdleConnections() }
func (c *Client) request(ctx context.Context, method, route string, body io.Reader, length int64, digest, grant, encoding string) (*http.Response, string, error) {
	if c.HTTP == nil {
		return nil, "", fmt.Errorf("连接未初始化")
	}
	nonce := ID()
	ts := strconv.FormatFloat(Now(), 'f', 6, 64)
	req, e := http.NewRequestWithContext(ctx, method, "https://"+c.Address+route, body)
	if e != nil {
		return nil, "", e
	}
	req.ContentLength = length
	req.Header.Set("X-Time", ts)
	req.Header.Set("X-Nonce", nonce)
	req.Header.Set("X-Digest", digest)
	req.Header.Set("X-Auth", MAC(c.Key, method+"|"+route+"|"+ts+"|"+nonce+"|"+digest))
	req.Header.Set("X-Large-Manifests", "1")
	req.Header.Set("Accept-Encoding", "gzip")
	if grant != "" {
		req.Header.Set("X-Grant", grant)
	}
	if encoding != "" {
		req.Header.Set("Content-Encoding", encoding)
	}
	res, e := c.HTTP.Do(req)
	if e != nil {
		return nil, "", fmt.Errorf("连接或传输中断：%w", e)
	}
	if res.TLS == nil || len(res.TLS.PeerCertificates) == 0 {
		res.Body.Close()
		return nil, "", fmt.Errorf("对端未使用加密连接")
	}
	fp := Digest(res.TLS.PeerCertificates[0].Raw)
	c.mu.Lock()
	pinned := c.Fingerprint
	c.mu.Unlock()
	if pinned != "" && pinned != fp {
		res.Body.Close()
		return nil, "", fmt.Errorf("设备证书已变化，请重新连接")
	}
	return res, nonce, nil
}
func (c *Client) response(res *http.Response, nonce string, out any) error {
	defer res.Body.Close()
	raw, e := io.ReadAll(io.LimitReader(res.Body, 256*1024*1024+1))
	if e != nil {
		return e
	}
	if len(raw) > 256*1024*1024 {
		return fmt.Errorf("响应清单过大")
	}
	fp := Digest(res.TLS.PeerCertificates[0].Raw)
	proof := MAC(c.Key, nonce+"|"+strconv.Itoa(res.StatusCode)+"|"+Digest(raw)+"|"+fp)
	if !hmac.Equal([]byte(proof), []byte(res.Header.Get("X-Proof"))) {
		// An unsigned rejection is only a pairing hint, never an authenticated response.
		if header := res.Header.Get("X-Proof"); res.StatusCode == http.StatusForbidden && len(header) == 64 {
			if _, err := hex.DecodeString(header); err == nil {
				return ErrPairingRequired
			}
		}
		return fmt.Errorf("对端响应校验失败，请重新连接")
	}
	c.mu.Lock()
	c.Fingerprint = fp
	c.mu.Unlock()
	if res.Header.Get("Content-Encoding") == "gzip" {
		gz, e := gzip.NewReader(bytes.NewReader(raw))
		if e != nil {
			return e
		}
		raw, e = io.ReadAll(io.LimitReader(gz, 512*1024*1024+1))
		gz.Close()
		if e != nil {
			return e
		}
		if len(raw) > 512*1024*1024 {
			return fmt.Errorf("响应解压后过大")
		}
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		var v struct {
			Error string `json:"error"`
		}
		json.Unmarshal(raw, &v)
		if v.Error == "" {
			v.Error = "对端操作失败"
		}
		return fmt.Errorf("%s", v.Error)
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(raw, out)
}
func (c *Client) Call(ctx context.Context, method, route string, obj, out any, grant string) error {
	if obj == nil {
		obj = map[string]any{}
	}
	if req, ok := obj.(Request); ok {
		if req.Kind == "" {
			req.Kind = "project"
		}
		if req.Excludes == nil {
			req.Excludes = []string{}
		}
		if req.RequestID == "" {
			req.RequestID = ID()
		}
		obj = req
	}
	if req, ok := obj.(Request); ok && c.Info.Capabilities["compact_jobs"] {
		req.PlanFormat = "compact-v1"
		obj = map[string]any{"direction": req.Direction, "project": req.Project, "kind": req.Kind, "filename": req.Filename, "directory_name": req.Directory, "requester": req.Requester, "requester_id": req.RequesterID, "request_id": req.RequestID, "fast_send": req.Fast, "excludes": req.Excludes, "plan_format": "compact-v1", "plan": map[string]any{"source": req.Plan.Source, "target": req.Plan.Target, "selections": req.Plan.Selections, "mirror": req.Plan.Mirror}}
	}
	body, e := json.Marshal(obj)
	if e != nil {
		return e
	}
	encoding := ""
	if route == "/jobs" && c.Info.Capabilities["compact_jobs"] {
		var b bytes.Buffer
		gz, _ := gzip.NewWriterLevel(&b, gzip.BestSpeed)
		gz.Write(body)
		gz.Close()
		body = b.Bytes()
		encoding = "gzip"
	}
	if len(body) > 256*1024*1024 {
		return fmt.Errorf("申请清单过大")
	}
	res, nonce, e := c.request(ctx, method, route, bytes.NewReader(body), int64(len(body)), Digest(body), grant, encoding)
	if e != nil {
		return e
	}
	return c.response(res, nonce, out)
}
func (c *Client) Connect(ctx context.Context, identity any) (Info, error) {
	var info Info
	e := c.Call(ctx, "GET", "/info", identity, &info, "")
	if e == nil {
		c.Info = info
	}
	return info, e
}
func (c *Client) Manifest(ctx context.Context, id string, rules []string) (Manifest, []string, error) {
	query, _ := json.Marshal(rules)
	route := "/manifest/" + url.PathEscape(id) + "?excludes=" + url.QueryEscape(string(query))
	var v struct {
		Manifest Manifest `json:"manifest"`
		Skipped  []string `json:"skipped_names"`
	}
	e := c.Call(ctx, "GET", route, nil, &v, "")
	return v.Manifest, v.Skipped, e
}

type countedReader struct {
	r    io.Reader
	ctx  context.Context
	hash io.Writer
	tick func(int64)
}

func (r *countedReader) Read(b []byte) (int, error) {
	if e := ContextError(r.ctx); e != nil {
		return 0, e
	}
	n, e := r.r.Read(b)
	if n > 0 {
		if r.hash != nil {
			r.hash.Write(b[:n])
		}
		if r.tick != nil {
			r.tick(int64(n))
		}
	}
	return n, e
}
func (c *Client) Upload(ctx context.Context, id, name, file string, expected Entry, grant string, fast bool, tick func(int64)) error {
	fi, e := os.Lstat(file)
	if e != nil || fi.Size() != expected.Size || fi.ModTime().UnixNano() != expected.MTime || linked(file, fi) {
		return fmt.Errorf("文件已变化：%s", name)
	}
	f, e := os.Open(file)
	if e != nil {
		return e
	}
	defer f.Close()
	sha := expected.Hash()
	if fast {
		sha = strings.Repeat("0", 64)
	}
	h := sha256.New()
	res, nonce, e := c.request(ctx, "PUT", "/jobs/"+id+"/file?path="+url.QueryEscape(name), &countedReader{f, ctx, h, tick}, fi.Size(), sha, grant, "")
	if e != nil {
		return e
	}
	var v struct {
		SHA string `json:"sha256"`
	}
	if e = c.response(res, nonce, &v); e != nil {
		return e
	}
	actual := hex.EncodeToString(h.Sum(nil))
	if fast && v.SHA != actual || !fast && actual != expected.Hash() {
		return fmt.Errorf("上传内容校验失败：%s", name)
	}
	after, e := os.Lstat(file)
	if e != nil || after.Size() != fi.Size() || after.ModTime() != fi.ModTime() {
		return fmt.Errorf("发送期间文件发生变化：%s", name)
	}
	return nil
}
func (c *Client) Batch(ctx context.Context, id, root string, actions []Action, grant string, fast bool, tick func(int64)) error {
	names := []string{}
	content := bytes.Buffer{}
	size := int64(0)
	for _, a := range actions {
		file, e := Safe(root, a.Path)
		if e != nil {
			return e
		}
		fi, e := os.Lstat(file)
		if e != nil || fi.Size() != a.After.Size || fi.ModTime().UnixNano() != a.After.MTime {
			return fmt.Errorf("文件已变化：%s", a.Path)
		}
		body, e := os.ReadFile(file)
		if e != nil {
			return e
		}
		after, e := os.Lstat(file)
		if e != nil || after.Size() != fi.Size() || after.ModTime() != fi.ModTime() {
			return fmt.Errorf("读取期间文件变化")
		}
		if !fast && Digest(body) != a.After.Hash() {
			return fmt.Errorf("内容已变化：%s", a.Path)
		}
		names = append(names, a.Path)
		content.Write(body)
		size += int64(len(body))
	}
	header, _ := json.Marshal(names)
	body := make([]byte, 4+len(header)+content.Len())
	binary.BigEndian.PutUint32(body[:4], uint32(len(header)))
	copy(body[4:], header)
	copy(body[4+len(header):], content.Bytes())
	wire := int64(0)
	counted := int64(0)
	reader := &countedReader{bytes.NewReader(body), ctx, nil, func(n int64) {
		wire += n
		progress := size * wire / int64(len(body))
		delta := progress - counted
		counted = progress
		if tick != nil {
			tick(delta)
		}
	}}
	res, nonce, e := c.request(ctx, "PUT", "/jobs/"+id+"/batch", reader, int64(len(body)), Digest(body), grant, "")
	if e != nil {
		return e
	}
	return c.response(res, nonce, nil)
}
func (c *Client) Download(ctx context.Context, id, name, stage string, expected Entry, grant string, tick func(int64)) error {
	body := []byte(`{}`)
	res, nonce, e := c.request(ctx, "GET", "/jobs/"+id+"/file?path="+url.QueryEscape(name), bytes.NewReader(body), 2, Digest(body), grant, "")
	if e != nil {
		return e
	}
	if res.StatusCode != 200 {
		return c.response(res, nonce, nil)
	}
	defer res.Body.Close()
	if res.ContentLength != expected.Size {
		return fmt.Errorf("文件大小与审批不一致")
	}
	file, e := Safe(stage, name)
	if e != nil {
		return e
	}
	if e = os.MkdirAll(filepath.Dir(file), 0700); e != nil {
		return e
	}
	tmp := file + ".partial"
	defer os.Remove(tmp)
	f, e := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
	if e != nil {
		return e
	}
	h := sha256.New()
	_, e = io.CopyBuffer(f, &countedReader{io.LimitReader(res.Body, expected.Size), ctx, h, tick}, make([]byte, Chunk))
	if e == nil {
		e = f.Sync()
	}
	f.Close()
	if e != nil {
		return e
	}
	sha := hex.EncodeToString(h.Sum(nil))
	fp := Digest(res.TLS.PeerCertificates[0].Raw)
	if sha != expected.Hash() || !hmac.Equal([]byte(MAC(c.Key, nonce+"|200|"+sha+"|"+fp)), []byte(res.Header.Get("X-Proof"))) {
		return fmt.Errorf("下载内容校验失败")
	}
	return replaceFile(tmp, file)
}

type Status struct {
	ID        string   `json:"id"`
	State     string   `json:"state"`
	Message   string   `json:"message"`
	Grant     string   `json:"grant"`
	Skip      []string `json:"skip_paths"`
	CopyPaths []string `json:"copy_paths"`
	Progress  Progress `json:"apply_progress"`
}

func Transfer(ctx context.Context, c *Client, id, root, data string, p Plan, direction, grant string, rules []string, workers int, cache *Cache, report Reporter) (Status, error) {
	if direction == "pull" {
		defer func() {
			cleanupStage(data, root, id)
			folder := filepath.Join(data, "backups", id)
			if _, e := os.Stat(filepath.Join(folder, "journal.json")); os.IsNotExist(e) {
				os.RemoveAll(folder)
			}
		}()
	}
	cancelRemote := func() {
		q, cn := context.WithTimeout(context.Background(), 5*time.Second)
		defer cn()
		c.Call(q, "POST", "/jobs/"+id+"/cancel", nil, nil, "")
	}
	fail := func(e error) (Status, error) { cancelRemote(); return Status{}, e }
	if direction == "pull" {
		if e := Backup(ctx, root, p, filepath.Join(data, "backups", id), report); e != nil {
			return fail(e)
		}
		if e := VerifyTarget(ctx, root, p, rules, false, cache, report); e != nil {
			return fail(e)
		}
		if e := createStage(data, root, id, p); e != nil {
			return fail(e)
		}
	}
	total := Summary(p).Bytes
	done := int64(0)
	started := time.Now()
	mu := sync.Mutex{}
	limit := throttle{}
	tick := func(n int64, name string) {
		mu.Lock()
		done = max(int64(0), min(total, done+n))
		value := Progress{Phase: "transfer", Done: done, Total: total, Path: name, Speed: float64(done) / max(.01, time.Since(started).Seconds())}
		mu.Unlock()
		if report != nil && limit.allow(value.Done == total) {
			report(value)
		}
	}
	type unit struct{ actions []Action }
	units := make(chan unit)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if workers < 1 {
		workers = 16
	}
	workers = min(workers, max(1, c.Info.Parallel))
	wg := sync.WaitGroup{}
	var failure error
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for unit := range units {
				if ctx.Err() != nil {
					continue
				}
				var e error
				for attempt := 0; attempt < 3; attempt++ {
					attemptBytes := int64(0)
					progress := func(n int64) { attemptBytes += n; tick(n, unit.actions[len(unit.actions)-1].Path) }
					if len(unit.actions) > 1 {
						e = c.Batch(ctx, id, root, unit.actions, grant, c.Info.Capabilities["fast_send"] && unit.actions[0].After.SHA == nil, progress)
					} else {
						a := unit.actions[0]
						if direction == "push" {
							file, er := Safe(root, a.Path)
							if er != nil {
								e = er
							} else {
								e = c.Upload(ctx, id, a.Path, file, *a.After, grant, a.After.SHA == nil, progress)
							}
						} else {
							stage, _ := StageDir(root, id)
							e = c.Download(ctx, id, a.Path, stage, *a.After, grant, progress)
						}
					}
					if e == nil {
						break
					}
					if attemptBytes > 0 {
						tick(-attemptBytes, unit.actions[0].Path)
					}
					if ctx.Err() != nil {
						break
					}
					time.Sleep(time.Duration(attempt+1) * 250 * time.Millisecond)
				}
				if e != nil {
					mu.Lock()
					if failure == nil {
						failure = e
						cancel()
					}
					mu.Unlock()
				}
			}
		}()
	}
	batch := []Action{}
	batchBytes := int64(0)
	flush := func() {
		if len(batch) > 0 {
			select {
			case units <- unit{batch}:
			case <-ctx.Done():
			}
			batch = nil
			batchBytes = 0
		}
	}
	for _, a := range p.Actions {
		if a.Op != "copy" {
			continue
		}
		if direction == "push" && c.Info.Capabilities["batch_files"] && a.After.Size <= 256*1024 {
			if len(batch) >= 256 || batchBytes+a.After.Size > 8*Chunk {
				flush()
			}
			batch = append(batch, a)
			batchBytes += a.After.Size
		} else {
			flush()
			select {
			case units <- unit{[]Action{a}}:
			case <-ctx.Done():
			}
		}
	}
	flush()
	close(units)
	wg.Wait()
	if failure != nil {
		return fail(failure)
	}
	if e := ContextError(ctx); e != nil {
		return fail(e)
	}
	tick(0, "")
	if direction == "pull" {
		_, e := Apply(ctx, root, data, id, p, rules, false, nil, cache, report)
		if e != nil {
			return fail(e)
		}
		var result Status
		e = c.Call(ctx, "POST", "/jobs/"+id+"/finish", nil, &result, grant)
		if e != nil {
			return Status{State: "complete", Message: "本机已完成，对端回执未送达"}, nil
		}
		return Status{State: "complete", Message: "同步完成，旧版本已保留"}, nil
	}
	commitCtx, cn := context.WithCancel(ctx)
	defer cn()
	result := make(chan struct {
		s Status
		e error
	}, 1)
	go func() {
		var state Status
		e := c.Call(commitCtx, "POST", "/jobs/"+id+"/commit", nil, &state, grant)
		result <- struct {
			s Status
			e error
		}{state, e}
	}()
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case completed := <-result:
			if completed.e != nil {
				q, cn := context.WithTimeout(context.Background(), 5*time.Second)
				defer cn()
				var state Status
				if c.Call(q, "GET", "/jobs/"+id, nil, &state, "") == nil && state.State == "complete" {
					return state, nil
				}
				return fail(completed.e)
			}
			return completed.s, nil
		case <-ctx.Done():
			cancelRemote()
			return Status{}, ErrCancelled
		case <-ticker.C:
			q, cn := context.WithTimeout(ctx, 3*time.Second)
			var state Status
			e := c.Call(q, "GET", "/jobs/"+id, nil, &state, "")
			cn()
			if e == nil && report != nil && state.Progress.Phase != "" {
				report(state.Progress)
			}
		}
	}
}
