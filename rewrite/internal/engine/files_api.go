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
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

const maxFileUpload = 16 << 30
const filePageSize = 2000

const headerFileRevision = "X-LPS-File-Revision"

func sameOrDescendantPath(src, dst string) bool {
	return strings.EqualFold(dst, src) || (len(dst) > len(src) && strings.EqualFold(dst[:len(src)], src) && dst[len(src)] == '/')
}

type FileEntry struct {
	Name     string  `json:"name"`
	Path     string  `json:"path"`
	Dir      bool    `json:"dir"`
	Link     bool    `json:"link"`
	Size     int64   `json:"size"`
	Modified float64 `json:"modified"`
	Mode     string  `json:"mode"`
}

type FileListing struct {
	Path       string      `json:"path"`
	Parent     string      `json:"parent"`
	Entries    []FileEntry `json:"entries"`
	NextOffset int         `json:"next_offset,omitempty"`
	Skipped    int         `json:"skipped,omitempty"`
	Truncated  bool        `json:"truncated"`
	ReadOnly   bool        `json:"read_only"`
}

// ReadFilePage keeps only one page of visible entries. The offset counts
// directory entries before filtering so the next page also sees hidden items.
func ReadFilePage(dir *os.File, folder, name string, offset int, remote bool) (*FileListing, error) {
	return readFilePage(dir, folder, name, offset, remote, filePageSize)
}

func readFilePage(dir *os.File, folder, name string, offset int, remote bool, pageSize int) (*FileListing, error) {
	if offset < 0 {
		return nil, fmt.Errorf("目录页位置无效")
	}
	listing := &FileListing{Path: name, Entries: []FileEntry{}}
	for advanced := 0; advanced < offset; {
		entries, err := dir.ReadDir(min(256, offset-advanced))
		advanced += len(entries)
		if errors.Is(err, io.EOF) {
			return listing, nil
		}
		if err != nil {
			return nil, err
		}
	}
	for {
		entries, err := dir.ReadDir(256)
		if err != nil && !errors.Is(err, io.EOF) {
			return nil, err
		}
		for i, entry := range entries {
			itemPath := filepath.Join(folder, entry.Name())
			child := itemPath
			if remote {
				child = path.Join(name, entry.Name())
			}
			if InternalPath(entry.Name()) {
				listing.Skipped++
				continue
			}
			info, infoErr := entry.Info()
			if infoErr != nil {
				listing.Skipped++
				continue
			}
			listing.Entries = append(listing.Entries, FileEntry{
				Name: entry.Name(), Path: child, Dir: entry.IsDir(), Link: enumeratedLink(itemPath, info),
				Size: info.Size(), Modified: float64(info.ModTime().UnixNano()) / 1e9, Mode: info.Mode().String(),
			})
			if len(listing.Entries) == pageSize {
				more := i+1 < len(entries)
				if !more && err == nil {
					next, readErr := dir.ReadDir(1)
					if readErr != nil && !errors.Is(readErr, io.EOF) {
						return nil, readErr
					}
					more = len(next) > 0
				}
				if more {
					listing.NextOffset = offset + i + 1
					listing.Truncated = true
				}
				break
			}
		}
		if err != nil || len(listing.Entries) == pageSize {
			break
		}
		offset += len(entries)
	}
	sort.Slice(listing.Entries, func(i, j int) bool {
		if listing.Entries[i].Dir != listing.Entries[j].Dir {
			return listing.Entries[i].Dir
		}
		return strings.ToLower(listing.Entries[i].Name) < strings.ToLower(listing.Entries[j].Name)
	})
	return listing, nil
}

