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
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

// maxDeltaSignatureBytes bounds the JSON signature a pull receiver uploads.
// The largest legal signature has maxDeltaChunks entries; leave ample room for
// JSON field names and hexadecimal digests without allowing an unbounded body.
const maxDeltaSignatureBytes = 64 << 20

func deltaPullFallback(format string, args ...any) error {
	return fmt.Errorf("%w: %s", errDeltaFallback, fmt.Sprintf(format, args...))
}

func (c *Client) downloadDelta(ctx context.Context, id, name, root, stage string, expected *Entry, before Entry, grant string, tick func(int64)) (err error) {
	reported := int64(0)
	defer func() {
		if err != nil && tick != nil && reported > 0 {
			// The caller immediately retries this action as a whole-file
			// download. Undo the speculative scaled progress so the retry does
			// not make the job look larger than the plan.
			tick(-reported)
		}
	}()
	if c == nil || !c.Info.Capabilities["delta_pull"] {
		return deltaPullFallback("对端不支持拉取增量")
	}
	if expected == nil || expected.Kind != "file" || before.Kind != "file" ||
		expected.Size < deltaMinFile || before.Size < deltaMinFile {
		return deltaPullFallback("文件不满足增量条件")
	}
	projectRoot, err := OpenSafeRoot(root)
	if err != nil {
		return err
	}
	defer projectRoot.Close()
	oldLocal, err := RootSafe(projectRoot, name)
	if err != nil {
		return err
	}
	old, err := openSourceRetry(ctx, projectRoot, oldLocal)
	if err != nil {
		return deltaPullFallback("旧文件不可读：%v", err)
	}
	defer old.Close()
	oldInfo, err := old.Stat()
	if err != nil || !oldInfo.Mode().IsRegular() || oldInfo.Size() != before.Size ||
		before.MTime != 0 && !matchesManifestMTime(oldInfo.ModTime(), before.MTime) {
		return deltaPullFallback("旧文件已变化")
	}
	signature, err := computeDeltaSignature(ctx, old, oldInfo.Size(), oldInfo.ModTime().UnixNano())
	if err != nil {
		return deltaPullFallback("无法建立增量签名：%v", err)
	}
	if len(signature.Chunks) == 0 || len(signature.Chunks) > maxDeltaChunks {
		return deltaPullFallback("旧文件不适合增量")
	}
	body, err := json.Marshal(signature)
	if err != nil {
		return err
	}
	if int64(len(body)) > maxDeltaSignatureBytes {
		return deltaPullFallback("增量签名过大")
	}
	route := "/jobs/" + id + "/delta-pull?path=" + url.QueryEscape(name)
	res, nonce, err := c.request(ctx, http.MethodPost, route, bytes.NewReader(body), int64(len(body)), Digest(body), grant, "")
	if err != nil {
		return deltaPullFallback("%v", err)
	}
	if res.StatusCode != http.StatusOK {
		responseErr := c.response(res, nonce, nil)
		if responseErr == nil {
			responseErr = fmt.Errorf("对端未提供增量补丁")
		}
		return deltaPullFallback("%v", responseErr)
	}
	if res.Header.Get("X-LPS-Delta") != "1" {
		res.Body.Close()
		return deltaPullFallback("对端增量响应无效")
	}
	patchSize := res.ContentLength
	if patchSize <= 0 || patchSize >= expected.Size {
		res.Body.Close()
		return deltaPullFallback("增量补丁大小无效")
	}

	stageRoot, err := OpenSafeRoot(stage)
	if err != nil {
		res.Body.Close()
		return err
	}
	defer stageRoot.Close()
	stageLocal, err := RootSafe(stageRoot, name)
	if err != nil {
		res.Body.Close()
		return err
	}
	if dir := filepath.Dir(stageLocal); dir != "." {
		if err := asUser(func() error { return stageRoot.MkdirAll(dir, 0700) }); err != nil {
			res.Body.Close()
			return err
		}
	}
	tmp := rootTempName(stageLocal)
	defer stageRoot.Remove(tmp)
	var out *os.File
	if err := asUser(func() error {
		opened, openErr := stageRoot.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if openErr != nil {
			return openErr
		}
		out = opened
		return nil
	}); err != nil {
		return err
	}
	if err != nil {
		res.Body.Close()
		return err
	}
	wireHash := sha256.New()
	var sent int64
	wire := &countedReader{r: io.LimitReader(res.Body, patchSize+1), ctx: ctx, hash: wireHash, tick: func(n int64) {
		if tick == nil || patchSize <= 0 {
			return
		}
		sent += n
		want := sent * expected.Size / patchSize
		if want > expected.Size {
			want = expected.Size
		}
		if want > reported {
			tick(want - reported)
			reported = want
		}
	}}
	var reader io.Reader = wire
	var gz *gzip.Reader
	if res.Header.Get(headerEncoding) == "gzip" {
		gz, err = gzip.NewReader(wire)
		if err != nil {
			out.Close()
			res.Body.Close()
			return deltaPullFallback("增量补丁压缩格式无效")
		}
		reader = gz
	} else if res.Header.Get(headerEncoding) != "" {
		out.Close()
		res.Body.Close()
		return deltaPullFallback("增量补丁压缩格式不支持")
	}
	actual, applyErr := applyDeltaPatch(ctx, reader, old, out, oldInfo.Size(), oldInfo.ModTime().UnixNano(), identityFile(old), expected.Size)
	if gz != nil {
		if closeErr := gz.Close(); applyErr == nil {
			applyErr = closeErr
		}
	}
	if applyErr == nil {
		applyErr = out.Sync()
	}
	closeErr := out.Close()
	res.Body.Close()
	if applyErr == nil {
		applyErr = closeErr
	}
	if applyErr != nil {
		return deltaPullFallback("%v", applyErr)
	}
	if sent != patchSize {
		return deltaPullFallback("增量补丁长度不完整")
	}
	fp := Digest(res.TLS.PeerCertificates[0].Raw)
	proof := responseProof(c.Key, nonce, http.StatusOK, hex.EncodeToString(wireHash.Sum(nil)), fp)
	if !sameProof(proof, proofFromResponse(res)) {
		return deltaPullFallback("增量补丁响应校验失败")
	}
	if expected.SHA != nil && actual != expected.Hash() {
		return deltaPullFallback("增量结果校验失败")
	}
	if after, statErr := old.Stat(); statErr != nil || after.Size() != oldInfo.Size() || after.ModTime() != oldInfo.ModTime() {
		return deltaPullFallback("增量期间旧文件发生变化")
	}
	if err := asUser(func() error { return renameRoot(stageRoot, tmp, stageLocal) }); err != nil {
		return err
	}
	if tick != nil && reported < expected.Size {
		tick(expected.Size - reported)
	}
	expected.SHA = HashPtr(actual)
	return nil
}

