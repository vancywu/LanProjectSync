package engine

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

type batchDownloadRequest struct {
	Names []string `json:"names"`
}

// BatchDownload fetches several approved small files as one bounded packet.
// A v3 peer returns an exact Content-Length and X-Proof header; v2 peers keep
// the historical streaming response with an X-Proof trailer. Neither side
// creates an archive on disk.
func (c *Client) BatchDownload(ctx context.Context, id, root string, actions []Action, grant string, tick func(int64), paths ...*TransferPaths) error {
	if len(actions) < 2 {
		return fmt.Errorf("批次文件数量无效")
	}
	version := batchVersionFor(c.Info.Capabilities)
	profile := batchProfileFor(version)
	if len(actions) > profile.MaxFiles {
		return fmt.Errorf("批次文件数量无效")
	}
	names := make([]string, len(actions))
	total := int64(0)
	for i, action := range actions {
		if action.After == nil || action.After.Kind != "file" || action.After.Size < 0 || action.After.Size > profile.MaxFileBytes {
			return fmt.Errorf("批次文件大小无效")
		}
		names[i] = action.Path
		total += action.After.Size
	}
	if total > profile.PayloadBytes {
		return fmt.Errorf("批次总大小无效")
	}
	if len(paths) > 0 && paths[0] != nil {
		client, release, err := paths[0].AcquireBytes(ctx, total)
		if err != nil {
			return err
		}
		err = client.BatchDownload(ctx, id, root, actions, grant, tick)
		release(err)
		return err
	}
	body, err := json.Marshal(batchDownloadRequest{Names: names})
	if err != nil {
		return err
	}
	if len(body) > profile.HeaderBytes+4096 {
		return fmt.Errorf("批次清单过大")
	}
	route := "/jobs/" + id + "/batch-download" + batchRoute(version)
	if version >= batchVersionV3 && c.Info.Capabilities["batch_length"] {
		route += "&length=1"
	}
	if c.Info.Capabilities["batch_gzip"] && batchAllText(names) {
		route += "&compress=gzip"
	}
	watchdog := newActivityWatchdog(ctx, 45*time.Second)
	defer watchdog.stop()
	res, nonce, err := c.request(watchdog.ctx, http.MethodPost, route, bytes.NewReader(body), int64(len(body)), Digest(body), grant, "")
	if err != nil {
		return watchdog.err(err)
	}
	if res.StatusCode != http.StatusOK {
		return watchdog.err(c.response(res, nonce, nil))
	}
	defer res.Body.Close()
	if res.TLS == nil || len(res.TLS.PeerCertificates) == 0 {
		return fmt.Errorf("对端证书缺失")
	}
	fp := Digest(res.TLS.PeerCertificates[0].Raw)

	var wire io.Reader = res.Body
	packHash := sha256.New()
	switch res.Header.Get(headerEncoding) {
	case "":
		wire = io.TeeReader(res.Body, packHash)
	case "gzip":
		gz, gzipErr := gzip.NewReader(res.Body)
		if gzipErr != nil {
			return fmt.Errorf("批次解压失败")
		}
		defer gz.Close()
		wire = io.TeeReader(gz, packHash)
	default:
		return fmt.Errorf("对端批次压缩格式无效")
	}
	var length [4]byte
	if _, err = io.ReadFull(wire, length[:]); err != nil {
		if watchdogErr := watchdog.err(err); watchdogErr != err {
			return watchdogErr
		}
		return fmt.Errorf("批次包头不完整")
	}
	header := int(binary.BigEndian.Uint32(length[:]))
	if header < 1 || header > profile.HeaderBytes {
		return fmt.Errorf("批次包头无效")
	}
	headerBytes := make([]byte, header)
	if _, err = io.ReadFull(wire, headerBytes); err != nil {
		if watchdogErr := watchdog.err(err); watchdogErr != err {
			return watchdogErr
		}
		return fmt.Errorf("批次包头不完整")
	}
	var remoteNames []string
	if err = json.Unmarshal(headerBytes, &remoteNames); err != nil || len(remoteNames) != len(names) {
		return fmt.Errorf("批次清单无效")
	}
	for i, name := range names {
		if remoteNames[i] != name {
			return fmt.Errorf("批次清单顺序不一致")
		}
	}
	stage, err := StageDir(root, id)
	if err != nil {
		return err
	}
	stageRoot, err := OpenSafeRoot(stage)
	if err != nil {
		return err
	}
	defer stageRoot.Close()
	written := make([]string, 0, len(actions))
	verifiedDirs := make(map[string]struct{})
	success := false
	defer func() {
		if success {
			return
		}
		for _, name := range written {
			if local, err := RootSafe(stageRoot, name); err == nil {
				_ = stageRoot.Remove(local)
			}
		}
	}()
	streamingStarted := false
	for _, action := range actions {
		if err = ContextError(watchdog.ctx); err != nil {
			return watchdog.err(err)
		}
		hash := sha256.New()
		var got int64
		reader := &countedReader{
			r:    io.LimitReader(wire, action.After.Size),
			ctx:  watchdog.ctx,
			hash: hash,
			tick: func(n int64) {
				if !streamingStarted {
					streamingStarted = true
					watchdog.extend(30 * time.Second)
				} else {
					watchdog.touch()
				}
				got += n
				if tick != nil {
					tick(n)
				}
			},
		}
		if err = rootWriteStage(watchdog.ctx, stageRoot, action.Path, reader, 0600, verifiedDirs); err != nil {
			return watchdog.err(err)
		}
		written = append(written, action.Path)
		if got != action.After.Size {
			return fmt.Errorf("批次文件不完整：%s", action.Path)
		}
		actual := hex.EncodeToString(hash.Sum(nil))
		if action.After.SHA == nil {
			// Quick plans do not carry a source digest. Record the digest of the
			// bytes just downloaded so apply's strict preflight can validate it.
			action.After.SHA = HashPtr(actual)
		} else if actual != action.After.Hash() {
			return fmt.Errorf("批次文件校验失败：%s", action.Path)
		}
	}
	// A well-formed packet ends exactly after the declared files.
	var extra [1]byte
	n, readErr := io.ReadFull(wire, extra[:])
	if n != 0 || readErr != io.EOF {
		if watchdogErr := watchdog.err(readErr); watchdogErr != readErr {
			return watchdogErr
		}
		return fmt.Errorf("批次包含多余数据")
	}
	if _, err := io.Copy(io.Discard, res.Body); err != nil {
		if watchdogErr := watchdog.err(err); watchdogErr != err {
			return watchdogErr
		}
		return fmt.Errorf("批次读取失败")
	}
	watchdog.stop()
	// v3 对端把证明放头部，v2 对端与缓冲池耗尽后的流式回退只能放尾部字段。
	proof := responseProof(c.Key, nonce, http.StatusOK, hex.EncodeToString(packHash.Sum(nil)), fp)
	if !sameProof(proof, proofFromResponse(res)) {
		return fmt.Errorf("批次响应校验失败，请重新连接")
	}
	c.mu.Lock()
	c.Fingerprint = fp
	c.mu.Unlock()
	success = true
	return nil
}