func (s *Service) handleFileList(w http.ResponseWriter, r *http.Request) {
	projectID := r.URL.Query().Get("project")
	s.Mu.Lock()
	project, ok := s.Config.Projects[projectID]
	s.Mu.Unlock()
	if !ok {
		s.reply(w, r, 404, map[string]string{"error": "项目不存在"})
		return
	}
	offset := 0
	if rawOffset := r.URL.Query().Get("offset"); rawOffset != "" {
		var err error
		offset, err = strconv.Atoi(rawOffset)
		if err != nil || offset < 0 {
			s.reply(w, r, 400, map[string]string{"error": "目录页位置无效"})
			return
		}
	}
	pageSize := filePageSize
	if rawLimit := r.URL.Query().Get("limit"); rawLimit != "" {
		var err error
		pageSize, err = strconv.Atoi(rawLimit)
		if err != nil || pageSize < 1 || pageSize > filePageSize {
			s.reply(w, r, 400, map[string]string{"error": "目录页大小无效"})
			return
		}
	}
	raw := strings.TrimSpace(r.URL.Query().Get("path"))
	rel := ""
	if raw != "" && raw != "." {
		var err error
		rel, err = Relative(raw)
		if err != nil {
			s.reply(w, r, 400, map[string]string{"error": err.Error()})
			return
		}
	}
	if InternalPath(rel) {
		s.reply(w, r, 400, map[string]string{"error": "内部目录不可访问"})
		return
	}
	root, err := OpenSafeRoot(project.Path)
	if err != nil {
		s.reply(w, r, 400, map[string]string{"error": err.Error()})
		return
	}
	defer root.Close()
	name := "."
	if rel != "" {
		name, err = RootSafe(root, rel)
		if err != nil {
			s.reply(w, r, 400, map[string]string{"error": "目录不可读"})
			return
		}
	}
	dir, err := root.Open(name)
	if err != nil {
		s.reply(w, r, 400, map[string]string{"error": "目录不可读"})
		return
	}
	defer dir.Close()
	listing, err := readFilePage(dir, filepath.Join(root.Name(), name), rel, offset, true, pageSize)
	if err != nil {
		s.reply(w, r, 400, map[string]string{"error": err.Error()})
		return
	}
	listing.ReadOnly = !project.FileWrite
	if rel != "" {
		parent := path.Dir(rel)
		if parent == "." {
			parent = ""
		}
		listing.Parent = parent
	}
	s.reply(w, r, 200, listing)
}

type fileOpRequest struct {
	Project  string `json:"project"`
	Op       string `json:"op"`
	Path     string `json:"path"`
	Target   string `json:"target"`
	Name     string `json:"name"`
	Revision string `json:"revision"`
}

func workspaceFileRevision(file *os.File, info os.FileInfo) string {
	id := identityFile(file)
	if id == "" {
		return ""
	}
	return fmt.Sprintf("%s/%d/%d", id, info.Size(), info.ModTime().UnixNano())
}

var errWriteDenied = errors.New("项目未允许对端写入")

// project resolves a project under the service lock.
func (s *Service) project(id string) (Project, bool) {
	s.Mu.Lock()
	project, ok := s.Config.Projects[id]
	s.Mu.Unlock()
	return project, ok
}

// writableProject resolves a project and enforces the owner's write opt-in.
// Pairing alone only grants read/list access to the Files panel.
func (s *Service) writableProject(id string) (Project, bool) {
	project, ok := s.project(id)
	return project, ok && project.FileWrite
}

func (s *Service) replyWriteDenied(w http.ResponseWriter, r *http.Request) {
	s.reply(w, r, 403, map[string]string{"error": "项目未允许对端写入"})
}

func (s *Service) requireWritableProject(w http.ResponseWriter, r *http.Request, id string) (Project, bool) {
	project, exists := s.project(id)
	if !exists {
		s.reply(w, r, 404, map[string]string{"error": "项目不存在"})
		return Project{}, false
	}
	if !project.FileWrite {
		s.replyWriteDenied(w, r)
		return Project{}, false
	}
	return project, true
}

