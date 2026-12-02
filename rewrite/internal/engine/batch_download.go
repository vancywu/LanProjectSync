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
	"strconv"
)

// batchNames 校验清单里的名字都在获批范围内，并累加总大小。
func (s *Service) batchEntries(j *Job, names []string, profile batchProfile) ([]Entry, int64, error) {
	seen := make(map[string]bool, len(names))
	entries := make([]Entry, len(names))
	total := int64(0)
	s.Mu.Lock()
	defer s.Mu.Unlock()
	for i, name := range names {
		expected := j.Copy[name]
		if seen[name] || expected == nil || expected.Size < 0 || expected.Size > profile.MaxFileBytes {
			return nil, 0, fmt.Errorf("文件不在获批范围")
		}
		seen[name] = true
		entries[i] = *expected
		total += expected.Size
		if total > profile.PayloadBytes {
			return nil, 0, fmt.Errorf("批次总大小无效")
		}
	}
	return entries, total, nil
}

// batchFilesPresent 在提交 200 之前确认每个文件仍存在且大小未变；
// 之后的读错误仍会截断流，由客户端侧的摘要校验拒绝。
func batchFilesPresent(projectRoot *os.Root, names []string, entries []Entry) error {
	// Catch missing/replaced files before committing the 200 status. A later
	// read error still truncates the stream and is rejected by the client.
	folders := transferFolder{root: projectRoot}
	defer folders.close()
	for i, name := range names {
		folder, local, pathErr := folders.file(name, false)
		if pathErr != nil {
			return pathErr
		}
		info, statErr := folder.Lstat(local)
		if statErr != nil || !info.Mode().IsRegular() || info.Size() != entries[i].Size {
			return fmt.Errorf("发送文件已变化：%s", name)
		}
	}
	return nil
}

func (s *Service) writeBatchFiles(ctx context.Context, out io.Writer, j *Job, projectRoot *os.Root, names []string, entries []Entry) error {
	folders := transferFolder{root: projectRoot}
	defer folders.close()
	for i, name := range names {
		if err := ContextError(ctx); err != nil {
			return err
		}
		folder, local, err := folders.file(name, false)
		if err != nil {
			return err
		}
		if _, err := RootSafe(folder, local); err != nil {
			return err
		}
		file, err := openSourceRetry(ctx, folder, local)
		if err != nil {
			return err
		}
		initial, err := file.Stat()
		size := entries[i].Size
		if err != nil || !initial.Mode().IsRegular() || initial.Size() != size {
			file.Close()
			return fmt.Errorf("发送文件已变化：%s", name)
		}
		identity := identityFile(file)
		if j.Req.Plan.Quick {
			if err := s.rememberQuickSource(j, name, initial, identity); err != nil {
				file.Close()
				return err
			}
		}
		copied, err := copyWithBuffer(out, &contextReader{ctx: ctx, r: io.LimitReader(file, size)})
		if err == nil && copied != size {
			err = io.ErrUnexpectedEOF
		}
		if err == nil {
			err = checkTransferSource(folder, file, local, initial, identity, name)
		}
		file.Close()
		if err != nil {
			return err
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
	entries, total, err := s.batchEntries(j, request.Names, profile)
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
		return s.sendBatchLegacy(w, r, j, projectRoot, request.Names, entries, header, compress)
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
		return s.sendBatchLegacy(w, r, j, projectRoot, request.Names, entries, header, compress)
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
	if err == nil {
		err = s.writeBatchFiles(r.Context(), out, j, projectRoot, request.Names, entries)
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
func (s *Service) sendBatchLegacy(w http.ResponseWriter, r *http.Request, j *Job, projectRoot *os.Root, names []string, entries []Entry, header []byte, compress bool) error {
	if err := batchFilesPresent(projectRoot, names, entries); err != nil {
		return err
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("X-LPS-Batch", "1")
	declareProofTrailer(w)
	if compress {
		w.Header().Set(headerEncoding, "gzip")
	}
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
	w.WriteHeader(http.StatusOK)
	var length [4]byte
	binary.BigEndian.PutUint32(length[:], uint32(len(header)))
	if _, err = out.Write(length[:]); err == nil {
		_, err = out.Write(header)
	}
	if err == nil {
		err = s.writeBatchFiles(r.Context(), out, j, projectRoot, names, entries)
	}
	if err == nil && gz != nil {
		err = gz.Close()
	}
	if err != nil {
		// Headers are already sent. Omit the trailer so the client rejects
		// the incomplete packet and can retry its files.
		return nil
	}
	w.Header().Set(headerProof, responseProof(s.Key, r.Header.Get(headerNonce), 200, hex.EncodeToString(packHash.Sum(nil)), s.Fingerprint))
	return nil
}
