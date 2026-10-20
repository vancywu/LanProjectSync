package engine

import (
	"compress/gzip"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
)

// sendBatch streams approved small files as one bounded packet. The response
// is generated directly into the HTTP writer; no archive is written to disk.
func (s *Service) sendBatch(w http.ResponseWriter, r *http.Request, id, sha string) error {
	j, err := s.authorized(id, r.Header.Get("X-Grant"), "pull")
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
	maxFiles, maxFileBytes := batchLimits(true)
	if len(request.Names) > maxFiles {
		return fmt.Errorf("批次文件数量无效")
	}
	seen := map[string]bool{}
	total := int64(0)
	for _, name := range request.Names {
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
		total += expected.Size
		if total > batchPayloadBytes {
			return fmt.Errorf("批次总大小无效")
		}
	}
	header, err := json.Marshal(request.Names)
	if err != nil || len(header) > maxBatchHeaderBytes {
		return fmt.Errorf("批次清单过大")
	}
	projectRoot, err := OpenSafeRoot(j.Root)
	if err != nil {
		return err
	}
	defer projectRoot.Close()
	// Catch missing/replaced files before committing the 200 status. A later
	// read error still truncates the stream and is rejected by the client.
	for _, name := range request.Names {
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
	if err = s.reserve(j, request.Names); err != nil {
		return err
	}
	defer s.release(j, request.Names)
	s.Mu.Lock()
	j.Batches++
	s.Mu.Unlock()

	compress := len(request.Names) > 1
	for _, name := range request.Names {
		if !textLike(name) {
			compress = false
			break
		}
	}
	if compress {
		w.Header().Set("Content-Encoding", "gzip")
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("X-LPS-Batch", "1")
	w.Header().Set("Trailer", "X-Proof")
	w.WriteHeader(http.StatusOK)
	var out io.Writer
	var gz *gzip.Writer
	packHash := sha256.New()
	// Hash the uncompressed packet so the client can validate the trailer after
	// decompression, regardless of whether text compression was used.
	if compress {
		gz, err = gzip.NewWriterLevel(w, gzip.BestSpeed)
		if err != nil {
			return err
		}
		out = io.MultiWriter(gz, packHash)
	} else {
		out = io.MultiWriter(w, packHash)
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
	if gz != nil {
		closeErr := gz.Close()
		if err == nil {
			err = closeErr
		}
	}
	if err != nil {
		// Status 200 is already committed. Returning the error closes the
		// packet short; the client's per-file size/hash check rejects it.
		return err
	}
	w.Header().Set("X-Proof", MAC(s.Key, r.Header.Get("X-Nonce")+"|200|"+hex.EncodeToString(packHash.Sum(nil))+"|"+s.Fingerprint))
	return nil
}
