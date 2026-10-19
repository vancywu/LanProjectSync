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
)

const resumeLargeThreshold = 32 * 1024 * 1024

type Client struct {
	Address     string
	Key         []byte
	HTTP        *http.Client
	Transport   *http.Transport
	mu          sync.Mutex
	Fingerprint string
	Info        Info
	localIP     net.IP
	paths       *TransferPaths
}

func NewClient(address, code string) *Client {
	return newClient(address, Key(code), nil)
}

func newClient(address string, key []byte, localIP net.IP) *Client {
	address = strings.TrimSpace(address)
	if !strings.Contains(address, ":") {
		address = net.JoinHostPort(address, strconv.Itoa(Port))
	}
	c := &Client{Address: address, Key: append([]byte(nil), key...), localIP: append(net.IP(nil), localIP...)}
	tr := &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS12}, DisableCompression: true, MaxIdleConns: 32, MaxIdleConnsPerHost: 20, IdleConnTimeout: 120 * time.Second}
	dialer := &net.Dialer{Timeout: 2 * time.Second, KeepAlive: 30 * time.Second}
	if len(localIP) > 0 {
		dialer.LocalAddr = &net.TCPAddr{IP: append(net.IP(nil), localIP...)}
	}
	tr.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		conn, err := dialer.DialContext(ctx, network, address)
		if err == nil {
			if tcp, ok := conn.LocalAddr().(*net.TCPAddr); ok {
				c.mu.Lock()
				c.localIP = append(net.IP(nil), tcp.IP...)
				c.mu.Unlock()
			}
		}
		return conn, err
	}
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
	// Transfer duration is determined by file size and LAN throughput. A client
	// wide timeout silently aborts valid multi-hour transfers; operation context
	// cancellation and transport errors remain the termination mechanisms.
	c.HTTP = &http.Client{Transport: tr}
	return c
}
func (c *Client) Pin() string { c.mu.Lock(); defer c.mu.Unlock(); return c.Fingerprint }

