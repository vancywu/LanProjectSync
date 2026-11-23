package engine

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"strconv"
	"strings"
)

const resumeChunkBytes = 16 * 1024 * 1024

var errInvalidResumeMarker = errors.New("续传标记无效")

type resumeMarker struct {
	Version int    `json:"version"`
	JobID   string `json:"job_id"`
	Path    string `json:"path"`
	Size    int64  `json:"size"`
	MTime   int64  `json:"mtime"`
	SHA     string `json:"sha256,omitempty"`
	Offset  int64  `json:"offset"`
}

type resumeOffsetReply struct {
	Offset   int64  `json:"offset"`
	Complete bool   `json:"complete"`
	SHA      string `json:"sha256,omitempty"`
}

func resumeNames(name string) (string, string) {
	key := sha256.Sum256([]byte(name))
	base := ".lps-resume-" + hex.EncodeToString(key[:])
	return base + ".part", base + ".json"
}

func resumeMarkerMatches(marker resumeMarker, jobID, name string, expected Entry) bool {
	return marker.Version == 1 && marker.JobID == jobID && marker.Path == name && marker.Size == expected.Size && marker.MTime == expected.MTime && marker.SHA == expected.Hash()
}

func readResumeMarker(root *os.Root, markerName string) (resumeMarker, bool, error) {
	local, err := RootSafe(root, markerName)
	if err != nil {
		return resumeMarker{}, false, err
	}
	file, err := root.Open(local)
	if os.IsNotExist(err) {
		return resumeMarker{}, false, nil
	}
	if err != nil {
		return resumeMarker{}, false, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return resumeMarker{}, false, err
	}
	if !info.Mode().IsRegular() || info.Size() > 4096 {
		return resumeMarker{}, true, errInvalidResumeMarker
	}
	var marker resumeMarker
	decoder := json.NewDecoder(io.LimitReader(file, 4097))
	if err := decoder.Decode(&marker); err != nil {
		return resumeMarker{}, true, fmt.Errorf("%w：%v", errInvalidResumeMarker, err)
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return resumeMarker{}, true, errInvalidResumeMarker
	}
	return marker, true, nil
}

