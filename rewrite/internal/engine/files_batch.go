package engine

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
)

// The file workspace uses the same bounded packet idea as project sync, but
// with a self-describing manifest because these transfers are not backed by an
// approved project plan. A directory entry has no payload; file entries are
// concatenated in manifest order.
const (
	filesBatchMaxFiles  = 3000
	filesBatchMaxHeader = maxBatchHeaderBytes
	filesBatchPayload   = 7 * Chunk
	filesBatchPacket    = 9 * Chunk
	filesBatchMaxFile   = 4 * Chunk
)

// FileBatchLimits exposes the packet bounds to the app layer, which groups a
// folder into multiple packets before calling BatchUploadFS/BatchDownloadFS.
func FileBatchLimits() (maxFiles int, maxPayload, maxFile int64) {
	return filesBatchMaxFiles, filesBatchPayload, filesBatchMaxFile
}

type FileBatchEntry struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256,omitempty"`
	Dir    bool   `json:"dir,omitempty"`
}

type FileBatchManifest struct {
	Entries []FileBatchEntry `json:"entries"`
}

// FileBatchSource describes one local file or directory to upload. SHA256 and
// Size are checked again by the sender before the packet is built.
type FileBatchSource struct {
	Path      string
	LocalPath string
	Size      int64
	ModTime   int64
	SHA256    string
	Dir       bool
}

// FileBatchTarget maps a remote path to a path relative to the local download
// root. Both use slash-separated relative paths.
type FileBatchTarget struct {
	RemotePath string
	LocalName  string
}

type FileBatchResult struct {
	Files    int       `json:"files"`
	Dirs     int       `json:"dirs"`
	Bytes    int64     `json:"bytes"`
	Modified []float64 `json:"modified,omitempty"`
	Error    string    `json:"error,omitempty"`
}

func (e FileBatchEntry) hash() string {
	return strings.ToLower(strings.TrimSpace(e.SHA256))
}

func validateFileBatchPath(name string) (string, error) {
	rel, err := Relative(name)
	if err != nil {
		return "", err
	}
	if rel == "" || InternalPath(rel) {
		return "", fmt.Errorf("内部或空路径不可传输")
	}
	return rel, nil
}

func decodeFileBatchPack(body []byte) ([]FileBatchEntry, [][]byte, error) {
	if len(body) < 4 {
		return nil, nil, fmt.Errorf("批次包头不完整")
	}
	headerLen := int(binary.BigEndian.Uint32(body[:4]))
	if headerLen < 2 || headerLen > filesBatchMaxHeader || 4+headerLen > len(body) {
		return nil, nil, fmt.Errorf("批次清单无效")
	}
	var manifest FileBatchManifest
	if err := json.Unmarshal(body[4:4+headerLen], &manifest); err != nil {
		return nil, nil, fmt.Errorf("批次清单无效")
	}
	if len(manifest.Entries) == 0 || len(manifest.Entries) > filesBatchMaxFiles {
		return nil, nil, fmt.Errorf("批次文件数量无效")
	}
	offset := 4 + headerLen
	contents := make([][]byte, len(manifest.Entries))
	seen := make(map[string]bool, len(manifest.Entries))
	total := int64(0)
	for i, entry := range manifest.Entries {
		rel, err := validateFileBatchPath(entry.Path)
		if err != nil {
			return nil, nil, err
		}
		key := strings.ToLower(rel)
		if seen[key] {
			return nil, nil, fmt.Errorf("批次路径重复")
		}
		seen[key] = true
		manifest.Entries[i].Path = rel
		if entry.Dir {
			if entry.Size != 0 {
				return nil, nil, fmt.Errorf("目录大小无效")
			}
			continue
		}
		if entry.Size < 0 || entry.Size > filesBatchMaxFile {
			return nil, nil, fmt.Errorf("批次文件大小无效")
		}
		total += entry.Size
		if total > filesBatchPayload {
			return nil, nil, fmt.Errorf("批次总大小无效")
		}
		if len(entry.SHA256) != 64 {
			return nil, nil, fmt.Errorf("批次摘要无效")
		}
		if _, err := hex.DecodeString(entry.SHA256); err != nil {
			return nil, nil, fmt.Errorf("批次摘要无效")
		}
		end := int64(offset) + entry.Size
		if end > int64(len(body)) {
			return nil, nil, fmt.Errorf("批次长度无效")
		}
		content := body[offset:int(end)]
		if !strings.EqualFold(Digest(content), entry.SHA256) {
			return nil, nil, fmt.Errorf("批次内容校验失败")
		}
		contents[i] = content
		offset = int(end)
	}
	if offset != len(body) {
		return nil, nil, fmt.Errorf("批次含多余数据")
	}
	return manifest.Entries, contents, nil
}