// ControlClient has an independent transport and no transfer-path retries.
// Non-idempotent terminal input must never be replayed after an ambiguous failure.
func (c *Client) ControlClient() *Client {
	c.mu.Lock()
	defer c.mu.Unlock()
	control := newClient(c.Address, c.Key, nil)
	control.Fingerprint = c.Fingerprint
	return control
}
func (c *Client) Close() { c.Transport.CloseIdleConnections() }
func (c *Client) BindTransferPaths(paths *TransferPaths) {
	c.mu.Lock()
	c.paths = paths
	c.mu.Unlock()
}
func (c *Client) CurrentTransferPaths() *TransferPaths {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.paths
}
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
	if length == 0 {
		// A non-nil streaming reader with length zero is treated as unknown
		// length by net/http, breaking the approval check for empty files.
		req.Body = http.NoBody
	} else if _, pooledBytes := body.(*bytes.Reader); pooledBytes {
		req.Body = &safeRequestBody{reader: req.Body}
	}
	defer req.Body.Close()
	req.Header.Set("X-Time", ts)
	req.Header.Set("X-Nonce", nonce)
	req.Header.Set("X-Digest", digest)
	req.Header.Set("X-Auth", requestMAC(c.Key, method, route, ts, nonce, digest, grant, encoding))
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
	if res.Header.Get("Content-Encoding") == "gzip" || res.ContentLength > 32*1024*1024 {
		return c.responseStream(res, nonce, out)
	}
	defer res.Body.Close()
	raw, e := io.ReadAll(io.LimitReader(res.Body, maxJSONBody+1))
	if e != nil {
		return e
	}
	if int64(len(raw)) > maxJSONBody {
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
		raw, e = io.ReadAll(io.LimitReader(gz, maxJSONBody+1))
		gz.Close()
		if e != nil {
			return e
		}
		if int64(len(raw)) > maxJSONBody {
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

func (c *Client) responseStream(res *http.Response, nonce string, out any) error {
	defer res.Body.Close()
	if res.ContentLength > maxJSONBody {
		return fmt.Errorf("响应清单过大")
	}
	wire, err := tempFile("response-wire")
	if err != nil {
		return err
	}
	defer os.Remove(wire.Name())
	defer wire.Close()
	hash := sha256.New()
	n, err := io.CopyBuffer(io.MultiWriter(wire, hash), io.LimitReader(res.Body, maxJSONBody+1), make([]byte, Chunk))
	if err != nil {
		return err
	}
	if n > maxJSONBody {
		return fmt.Errorf("响应清单过大")
	}
	fp := Digest(res.TLS.PeerCertificates[0].Raw)
	proof := MAC(c.Key, nonce+"|"+strconv.Itoa(res.StatusCode)+"|"+hex.EncodeToString(hash.Sum(nil))+"|"+fp)
	if !hmac.Equal([]byte(proof), []byte(res.Header.Get("X-Proof"))) {
		if header := res.Header.Get("X-Proof"); res.StatusCode == http.StatusForbidden && len(header) == 64 {
			if _, decodeErr := hex.DecodeString(header); decodeErr == nil {
				return ErrPairingRequired
			}
		}
		return fmt.Errorf("对端响应校验失败，请重新连接")
	}
	c.mu.Lock()
	c.Fingerprint = fp
	c.mu.Unlock()
	if _, err := wire.Seek(0, io.SeekStart); err != nil {
		return err
	}
	var reader io.Reader = wire
	if encoding := res.Header.Get("Content-Encoding"); encoding == "gzip" {
		gz, gzipErr := gzip.NewReader(wire)
		if gzipErr != nil {
			return gzipErr
		}
		defer gz.Close()
		reader = gz
	} else if encoding != "" {
		return fmt.Errorf("对端响应压缩格式无效")
	}
	var remoteError struct {
		Error string `json:"error"`
	}
	destination := out
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		destination = &remoteError
	}
	if err := decodeJSONReader(reader, maxJSONBody, destination); err != nil {
		return err
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		if remoteError.Error == "" {
			remoteError.Error = "对端操作失败"
		}
		return fmt.Errorf("%s", remoteError.Error)
	}
	return nil
}

func (c *Client) Call(ctx context.Context, method, route string, obj, out any, grant string) error {
	if paths := c.CurrentTransferPaths(); paths != nil {
		return useControlPath(ctx, c, paths, func(client *Client) error {
			return client.callRaw(ctx, method, route, obj, out, grant)
		})
	}
	return c.callRaw(ctx, method, route, obj, out, grant)
}

func (c *Client) callRaw(ctx context.Context, method, route string, obj, out any, grant string) error {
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
		if route == "/jobs" && c.Info.Capabilities["compact_jobs"] {
			return c.callCompactJob(ctx, method, req, out, grant)
		}
		if route == "/jobs" && len(req.Plan.Source)+len(req.Plan.Target) > 500_000 {
			return fmt.Errorf("对端版本不支持百万级清单，请先更新两端软件")
		}
		obj = req
	}
	body, e := json.Marshal(obj)
	if e != nil {
		return e
	}
	if int64(len(body)) > maxJSONBody {
		return fmt.Errorf("申请清单过大")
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
	if int64(len(body)) > maxJSONBody {
		return fmt.Errorf("申请清单过大")
	}
	res, nonce, e := c.request(ctx, method, route, bytes.NewReader(body), int64(len(body)), Digest(body), grant, encoding)
	if e != nil {
		return e
	}
	return c.response(res, nonce, out)
}

func (c *Client) callCompactJob(ctx context.Context, method string, req Request, out any, grant string) error {
	path, length, digest, encoding, cleanup, err := prepareCompactJob(ctx, req)
	if err != nil {
		return err
	}
	defer cleanup()
	body, err := os.Open(path)
	if err != nil {
		return err
	}
	res, nonce, err := c.request(ctx, method, "/jobs", body, length, digest, grant, encoding)
	_ = body.Close()
	if err != nil {
		return err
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
	return c.ManifestMode(ctx, id, rules, false)
}
func (c *Client) ManifestMode(ctx context.Context, id string, rules []string, quick bool) (Manifest, []string, error) {
	query, _ := json.Marshal(rules)
	route := "/manifest/" + url.PathEscape(id) + "?excludes=" + url.QueryEscape(string(query))
	if quick {
		route += "&quick=1"
	}
	var v struct {
		Manifest Manifest `json:"manifest"`
		Skipped  []string `json:"skipped_names"`
	}
	e := c.Call(ctx, "GET", route, nil, &v, "")
	return v.Manifest, v.Skipped, e
}

func (c *Client) UpdateManifest(ctx context.Context) ([]byte, error) {
	var v struct {
		Manifest json.RawMessage `json:"manifest"`
	}
	if err := c.Call(ctx, http.MethodGet, "/updates/manifest", nil, &v, ""); err != nil {
		return nil, err
	}
	if len(v.Manifest) == 0 || len(v.Manifest) > 256*1024 {
		return nil, fmt.Errorf("对端更新清单无效")
	}
	return append([]byte(nil), v.Manifest...), nil
}

func (c *Client) UpdateChunk(ctx context.Context, manifest string, index int, expectedLength int64) ([]byte, error) {
	if len(manifest) != 64 || index < 0 || expectedLength <= 0 || expectedLength > Chunk {
		return nil, fmt.Errorf("更新分块请求无效")
	}
	route := "/updates/chunk?manifest=" + url.QueryEscape(manifest) + "&index=" + strconv.Itoa(index)
	res, nonce, err := c.request(ctx, http.MethodGet, route, bytes.NewReader(nil), 0, Digest(nil), "", "")
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, expectedLength+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > expectedLength {
		return nil, fmt.Errorf("对端更新分块过大")
	}
	fp := Digest(res.TLS.PeerCertificates[0].Raw)
	proof := MAC(c.Key, nonce+"|"+strconv.Itoa(res.StatusCode)+"|"+Digest(data)+"|"+fp)
	if !hmac.Equal([]byte(proof), []byte(res.Header.Get("X-Proof"))) {
		return nil, fmt.Errorf("对端更新分块校验失败")
	}
	c.mu.Lock()
	if c.Fingerprint != "" && c.Fingerprint != fp {
		c.mu.Unlock()
		return nil, fmt.Errorf("设备证书已变化，请重新连接")
	}
	c.Fingerprint = fp
	c.mu.Unlock()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		var v struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(data, &v)
		if v.Error == "" {
			v.Error = "对端更新分块暂不可用"
		}
		return nil, fmt.Errorf("%s", v.Error)
	}
	if int64(len(data)) != expectedLength {
		return nil, fmt.Errorf("对端更新分块长度不匹配")
	}
	return data, nil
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
func (c *Client) Upload(ctx context.Context, id, name, rootPath string, expected Entry, grant string, fast bool, tick func(int64), paths ...*TransferPaths) error {
	var pool *TransferPaths
	if len(paths) > 0 {
		pool = paths[0]
	}
	if pool != nil && expected.Size >= resumeLargeThreshold && c.Info.Capabilities["parallel_chunks"] {
		return c.uploadParallelChunks(ctx, pool, id, name, rootPath, expected, grant, fast, tick)
	}
	if pool != nil {
		client, release, err := pool.AcquireBytes(ctx, expected.Size)
		if err != nil {
			return err
		}
		err = client.upload(ctx, id, name, rootPath, expected, grant, fast, tick)
		release(err)
		return err
	}
	return c.upload(ctx, id, name, rootPath, expected, grant, fast, tick)
}

func (c *Client) upload(ctx context.Context, id, name, rootPath string, expected Entry, grant string, fast bool, tick func(int64)) error {
	if expected.Size >= resumeLargeThreshold && c.Info.Capabilities["resume_large"] {
		return c.uploadResumable(ctx, id, name, rootPath, expected, grant, fast, tick)
	}
	return c.uploadWhole(ctx, id, name, rootPath, expected, grant, fast, tick)
}

func (c *Client) uploadWhole(ctx context.Context, id, name, rootPath string, expected Entry, grant string, fast bool, tick func(int64)) error {
	root, e := OpenSafeRoot(rootPath)
	if e != nil {
		return e
	}
	defer root.Close()
	local, e := RootSafe(root, name)
	if e != nil {
		return e
	}
	f, e := root.Open(local)
	if e != nil {
		return e
	}
	defer f.Close()
	fi, e := f.Stat()
	if e != nil || !fi.Mode().IsRegular() || fi.Size() != expected.Size || fi.ModTime().UnixNano() != expected.MTime {
		return fmt.Errorf("文件已变化：%s", name)
	}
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
	after, e := f.Stat()
	if e != nil || after.Size() != fi.Size() || after.ModTime() != fi.ModTime() {
		return fmt.Errorf("发送期间文件发生变化：%s", name)
	}
	return nil
}

func (c *Client) uploadResumable(ctx context.Context, id, name, rootPath string, expected Entry, grant string, fast bool, tick func(int64)) error {
	root, err := OpenSafeRoot(rootPath)
	if err != nil {
		return err
	}
	defer root.Close()
	local, err := RootSafe(root, name)
	if err != nil {
		return err
	}
	f, err := root.Open(local)
	if err != nil {
		return err
	}
	defer f.Close()
	initial, err := f.Stat()
	if err != nil || !initial.Mode().IsRegular() || initial.Size() != expected.Size || initial.ModTime().UnixNano() != expected.MTime {
		return fmt.Errorf("文件已变化：%s", name)
	}
	initialIdentity := identityFile(f)
	var state struct {
		Offset   int64  `json:"offset"`
		Complete bool   `json:"complete"`
		SHA      string `json:"sha256"`
	}
	route := "/jobs/" + id + "/offset?path=" + url.QueryEscape(name)
	if err = c.Call(ctx, http.MethodGet, route, nil, &state, grant); err != nil {
		return err
	}
	if state.Offset < 0 || state.Offset > expected.Size || state.Offset != expected.Size && state.Offset%resumeChunkBytes != 0 {
		return fmt.Errorf("对端续传位置无效")
	}
	if tick != nil && state.Offset > 0 {
		tick(state.Offset)
	}
	if state.Complete {
		if state.Offset != expected.Size || !fast && state.SHA != expected.Hash() {
			return fmt.Errorf("对端已完成文件校验不一致")
		}
	} else {
		for offset := state.Offset; offset < expected.Size; {
			if err := ContextError(ctx); err != nil {
				return err
			}
			length := min(int64(resumeChunkBytes), expected.Size-offset)
			chunk := make([]byte, int(length))
			read, readErr := f.ReadAt(chunk, offset)
			if readErr != nil && !(readErr == io.EOF && int64(read) == length) {
				return readErr
			}
			if int64(read) != length {
				return io.ErrUnexpectedEOF
			}
			chunkRoute := "/jobs/" + id + "/file?path=" + url.QueryEscape(name) + "&offset=" + strconv.FormatInt(offset, 10) + "&total=" + strconv.FormatInt(expected.Size, 10)
			res, nonce, requestErr := c.request(ctx, http.MethodPut, chunkRoute, bytes.NewReader(chunk), length, Digest(chunk), grant, "")
			if requestErr != nil {
				return requestErr
			}
			var ack struct {
				Offset   int64  `json:"offset"`
				Complete bool   `json:"complete"`
				SHA      string `json:"sha256"`
			}
			if err = c.response(res, nonce, &ack); err != nil {
				return err
			}
			next := offset + length
			if ack.Offset != next || ack.Complete != (next == expected.Size) || ack.Complete && !fast && ack.SHA != expected.Hash() {
				return fmt.Errorf("对端续传响应校验失败")
			}
			offset = ack.Offset
			if tick != nil {
				tick(length)
			}
			if ack.Complete {
				state = ack
			}
		}
	}
	after, err := f.Stat()
	currentPath, pathErr := root.Lstat(local)
	if err != nil || pathErr != nil || after.Size() != initial.Size() || after.ModTime() != initial.ModTime() || !os.SameFile(initial, currentPath) || initialIdentity != "" && identityFile(f) != initialIdentity {
		return fmt.Errorf("发送期间文件发生变化：%s", name)
	}
	return nil
}
func (c *Client) Batch(ctx context.Context, id, root string, actions []Action, grant string, fast bool, tick func(int64), paths ...*TransferPaths) error {
	if len(paths) > 0 && paths[0] != nil {
		var size int64
		for _, action := range actions {
			if action.After != nil {
				size += action.After.Size
			}
		}
		client, release, err := paths[0].AcquireBytes(ctx, size)
		if err != nil {
			return err
		}
		err = client.Batch(ctx, id, root, actions, grant, fast, tick)
		release(err)
		return err
	}
	return c.batch(ctx, id, root, actions, grant, fast, tick)
}

func (c *Client) batch(ctx context.Context, id, root string, actions []Action, grant string, fast bool, tick func(int64)) error {
	rootFS, e := OpenSafeRoot(root)
	if e != nil {
		return e
	}
	defer rootFS.Close()
	maxFiles, maxFileBytes := batchLimits(c.Info.Capabilities["batch_v2"])
	if len(actions) == 0 || len(actions) > maxFiles {
		return fmt.Errorf("批次文件数量无效")
	}
	names := make([]string, len(actions))
	size := int64(0)
	for i, action := range actions {
		if action.After == nil || action.After.Kind != "file" || action.After.Size < 0 || action.After.Size > maxFileBytes || action.After.Size > batchPayloadBytes-size {
			return fmt.Errorf("批次文件大小无效")
		}
		names[i] = action.Path
		size += action.After.Size
	}
	header, e := json.Marshal(names)
	if e != nil {
		return e
	}
	if len(header) > Chunk {
		return fmt.Errorf("批次清单过大")
	}
	body := make([]byte, 4+len(header)+int(size))
	binary.BigEndian.PutUint32(body[:4], uint32(len(header)))
	copy(body[4:], header)
	offset := 4 + len(header)
	for _, action := range actions {
		if err := ContextError(ctx); err != nil {
			return err
		}
		local, e := RootSafe(rootFS, action.Path)
		if e != nil {
			return e
		}
		file, e := rootFS.Open(local)
		if e != nil {
			return e
		}
		initial, e := file.Stat()
		if e != nil || !initial.Mode().IsRegular() || initial.Size() != action.After.Size || initial.ModTime().UnixNano() != action.After.MTime {
			file.Close()
			return fmt.Errorf("文件已变化：%s", action.Path)
		}
		identity := identityFile(file)
		payload := body[offset : offset+int(action.After.Size)]
		_, e = io.ReadFull(file, payload)
		if e == nil {
			e = checkTransferSource(rootFS, file, local, initial, identity, action.Path)
		}
		closeErr := file.Close()
		if e != nil {
			return e
		}
		if closeErr != nil {
			return closeErr
		}
		if !fast && Digest(payload) != action.After.Hash() {
			return fmt.Errorf("内容已变化：%s", action.Path)
		}
		offset += len(payload)
	}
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
	route := "/jobs/" + id + "/batch"
	if c.Info.Capabilities["batch_v2"] {
		route += "?v=2"
	}
	res, nonce, e := c.request(ctx, "PUT", route, reader, int64(len(body)), Digest(body), grant, "")
	if e != nil {
		return e
	}
	return c.response(res, nonce, nil)
}
func (c *Client) Download(ctx context.Context, id, name, stage string, expected Entry, grant string, tick func(int64), paths ...*TransferPaths) error {
	return c.DownloadEntry(ctx, id, name, stage, &expected, grant, tick, paths...)
}

func (c *Client) DownloadEntry(ctx context.Context, id, name, stage string, expected *Entry, grant string, tick func(int64), paths ...*TransferPaths) error {
	var pool *TransferPaths
	if len(paths) > 0 {
		pool = paths[0]
	}
	if pool != nil && expected.Size >= resumeLargeThreshold && (expected.SHA != nil || c.Info.Capabilities["quick_sync"]) && c.Info.Capabilities["parallel_chunks"] {
		return c.downloadParallelEntry(ctx, pool, id, name, stage, expected, grant, tick)
	}
	if pool != nil {
		client, release, err := pool.AcquireBytes(ctx, expected.Size)
		if err != nil {
			return err
		}
		err = client.download(ctx, id, name, stage, expected, grant, tick)
		release(err)
		return err
	}
	return c.download(ctx, id, name, stage, expected, grant, tick)
}

func (c *Client) download(ctx context.Context, id, name, stage string, expected *Entry, grant string, tick func(int64)) error {
	if expected.Size >= resumeLargeThreshold && c.Info.Capabilities["resume_large"] {
		return c.downloadResumable(ctx, id, name, stage, expected, grant, tick)
	}
	return c.downloadWhole(ctx, id, name, stage, expected, grant, tick)
}

func (c *Client) downloadWhole(ctx context.Context, id, name, stage string, expected *Entry, grant string, tick func(int64)) error {
	body := []byte(`{}`)
	res, nonce, e := c.request(ctx, "GET", "/jobs/"+id+"/file?path="+url.QueryEscape(name), bytes.NewReader(body), 2, Digest(body), grant, "")
	if e != nil {
		return e
	}
	if res.StatusCode != 200 {
		return c.response(res, nonce, nil)
	}
	defer res.Body.Close()
	quick := expected.SHA == nil
	if !quick && res.ContentLength != expected.Size || quick && (res.Header.Get("X-LPS-Size") != strconv.FormatInt(expected.Size, 10) || res.ContentLength >= 0 && res.ContentLength != expected.Size) {
		return fmt.Errorf("文件大小与审批不一致")
	}
	root, e := OpenSafeRoot(stage)
	if e != nil {
		return e
	}
	defer root.Close()
	local, e := RootSafe(root, name)
	if e != nil {
		return e
	}
	dir := filepath.Dir(local)
	if dir != "." {
		if e = root.MkdirAll(dir, 0700); e != nil {
			return e
		}
	}
	tmp := rootTempName(local)
	defer root.Remove(tmp)
	f, e := root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return e
	}
	h := sha256.New()
	// Read through EOF to obtain authenticated trailers and reject extra bytes.
	n, readErr := io.CopyBuffer(f, &countedReader{io.LimitReader(res.Body, expected.Size+1), ctx, h, tick}, make([]byte, Chunk))
	e = readErr
	if e == nil && n != expected.Size {
		e = io.ErrUnexpectedEOF
	}
	if e == nil {
		e = f.Sync()
	}
	f.Close()
	if e != nil {
		return e
	}
	sha := hex.EncodeToString(h.Sum(nil))
	fp := Digest(res.TLS.PeerCertificates[0].Raw)
	proof := res.Header.Get("X-Proof")
	if quick {
		proof = res.Trailer.Get("X-Proof")
	}
	if !quick && sha != expected.Hash() || !hmac.Equal([]byte(MAC(c.Key, nonce+"|200|"+sha+"|"+fp)), []byte(proof)) {
		return fmt.Errorf("下载内容校验失败")
	}
	if err := root.Rename(tmp, local); err != nil {
		return err
	}
	expected.SHA = HashPtr(sha)
	return nil
}

func (c *Client) downloadResumable(ctx context.Context, id, name, stage string, expected *Entry, grant string, tick func(int64)) error {
	root, err := OpenSafeRoot(stage)
	if err != nil {
		return err
	}
	defer root.Close()
	local, err := RootSafe(root, name)
	if err != nil {
		return err
	}
	if dir := filepath.Dir(local); dir != "." {
		if err := root.MkdirAll(dir, 0700); err != nil {
			return err
		}
	}
	marker, part, markerName, err := loadResumeMarker(root, id, name, *expected)
	if err != nil {
		return err
	}
	if tick != nil && marker.Offset > 0 {
		tick(marker.Offset)
	}
	if marker.Offset == expected.Size {
		reply, err := finalizeResume(ctx, root, name, *expected, expected.SHA == nil, part, markerName)
		if err == nil {
			expected.SHA = HashPtr(reply.SHA)
		}
		return err
	}
	body := []byte(`{}`)
	for offset := marker.Offset; offset < expected.Size; {
		if err := ContextError(ctx); err != nil {
			return err
		}
		length := min(int64(resumeChunkBytes), expected.Size-offset)
		route := "/jobs/" + id + "/file?path=" + url.QueryEscape(name) + "&offset=" + strconv.FormatInt(offset, 10) + "&total=" + strconv.FormatInt(expected.Size, 10)
		res, nonce, err := c.request(ctx, http.MethodGet, route, bytes.NewReader(body), int64(len(body)), Digest(body), grant, "")
		if err != nil {
			return err
		}
		chunk, err := c.responseBytes(res, nonce, length)
		if err != nil {
			return err
		}
		partPath, err := RootSafe(root, part)
		if err != nil {
			return err
		}
		file, err := root.OpenFile(partPath, os.O_CREATE|os.O_RDWR, 0600)
		if err != nil {
			return err
		}
		info, err := file.Stat()
		if err != nil || info.Size() != offset {
			file.Close()
			if err != nil {
				return err
			}
			return fmt.Errorf("本地续传位置已变化")
		}
		if _, err := file.Seek(offset, io.SeekStart); err != nil {
			file.Close()
			return err
		}
		written, writeErr := file.Write(chunk)
		if writeErr != nil || int64(written) != length {
			file.Close()
			if writeErr != nil {
				return writeErr
			}
			return io.ErrShortWrite
		}
		if err := file.Sync(); err != nil {
			file.Close()
			return err
		}
		if err := file.Close(); err != nil {
			return err
		}
		marker.Offset = offset + length
		if err := writeResumeMarker(root, markerName, marker); err != nil {
			return err
		}
		offset = marker.Offset
		if tick != nil {
			tick(length)
		}
	}
	reply, err := finalizeResume(ctx, root, name, *expected, expected.SHA == nil, part, markerName)
	if err == nil {
		expected.SHA = HashPtr(reply.SHA)
	}
	return err
}

func (c *Client) responseBytes(res *http.Response, nonce string, expected int64) ([]byte, error) {
	return c.responseBytesInto(res, nonce, expected, nil)
}

func (c *Client) responseBytesInto(res *http.Response, nonce string, expected int64, buffer []byte) ([]byte, error) {
	if res.StatusCode != http.StatusOK {
		return nil, c.response(res, nonce, nil)
	}
	defer res.Body.Close()
	if res.ContentLength != expected || res.Header.Get("Content-Encoding") != "" {
		return nil, fmt.Errorf("对端分块长度无效")
	}
	if expected < 0 || expected > 32*Chunk {
		return nil, fmt.Errorf("对端分块长度无效")
	}
	if buffer == nil {
		buffer = make([]byte, int(expected))
	}
	if int64(len(buffer)) != expected {
		return nil, fmt.Errorf("分块缓冲区长度无效")
	}
	body := buffer
	n, err := io.ReadFull(res.Body, body)
	if err != nil {
		return nil, err
	}
	if int64(n) != expected {
		return nil, io.ErrUnexpectedEOF
	}
	var extra [1]byte
	if n, err := io.ReadFull(res.Body, extra[:]); n != 0 || err != io.EOF {
		return nil, fmt.Errorf("对端分块含多余数据")
	}
	fp := Digest(res.TLS.PeerCertificates[0].Raw)
	proof := MAC(c.Key, nonce+"|200|"+Digest(body)+"|"+fp)
	if !hmac.Equal([]byte(proof), []byte(res.Header.Get("X-Proof"))) {
		return nil, fmt.Errorf("下载分块校验失败")
	}
	c.mu.Lock()
	c.Fingerprint = fp
	c.mu.Unlock()
	return body, nil
}

// A busy range may belong to a timed-out attempt still unwinding on the peer.
// Retry it without treating a healthy NIC as failed.
func transferStateRetry(err error) bool {
	if err == nil {
		return false
	}
	message := err.Error()
	for _, text := range []string{"文件正在传输", "文件正在以单路方式传输", "分块正在传输", "文件仍在传输", "续传位置已变化", "本地续传位置已变化"} {
		if strings.Contains(message, text) {
			return true
		}
	}
	return false
}

func retryableTransferError(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) {
		return false
	}
	if transferStateRetry(err) {
		return true
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}
	var networkErr net.Error
	if errors.As(err, &networkErr) {
		return true
	}
	message := strings.ToLower(err.Error())
	return strings.Contains(message, "连接或传输中断") || strings.Contains(message, "续传分块中断") || strings.Contains(message, "续传位置已变化") || strings.Contains(message, "本地续传位置已变化")
}

