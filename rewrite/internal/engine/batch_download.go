package engine

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
)

// batchNames 校验清单里的名字都在获批范围内，并累加总大小。
func (s *Service) batchNames(j *Job, names []string, profile batchProfile) (int64, error) {
	seen := map[string]bool{}
	total := int64(0)
	for _, name := range names {
		s.Mu.Lock()
		expected := j.Copy[name]
		if expected != nil {
			copyOfExpected := *expected
			expected = &copyOfExpected
		}
		s.Mu.Unlock()
		if seen[name] || expected == nil || expected.Size < 0 || expected.Size > profile.MaxFileBytes {
			return 0, fmt.Errorf("文件不在获批范围")
		}
		seen[name] = true
		total += expected.Size
		if total > profile.PayloadBytes {
			return 0, fmt.Errorf("批次总大小无效")
		}
	}
	return total, nil
}

// batchFilesPresent 在提交 200 之前确认每个文件仍存在且大小未变；
// 之后的读错误仍会截断流，由客户端侧的摘要校验拒绝。
func (s *Service) batchFilesPresent(j *Job, projectRoot *os.Root, names []string) error {
	// Catch missing/replaced files before committing the 200 status. A later
	// read error still truncates the stream and is rejected by the client.
	for _, name := range names {
		s.Mu.Lock()
		expected := j.Copy[name]
		if expected != nil {
			copyOfExpected := *expected
			expected = &copyOfExpected
		}
		s.Mu.Unlock()
		if expected == nil {
			return fmt.Errorf("文件不在获批范围")
		}
		local, pathErr := RootSafe(projectRoot, name)
		if pathErr != nil {
			return pathErr
		}
		info, statErr := projectRoot.Lstat(local)
		if statErr != nil || !info.Mode().IsRegular() || info.Size() != expected.Size {
			return fmt.Errorf("发送文件已变化：%s", name)
		}
	}
	return nil
}

// sendBatch sends approved small files as one bounded packet. With
// batch_length negotiation the v3 path builds the packet before committing the
// status line so it can return Content-Length and an X-Proof header; v2 and
// pre-length v3 peers keep the historical streaming/trailer response. Neither
// path writes an archive to disk.
func (s *Service) sendBatch(w http.ResponseWriter, r *http.Request, id, sha string) error {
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
	select {
	case s.BatchSlots <- struct{}{}:
		defer func() { <-s.BatchSlots }()
	case <-r.Context().Done():
		return ContextError(r.Context())
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 2*Chunk+1))
	if err != nil || len(body) > 2*Chunk || Digest(body) != sha {
		return fmt.Errorf("批次请求校验失败")
	}
	var request batchDownloadRequest
	if err = json.Unmarshal(body, &request); err != nil || len(request.Names) < 2 {
		return fmt.Errorf("批次清单无效")
	}
	profile := batchProfileForRequest(r)
	if len(request.Names) > profile.MaxFiles {
		return fmt.Errorf("批次文件数量无效")
	}
	total, err := s.batchNames(j, request.Names, profile)
	if err != nil {
		return err
	}
	header, err := json.Marshal(request.Names)
	if err != nil || len(header) > profile.HeaderBytes {
		return fmt.Errorf("批次清单过大")
	}
	projectRoot, err := OpenSafeRoot(j.Root)
	if err != nil {
		return err
	}
	defer projectRoot.Close()
	if err = s.batchFilesPresent(j, projectRoot, request.Names); err != nil {
		return err
	}
	if err = s.reserve(j, request.Names); err != nil {
		return err
	}
	defer s.release(j, request.Names)
	s.Mu.Lock()
	j.Batches++
	s.Mu.Unlock()

	compress := r.URL.Query().Get("compress") == "gzip" && batchAllText(request.Names) && total >= 256*1024
	if compress {
		s.Mu.Lock()
		j.Compressed = true
		s.Mu.Unlock()
	}
	version := batchVersionFromRequest(r)
	// Content-Length is a new v3 sub-capability. A v3 peer from an older
	// build still expects the streaming/trailer response, so only buffer when
	// the caller explicitly negotiated the length-bearing variant.
	if version < batchVersionV3 || r.URL.Query().Get("length") != "1" {
		return s.sendBatchLegacy(w, r, j, projectRoot, request.Names, header, compress)
	}
	// Build the bounded packet before committing the status line. This lets us
	// send an exact Content-Length and an X-Proof header (HTTP trailers are
	// unavailable with Content-Length), while also turning a mid-stream source
	// read failure into a proper HTTP error instead of a 200 with a short body.
	// Only a small number of responses may hold a full packet in memory; beyond
	// that budget use the streaming/trailer path instead of multiplying the
	// worst-case BatchSlots memory by one packet buffer each. The buffer itself
	// is borrowed from a bounded pool so packet hot paths do not allocate a new
	// bytes.Buffer for every request.
	buffer, releaseBuffer, ok := batchResponseBuffers.tryAcquire()
	if !ok {
		return s.sendBatchLegacy(w, r, j, projectRoot, request.Names, header, compress)
	}
	defer releaseBuffer()
	packet := bytes.NewBuffer((*buffer)[:0])
	packHash := sha256.New()
	var out io.Writer
	var gz *gzip.Writer
	if compress {
		var gzErr error
		gz, gzErr = gzip.NewWriterLevel(packet, gzip.BestSpeed)
		if gzErr != nil {
			return gzErr
		}
		out = io.MultiWriter(gz, packHash)
	} else {
		out = io.MultiWriter(packet, packHash)
	}
	var length [4]byte
	binary.BigEndian.PutUint32(length[:], uint32(len(header)))
	if _, err = out.Write(length[:]); err == nil {
		_, err = out.Write(header)
	}
	for _, name := range request.Names {
		if err != nil || ContextError(r.Context()) != nil {
			break
		}
		s.Mu.Lock()
		expected := j.Copy[name]
		if expected != nil {
			copyOfExpected := *expected
			expected = &copyOfExpected
		}
		s.Mu.Unlock()
		if expected == nil {
			err = fmt.Errorf("文件不在获批范围")
			break
		}
		local, pathErr := RootSafe(projectRoot, name)
		if pathErr != nil {
			err = pathErr
			break
		}
		f, openErr := projectRoot.Open(local)
		if openErr != nil {
			err = openErr
			break
		}
		initial, statErr := f.Stat()
		if statErr != nil || !initial.Mode().IsRegular() || initial.Size() != expected.Size {
			f.Close()
			err = fmt.Errorf("发送文件已变化：%s", name)
			break
		}
		if j.Req.Plan.Quick {
			if checkErr := s.checkQuickSource(j, projectRoot, f, name); checkErr != nil {
				f.Close()
				err = checkErr
				break
			}
		}
		identity := identityFile(f)
		var copied int64
		copied, err = copyWithBuffer(out, &contextReader{ctx: r.Context(), r: io.LimitReader(f, expected.Size)})
		if err == nil && copied != expected.Size {
			err = io.ErrUnexpectedEOF
		}
		if err == nil {
			err = checkTransferSource(projectRoot, f, local, initial, identity, name)
		}
		f.Close()
	}
	if err == nil && gz != nil {
		err = gz.Close()
	}
	if err != nil {
		return err
	}
	if int64(packet.Len()) > profile.PacketBytes {
		return fmt.Errorf("批次包超过协议上限")
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("X-LPS-Batch", "1")
	w.Header().Set("Content-Length", strconv.Itoa(packet.Len()))
	if compress {
		w.Header().Set(headerEncoding, "gzip")
	}
	w.Header().Set(headerProof, responseProof(s.Key, r.Header.Get(headerNonce), 200, hex.EncodeToString(packHash.Sum(nil)), s.Fingerprint))
	w.WriteHeader(http.StatusOK)
	_, err = w.Write(packet.Bytes())
	return err
}

