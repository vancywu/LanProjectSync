package engine

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
)

type batchDownloadRequest struct {
	Names []string `json:"names"`
}

// BatchDownload fetches several approved small files as one bounded packet.
// The server streams the packet, so neither side creates an archive on disk.
func (c *Client) BatchDownload(ctx context.Context, id, root string, actions []Action, grant string, tick func(int64), paths ...*TransferPaths) error {
	if len(actions) < 2 {
		return fmt.Errorf("批次文件数量无效")
	}
	maxFiles, maxFileBytes := batchLimits(c.Info.Capabilities["batch_v2"])
	if len(actions) > maxFiles {
		return fmt.Errorf("批次文件数量无效")
	}
	names := make([]string, len(actions))
	total := int64(0)
	for i, action := range actions {
		if action.After == nil || action.After.Kind != "file" || action.After.Size < 0 || action.After.Size > maxFileBytes {
			return fmt.Errorf("批次文件大小无效")
		}
		names[i] = action.Path
		total += action.After.Size
	}
	if total > batchPayloadBytes {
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
	if len(body) > maxBatchHeaderBytes+4096 {
		return fmt.Errorf("批次清单过大")
	}
	res, nonce, err := c.request(ctx, http.MethodPost, "/jobs/"+id+"/batch-download", bytes.NewReader(body), int64(len(body)), Digest(body), grant, "")
	if err != nil {
		return err
	}
	if res.StatusCode != http.StatusOK {
		return c.response(res, nonce, nil)
	}
	defer res.Body.Close()
	fp := Digest(res.TLS.PeerCertificates[0].Raw)

	var wire io.Reader = res.Body
	packHash := sha256.New()
	switch res.Header.Get("Content-Encoding") {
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
		return fmt.Errorf("批次包头不完整")
	}
	header := int(binary.BigEndian.Uint32(length[:]))
	if header < 1 || header > maxBatchHeaderBytes {
		return fmt.Errorf("批次包头无效")
	}
	headerBytes := make([]byte, header)
	if _, err = io.ReadFull(wire, headerBytes); err != nil {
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
	for _, action := range actions {
		if err = ContextError(ctx); err != nil {
			return err
		}
		hash := sha256.New()
		var got int64
		reader := &countedReader{
			r:    io.LimitReader(wire, action.After.Size),
			ctx:  ctx,
			hash: hash,
			tick: func(n int64) {
				got += n
				if tick != nil {
					tick(n)
				}
			},
		}
		if err = RootWriteStage(ctx, stageRoot, action.Path, reader, 0600); err != nil {
			return err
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
	n, readErr := wire.Read(extra[:])
	if n > 0 || readErr != nil && readErr != io.EOF {
		return fmt.Errorf("批次包含多余数据")
	}
	proof := MAC(c.Key, nonce+"|200|"+hex.EncodeToString(packHash.Sum(nil))+"|"+fp)
	if !hmac.Equal([]byte(proof), []byte(res.Trailer.Get("X-Proof"))) {
		return fmt.Errorf("批次响应校验失败，请重新连接")
	}
	c.mu.Lock()
	c.Fingerprint = fp
	c.mu.Unlock()
	success = true
	return nil
}