// receiveDeltaPull builds a patch on the sender from the receiver's old-file
// signature. The response body is the patch (optionally gzip-encoded), not the
// complete source file.
func (s *Service) receiveDeltaPull(w http.ResponseWriter, r *http.Request, id string) error {
	j, err := s.authorized(id, r.Header.Get(headerGrant), "pull")
	if err != nil {
		return err
	}
	r, untrack := s.trackRequest(j, r)
	defer untrack()
	select {
	case s.DataSlots <- struct{}{}:
		defer func() { <-s.DataSlots }()
	case <-r.Context().Done():
		return ContextError(r.Context())
	}
	name := r.URL.Query().Get("path")
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxDeltaSignatureBytes+1))
	if err != nil || int64(len(raw)) > maxDeltaSignatureBytes || Digest(raw) != r.Header.Get(headerDigest) {
		return fmt.Errorf("增量签名请求无效")
	}
	var signature deltaSignature
	if err := json.Unmarshal(raw, &signature); err != nil {
		return fmt.Errorf("增量签名格式无效")
	}
	if signature.Version != deltaVersion || signature.Size < deltaMinFile || len(signature.Chunks) == 0 || len(signature.Chunks) > maxDeltaChunks {
		return fmt.Errorf("增量签名无效")
	}
	s.Mu.Lock()
	expected := j.Copy[name]
	before, hasBefore := j.Req.Plan.Target[name]
	if expected != nil {
		copyOfExpected := *expected
		expected = &copyOfExpected
	}
	s.Mu.Unlock()
	if expected == nil || expected.Kind != "file" || expected.Size < deltaMinFile ||
		!hasBefore || before.Kind != "file" || before.Size < deltaMinFile ||
		signature.Size != before.Size ||
		before.MTime != 0 && !matchesManifestMTime(time.Unix(0, signature.MTime), before.MTime) {
		return fmt.Errorf("文件不在拉取增量范围")
	}
	projectRoot, err := OpenSafeRoot(j.Root)
	if err != nil {
		return err
	}
	defer projectRoot.Close()
	local, err := RootSafe(projectRoot, name)
	if err != nil {
		return err
	}
	source, err := projectRoot.Open(local)
	if err != nil {
		return err
	}
	defer source.Close()
	info, err := source.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() != expected.Size ||
		expected.MTime != 0 && !matchesManifestMTime(info.ModTime(), expected.MTime) {
		return fmt.Errorf("发送端文件已变化")
	}
	if err := s.reserve(j, []string{name}); err != nil {
		return err
	}
	defer s.release(j, []string{name})

	dataDir := s.Data
	if dataDir == "" {
		dataDir = os.TempDir()
	}
	if err := os.MkdirAll(dataDir, 0700); err != nil {
		return err
	}
	patch, err := os.CreateTemp(dataDir, ".lps-pull-delta-*")
	if err != nil {
		return err
	}
	patchPath := patch.Name()
	defer func() {
		patch.Close()
		os.Remove(patchPath)
	}()
	encoding := ""
	writer := io.Writer(patch)
	var gz *gzip.Writer
	if textLike(name) {
		gz, err = gzip.NewWriterLevel(patch, gzip.BestSpeed)
		if err != nil {
			return err
		}
		writer = gz
		encoding = "gzip"
	}
	sourceSHA, err := writeDeltaPatch(r.Context(), source, expected.Size, signature, writer)
	if gz != nil {
		if closeErr := gz.Close(); err == nil {
			err = closeErr
		}
	}
	if err == nil {
		err = patch.Close()
	}
	if err != nil {
		return err
	}
	after, err := source.Stat()
	if err != nil || after.Size() != info.Size() || after.ModTime() != info.ModTime() {
		return fmt.Errorf("生成增量期间发送端文件发生变化")
	}
	digest, patchSize, err := patchDigest(patchPath)
	if err != nil {
		return err
	}
	if patchSize <= 0 || patchSize >= expected.Size {
		return fmt.Errorf("增量补丁没有收益")
	}
	if expected.SHA != nil && expected.Hash() != sourceSHA {
		return fmt.Errorf("发送内容校验失败")
	}
	file, err := os.Open(patchPath)
	if err != nil {
		return err
	}
	defer file.Close()
	s.Mu.Lock()
	j.Delta = true
	if encoding == "gzip" {
		j.Compressed = true
	}
	s.Mu.Unlock()
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("X-LPS-Delta", "1")
	w.Header().Set("X-LPS-Source-SHA", sourceSHA)
	if encoding != "" {
		w.Header().Set(headerEncoding, encoding)
	}
	w.Header().Set("Content-Length", strconv.FormatInt(patchSize, 10))
	w.Header().Set(headerProof, responseProof(s.Key, r.Header.Get(headerNonce), 200, digest, s.Fingerprint))
	w.WriteHeader(http.StatusOK)
	_, _ = copyWithBuffer(w, &contextReader{ctx: r.Context(), r: file})
	return nil
}