// sendBatchLegacy preserves the historical streaming response for v2 peers
// and pre-length v3 peers: no Content-Length (gzip length is not known in
// advance), and the proof arrives as an HTTP trailer after the packet body.
func (s *Service) sendBatchLegacy(w http.ResponseWriter, r *http.Request, j *Job, projectRoot *os.Root, names []string, header []byte, compress bool) error {
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("X-LPS-Batch", "1")
	declareProofTrailer(w)
	if compress {
		w.Header().Set(headerEncoding, "gzip")
	}
	w.WriteHeader(http.StatusOK)
	packHash := sha256.New()
	var out io.Writer = io.MultiWriter(w, packHash)
	var gz *gzip.Writer
	var err error
	if compress {
		gz, err = gzip.NewWriterLevel(w, gzip.BestSpeed)
		if err != nil {
			return err
		}
		out = io.MultiWriter(gz, packHash)
	}
	var length [4]byte
	binary.BigEndian.PutUint32(length[:], uint32(len(header)))
	if _, err = out.Write(length[:]); err == nil {
		_, err = out.Write(header)
	}
	for _, name := range names {
		if err != nil || ContextError(r.Context()) != nil {
			break
		}
		s.Mu.Lock()
		expected := j.Copy[name]
		if expected != nil {
			copyOfExpected := *expected
			expected = &copyOfExpected
		}
		s.Mu.Unlock()
		if expected == nil {
			err = fmt.Errorf("文件不在获批范围")
			break
		}
		local, pathErr := RootSafe(projectRoot, name)
		if pathErr != nil {
			err = pathErr
			break
		}
		f, openErr := projectRoot.Open(local)
		if openErr != nil {
			err = openErr
			break
		}
		initial, statErr := f.Stat()
		if statErr != nil || !initial.Mode().IsRegular() || initial.Size() != expected.Size {
			f.Close()
			err = fmt.Errorf("发送文件已变化：%s", name)
			break
		}
		if j.Req.Plan.Quick {
			if checkErr := s.checkQuickSource(j, projectRoot, f, name); checkErr != nil {
				f.Close()
				err = checkErr
				break
			}
		}
		identity := identityFile(f)
		var copied int64
		copied, err = copyWithBuffer(out, &contextReader{ctx: r.Context(), r: io.LimitReader(f, expected.Size)})
		if err == nil && copied != expected.Size {
			err = io.ErrUnexpectedEOF
		}
		if err == nil {
			err = checkTransferSource(projectRoot, f, local, initial, identity, name)
		}
		f.Close()
	}
	if err == nil && gz != nil {
		err = gz.Close()
	}
	if err != nil {
		// Status 200 is already committed; returning closes the packet short
		// and the client's per-file size/hash check rejects it.
		return err
	}
	w.Header().Set(headerProof, responseProof(s.Key, r.Header.Get(headerNonce), 200, hex.EncodeToString(packHash.Sum(nil)), s.Fingerprint))
	return nil
}