func encodeFileBatchPack(entries []FileBatchEntry, contents [][]byte) ([]byte, error) {
	if len(entries) == 0 || len(entries) > filesBatchMaxFiles {
		return nil, fmt.Errorf("批次文件数量无效")
	}
	manifest, err := json.Marshal(FileBatchManifest{Entries: entries})
	if err != nil {
		return nil, err
	}
	if len(manifest) > filesBatchMaxHeader {
		return nil, fmt.Errorf("批次清单过大")
	}
	total := int64(0)
	for i, entry := range entries {
		if entry.Dir {
			if i < len(contents) && len(contents[i]) != 0 {
				return nil, fmt.Errorf("目录不应含内容")
			}
			continue
		}
		if entry.Size < 0 || entry.Size > filesBatchMaxFile || int64(len(contents[i])) != entry.Size {
			return nil, fmt.Errorf("批次文件大小无效")
		}
		total += entry.Size
	}
	if total > filesBatchPayload || int64(4+len(manifest))+total > filesBatchPacket {
		return nil, fmt.Errorf("批次总大小无效")
	}
	body := make([]byte, 4+len(manifest)+int(total))
	binary.BigEndian.PutUint32(body[:4], uint32(len(manifest)))
	copy(body[4:], manifest)
	offset := 4 + len(manifest)
	for i, entry := range entries {
		if entry.Dir {
			continue
		}
		copy(body[offset:], contents[i])
		offset += int(entry.Size)
	}
	return body, nil
}

func gzipFileBatch(body []byte, names []string) ([]byte, string) {
	if !batchAllText(names) {
		return body, ""
	}
	if compressed := gzipBatch(body); compressed != nil {
		return compressed, "gzip"
	}
	return body, ""
}

func decodeFileBatchBody(r *http.Request, expectedDigest string) ([]byte, error) {
	if r.ContentLength < 4 || r.ContentLength > filesBatchPacket {
		return nil, fmt.Errorf("批次长度无效")
	}
	compressed := make([]byte, int(r.ContentLength))
	if _, err := io.ReadFull(r.Body, compressed); err != nil {
		return nil, fmt.Errorf("批次读取失败")
	}
	if Digest(compressed) != expectedDigest {
		return nil, fmt.Errorf("批次校验失败")
	}
	encoding := strings.ToLower(strings.TrimSpace(r.Header.Get(headerEncoding)))
	switch encoding {
	case "":
		return compressed, nil
	case "gzip":
		gz, err := gzip.NewReader(bytes.NewReader(compressed))
		if err != nil {
			return nil, fmt.Errorf("批次解压失败")
		}
		body, readErr := io.ReadAll(io.LimitReader(gz, filesBatchPacket+1))
		closeErr := gz.Close()
		if readErr != nil || closeErr != nil || len(body) > filesBatchPacket {
			return nil, fmt.Errorf("批次解压失败或过大")
		}
		return body, nil
	default:
		return nil, fmt.Errorf("不支持的批次压缩格式")
	}
}

