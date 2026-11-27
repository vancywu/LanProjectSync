package engine

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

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
	watchdog := newActivityWatchdog(ctx, 30*time.Second)
	defer watchdog.stop()
	body := []byte(`{}`)
	res, nonce, e := c.request(watchdog.ctx, "GET", "/jobs/"+id+"/file?path="+url.QueryEscape(name), bytes.NewReader(body), 2, Digest(body), grant, "")
	if e != nil {
		return watchdog.err(e)
	}
	if res.StatusCode != 200 {
		return watchdog.err(c.response(res, nonce, nil))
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
	tmp := rootTempName(local)
	defer root.Remove(tmp)
	var f *os.File
	if e = asUser(func() error {
		if dir != "." {
			if mkdirErr := root.MkdirAll(dir, 0700); mkdirErr != nil {
				return mkdirErr
			}
		}
		opened, openErr := root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if openErr != nil {
			return openErr
		}
		f = opened
		return nil
	}); e != nil {
		return e
	}
	h := sha256.New()
	wrappedTick := func(n int64) {
		watchdog.touch()
		if tick != nil {
			tick(n)
		}
	}
	// Read through EOF to obtain authenticated trailers and reject extra bytes.
	n, readErr := copyWithBuffer(f, &countedReader{io.LimitReader(res.Body, expected.Size+1), watchdog.ctx, h, wrappedTick})
	e = watchdog.err(readErr)
	watchdog.stop()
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
	// quick 是流式响应，证明只能落在尾部字段；普通下载走响应头。
	proof := proofHeader(res)
	if quick {
		proof = proofTrailer(res)
	}
	if !quick && sha != expected.Hash() || !sameProof(responseProof(c.Key, nonce, http.StatusOK, sha, fp), proof) {
		return fmt.Errorf("下载内容校验失败")
	}
	if err := asUser(func() error { return renameRoot(root, tmp, local) }); err != nil {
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
		if err := asUser(func() error { return root.MkdirAll(dir, 0700) }); err != nil {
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
		var file *os.File
		if err := asUser(func() error {
			opened, openErr := root.OpenFile(partPath, os.O_CREATE|os.O_RDWR, 0600)
			if openErr != nil {
				return openErr
			}
			file = opened
			return nil
		}); err != nil {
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
	return c.responseBytesIntoProgress(res, nonce, expected, buffer, nil)
}

func (c *Client) responseBytesIntoProgress(res *http.Response, nonce string, expected int64, buffer []byte, onBytes func(int64)) ([]byte, error) {
	if res.StatusCode != http.StatusOK {
		return nil, c.response(res, nonce, nil)
	}
	defer res.Body.Close()
	if res.ContentLength != expected || res.Header.Get(headerEncoding) != "" {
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
	var reader io.Reader = res.Body
	if onBytes != nil {
		reader = &countedReader{r: res.Body, ctx: context.Background(), tick: onBytes}
	}
	n, err := io.ReadFull(reader, body)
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
	if !sameProof(responseProof(c.Key, nonce, http.StatusOK, Digest(body), fp), proofFromResponse(res)) {
		return nil, fmt.Errorf("下载分块校验失败")
	}
	c.mu.Lock()
	c.Fingerprint = fp
	c.mu.Unlock()
	return body, nil
}
