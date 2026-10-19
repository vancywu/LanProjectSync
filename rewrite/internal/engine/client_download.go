package engine

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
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
	n, readErr := copyWithBuffer(f, &countedReader{io.LimitReader(res.Body, expected.Size+1), ctx, h, tick})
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