func (s *Service) handleFileBatchUpload(w http.ResponseWriter, r *http.Request, expectedDigest string) error {
	projectID := r.URL.Query().Get("project")
	project, exists := s.project(projectID)
	if !exists {
		return fmt.Errorf("项目不存在")
	}
	if !project.FileWrite {
		return errWriteDenied
	}
	body, err := decodeFileBatchBody(r, expectedDigest)
	if err != nil {
		return err
	}
	entries, contents, err := decodeFileBatchPack(body)
	if err != nil {
		return err
	}
	overwrite := r.URL.Query().Get("overwrite") == "1"

	root, err := OpenSafeRoot(project.Path)
	if err != nil {
		return err
	}
	defer root.Close()
	// Validate every target before writing anything. This keeps the common
	// "already exists" failure from leaving a half-applied folder behind.
	for _, entry := range entries {
		local, pathErr := RootSafe(root, entry.Path)
		if pathErr != nil {
			return pathErr
		}
		info, statErr := root.Lstat(local)
		if statErr == nil {
			if entry.Dir {
				if !info.IsDir() {
					return fmt.Errorf("目标路径冲突：%s", entry.Path)
				}
				continue
			}
			if info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
				return fmt.Errorf("目标路径冲突：%s", entry.Path)
			}
			if !overwrite {
				return ErrFileExists
			}
		} else if !os.IsNotExist(statErr) {
			return statErr
		}
	}
	// Create the directory tree only after every entry has passed validation.
	for _, entry := range entries {
		if !entry.Dir {
			continue
		}
		local, pathErr := RootSafe(root, entry.Path)
		if pathErr != nil {
			return pathErr
		}
		if err := asUser(func() error { return root.MkdirAll(local, 0700) }); err != nil {
			return err
		}
	}
	store, err := OpenFileStore(project.Path)
	if err != nil {
		return err
	}
	defer store.Close()
	result := FileBatchResult{}
	for i, entry := range entries {
		if entry.Dir {
			result.Dirs++
			continue
		}
		written, writeErr := store.WriteFile(r.Context(), entry.Path, bytes.NewReader(contents[i]), AtomicOptions{
			Overwrite: overwrite, PreserveACL: true,
			ExpectedHash: entry.SHA256, MaxBytes: filesBatchMaxFile,
		})
		if writeErr != nil {
			if result.Files > 0 && r.URL.Query().Get("partial") == "1" {
				result.Error = writeErr.Error()
				s.reply(w, r, http.StatusOK, result)
				return nil
			}
			return writeErr
		}
		result.Files++
		result.Bytes += written.Size
		result.Modified = append(result.Modified, *written.Modified)
	}
	s.reply(w, r, 200, result)
	return nil
}

