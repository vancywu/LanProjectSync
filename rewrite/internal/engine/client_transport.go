package engine

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"time"
)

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
	} else if needsSafeRequestBody(body) {
		req.Body = &safeRequestBody{reader: req.Body}
	}
	defer req.Body.Close()
	in := signedRequest{method: method, uri: route, timestamp: ts, nonce: nonce, digest: digest, grant: grant, encoding: encoding}
	req.Header.Set(headerTime, in.timestamp)
	req.Header.Set(headerNonce, in.nonce)
	req.Header.Set(headerDigest, in.digest)
	req.Header.Set(headerAuth, in.proof(c.Key))
	req.Header.Set("X-Large-Manifests", "1")
	req.Header.Set("Accept-Encoding", "gzip")
	if grant != "" {
		req.Header.Set(headerGrant, grant)
	}
	if encoding != "" {
		req.Header.Set(headerEncoding, encoding)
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
		return nil, "", ErrPeerCertificateChanged
	}
	return res, nonce, nil
}

func needsSafeRequestBody(body io.Reader) bool {
	if _, pooledBytes := body.(*bytes.Reader); pooledBytes {
		return true
	}
	if counted, ok := body.(*countedReader); ok {
		_, pooledBytes := counted.r.(*bytes.Reader)
		return pooledBytes
	}
	return false
}

func (c *Client) response(res *http.Response, nonce string, out any) error {
	if res.Header.Get(headerEncoding) == "gzip" || res.ContentLength > 32*1024*1024 {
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
	proof := responseProof(c.Key, nonce, res.StatusCode, Digest(raw), fp)
	if !sameProof(proof, proofFromResponse(res)) {
		// 未签名的 403 只是“需要重新配对”的提示，不能当成已认证的响应。
		if pairingHint(res) {
			return ErrPairingRequired
		}
		return fmt.Errorf("对端响应校验失败，请重新连接")
	}
	c.mu.Lock()
	c.Fingerprint = fp
	c.mu.Unlock()
	if res.Header.Get(headerEncoding) == "gzip" {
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
	n, err := copyWithBuffer(io.MultiWriter(wire, hash), io.LimitReader(res.Body, maxJSONBody+1))
	if err != nil {
		return err
	}
	if n > maxJSONBody {
		return fmt.Errorf("响应清单过大")
	}
	fp := Digest(res.TLS.PeerCertificates[0].Raw)
	proof := responseProof(c.Key, nonce, res.StatusCode, hex.EncodeToString(hash.Sum(nil)), fp)
	if !sameProof(proof, proofFromResponse(res)) {
		if header := proofHeader(res); res.StatusCode == http.StatusForbidden && len(header) == 64 {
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
	if encoding := res.Header.Get(headerEncoding); encoding == "gzip" {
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

func (c *Client) Call(ctx context.Context, method, route string, obj, out any, grant string) (err error) {
	if c.closed.Err() != nil {
		return ErrPeerDisconnected
	}
	ctx, cancel := context.WithCancelCause(ctx)
	stop := context.AfterFunc(c.closed, func() { cancel(ErrPeerDisconnected) })
	defer func() {
		stop()
		if err != nil && context.Cause(ctx) == ErrPeerDisconnected {
			err = ErrPeerDisconnected
		}
		cancel(nil)
	}()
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
		if route == "/jobs" && len(req.Plan.Skipped) > 0 && !c.Info.Capabilities["skip_links"] {
			return fmt.Errorf("对端版本不支持链接跳过，请先更新两端软件")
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
	return c.callBody(ctx, method, route, bytes.NewReader(body), int64(len(body)), Digest(body), grant, encoding, out)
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
	defer body.Close()
	return c.callBody(ctx, method, "/jobs", body, length, digest, grant, encoding, out)
}

func (c *Client) callBody(ctx context.Context, method, route string, body io.Reader, length int64, digest, grant, encoding string, out any) (err error) {
	if method == http.MethodPost && route == "/jobs" {
		watchdog := newActivityWatchdog(ctx, 45*time.Second)
		defer func() {
			watchdog.stop()
			err = watchdog.err(err)
		}()
		ctx = watchdog.ctx
		body = &countedReader{ctx: ctx, r: body, tick: func(int64) { watchdog.touch() }}
	}
	res, nonce, err := c.request(ctx, method, route, body, length, digest, grant, encoding)
	if err != nil {
		return err
	}
	return c.response(res, nonce, out)
}