func resetResumeFiles(root *os.Root, part, marker string) error {
	for _, name := range []string{part, marker} {
		if err := root.Remove(name); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

// loadResumeMarker treats the small atomically-written marker as the commit
// point for each chunk. Bytes written beyond it are truncated after a crash.
func loadResumeMarker(root *os.Root, jobID, name string, expected Entry) (resumeMarker, string, string, error) {
	part, markerName := resumeNames(name)
	marker, exists, err := readResumeMarker(root, markerName)
	if err != nil && !errors.Is(err, errInvalidResumeMarker) {
		return resumeMarker{}, part, markerName, err
	}
	if err != nil {
		exists = true
	}
	if !exists || !resumeMarkerMatches(marker, jobID, name, expected) || marker.Offset < 0 || marker.Offset > expected.Size || marker.Offset != expected.Size && marker.Offset%resumeChunkBytes != 0 {
		if resetErr := resetResumeFiles(root, part, markerName); resetErr != nil {
			return resumeMarker{}, part, markerName, resetErr
		}
		return resumeMarker{Version: 1, JobID: jobID, Path: name, Size: expected.Size, MTime: expected.MTime, SHA: expected.Hash()}, part, markerName, nil
	}
	partPath, err := RootSafe(root, part)
	if err != nil {
		return resumeMarker{}, part, markerName, err
	}
	var file *os.File
	if err := asUser(func() error {
		opened, openErr := root.OpenFile(partPath, os.O_CREATE|os.O_RDWR, 0600)
		if openErr != nil {
			return openErr
		}
		file = opened
		return nil
	}); err != nil {
		return resumeMarker{}, part, markerName, err
	}
	info, statErr := file.Stat()
	if statErr != nil || !info.Mode().IsRegular() || info.Size() < marker.Offset {
		file.Close()
		if err := resetResumeFiles(root, part, markerName); err != nil {
			return resumeMarker{}, part, markerName, err
		}
		return resumeMarker{Version: 1, JobID: jobID, Path: name, Size: expected.Size, MTime: expected.MTime, SHA: expected.Hash()}, part, markerName, nil
	}
	if info.Size() > marker.Offset {
		if err := file.Truncate(marker.Offset); err != nil {
			file.Close()
			return resumeMarker{}, part, markerName, err
		}
		if err := file.Sync(); err != nil {
			file.Close()
			return resumeMarker{}, part, markerName, err
		}
	}
	if err := file.Close(); err != nil {
		return resumeMarker{}, part, markerName, err
	}
	return marker, part, markerName, nil
}

func writeResumeMarker(root *os.Root, markerName string, marker resumeMarker) error {
	body, err := json.Marshal(marker)
	if err != nil {
		return err
	}
	return RootWrite(context.Background(), root, markerName, bytes.NewReader(body), 0600)
}

func (s *Service) resumeOffset(id, grant, name string) (resumeOffsetReply, error) {
	j, err := s.authorized(id, grant, "push")
	if err != nil {
		return resumeOffsetReply{}, err
	}
	if err := s.reserve(j, []string{name}); err != nil {
		return resumeOffsetReply{}, err
	}
	defer s.release(j, []string{name})
	s.Mu.Lock()
	entry := j.Copy[name]
	if entry != nil {
		copyOfEntry := *entry
		entry = &copyOfEntry
	}
	s.Mu.Unlock()
	if entry == nil || entry.Kind != "file" || entry.Size < resumeChunkBytes {
		return resumeOffsetReply{}, fmt.Errorf("文件不在续传范围")
	}
	rootPath, err := StageDir(j.Root, id)
	if err != nil {
		return resumeOffsetReply{}, err
	}
	root, err := OpenSafeRoot(rootPath)
	if err != nil {
		return resumeOffsetReply{}, err
	}
	defer root.Close()
	if _, err := RootSafe(root, name); err != nil {
		return resumeOffsetReply{}, err
	}
	s.Mu.Lock()
	verified := j.Verified[name]
	current := j.Copy[name]
	if current != nil {
		copyOfCurrent := *current
		current = &copyOfCurrent
	}
	s.Mu.Unlock()
	if current != nil && verified != "" {
		stamp, stampErr := rootEntryIdentity(root, name)
		if stampErr == nil && stamp == verified {
			return resumeOffsetReply{Offset: entry.Size, Complete: true, SHA: current.Hash()}, nil
		}
	}
	marker, part, markerName, err := loadResumeMarker(root, id, name, *entry)
	if err != nil {
		return resumeOffsetReply{}, err
	}
	if marker.Offset == marker.Size {
		reply, err := finalizeResume(j.Ctx, root, name, *entry, (j.Req.Fast || j.Req.Plan.Quick), part, markerName)
		if err != nil {
			return resumeOffsetReply{}, err
		}
		s.received(j, name, reply.SHA, root)
		return reply, nil
	}
	return resumeOffsetReply{Offset: marker.Offset}, nil
}

func hashResumeFile(ctx context.Context, root *os.Root, name string) ([32]byte, error) {
	local, err := RootSafe(root, name)
	if err != nil {
		return [32]byte{}, err
	}
	file, err := root.Open(local)
	if err != nil {
		return [32]byte{}, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		if err != nil {
			return [32]byte{}, err
		}
		return [32]byte{}, fmt.Errorf("续传文件类型无效")
	}
	hasher := sha256.New()
	if _, err := copyWithBuffer(hasher, &contextReader{ctx: ctx, r: file}); err != nil {
		return [32]byte{}, err
	}
	var digest [32]byte
	copy(digest[:], hasher.Sum(nil))
	return digest, nil
}

func finalizeResume(ctx context.Context, root *os.Root, name string, expected Entry, fast bool, part, markerName string) (resumeOffsetReply, error) {
	partPath, err := RootSafe(root, part)
	if err != nil {
		return resumeOffsetReply{}, err
	}
	// Transfer names always use slash separators, independent of the host OS.
	// filepath.Dir would turn this into `.git\\objects\\pack` on Windows,
	// which then fails Relative's canonical-path validation in RootSafe.
	if dir := path.Dir(name); dir != "." {
		localDir, safeErr := RootSafe(root, dir)
		if safeErr != nil {
			return resumeOffsetReply{}, safeErr
		}
		if err := asUser(func() error { return root.MkdirAll(localDir, 0700) }); err != nil {
			return resumeOffsetReply{}, err
		}
	}
	info, err := root.Stat(partPath)
	if err != nil || info.Size() != expected.Size {
		if err != nil {
			return resumeOffsetReply{}, err
		}
		return resumeOffsetReply{}, fmt.Errorf("续传文件长度无效")
	}
	digest, err := hashResumeFile(ctx, root, partPath)
	if err != nil {
		return resumeOffsetReply{}, err
	}
	actual := hex.EncodeToString(digest[:])
	if !fast && actual != expected.Hash() {
		if err := resetResumeFiles(root, part, markerName); err != nil {
			return resumeOffsetReply{}, err
		}
		return resumeOffsetReply{}, fmt.Errorf("续传文件校验失败")
	}
	local, err := RootSafe(root, name)
	if err != nil {
		return resumeOffsetReply{}, err
	}
	if err := asUser(func() error { return renameRoot(root, partPath, local) }); err != nil {
		return resumeOffsetReply{}, err
	}
	if err := root.Remove(markerName); err != nil && !os.IsNotExist(err) {
		return resumeOffsetReply{}, err
	}
	return resumeOffsetReply{Offset: expected.Size, Complete: true, SHA: actual}, nil
}

func (s *Service) receiveResumeChunk(w http.ResponseWriter, r *http.Request, j *Job, root *os.Root, requestDigest string) error {
	name := r.URL.Query().Get("path")
	s.Mu.Lock()
	expected := j.Copy[name]
	if expected != nil {
		copyOfExpected := *expected
		expected = &copyOfExpected
	}
	s.Mu.Unlock()
	if expected == nil || expected.Kind != "file" || expected.Size < resumeChunkBytes {
		return fmt.Errorf("文件不在续传范围")
	}
	offset, offsetErr := strconv.ParseInt(r.URL.Query().Get("offset"), 10, 64)
	total, totalErr := strconv.ParseInt(r.URL.Query().Get("total"), 10, 64)
	if offsetErr != nil || totalErr != nil || total != expected.Size || offset < 0 || offset >= total || offset%resumeChunkBytes != 0 {
		return fmt.Errorf("续传分块位置无效")
	}
	length := min(int64(resumeChunkBytes), total-offset)
	if r.ContentLength != length || len(requestDigest) != 64 {
		return fmt.Errorf("续传分块长度无效")
	}
	if !(j.Req.Fast || j.Req.Plan.Quick) && requestDigest == strings.Repeat("0", 64) {
		return fmt.Errorf("续传分块校验无效")
	}
	if err := s.reserve(j, []string{name}); err != nil {
		return err
	}
	defer s.release(j, []string{name})
	if _, err := RootSafe(root, name); err != nil {
		return err
	}
	marker, part, markerName, err := loadResumeMarker(root, j.ID, name, *expected)
	if err != nil {
		return err
	}
	if marker.Offset != offset {
		return fmt.Errorf("续传位置已变化，请重试")
	}
	partPath, err := RootSafe(root, part)
	if err != nil {
		return err
	}
	var out *os.File
	if err := asUser(func() error {
		opened, openErr := root.OpenFile(partPath, os.O_CREATE|os.O_RDWR, 0600)
		if openErr != nil {
			return openErr
		}
		out = opened
		return nil
	}); err != nil {
		return err
	}
	if _, err = out.Seek(offset, io.SeekStart); err != nil {
		out.Close()
		return err
	}
	hasher := sha256.New()
	writer, releaseWriter := bufferedTransferWriter(out)
	defer releaseWriter()
	written, copyErr := io.CopyN(io.MultiWriter(writer, hasher), &contextReader{ctx: r.Context(), r: r.Body}, length)
	if copyErr != nil || written != length {
		out.Close()
		if copyErr != nil {
			return fmt.Errorf("续传分块中断：%w", copyErr)
		}
		return io.ErrUnexpectedEOF
	}
	if hex.EncodeToString(hasher.Sum(nil)) != requestDigest {
		out.Close()
		return fmt.Errorf("续传分块校验失败")
	}
	if err := writer.Flush(); err != nil {
		out.Close()
		return err
	}
	if err := out.Sync(); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	marker.Offset = offset + length
	if err := writeResumeMarker(root, markerName, marker); err != nil {
		return err
	}
	if marker.Offset == marker.Size {
		result, err := finalizeResume(j.Ctx, root, name, *expected, (j.Req.Fast || j.Req.Plan.Quick), part, markerName)
		if err != nil {
			return err
		}
		s.received(j, name, result.SHA, root)
		if err := s.writeResumeReply(w, r, result); err != nil {
			return err
		}
		return nil
	}
	return s.writeResumeReply(w, r, resumeOffsetReply{Offset: marker.Offset})
}

func (s *Service) writeResumeReply(w http.ResponseWriter, r *http.Request, state resumeOffsetReply) error {
	s.reply(w, r, http.StatusOK, state)
	return nil
}