func (s *Service) handleFileBatchDownload(w http.ResponseWriter, r *http.Request, expectedDigest string) (bool, error) {
	projectID := r.URL.Query().Get("project")
	s.Mu.Lock()
	project, ok := s.Config.Projects[projectID]
	s.Mu.Unlock()
	if !ok {
		return false, fmt.Errorf("项目不存在")
	}
	if r.ContentLength < 2 || r.ContentLength > filesBatchMaxHeader+4096 {
		return false, fmt.Errorf("批次清单长度无效")
	}
	requestBody := make([]byte, int(r.ContentLength))
	if _, err := io.ReadFull(r.Body, requestBody); err != nil {
		return false, fmt.Errorf("批次清单读取失败")
	}
	if Digest(requestBody) != expectedDigest {
		return false, fmt.Errorf("批次清单校验失败")
	}
	var request struct {
		Paths []string `json:"paths"`
	}
	if err := json.Unmarshal(requestBody, &request); err != nil || len(request.Paths) == 0 || len(request.Paths) > filesBatchMaxFiles {
		return false, fmt.Errorf("批次清单无效")
	}
	root, err := OpenSafeRoot(project.Path)
	if err != nil {
		return false, err
	}
	defer root.Close()
	entries := make([]FileBatchEntry, len(request.Paths))
	total := int64(0)
	seen := make(map[string]bool, len(request.Paths))
	for i, raw := range request.Paths {
		rel, pathErr := validateFileBatchPath(raw)
		if pathErr != nil {
			return false, pathErr
		}
		if seen[strings.ToLower(rel)] {
			return false, fmt.Errorf("批次路径重复")
		}
		seen[strings.ToLower(rel)] = true
		local, pathErr := RootSafe(root, rel)
		if pathErr != nil {
			return false, pathErr
		}
		file, openErr := root.Open(local)
		if openErr != nil {
			return false, fmt.Errorf("文件不可读：%s", rel)
		}
		info, statErr := file.Stat()
		if statErr != nil || !info.Mode().IsRegular() || info.Size() > filesBatchMaxFile {
			file.Close()
			return false, fmt.Errorf("批次文件大小无效：%s", rel)
		}
		hash := sha256.New()
		_, hashErr := io.Copy(hash, file)
		file.Close()
		if hashErr != nil {
			return false, fmt.Errorf("文件读取失败：%s", rel)
		}
		entries[i] = FileBatchEntry{Path: rel, Size: info.Size(), SHA256: hex.EncodeToString(hash.Sum(nil))}
		total += info.Size()
		if total > filesBatchPayload {
			return false, fmt.Errorf("批次总大小无效")
		}
	}
	manifest, err := json.Marshal(FileBatchManifest{Entries: entries})
	if err != nil || len(manifest) > filesBatchMaxHeader {
		return false, fmt.Errorf("批次清单过大")
	}
	names := make([]string, len(entries))
	for i, entry := range entries {
		names[i] = entry.Path
	}
	compress := r.URL.Query().Get("compress") == "gzip" && batchAllText(names) && total >= 256*1024
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("X-LPS-Files-Batch", "1")
	declareProofTrailer(w)
	if compress {
		w.Header().Set(headerEncoding, "gzip")
	}
	w.WriteHeader(http.StatusOK)
	packHash := sha256.New()
	var out io.Writer = io.MultiWriter(w, packHash)
	var gz *gzip.Writer
	if compress {
		gz, err = gzip.NewWriterLevel(w, gzip.BestSpeed)
		if err != nil {
			return true, err
		}
		out = io.MultiWriter(gz, packHash)
	}
	var length [4]byte
	binary.BigEndian.PutUint32(length[:], uint32(len(manifest)))
	if _, err = out.Write(length[:]); err == nil {
		_, err = out.Write(manifest)
	}
	for _, entry := range entries {
		if err != nil || ContextError(r.Context()) != nil {
			break
		}
		local, pathErr := RootSafe(root, entry.Path)
		if pathErr != nil {
			err = pathErr
			break
		}
		file, openErr := root.Open(local)
		if openErr != nil {
			err = openErr
			break
		}
		info, statErr := file.Stat()
		if statErr != nil || !info.Mode().IsRegular() || info.Size() != entry.Size {
			file.Close()
			err = fmt.Errorf("发送文件已变化：%s", entry.Path)
			break
		}
		copied, copyErr := copyWithBuffer(out, &contextReader{ctx: r.Context(), r: io.LimitReader(file, entry.Size)})
		file.Close()
		if copyErr != nil {
			err = copyErr
			break
		}
		if copied != entry.Size {
			err = io.ErrUnexpectedEOF
			break
		}
	}
	if err == nil && gz != nil {
		err = gz.Close()
	}
	if err != nil {
		return true, err
	}
	w.Header().Set(headerProof, responseProof(s.Key, r.Header.Get(headerNonce), 200, hex.EncodeToString(packHash.Sum(nil)), s.Fingerprint))
	return true, nil
}