// handleFileOp handles the small set of single-root file operations used by the
// Files panel. It requires the owner to opt a project into Files-panel writes;
// paired-device presence alone never grants delete/rename rights.
func (s *Service) handleFileOp(w http.ResponseWriter, r *http.Request, body []byte) {
	var req fileOpRequest
	if err := json.Unmarshal(body, &req); err != nil {
		s.reply(w, r, 400, map[string]string{"error": "请求格式无效"})
		return
	}
	project, ok := s.requireWritableProject(w, r, req.Project)
	if !ok {
		return
	}
	root, err := OpenSafeRoot(project.Path)
	if err != nil {
		s.reply(w, r, 400, map[string]string{"error": err.Error()})
		return
	}
	defer root.Close()
	rel := ""
	if req.Path != "" && req.Path != "." {
		rel, err = Relative(req.Path)
		if err != nil {
			s.reply(w, r, 400, map[string]string{"error": err.Error()})
			return
		}
	}
	if rel != "" && InternalPath(rel) {
		s.reply(w, r, 400, map[string]string{"error": "内部文件不可操作"})
		return
	}
	switch req.Op {
	case "mkdir":
		if rel == "" {
			s.reply(w, r, 400, map[string]string{"error": "目录名不能为空"})
			return
		}
		if existing, statErr := root.Stat(rel); statErr == nil {
			if existing.IsDir() {
				s.reply(w, r, 200, map[string]any{"ok": true, "path": rel})
				return
			}
			s.reply(w, r, 400, map[string]string{"error": "同名文件已存在"})
			return
		}
		if err := asUser(func() error { return root.Mkdir(rel, 0700) }); err != nil {
			s.reply(w, r, 400, map[string]string{"error": err.Error()})
			return
		}
	case "rename":
		if rel == "" {
			s.reply(w, r, 400, map[string]string{"error": "不能重命名共享根"})
			return
		}
		if strings.ContainsAny(req.Name, `/\`) {
			s.reply(w, r, 400, map[string]string{"error": "新名称无效"})
			return
		}
		if _, err := Relative(req.Name); err != nil {
			s.reply(w, r, 400, map[string]string{"error": "新名称无效"})
			return
		}
		target := path.Join(path.Dir(rel), req.Name)
		if InternalPath(target) {
			s.reply(w, r, 400, map[string]string{"error": "不能写入内部文件"})
			return
		}
		srcInfo, srcErr := root.Lstat(rel)
		if srcErr != nil {
			s.reply(w, r, 400, map[string]string{"error": srcErr.Error()})
			return
		}
		if _, err := RootSafe(root, rel); err != nil {
			s.reply(w, r, 400, map[string]string{"error": err.Error()})
			return
		}
		if dstInfo, statErr := root.Lstat(target); statErr == nil {
			if !os.SameFile(srcInfo, dstInfo) {
				s.reply(w, r, 409, map[string]string{"error": "目标名称已存在，请换一个名称"})
				return
			}
		} else if !os.IsNotExist(statErr) {
			s.reply(w, r, 400, map[string]string{"error": statErr.Error()})
			return
		}
		if err := asUser(func() error { return renameRoot(root, rel, target) }); err != nil {
			s.reply(w, r, 400, map[string]string{"error": err.Error()})
			return
		}
	case "delete-file":
		if rel == "" || req.Revision == "" {
			s.reply(w, r, 400, map[string]string{"error": "剪切需要源文件的版本信息"})
			return
		}
		local, err := RootSafe(root, rel)
		if err != nil {
			s.reply(w, r, 400, map[string]string{"error": err.Error()})
			return
		}
		file, err := root.Open(local)
		if err != nil {
			s.reply(w, r, 409, map[string]string{"error": "源文件已变化，已保留源路径"})
			return
		}
		info, err := file.Stat()
		same := err == nil && info.Mode().IsRegular() && workspaceFileRevision(file, info) == req.Revision
		file.Close()
		if !same {
			s.reply(w, r, 409, map[string]string{"error": "源文件已变化，已保留源路径"})
			return
		}
		if r.Context().Err() != nil {
			return
		}
		if err := root.Remove(local); err != nil {
			s.reply(w, r, 400, map[string]string{"error": err.Error()})
			return
		}
	case "delete":
		if rel == "" {
			s.reply(w, r, 400, map[string]string{"error": "不能删除共享根"})
			return
		}
		if r.Context().Err() != nil {
			return
		}
		if err := root.RemoveAll(rel); err != nil {
			s.reply(w, r, 400, map[string]string{"error": err.Error()})
			return
		}
	case "copy", "move":
		if rel == "" {
			s.reply(w, r, 400, map[string]string{"error": "不能操作共享根"})
			return
		}
		target, err := Relative(strings.TrimSpace(req.Target))
		if err != nil {
			s.reply(w, r, 400, map[string]string{"error": "目标路径无效"})
			return
		}
		if InternalPath(target) {
			s.reply(w, r, 400, map[string]string{"error": "不能写入内部文件"})
			return
		}
		if sameOrDescendantPath(rel, target) {
			s.reply(w, r, 400, map[string]string{"error": "目标不能是源目录自身或子目录"})
			return
		}
		if _, err := RootSafe(root, rel); err != nil {
			s.reply(w, r, 400, map[string]string{"error": err.Error()})
			return
		}
		if parent := path.Dir(target); parent != "." {
			if _, err := RootSafe(root, parent); err != nil {
				s.reply(w, r, 400, map[string]string{"error": err.Error()})
				return
			}
		}
		if _, statErr := root.Lstat(target); statErr == nil {
			s.reply(w, r, 409, map[string]string{"error": "目标已存在"})
			return
		} else if !os.IsNotExist(statErr) {
			s.reply(w, r, 400, map[string]string{"error": statErr.Error()})
			return
		}
		if r.Context().Err() != nil {
			return
		}
		if req.Op == "move" {
			if err := asUser(func() error { return renameRoot(root, rel, target) }); err != nil {
				s.reply(w, r, 400, map[string]string{"error": err.Error()})
				return
			}
		} else if err := CopyWorkspaceTree(r.Context(), root, root, rel, target, false); err != nil {
			s.reply(w, r, 400, map[string]string{"error": err.Error()})
			return
		}
	default:
		s.reply(w, r, 400, map[string]string{"error": "不支持的文件操作"})
		return
	}
	s.reply(w, r, 200, map[string]any{"ok": true, "path": rel})
}

// CopyWorkspaceTree publishes a directory only after its contents are copied.
// A move requires every entry to be copied before the caller can remove it.
func CopyWorkspaceTree(ctx context.Context, srcRoot, dstRoot *os.Root, src, dst string, move bool) error {
	src, err := RootSafe(srcRoot, src)
	if err != nil {
		return err
	}
	dst, err = RootSafe(dstRoot, dst)
	if err != nil {
		return err
	}
	info, err := srcRoot.Lstat(src)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return copyTreeInto(ctx, srcRoot, &FileStore{root: dstRoot}, filepath.ToSlash(src), filepath.ToSlash(dst), move)
	}
	stage := filepath.Join(filepath.Dir(dst), ".lps-stage-"+ID())
	if err := asUser(func() error { return dstRoot.Mkdir(stage, 0700) }); err != nil {
		return err
	}
	defer dstRoot.RemoveAll(stage)
	stageRoot, err := dstRoot.OpenRoot(stage)
	if err != nil {
		return err
	}
	err = copyTreeInto(ctx, srcRoot, &FileStore{root: stageRoot}, filepath.ToSlash(src), ".", move)
	stageRoot.Close()
	if err != nil {
		return err
	}
	if err := ContextError(ctx); err != nil {
		return err
	}
	if _, err := dstRoot.Lstat(dst); err == nil {
		return ErrFileExists
	} else if !os.IsNotExist(err) {
		return err
	}
	return asUser(func() error { return renameRoot(dstRoot, stage, dst) })
}

func copyTreeInto(ctx context.Context, srcRoot *os.Root, store *FileStore, src, dst string, move bool) error {
	if err := ContextError(ctx); err != nil {
		return err
	}
	source, err := srcRoot.Open(src)
	if err != nil {
		return err
	}
	info, err := source.Stat()
	if err != nil {
		source.Close()
		return err
	}
	if info.IsDir() {
		entries, err := source.ReadDir(-1)
		source.Close()
		if err != nil {
			return err
		}
		if dst != "." {
			if err := asUser(func() error { return store.root.Mkdir(dst, 0700) }); err != nil {
				return err
			}
		}
		for _, entry := range entries {
			childSrc := path.Join(src, entry.Name())
			entryInfo, err := entry.Info()
			if err != nil {
				return err
			}
			if InternalPath(entry.Name()) || enumeratedLink(filepath.Join(srcRoot.Name(), filepath.FromSlash(childSrc)), entryInfo) {
				if move {
					return fmt.Errorf("目录含有无法移动的条目：%s", childSrc)
				}
				continue
			}
			if err := copyTreeInto(ctx, srcRoot, store, childSrc, path.Join(dst, entry.Name()), move); err != nil {
				return err
			}
		}
		return nil
	}
	defer source.Close()
	mode := 0600 | (info.Mode().Perm() & 0111)
	if tryCloneRootFile(ctx, srcRoot, filepath.FromSlash(src), store.root, dst, mode, false) {
		return nil
	}
	_, err = store.WriteFile(ctx, dst, source, AtomicOptions{
		Mode:        mode,
		PreserveACL: true,
	})
	return err
}

type fileTransferRequest struct {
	SourceProject string `json:"source_project"`
	SourcePath    string `json:"source_path"`
	TargetProject string `json:"target_project"`
	TargetPath    string `json:"target_path"`
	Move          bool   `json:"move"`
}

func (s *Service) handleFileTransfer(w http.ResponseWriter, r *http.Request, body []byte) {
	var req fileTransferRequest
	if err := json.Unmarshal(body, &req); err != nil {
		s.reply(w, r, 400, map[string]string{"error": "请求格式无效"})
		return
	}
	sourceProject, sourceOK := s.project(req.SourceProject)
	targetProject, targetOK := s.project(req.TargetProject)
	if !sourceOK || !targetOK {
		s.reply(w, r, 404, map[string]string{"error": "项目不存在"})
		return
	}
	if !targetProject.FileWrite {
		s.replyWriteDenied(w, r)
		return
	}
	if req.Move && !sourceProject.FileWrite {
		s.replyWriteDenied(w, r)
		return
	}
	src, err := Relative(strings.TrimSpace(req.SourcePath))
	if err != nil {
		s.reply(w, r, 400, map[string]string{"error": "源路径无效"})
		return
	}
	dst, err := Relative(strings.TrimSpace(req.TargetPath))
	if err != nil {
		s.reply(w, r, 400, map[string]string{"error": "目标路径无效"})
		return
	}
	if InternalPath(src) || InternalPath(dst) {
		s.reply(w, r, 400, map[string]string{"error": "内部文件不可传输"})
		return
	}
	srcRoot, err := OpenSafeRoot(sourceProject.Path)
	if err != nil {
		s.reply(w, r, 400, map[string]string{"error": err.Error()})
		return
	}
	defer srcRoot.Close()
	dstRoot, err := OpenSafeRoot(targetProject.Path)
	if err != nil {
		s.reply(w, r, 400, map[string]string{"error": err.Error()})
		return
	}
	defer dstRoot.Close()
	if SameRoot(sourceProject.Path, targetProject.Path) && sameOrDescendantPath(src, dst) {
		s.reply(w, r, 400, map[string]string{"error": "目标不能是源目录自身或子目录"})
		return
	}
	srcAbs, _ := filepath.Abs(sourceProject.Path)
	dstAbs, _ := filepath.Abs(targetProject.Path)
	if relative, relErr := filepath.Rel(srcAbs, dstAbs); relErr == nil && relative != "." && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		s.reply(w, r, 400, map[string]string{"error": "目标项目不能位于源项目目录内"})
		return
	}
	srcAbs = filepath.Join(srcAbs, filepath.FromSlash(src))
	dstAbs = filepath.Join(dstAbs, filepath.FromSlash(dst))
	if rel, err := filepath.Rel(srcAbs, dstAbs); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		s.reply(w, r, 400, map[string]string{"error": "目标不能是源目录自身或子目录"})
		return
	}
	if _, err := dstRoot.Stat(dst); err == nil {
		s.reply(w, r, 409, map[string]string{"error": "目标已存在"})
		return
	}
	if err := CopyWorkspaceTree(r.Context(), srcRoot, dstRoot, src, dst, req.Move); err != nil {
		s.reply(w, r, 400, map[string]string{"error": err.Error()})
		return
	}
	if req.Move {
		if r.Context().Err() != nil {
			return
		}
		if err := srcRoot.RemoveAll(src); err != nil {
			s.reply(w, r, 400, map[string]string{"error": "复制完成但删除源失败"})
			return
		}
	}
	s.reply(w, r, 200, map[string]any{"ok": true, "path": dst})
}

func (s *Service) handleFileDownload(w http.ResponseWriter, r *http.Request) error {
	projectID := r.URL.Query().Get("project")
	s.Mu.Lock()
	project, ok := s.Config.Projects[projectID]
	s.Mu.Unlock()
	if !ok {
		s.reply(w, r, 404, map[string]string{"error": "项目不存在"})
		return nil
	}
	move := r.URL.Query().Get("move") == "1"
	if move && !project.FileWrite {
		s.replyWriteDenied(w, r)
		return nil
	}
	rel, err := Relative(strings.TrimSpace(r.URL.Query().Get("path")))
	if err != nil {
		s.reply(w, r, 400, map[string]string{"error": err.Error()})
		return nil
	}
	if InternalPath(rel) {
		s.reply(w, r, 400, map[string]string{"error": "内部文件不可下载"})
		return nil
	}
	root, err := OpenSafeRoot(project.Path)
	if err != nil {
		s.reply(w, r, 400, map[string]string{"error": err.Error()})
		return nil
	}
	defer root.Close()
	if move {
		if _, err := RootSafe(root, rel); err != nil {
			s.reply(w, r, 400, map[string]string{"error": err.Error()})
			return nil
		}
	}
	file, err := root.Open(rel)
	if err != nil {
		s.reply(w, r, 400, map[string]string{"error": "文件不可读"})
		return nil
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		s.reply(w, r, 400, map[string]string{"error": "不是普通文件"})
		return nil
	}
	var revision string
	if move {
		revision = workspaceFileRevision(file, info)
		if revision == "" {
			s.reply(w, r, 400, map[string]string{"error": "无法取得源文件的版本信息"})
			return nil
		}
	}
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		s.reply(w, r, 400, map[string]string{"error": "读取文件失败"})
		return nil
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		s.reply(w, r, 400, map[string]string{"error": "读取文件失败"})
		return nil
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.FormatInt(info.Size(), 10))
	if revision != "" {
		w.Header().Set(headerFileRevision, revision)
	}
	w.Header().Set(headerProof, responseProof(s.Key, r.Header.Get(headerNonce), 200, hex.EncodeToString(hash.Sum(nil)), s.Fingerprint))
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, file)
	return nil
}

func (s *Service) handleFileUpload(w http.ResponseWriter, r *http.Request, expectedDigest string) error {
	projectID := r.URL.Query().Get("project")
	project, ok := s.requireWritableProject(w, r, projectID)
	if !ok {
		return nil
	}
	rel, err := Relative(strings.TrimSpace(r.URL.Query().Get("path")))
	if err != nil {
		s.reply(w, r, 400, map[string]string{"error": err.Error()})
		return nil
	}
	if InternalPath(rel) {
		s.reply(w, r, 400, map[string]string{"error": "不能写入内部文件"})
		return nil
	}
	if r.ContentLength > maxFileUpload {
		s.reply(w, r, 413, map[string]string{"error": "文件超过 16 GiB 上限"})
		return nil
	}
	result, err := WriteFileAtomic(r.Context(), project.Path, rel, r.Body, AtomicOptions{
		Overwrite:    r.URL.Query().Get("overwrite") == "1",
		PreserveACL:  true,
		ExpectedHash: expectedDigest,
		MaxBytes:     maxFileUpload,
	})
	if err != nil {
		s.replyUploadError(w, r, err)
		return nil
	}
	s.reply(w, r, 200, map[string]any{"ok": true, "path": rel, "size": result.Size, "sha256": result.SHA, "modified": result.Modified})
	return nil
}

func (s *Service) replyUploadError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, ErrFileExists):
		s.reply(w, r, 409, map[string]string{"error": "目标文件已存在"})
	case errors.Is(err, ErrFileTooLarge):
		s.reply(w, r, 413, map[string]string{"error": "文件超过 16 GiB 上限"})
	case errors.Is(err, ErrDigestMismatch):
		s.reply(w, r, 400, map[string]string{"error": "上传内容校验失败"})
	case errors.Is(err, ErrFileChanged):
		s.reply(w, r, 409, map[string]string{"error": "文件已被修改，请重新打开后再保存"})
	default:
		s.reply(w, r, 400, map[string]string{"error": "上传失败：" + err.Error()})
	}
}

const maxTextFile = 2 << 20

var errTextTooLarge = errors.New("文本文件超过 2 MiB，请下载后编辑")

// ReadEditorText reads a UTF-8 document without losing bytes in JSON encoding.
func ReadEditorText(file *os.File) (TextFile, error) {
	info, err := file.Stat()
	if err != nil {
		return TextFile{}, err
	}
	if !info.Mode().IsRegular() {
		return TextFile{}, errors.New("文件不可读")
	}
	if info.Size() > maxTextFile {
		return TextFile{}, errTextTooLarge
	}
	raw, err := io.ReadAll(io.LimitReader(file, maxTextFile+1))
	if err != nil {
		return TextFile{}, err
	}
	if len(raw) > maxTextFile {
		return TextFile{}, errTextTooLarge
	}
	if !utf8.Valid(raw) || bytes.IndexByte(raw, 0) >= 0 {
		return TextFile{}, errors.New("在线编辑仅支持 UTF-8 文本，请用本机编辑器打开")
	}
	return TextFile{Content: string(raw), Hash: Digest(raw), Size: int64(len(raw)), Modified: float64(info.ModTime().UnixNano()) / 1e9}, nil
}

func (s *Service) handleFileReadText(w http.ResponseWriter, r *http.Request) {
	projectID := r.URL.Query().Get("project")
	s.Mu.Lock()
	project, ok := s.Config.Projects[projectID]
	s.Mu.Unlock()
	if !ok {
		s.reply(w, r, 404, map[string]string{"error": "项目不存在"})
		return
	}
	rel, err := Relative(strings.TrimSpace(r.URL.Query().Get("path")))
	if err != nil {
		s.reply(w, r, 400, map[string]string{"error": err.Error()})
		return
	}
	if InternalPath(rel) {
		s.reply(w, r, 400, map[string]string{"error": "内部文件不可读取"})
		return
	}
	root, err := OpenSafeRoot(project.Path)
	if err != nil {
		s.reply(w, r, 400, map[string]string{"error": err.Error()})
		return
	}
	defer root.Close()
	file, err := root.Open(rel)
	if err != nil {
		s.reply(w, r, 400, map[string]string{"error": "文件不可读"})
		return
	}
	defer file.Close()
	doc, err := ReadEditorText(file)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, errTextTooLarge) {
			status = http.StatusRequestEntityTooLarge
		}
		s.reply(w, r, status, map[string]string{"error": err.Error()})
		return
	}
	s.reply(w, r, 200, doc)
}

func (s *Service) handleFileWriteText(w http.ResponseWriter, r *http.Request, body []byte) {
	var req struct {
		Project string `json:"project"`
		Path    string `json:"path"`
		Content string `json:"content"`
		Hash    string `json:"hash"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		s.reply(w, r, 400, map[string]string{"error": "请求格式无效"})
		return
	}
	project, ok := s.requireWritableProject(w, r, req.Project)
	if !ok {
		return
	}
	if len(req.Content) > maxTextFile {
		s.reply(w, r, 413, map[string]string{"error": "文本文件超过 2 MiB"})
		return
	}
	if req.Hash == "" {
		s.reply(w, r, 400, map[string]string{"error": "请先打开文件再保存"})
		return
	}
	rel, err := Relative(strings.TrimSpace(req.Path))
	if err != nil {
		s.reply(w, r, 400, map[string]string{"error": err.Error()})
		return
	}
	if InternalPath(rel) {
		s.reply(w, r, 400, map[string]string{"error": "不能写入内部文件"})
		return
	}
	root, err := OpenSafeRoot(project.Path)
	if err != nil {
		s.reply(w, r, 400, map[string]string{"error": err.Error()})
		return
	}
	defer root.Close()
	info, err := root.Stat(rel)
	if err != nil || info.IsDir() {
		s.reply(w, r, 400, map[string]string{"error": "文件不存在"})
		return
	}
	if info.Size() > maxTextFile {
		s.reply(w, r, 413, map[string]string{"error": "原文件超过 2 MiB，不能在线保存"})
		return
	}
	result, err := WriteBytesAtomic(r.Context(), project.Path, rel, []byte(req.Content), AtomicOptions{
		Overwrite:   true,
		PreserveACL: true,
		ReplaceHash: req.Hash,
	})
	if err != nil {
		if errors.Is(err, ErrFileChanged) {
			s.reply(w, r, 409, map[string]string{"error": "文件已被修改，请重新打开后再保存"})
			return
		}
		s.reply(w, r, 400, map[string]string{"error": "保存失败：" + err.Error()})
		return
	}
	s.reply(w, r, 200, map[string]any{"ok": true, "hash": result.SHA})
}