type Status struct {
	ID        string   `json:"id"`
	State     string   `json:"state"`
	Message   string   `json:"message"`
	Grant     string   `json:"grant"`
	PausedBy  string   `json:"paused_by"`
	Skip      []string `json:"skip_paths"`
	CopyPaths []string `json:"copy_paths"`
	Progress  Progress `json:"apply_progress"`
}

func Transfer(ctx context.Context, c *Client, id, root, data string, p Plan, direction, grant string, rules []string, workers int, cache *Cache, report Reporter) (Status, error) {
	return TransferControlled(ctx, c, id, root, data, p, direction, grant, rules, workers, cache, NewTransferControl(), report)
}

type TransferOptions struct{ BackupEnabled bool }

func TransferControlled(ctx context.Context, c *Client, id, root, data string, p Plan, direction, grant string, rules []string, workers int, cache *Cache, control *TransferControl, report Reporter, options ...TransferOptions) (Status, error) {
	backup := true
	if len(options) > 0 {
		backup = options[0].BackupEnabled
	}
	if control == nil {
		control = NewTransferControl()
	}
	parentCtx := ctx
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
	failRemote := func(e error) {
		message := strings.TrimSpace(e.Error())
		if len(message) > 512 {
			message = message[:512]
		}
		q, cn := context.WithTimeout(context.Background(), 5*time.Second)
		defer cn()
		_ = c.Call(q, "POST", "/jobs/"+id+"/fail", map[string]string{"message": message}, nil, grant)
	}
	fail := func(e error) (Status, error) {
		if parentCtx.Err() != nil {
			cancelRemote()
			return Status{}, ErrCancelled
		}
		failRemote(e)
		return Status{}, e
	}
	transferCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	paths, _ := DiscoverTransferPaths(transferCtx, c)
	if paths != nil {
		limit := workers
		if limit < 1 {
			limit = 16
		}
		// A shared budget covers chunks across all files and all interfaces.
		// Otherwise four large files could each create their own full worker set.
		paths.mu.Lock()
		paths.slots = make(chan struct{}, min(16, limit, max(1, c.Info.Parallel)))
		paths.mu.Unlock()
		c.BindTransferPaths(paths)
		defer func() {
			c.BindTransferPaths(nil)
			paths.Close()
		}()
	}
	var remoteMu sync.Mutex
	var remoteFailure error
	statusDone := make(chan struct{})
	go func() {
		defer close(statusDone)
		poll := func() bool {
			q, cn := context.WithTimeout(transferCtx, 3*time.Second)
			var state Status
			err := c.Call(q, "GET", "/jobs/"+id, nil, &state, "")
			cn()
			if err != nil {
				return false
			}
			control.Observe(state.PausedBy)
			if report != nil && state.Progress.Phase != "" {
				report(state.Progress)
			}
			if state.State == "failed" || state.State == "cancelled" || state.State == "rejected" || state.State == "expired" {
				if state.State == "cancelled" {
					remoteMu.Lock()
					remoteFailure = ErrCancelled
					remoteMu.Unlock()
					cancel()
					return true
				}
				message := state.Message
				if message == "" {
					message = "对端已结束传输"
				}
				remoteMu.Lock()
				remoteFailure = fmt.Errorf("%s", message)
				remoteMu.Unlock()
				cancel()
				return true
			}
			return false
		}
		_ = poll()
		ticker := time.NewTicker(500 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-transferCtx.Done():
				return
			case <-ticker.C:
				if poll() {
					return
				}
			}
		}
	}()
	remoteErr := func() error { remoteMu.Lock(); defer remoteMu.Unlock(); return remoteFailure }
	stopStatus := func() { cancel(); <-statusDone }
	defer stopStatus()
	if direction == "pull" {
		if e := control.Wait(transferCtx); e != nil {
			return fail(e)
		}
		if e := prepareBackup(transferCtx, root, p, filepath.Join(data, "backups", id), report, backup); e != nil {
			return fail(e)
		}
		if e := VerifyTarget(transferCtx, root, p, rules, false, cache, report); e != nil {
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
	verified := map[string]string{}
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
	ctx = transferCtx
	if workers < 1 {
		workers = 16
	}
	workers = min(workers, max(1, c.Info.Parallel))
	if paths != nil {
		paths.SetConcurrency(workers)
	}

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
				largeTransfer := len(unit.actions) == 1 && unit.actions[0].Op == "copy" && unit.actions[0].After != nil && unit.actions[0].After.Size >= resumeLargeThreshold && c.Info.Capabilities["resume_large"]
				attemptLimit := 3
				if largeTransfer {
					attemptLimit = 20
				}
			retry:
				for attempt := 0; attempt < attemptLimit; {
					if e = control.Wait(ctx); e != nil {
						break retry
					}
					attemptCtx, releaseAttempt := control.attemptContext(ctx)
					var attemptMu sync.Mutex
					attemptBytes := int64(0)
					progress := func(n int64) {
						attemptMu.Lock()
						attemptBytes += n
						attemptMu.Unlock()
						tick(n, unit.actions[len(unit.actions)-1].Path)
					}
					if len(unit.actions) > 1 {
						e = c.Batch(attemptCtx, id, root, unit.actions, grant, c.Info.Capabilities["fast_send"] && unit.actions[0].After.SHA == nil, progress, paths)
					} else {
						a := unit.actions[0]
						if direction == "push" {
							e = c.Upload(attemptCtx, id, a.Path, root, *a.After, grant, a.After.SHA == nil, progress, paths)
						} else {
							stage, _ := StageDir(root, id)
							e = c.DownloadEntry(attemptCtx, id, a.Path, stage, a.After, grant, progress, paths)
							if e == nil {
								stageRoot, openErr := OpenSafeRoot(stage)
								if openErr != nil {
									e = openErr
								} else {
									stamp, stampErr := rootEntryIdentity(stageRoot, a.Path)
									stageRoot.Close()
									mu.Lock()
									p.Source[a.Path] = *a.After
									if stampErr == nil {
										verified[a.Path] = stamp
									}
									mu.Unlock()
								}
							}
						}
					}
					releaseAttempt()
					attemptMu.Lock()
					attemptedBytes := attemptBytes
					attemptMu.Unlock()
					if e == nil {
						break
					}
					if attemptedBytes > 0 {
						tick(-attemptedBytes, unit.actions[0].Path)
					}
					if ctx.Err() != nil {
						break
					}
					if control.PausedBy() != "" {
						if waitErr := control.Wait(ctx); waitErr != nil {
							e = waitErr
							break retry
						}
						continue
					}
					if errors.Is(e, ErrPaused) || strings.Contains(e.Error(), ErrPaused.Error()) {
						select {
						case <-ctx.Done():
							e = ContextError(ctx)
							break retry
						case <-time.After(250 * time.Millisecond):
						}
						continue
					}
					if !retryableTransferError(e) {
						break
					}
					delay := time.Duration(attempt+1) * 250 * time.Millisecond
					if largeTransfer {
						shift := min(attempt, 5)
						delay = min(30*time.Second, time.Second<<shift)
					}
					timer := time.NewTimer(delay)
					select {
					case <-ctx.Done():
						timer.Stop()
						break retry
					case <-timer.C:
					}
					attempt++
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
	maxBatchFiles, maxBatchFileBytes := batchLimits(c.Info.Capabilities["batch_v2"])
	if c.Info.Capabilities["batch_v2"] {
		// Keep four packets available on modest transfers instead of collapsing
		// everything into one large packet and underusing receiver disk workers.
		groups := min(4, max(1, workers))
		maxBatchFiles = min(maxBatchFiles, max(32, (Summary(p).Copy+groups-1)/groups))
	}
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
		if direction == "push" && c.Info.Capabilities["batch_files"] && a.After.Size <= maxBatchFileBytes {
			if len(batch) >= maxBatchFiles || batchBytes+a.After.Size > batchPayloadBytes {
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
	if e := remoteErr(); e != nil {
		return Status{}, e
	}
	if failure != nil {
		return fail(failure)
	}
	if e := ContextError(ctx); e != nil {
		return fail(e)
	}
	tick(0, "")
	if direction == "pull" {
		if e := control.Wait(ctx); e != nil {
			return fail(e)
		}
		_, e := ApplyWithBackup(ctx, root, data, id, p, rules, false, verified, cache, report, backup)
		if e != nil {
			return fail(e)
		}
		if e := remoteErr(); e != nil {
			return Status{}, e
		}
		for {
			if e = control.Wait(ctx); e != nil {
				return fail(e)
			}
			var result Status
			e = c.Call(ctx, "POST", "/jobs/"+id+"/finish", nil, &result, grant)
			if e == nil {
				break
			}
			q, cn := context.WithTimeout(ctx, 5*time.Second)
			var state Status
			statusErr := c.Call(q, "GET", "/jobs/"+id, nil, &state, "")
			cn()
			if statusErr == nil && state.State == "paused" {
				control.Observe(state.PausedBy)
				continue
			}
			if statusErr == nil && state.State == "complete" {
				break
			}
			if statusErr == nil && (state.State == "failed" || state.State == "cancelled" || state.State == "rejected" || state.State == "expired") {
				if state.State == "cancelled" {
					return Status{}, ErrCancelled
				}
				if state.Message != "" {
					return Status{}, fmt.Errorf("%s", state.Message)
				}
				return Status{}, ErrCancelled
			}
			return Status{State: "complete", Message: "本机已完成，对端回执未送达"}, nil
		}
		message := "同步完成"
		if backup {
			message += "，旧版本已保留"
		}
		return Status{State: "complete", Message: message}, nil
	}
	for {
		if e := control.Wait(ctx); e != nil {
			return fail(e)
		}
		var result Status
		e := c.Call(ctx, "POST", "/jobs/"+id+"/commit", nil, &result, grant)
		if e == nil {
			return result, nil
		}
		q, cn := context.WithTimeout(ctx, 5*time.Second)
		var state Status
		statusErr := c.Call(q, "GET", "/jobs/"+id, nil, &state, "")
		cn()
		if statusErr == nil {
			control.Observe(state.PausedBy)
			switch state.State {
			case "complete":
				return state, nil
			case "paused":
				continue
			case "failed", "cancelled", "rejected", "expired":
				if state.State == "cancelled" {
					return Status{}, ErrCancelled
				}
				if state.Message != "" {
					return Status{}, fmt.Errorf("%s", state.Message)
				}
				return Status{}, ErrCancelled
			}
		}
		if re := remoteErr(); re != nil {
			return Status{}, re
		}
		return fail(e)
	}
}