// BatchUploadFS uploads a manifest-bounded group of file-workspace entries.
// The caller splits folders into packet-sized groups; this method enforces the
// same hard bounds again before putting anything on the wire.
func (c *Client) BatchUploadFS(ctx context.Context, project string, files []FileBatchSource, overwrite bool, tick func(int64)) (FileBatchResult, error) {
	if len(files) == 0 || len(files) > filesBatchMaxFiles {
		return FileBatchResult{}, fmt.Errorf("批次文件数量无效")
	}
	entries := make([]FileBatchEntry, len(files))
	contents := make([][]byte, len(files))
	names := make([]string, 0, len(files))
	total := int64(0)
	seen := make(map[string]bool, len(files))
	for i, file := range files {
		if err := ContextError(ctx); err != nil {
			return FileBatchResult{}, err
		}
		rel, err := validateFileBatchPath(file.Path)
		if err != nil {
			return FileBatchResult{}, err
		}
		key := strings.ToLower(rel)
		if seen[key] {
			return FileBatchResult{}, fmt.Errorf("批次路径重复")
		}
		seen[key] = true
		entries[i] = FileBatchEntry{Path: rel, Dir: file.Dir}
		if file.Dir {
			continue
		}
		info, err := os.Stat(file.LocalPath)
		if err != nil || info.IsDir() || info.Size() != file.Size || (file.ModTime != 0 && info.ModTime().UnixNano() != file.ModTime) {
			return FileBatchResult{}, fmt.Errorf("发送期间文件发生变化：%s", file.Path)
		}
		content, err := os.ReadFile(file.LocalPath)
		if err != nil || int64(len(content)) != file.Size {
			return FileBatchResult{}, fmt.Errorf("读取文件失败：%s", file.Path)
		}
		if after, err := os.Stat(file.LocalPath); err != nil || after.Size() != file.Size || (file.ModTime != 0 && after.ModTime().UnixNano() != file.ModTime) {
			return FileBatchResult{}, fmt.Errorf("发送期间文件发生变化：%s", file.Path)
		}
		digest := Digest(content)
		if file.SHA256 != "" && !strings.EqualFold(digest, file.SHA256) {
			return FileBatchResult{}, fmt.Errorf("内容已变化：%s", file.Path)
		}
		entries[i] = FileBatchEntry{Path: rel, Size: file.Size, SHA256: digest}
		contents[i] = content
		names = append(names, rel)
		total += file.Size
		if total > filesBatchPayload {
			return FileBatchResult{}, fmt.Errorf("批次总大小无效")
		}
	}
	body, err := encodeFileBatchPack(entries, contents)
	if err != nil {
		return FileBatchResult{}, err
	}
	encoding := ""
	if c.Info.Capabilities["batch_gzip"] {
		body, encoding = gzipFileBatch(body, names)
	}
	route := "/fs/batch-upload?partial=1&project=" + url.QueryEscape(project)
	if overwrite {
		route += "&overwrite=1"
	}
	reader := &countedReader{bytes.NewReader(body), ctx, nil, tick}
	res, nonce, err := c.request(ctx, http.MethodPut, route, reader, int64(len(body)), Digest(body), "", encoding)
	if err != nil {
		return FileBatchResult{}, err
	}
	var result FileBatchResult
	if err := c.response(res, nonce, &result); err != nil {
		return FileBatchResult{}, err
	}
	if result.Error != "" {
		return result, errors.New(result.Error)
	}
	return result, nil
}

