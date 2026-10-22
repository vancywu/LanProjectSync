package engine

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
)

type progressReader struct {
	r     io.Reader
	done  int64
	total int64
	cb    func(done, total int64)
}

func (p *progressReader) Read(buf []byte) (int, error) {
	n, err := p.r.Read(buf)
	p.done += int64(n)
	p.cb(p.done, p.total)
	return n, err
}

func (c *Client) DownloadFS(ctx context.Context, project, remotePath, localPath string, overwrite bool, progress ...func(done, total int64)) (int64, error) {
	if !overwrite {
		if _, err := os.Stat(localPath); err == nil {
			return 0, fmt.Errorf("本地文件已存在")
		}
	}
	if err := os.MkdirAll(filepath.Dir(localPath), 0700); err != nil {
		return 0, err
	}
	route := "/fs/download?project=" + url.QueryEscape(project) + "&path=" + url.QueryEscape(remotePath)
	res, nonce, err := c.request(ctx, "GET", route, nil, 0, Digest(nil), "", "")
	if err != nil {
		return 0, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		var reply struct {
			Error string `json:"error"`
		}
		_ = json.NewDecoder(io.LimitReader(res.Body, 64*1024)).Decode(&reply)
		if reply.Error == "" {
			reply.Error = fmt.Sprintf("下载失败（HTTP %d）", res.StatusCode)
		}
		return 0, fmt.Errorf("%s", reply.Error)
	}
	if len(res.TLS.PeerCertificates) == 0 {
		return 0, fmt.Errorf("对端证书缺失")
	}
	fp := Digest(res.TLS.PeerCertificates[0].Raw)
	tmp, err := os.CreateTemp(filepath.Dir(localPath), ".lps-download-*")
	if err != nil {
		return 0, err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	hash := sha256.New()
	var reader io.Reader = res.Body
	if len(progress) > 0 {
		reader = &progressReader{r: res.Body, total: res.ContentLength, cb: progress[0]}
	}
	n, copyErr := io.Copy(io.MultiWriter(tmp, hash), io.LimitReader(reader, maxFileUpload+1))
	closeErr := tmp.Close()
	if copyErr != nil || closeErr != nil {
		return 0, fmt.Errorf("下载中断")
	}
	if n > maxFileUpload {
		return 0, fmt.Errorf("文件超过 16 GiB 上限")
	}
	proof := MAC(c.Key, nonce+"|200|"+hex.EncodeToString(hash.Sum(nil))+"|"+fp)
	if !hmac.Equal([]byte(proof), []byte(res.Header.Get("X-Proof"))) {
		return 0, fmt.Errorf("下载内容校验失败")
	}
	if overwrite {
		_ = os.Remove(localPath)
	}
	if err := os.Rename(tmpName, localPath); err != nil {
		return 0, err
	}
	c.mu.Lock()
	c.Fingerprint = fp
	c.mu.Unlock()
	return n, nil
}

func (c *Client) UploadFS(ctx context.Context, project, remotePath, localPath string, overwrite bool, progress ...func(done, total int64)) (int64, error) {
	file, err := os.Open(localPath)
	if err != nil {
		return 0, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || info.IsDir() {
		return 0, fmt.Errorf("不是普通文件")
	}
	if info.Size() > maxFileUpload {
		return 0, fmt.Errorf("文件超过 16 GiB 上限")
	}
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return 0, err
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return 0, err
	}
	digest := hex.EncodeToString(hash.Sum(nil))
	route := "/fs/upload?project=" + url.QueryEscape(project) + "&path=" + url.QueryEscape(remotePath)
	if overwrite {
		route += "&overwrite=1"
	}
	var reader io.Reader = file
	if len(progress) > 0 {
		reader = &progressReader{r: file, total: info.Size(), cb: progress[0]}
	}
	res, nonce, err := c.request(ctx, "PUT", route, reader, info.Size(), digest, "", "")
	if err != nil {
		return 0, err
	}
	var reply struct {
		Size int64 `json:"size"`
	}
	if err := c.response(res, nonce, &reply); err != nil {
		return 0, err
	}
	return reply.Size, nil
}

type TextFile struct {
	Content  string  `json:"content"`
	Hash     string  `json:"hash"`
	Size     int64   `json:"size"`
	Modified float64 `json:"modified"`
}

func (c *Client) ReadFS(ctx context.Context, project, remotePath string) (TextFile, error) {
	route := "/fs/read-text?project=" + url.QueryEscape(project) + "&path=" + url.QueryEscape(remotePath)
	var file TextFile
	err := c.Call(ctx, "GET", route, nil, &file, "")
	return file, err
}

func (c *Client) WriteFS(ctx context.Context, project, remotePath, content, hash string) error {
	var reply map[string]any
	return c.Call(ctx, "POST", "/fs/write-text", map[string]string{
		"project": project, "path": remotePath, "content": content, "hash": hash,
	}, &reply, "")
}

func (c *Client) TransferFS(ctx context.Context, sourceProject, sourcePath, targetProject, targetPath string, move bool) error {
	var reply map[string]any
	return c.Call(ctx, "POST", "/fs/transfer", map[string]any{
		"source_project": sourceProject,
		"source_path":    sourcePath,
		"target_project": targetProject,
		"target_path":    targetPath,
		"move":           move,
	}, &reply, "")
}
