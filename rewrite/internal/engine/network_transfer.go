package engine

import (
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func (s *Service) receive(w http.ResponseWriter, r *http.Request, id string, batch bool, sha string) error {
	j, e := s.authorized(id, r.Header.Get(headerGrant), "push")
	if e != nil {
		return e
	}
	r, untrack := s.trackRequest(j, r)
	defer untrack()
	select {
	case s.DataSlots <- struct{}{}:
		defer func() { <-s.DataSlots }()
	case <-r.Context().Done():
		return ContextError(r.Context())
	}
	stage, e := StageDir(j.Root, id)
	if e != nil {
		return e
	}
	stageRoot, e := OpenSafeRoot(stage)
	if e != nil {
		return e
	}
	defer stageRoot.Close()
	if !batch && r.URL.Query().Has("offset") {
		if r.URL.Query().Get("range") == "1" {
			return s.receiveParallelChunk(w, r, j, stageRoot, sha)
		}
		return s.receiveResumeChunk(w, r, j, stageRoot, sha)
	}
	if batch {
		select {
		case s.BatchSlots <- struct{}{}:
			defer func() { <-s.BatchSlots }()
		case <-r.Context().Done():
			return ContextError(r.Context())
		}
		return s.receiveBatch(w, r, j, stageRoot, sha)
	}
	name := r.URL.Query().Get("path")
	s.Mu.Lock()
	approved := j.Copy[name]
	var expected Entry
	if approved != nil {
		expected = *approved
	}
	fast := j.Req.Fast || j.Req.Plan.Quick
	s.Mu.Unlock()
	encoding := strings.TrimSpace(strings.ToLower(r.Header.Get(headerEncoding)))
	if encoding != "" && encoding != "gzip" {
		return fmt.Errorf("不支持的文件压缩格式")
	}
	if approved == nil || !fast && sha != expected.Hash() || fast && sha != strings.Repeat("0", 64) {
		return fmt.Errorf("文件与获批版本不一致")
	}
	if encoding == "" && r.ContentLength != expected.Size || encoding != "" && (r.ContentLength < 0 || r.ContentLength > expected.Size+1<<20) {
		return fmt.Errorf("文件与获批版本不一致")
	}
	local, e := RootSafe(stageRoot, name)
	if e != nil {
		return e
	}
	if e = s.reserve(j, []string{name}); e != nil {
		return e
	}
	defer s.release(j, []string{name})
	tmp := rootTempName(local)
	defer stageRoot.Remove(tmp)
	var out *os.File
	retries := newRetryBudget()
	if _, e = retryFileAction(r.Context(), retries, func() error {
		return asUser(func() error {
			if dir := filepath.Dir(local); dir != "." {
				if err := stageRoot.MkdirAll(dir, 0700); err != nil {
					return err
				}
			}
			var err error
			out, err = stageRoot.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
			return err
		})
	}); e != nil {
		return e
	}
	defer out.Close()
	h := sha256.New()
	remaining := expected.Size
	var body io.Reader = r.Body
	var gz *gzip.Reader
	if encoding == "gzip" {
		gz, e = gzip.NewReader(r.Body)
		if e != nil {
			out.Close()
			return fmt.Errorf("文件解压失败")
		}
		defer gz.Close()
		body = gz
		s.Mu.Lock()
		j.Compressed = true
		s.Mu.Unlock()
	}
	buffer := hashBuffers.Get().(*[]byte)
	defer hashBuffers.Put(buffer)
	buf := *buffer
	writer, releaseWriter := bufferedTransferWriter(out)
	defer releaseWriter()
	for remaining > 0 {
		if e = ContextError(r.Context()); e != nil {
			out.Close()
			return e
		}
		n, er := body.Read(buf[:min(int64(len(buf)), remaining)])
		if n > 0 {
			if _, e = writer.Write(buf[:n]); e != nil {
				out.Close()
				return e
			}
			h.Write(buf[:n])
			remaining -= int64(n)
		}
		if er != nil && remaining > 0 {
			out.Close()
			return fmt.Errorf("传输中断：%w", er)
		}
	}
	actual := hex.EncodeToString(h.Sum(nil))
	if !fast && actual != expected.Hash() {
		out.Close()
		return fmt.Errorf("文件校验失败")
	}
	if e = writer.Flush(); e != nil {
		out.Close()
		return e
	}
	if e = out.Sync(); e != nil {
		out.Close()
		return e
	}
	if e = out.Close(); e != nil {
		return e
	}
	if _, e = retryFileAction(r.Context(), retries, func() error {
		return asUser(func() error { return renameRoot(stageRoot, tmp, local) })
	}); e != nil {
		return e
	}
	s.received(j, name, actual, stageRoot)
	s.reply(w, r, 200, map[string]any{"ok": true, "sha256": actual})
	return nil
}

func (s *Service) applyReceivedLocked(j *Job, name, hash, stamp string, stampErr error) {
	entry := j.Req.Plan.Source[name]
	entry.SHA = HashPtr(hash)
	j.Req.Plan.Source[name] = entry
	j.Copy[name].SHA = entry.SHA
	if stampErr == nil {
		j.Verified[name] = stamp
	} else {
		delete(j.Verified, name)
	}
}

func (s *Service) received(j *Job, name, hash string, root *os.Root) {
	stamp, stampErr := rootEntryIdentity(root, name)
	s.Mu.Lock()
	defer s.Mu.Unlock()
	s.applyReceivedLocked(j, name, hash, stamp, stampErr)
}

func (s *Service) receivedBatch(j *Job, names, hashes []string, root *os.Root) {
	type stamped struct {
		stamp string
		err   error
	}
	stamps := make([]stamped, len(names))
	folders := transferFolder{root: root}
	defer folders.close()
	retries := newRetryBudgetWith(15 * time.Second)
	for i, name := range names {
		folder, leaf, err := folders.file(name, false)
		if err != nil {
			stamps[i].err = err
			continue
		}
		file, stamp, stampErr := openStageEntryRetry(context.Background(), retries, folder, leaf)
		if file != nil {
			_ = file.Close()
		}
		stamps[i].stamp, stamps[i].err = stamp, stampErr
	}
	s.Mu.Lock()
	defer s.Mu.Unlock()
	for i, name := range names {
		s.applyReceivedLocked(j, name, hashes[i], stamps[i].stamp, stamps[i].err)
	}
}

func (s *Service) receiveBatch(w http.ResponseWriter, r *http.Request, j *Job, stageRoot *os.Root, sha string) error {
	encoding := strings.TrimSpace(strings.ToLower(r.Header.Get(headerEncoding)))
	if encoding != "" && encoding != "gzip" {
		return fmt.Errorf("不支持的批次压缩格式")
	}
	profile := batchProfileForRequest(r)
	if r.ContentLength < 4 || r.ContentLength > profile.PacketBytes {
		return fmt.Errorf("批次长度无效")
	}
	bodyHash := sha256.New()
	var wire io.Reader = io.TeeReader(r.Body, bodyHash)
	var gz *gzip.Reader
	if encoding == "gzip" {
		var err error
		gz, err = gzip.NewReader(wire)
		if err != nil {
			return fmt.Errorf("批次解压失败")
		}
		wire = gz
		s.Mu.Lock()
		j.Compressed = true
		s.Mu.Unlock()
	}
	// The packet is self-delimited by the name table and each entry size. The
	// limit is a defence against a malformed gzip stream expanding without
	// bound; it is one byte over the maximum so trailing data is detectable.
	wire = io.LimitReader(wire, profile.PacketBytes+1)
	var length [4]byte
	if _, err := io.ReadFull(wire, length[:]); err != nil {
		return fmt.Errorf("批次包头不完整")
	}
	headerLen := int(binary.BigEndian.Uint32(length[:]))
	if headerLen < 1 || headerLen > profile.HeaderBytes {
		return fmt.Errorf("批次清单无效")
	}
	header := make([]byte, headerLen)
	if _, err := io.ReadFull(wire, header); err != nil {
		return fmt.Errorf("批次清单不完整")
	}
	var names []string
	if json.Unmarshal(header, &names) != nil || len(names) == 0 || len(names) > profile.MaxFiles {
		return fmt.Errorf("批次清单无效")
	}
	seen := make(map[string]bool, len(names))
	expectedEntries := make([]Entry, len(names))
	total := int64(0)
	s.Mu.Lock()
	for i, name := range names {
		expected := j.Copy[name]
		if seen[name] || expected == nil || expected.Size < 0 || expected.Size > profile.MaxFileBytes {
			s.Mu.Unlock()
			return fmt.Errorf("文件不在获批范围")
		}
		expectedEntries[i] = *expected
		seen[name] = true
		total += expected.Size
		if total > profile.PayloadBytes {
			s.Mu.Unlock()
			return fmt.Errorf("批次总大小无效")
		}
	}
	fast := j.Req.Fast || j.Req.Plan.Quick
	s.Mu.Unlock()
	if err := s.reserve(j, names); err != nil {
		return err
	}
	defer s.release(j, names)
	s.Mu.Lock()
	j.Batches++
	s.Mu.Unlock()
	hashes := make([]string, 0, len(names))
	stageWriter := newStageBatchWriter(r.Context(), stageRoot)
	stageFinished := false
	defer func() {
		if !stageFinished {
			_ = stageWriter.finish(ErrCancelled)
		}
	}()
	for i, name := range names {
		if err := ContextError(r.Context()); err != nil {
			return err
		}
		hash := sha256.New()
		limited := &io.LimitedReader{R: wire, N: expectedEntries[i].Size}
		if err := stageWriter.write(name, io.TeeReader(limited, hash), 0600); err != nil {
			return err
		}
		if limited.N != 0 {
			return fmt.Errorf("批次文件不完整")
		}
		actual := hex.EncodeToString(hash.Sum(nil))
		if !fast && actual != expectedEntries[i].Hash() {
			return fmt.Errorf("文件校验失败")
		}
		hashes = append(hashes, actual)
	}
	var extra [1]byte
	if n, err := io.ReadFull(wire, extra[:]); n != 0 || err != io.EOF {
		return fmt.Errorf("批次含多余数据")
	}
	if gz != nil {
		if err := gz.Close(); err != nil {
			return fmt.Errorf("批次解压失败")
		}
	}
	if hex.EncodeToString(bodyHash.Sum(nil)) != sha {
		return fmt.Errorf("批次校验失败")
	}
	if err := stageWriter.finish(nil); err != nil {
		stageFinished = true
		return err
	}
	stageFinished = true
	s.receivedBatch(j, names, hashes, stageRoot)
	s.reply(w, r, 200, map[string]bool{"ok": true})
	return nil
}

func (s *Service) send(w http.ResponseWriter, r *http.Request, id string) error {
	j, e := s.authorized(id, r.Header.Get(headerGrant), "pull")
	if e != nil {
		return e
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
	expected := j.Copy[name]
	if expected == nil {
		return fmt.Errorf("文件不在获批范围")
	}
	if r.URL.Query().Has("offset") {
		if r.URL.Query().Get("range") == "1" {
			return s.sendParallelChunk(w, r, j, name, expected)
		}
		return s.sendResumeChunk(w, r, j, name, expected)
	}
	projectRoot, e := OpenSafeRoot(j.Root)
	if e != nil {
		return e
	}
	defer projectRoot.Close()
	local, e := RootSafe(projectRoot, name)
	if e != nil {
		return e
	}
	if e = s.reserve(j, []string{name}); e != nil {
		return e
	}
	defer s.release(j, []string{name})
	f, e := projectRoot.Open(local)
	if e != nil {
		return e
	}
	defer f.Close()
	fi, e := f.Stat()
	if e != nil || !fi.Mode().IsRegular() || fi.Size() != expected.Size {
		return fmt.Errorf("发送文件已变化")
	}
	if j.Req.Plan.Quick {
		if e := s.checkQuickSource(j, projectRoot, f, name); e != nil {
			return e
		}
		w.Header().Set("X-LPS-Size", strconv.FormatInt(expected.Size, 10))
		declareProofTrailer(w)
		w.WriteHeader(http.StatusOK)
		hash := sha256.New()
		n, err := copyWithBuffer(w, io.TeeReader(&contextReader{ctx: r.Context(), r: io.LimitReader(f, expected.Size)}, hash))
		if err != nil {
			return err
		}
		if n != expected.Size {
			return io.ErrUnexpectedEOF
		}
		if err := s.checkQuickSource(j, projectRoot, f, name); err != nil {
			return err
		}
		actual := hex.EncodeToString(hash.Sum(nil))
		w.Header().Set(headerProof, responseProof(s.Key, r.Header.Get(headerNonce), 200, actual, s.Fingerprint))
		return nil
	}
	w.Header().Set("Content-Length", strconv.FormatInt(expected.Size, 10))
	w.Header().Set(headerProof, responseProof(s.Key, r.Header.Get(headerNonce), 200, expected.Hash(), s.Fingerprint))
	w.WriteHeader(200)
	buffer := copyBuffers.Get().(*[]byte)
	defer copyBuffers.Put(buffer)
	buf := *buffer
	for {
		if e = ContextError(r.Context()); e != nil {
			return e
		}
		n, er := f.Read(buf)
		if n > 0 {
			if _, e = w.Write(buf[:n]); e != nil {
				return e
			}
		}
		if er == io.EOF {
			return nil
		}
		if er != nil {
			return er
		}
	}
}

func (s *Service) sendResumeChunk(w http.ResponseWriter, r *http.Request, j *Job, name string, expected *Entry) error {
	offset, offsetErr := strconv.ParseInt(r.URL.Query().Get("offset"), 10, 64)
	total, totalErr := strconv.ParseInt(r.URL.Query().Get("total"), 10, 64)
	if expected == nil || expected.Kind != "file" || expected.Size < resumeChunkBytes || offsetErr != nil || totalErr != nil || total != expected.Size || offset < 0 || offset >= total || offset%resumeChunkBytes != 0 {
		return fmt.Errorf("续传分块位置无效")
	}
	length := min(int64(resumeChunkBytes), total-offset)
	if err := s.reserve(j, []string{name}); err != nil {
		return err
	}
	defer s.release(j, []string{name})
	projectRoot, err := OpenSafeRoot(j.Root)
	if err != nil {
		return err
	}
	defer projectRoot.Close()
	local, err := RootSafe(projectRoot, name)
	if err != nil {
		return err
	}
	file, err := projectRoot.Open(local)
	if err != nil {
		return err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() != expected.Size {
		if err != nil {
			return err
		}
		return fmt.Errorf("发送文件已变化")
	}
	if j.Req.Plan.Quick {
		if err := s.checkQuickSource(j, projectRoot, file, name); err != nil {
			return err
		}
	}
	chunk := make([]byte, int(length))
	n, err := file.ReadAt(chunk, offset)
	if err != nil && !(err == io.EOF && int64(n) == length) {
		return err
	}
	if int64(n) != length {
		return io.ErrUnexpectedEOF
	}
	if j.Req.Plan.Quick {
		if err := s.checkQuickSource(j, projectRoot, file, name); err != nil {
			return err
		}
	}
	s.replyBytes(w, r, http.StatusOK, chunk)
	return nil
}
