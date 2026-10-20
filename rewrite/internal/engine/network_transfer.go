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
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

func (s *Service) receive(w http.ResponseWriter, r *http.Request, id string, batch bool, sha string) error {
	j, e := s.authorized(id, r.Header.Get("X-Grant"), "push")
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
		encoding := strings.TrimSpace(strings.ToLower(r.Header.Get("Content-Encoding")))
		if encoding != "" && encoding != "gzip" {
			return fmt.Errorf("不支持的批次压缩格式")
		}
		maxFiles, maxFileBytes := batchLimits(r.URL.Query().Get("v") == "2")
		var body []byte
		if r.ContentLength >= 4 && r.ContentLength <= legacyMaxBatchPacketBytes {
			body = make([]byte, int(r.ContentLength))
			_, e = io.ReadFull(r.Body, body)
		} else {
			return fmt.Errorf("批次长度无效")
		}
		if e != nil || len(body) < 4 || len(body) > legacyMaxBatchPacketBytes || Digest(body) != sha {
			return fmt.Errorf("批次校验失败")
		}
		if encoding == "gzip" {
			gz, err := gzip.NewReader(bytes.NewReader(body))
			if err != nil {
				return fmt.Errorf("批次解压失败")
			}
			body, err = io.ReadAll(io.LimitReader(gz, legacyMaxBatchPacketBytes+1))
			gz.Close()
			if err != nil || len(body) > legacyMaxBatchPacketBytes {
				return fmt.Errorf("批次解压失败或过大")
			}
			s.Mu.Lock()
			j.Compressed = true
			s.Mu.Unlock()
		}
		header := int(binary.BigEndian.Uint32(body[:4]))
		if header < 1 || header > Chunk || header+4 > len(body) {
			return fmt.Errorf("批次清单无效")
		}
		var names []string
		if json.Unmarshal(body[4:4+header], &names) != nil || len(names) == 0 || len(names) > maxFiles {
			return fmt.Errorf("批次清单无效")
		}
		seen := map[string]bool{}
		offset := 4 + header
		contents := [][]byte{}
		hashes := []string{}
		for _, name := range names {
			s.Mu.Lock()
			expected := j.Copy[name]
			if expected != nil {
				copyOfExpected := *expected
				expected = &copyOfExpected
			}
			s.Mu.Unlock()
			if seen[name] || expected == nil || expected.Size < 0 || expected.Size > maxFileBytes {
				return fmt.Errorf("文件不在获批范围")
			}
			seen[name] = true
			end := int64(offset) + expected.Size
			if end > int64(len(body)) {
				return fmt.Errorf("批次长度无效")
			}
			content := body[offset:int(end)]
			hash := Digest(content)
			if !(j.Req.Fast || j.Req.Plan.Quick) && hash != expected.Hash() {
				return fmt.Errorf("文件校验失败")
			}
			contents = append(contents, content)
			hashes = append(hashes, hash)
			offset = int(end)
		}
		if offset != len(body) {
			return fmt.Errorf("批次含多余数据")
		}
		if e = s.reserve(j, names); e != nil {
			return e
		}
		defer s.release(j, names)
		s.Mu.Lock()
		j.Batches++
		s.Mu.Unlock()
		workerCtx, cancel := context.WithCancel(r.Context())
		defer cancel()
		// Packet-level concurrency carries the 32-way budget: up to 32 packets
		// are in flight, each writing one file at a time. This avoids turning 32
		// packets into hundreds of simultaneous fsyncs.
		workers := 1
		indices := make(chan int)
		var wg sync.WaitGroup
		var failureMu sync.Mutex
		var failure error
		for i := 0; i < min(workers, len(names)); i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for index := range indices {
					if ContextError(workerCtx) != nil {
						continue
					}
					if err := RootWriteStage(workerCtx, stageRoot, names[index], bytes.NewReader(contents[index]), 0600); err != nil {
						failureMu.Lock()
						if failure == nil {
							failure = err
							cancel()
						}
						failureMu.Unlock()
						continue
					}
					s.received(j, names[index], hashes[index], stageRoot)
				}
			}()
		}
		for i := range names {
			select {
			case indices <- i:
			case <-workerCtx.Done():
				break
			}
			if workerCtx.Err() != nil {
				break
			}
		}
		close(indices)
		wg.Wait()
		if failure != nil {
			return failure
		}
		if err := ContextError(r.Context()); err != nil {
			return err
		}
		s.reply(w, r, 200, map[string]bool{"ok": true})
		return nil
	}
	name := r.URL.Query().Get("path")
	expected := j.Copy[name]
	encoding := strings.TrimSpace(strings.ToLower(r.Header.Get("Content-Encoding")))
	if encoding != "" && encoding != "gzip" {
		return fmt.Errorf("不支持的文件压缩格式")
	}
	if expected == nil || (!(j.Req.Fast || j.Req.Plan.Quick) && sha != expected.Hash()) || ((j.Req.Fast || j.Req.Plan.Quick) && sha != strings.Repeat("0", 64)) {
		return fmt.Errorf("文件与获批版本不一致")
	}
	if encoding == "" && r.ContentLength != expected.Size || encoding != "" && (r.ContentLength < 0 || r.ContentLength > expected.Size+1<<20) {
		return fmt.Errorf("文件与获批版本不一致")
	}
	local, e := RootSafe(stageRoot, name)
	if e != nil {
		return e
	}
	if dir := filepath.Dir(local); dir != "." {
		if e = stageRoot.MkdirAll(dir, 0700); e != nil {
			return e
		}
	}
	if e = s.reserve(j, []string{name}); e != nil {
		return e
	}
	defer s.release(j, []string{name})
	tmp := rootTempName(local)
	defer stageRoot.Remove(tmp)
	out, e := stageRoot.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return e
	}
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
	if !(j.Req.Fast || j.Req.Plan.Quick) && actual != expected.Hash() {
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
	if e = stageRoot.Rename(tmp, local); e != nil {
		return e
	}
	s.received(j, name, actual, stageRoot)
	s.reply(w, r, 200, map[string]any{"ok": true, "sha256": actual})
	return nil
}

func (s *Service) received(j *Job, name, hash string, root *os.Root) {
	stamp, stampErr := rootEntryIdentity(root, name)
	s.Mu.Lock()
	defer s.Mu.Unlock()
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

func (s *Service) send(w http.ResponseWriter, r *http.Request, id string) error {
	j, e := s.authorized(id, r.Header.Get("X-Grant"), "pull")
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
		w.Header().Set("Trailer", "X-Proof")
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
		w.Header().Set("X-Proof", MAC(s.Key, r.Header.Get("X-Nonce")+"|200|"+actual+"|"+s.Fingerprint))
		return nil
	}
	w.Header().Set("Content-Length", strconv.FormatInt(expected.Size, 10))
	w.Header().Set("X-Proof", MAC(s.Key, r.Header.Get("X-Nonce")+"|200|"+expected.Hash()+"|"+s.Fingerprint))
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