// BatchDownloadFS fetches a group of file-workspace files into localRoot. The
// response is buffered only up to the bounded packet size so the packet proof
// is verified before any local file is committed.
func (c *Client) BatchDownloadFS(ctx context.Context, project, localRoot string, targets []FileBatchTarget, overwrite bool, tick func(int64)) (FileBatchResult, error) {
	if len(targets) == 0 || len(targets) > filesBatchMaxFiles {
		return FileBatchResult{}, fmt.Errorf("批次文件数量无效")
	}
	paths := make([]string, len(targets))
	seenRemote := make(map[string]bool, len(targets))
	seenLocal := make(map[string]bool, len(targets))
	for i, target := range targets {
		remote, err := validateFileBatchPath(target.RemotePath)
		if err != nil {
			return FileBatchResult{}, err
		}
		local, err := validateFileBatchPath(target.LocalName)
		if err != nil {
			return FileBatchResult{}, err
		}
		if seenRemote[strings.ToLower(remote)] || seenLocal[strings.ToLower(local)] {
			return FileBatchResult{}, fmt.Errorf("批次路径重复")
		}
		seenRemote[strings.ToLower(remote)] = true
		seenLocal[strings.ToLower(local)] = true
		paths[i] = remote
		targets[i] = FileBatchTarget{RemotePath: remote, LocalName: local}
	}
	requestBody, err := json.Marshal(struct {
		Paths []string `json:"paths"`
	}{Paths: paths})
	if err != nil {
		return FileBatchResult{}, err
	}
	if len(requestBody) > filesBatchMaxHeader+4096 {
		return FileBatchResult{}, fmt.Errorf("批次清单过大")
	}
	route := "/fs/batch-download?project=" + url.QueryEscape(project)
	if c.Info.Capabilities["batch_gzip"] {
		route += "&compress=gzip"
	}
	res, nonce, err := c.request(ctx, http.MethodPost, route, bytes.NewReader(requestBody), int64(len(requestBody)), Digest(requestBody), "", "")
	if err != nil {
		return FileBatchResult{}, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		var reply struct {
			Error string `json:"error"`
		}
		_ = json.NewDecoder(io.LimitReader(res.Body, 64*1024)).Decode(&reply)
		if reply.Error == "" {
			reply.Error = fmt.Sprintf("批次下载失败（HTTP %d）", res.StatusCode)
		}
		return FileBatchResult{}, fmt.Errorf("%s", reply.Error)
	}
	if len(res.TLS.PeerCertificates) == 0 {
		return FileBatchResult{}, fmt.Errorf("对端证书缺失")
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
			return FileBatchResult{}, fmt.Errorf("批次解压失败")
		}
		defer gz.Close()
		wire = io.TeeReader(gz, packHash)
	default:
		return FileBatchResult{}, fmt.Errorf("对端批次压缩格式无效")
	}
	pack, err := io.ReadAll(io.LimitReader(wire, filesBatchPacket+1))
	if err != nil || len(pack) > filesBatchPacket {
		return FileBatchResult{}, fmt.Errorf("批次读取失败或过大")
	}
	// gzip may stop at the deflate footer before the underlying HTTP body has
	// reached EOF. Drain it so net/http publishes the trailer.
	if _, err := io.Copy(io.Discard, res.Body); err != nil {
		return FileBatchResult{}, fmt.Errorf("批次读取失败")
	}
	proof := responseProof(c.Key, nonce, http.StatusOK, hex.EncodeToString(packHash.Sum(nil)), fp)
	if !sameProof(proof, proofFromResponse(res)) {
		return FileBatchResult{}, fmt.Errorf("批次校验失败")
	}
	entries, contents, err := decodeFileBatchPack(pack)
	if err != nil {
		return FileBatchResult{}, err
	}
	if len(entries) != len(targets) {
		return FileBatchResult{}, fmt.Errorf("批次清单与请求不一致")
	}
	store, err := OpenFileStore(localRoot)
	if err != nil {
		return FileBatchResult{}, err
	}
	defer store.Close()
	result := FileBatchResult{}
	// Check local conflicts before committing the first file so a common
	// "already exists" error does not leave half of the folder behind.
	for _, target := range targets {
		local, pathErr := RootSafe(store.root, target.LocalName)
		if pathErr != nil {
			return FileBatchResult{}, pathErr
		}
		info, statErr := store.root.Lstat(local)
		if statErr == nil {
			if info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
				return FileBatchResult{}, fmt.Errorf("本地目标冲突：%s", target.LocalName)
			}
			if !overwrite {
				return FileBatchResult{}, fmt.Errorf("本地文件已存在")
			}
		} else if !os.IsNotExist(statErr) {
			return FileBatchResult{}, statErr
		}
	}
	for i, entry := range entries {
		if entry.Dir || entry.Path != targets[i].RemotePath || entry.Size != int64(len(contents[i])) {
			return FileBatchResult{}, fmt.Errorf("批次清单与请求不一致")
		}
		file, err := store.Create(targets[i].LocalName, AtomicOptions{
			Overwrite: overwrite, PreserveACL: true,
			ExpectedHash: entry.SHA256, MaxBytes: filesBatchMaxFile,
		})
		if errors.Is(err, ErrFileExists) {
			return result, fmt.Errorf("本地文件已存在")
		}
		if err != nil {
			return result, err
		}
		n, err := file.CopyFrom(ctx, bytes.NewReader(contents[i]))
		if err != nil || n != entry.Size {
			file.Abort()
			return result, fmt.Errorf("批次写入失败：%s", entry.Path)
		}
		written, err := file.Commit()
		if err != nil {
			return result, err
		}
		result.Files++
		result.Bytes += written.Size
		result.Modified = append(result.Modified, *written.Modified)
		if tick != nil {
			tick(written.Size)
		}
	}
	c.mu.Lock()
	c.Fingerprint = fp
	c.mu.Unlock()
	return result, nil
}
