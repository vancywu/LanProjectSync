package engine

import (
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

func (s *Service) deltaSignature(ctx context.Context, id, grant, name string) (deltaSignature, error) {
	j, err := s.authorized(id, grant, "push")
	if err != nil {
		return deltaSignature{}, err
	}
	s.Mu.Lock()
	before, ok := j.Req.Plan.Target[name]
	s.Mu.Unlock()
	if !ok || before.Kind != "file" || before.Size < deltaMinFile {
		return deltaSignature{}, fmt.Errorf("文件没有可用于增量的旧版本")
	}
	projectRoot, err := OpenSafeRoot(j.Root)
	if err != nil {
		return deltaSignature{}, err
	}
	defer projectRoot.Close()
	local, err := RootSafe(projectRoot, name)
	if err != nil {
		return deltaSignature{}, err
	}
	f, err := projectRoot.Open(local)
	if err != nil {
		return deltaSignature{}, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() != before.Size || before.MTime != 0 && !matchesManifestMTime(info.ModTime(), before.MTime) {
		return deltaSignature{}, fmt.Errorf("旧版本已变化，回退整文件传输")
	}
	if err := s.reserve(j, []string{name}); err != nil {
		return deltaSignature{}, err
	}
	defer s.release(j, []string{name})
	signature, err := computeDeltaSignature(ctx, f, info.Size(), info.ModTime().UnixNano())
	if err != nil {
		return deltaSignature{}, err
	}
	if len(signature.Chunks) == 0 || len(signature.Chunks) > maxDeltaChunks {
		return deltaSignature{}, fmt.Errorf("旧版本不适合增量传输")
	}
	return signature, nil
}

func (s *Service) receiveDelta(w http.ResponseWriter, r *http.Request, id string) error {
	j, err := s.authorized(id, r.Header.Get(headerGrant), "push")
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
	s.Mu.Lock()
	expected := j.Copy[name]
	before, hasBefore := j.Req.Plan.Target[name]
	if expected != nil {
		copyOfExpected := *expected
		expected = &copyOfExpected
	}
	s.Mu.Unlock()
	if expected == nil || expected.Kind != "file" || !hasBefore || before.Kind != "file" || expected.Size < deltaMinFile {
		return fmt.Errorf("文件不在增量传输范围")
	}
	encoding := strings.TrimSpace(strings.ToLower(r.Header.Get(headerEncoding)))
	if encoding != "" && encoding != "gzip" {
		return fmt.Errorf("不支持的增量压缩格式")
	}
	stage, err := StageDir(j.Root, id)
	if err != nil {
		return err
	}
	stageRoot, err := OpenSafeRoot(stage)
	if err != nil {
		return err
	}
	defer stageRoot.Close()
	projectRoot, err := OpenSafeRoot(j.Root)
	if err != nil {
		return err
	}
	defer projectRoot.Close()
	local, err := RootSafe(projectRoot, name)
	if err != nil {
		return err
	}
	old, err := projectRoot.Open(local)
	if err != nil {
		return err
	}
	defer old.Close()
	oldInfo, err := old.Stat()
	if err != nil || !oldInfo.Mode().IsRegular() || oldInfo.Size() != before.Size || before.MTime != 0 && !matchesManifestMTime(oldInfo.ModTime(), before.MTime) {
		return fmt.Errorf("旧版本已变化，请重试")
	}
	if err := s.reserve(j, []string{name}); err != nil {
		return err
	}
	defer s.release(j, []string{name})
	stageLocal, err := RootSafe(stageRoot, name)
	if err != nil {
		return err
	}
	if dir := filepath.Dir(stageLocal); dir != "." {
		if err := asUser(func() error { return stageRoot.MkdirAll(dir, 0700) }); err != nil {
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
		return err
	}
	writer, releaseWriter := bufferedTransferWriter(out)
	defer releaseWriter()
	body := io.Reader(r.Body)
	var gz *gzip.Reader
	if encoding == "gzip" {
		gz, err = gzip.NewReader(r.Body)
		if err != nil {
			out.Close()
			return err
		}
		defer gz.Close()
		body = gz
	}
	limit := expected.Size + 1<<20
	if limit < expected.Size {
		out.Close()
		return fmt.Errorf("增量补丁过大")
	}
	body = io.LimitReader(body, limit)
	actual, err := applyDeltaPatch(r.Context(), body, old, writer, oldInfo.Size(), oldInfo.ModTime().UnixNano(), identityFile(old), expected.Size)
	if err != nil {
		out.Close()
		return err
	}
	if expected.SHA != nil && expected.Hash() != actual {
		out.Close()
		return fmt.Errorf("增量内容校验失败")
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
	if err := asUser(func() error { return renameRoot(stageRoot, tmp, stageLocal) }); err != nil {
		return err
	}
	s.Mu.Lock()
	j.Delta = true
	if encoding == "gzip" {
		j.Compressed = true
	}
	s.Mu.Unlock()
	s.received(j, name, actual, stageRoot)
	s.reply(w, r, 200, map[string]any{"ok": true, "sha256": actual})
	return nil
}
