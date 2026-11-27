package app

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"golang.org/x/sys/windows"

	"lanprojectsync/internal/engine"
)

type FileRoot struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Path     string `json:"path"`
	Kind     string `json:"kind"`
	Writable bool   `json:"writable"`
}

type FileTransfer struct {
	Active    bool    `json:"active"`
	Op        string  `json:"op"`
	Current   string  `json:"current"`
	Done      int     `json:"done"`
	Total     int     `json:"total"`
	Bytes     int64   `json:"bytes"`
	FileDone  int64   `json:"file_done"`
	FileTotal int64   `json:"file_total"`
	Speed     float64 `json:"speed"`
	Remaining int64   `json:"remaining"`
}

func (a *App) fileTransferView() FileTransfer {
	a.fileTransferMu.Lock()
	defer a.fileTransferMu.Unlock()
	return a.fileTransfer
}

func (a *App) setFileTransfer(op, current string, done, total int, bytes int64, cancel ...context.CancelFunc) {
	a.fileTransferMu.Lock()
	a.fileTransfer = FileTransfer{Active: true, Op: op, Current: current, Done: done, Total: total, Bytes: bytes}
	a.fileProgressAt = time.Now()
	a.fileSpeedAt = time.Now()
	a.fileSpeedDone = 0
	if len(cancel) > 0 {
		a.fileTransferCancel = cancel[0]
	}
	a.fileTransferMu.Unlock()
	a.changed()
}

func (a *App) setFileTransferBytes(done, total int64) {
	a.fileTransferMu.Lock()
	if !a.fileTransfer.Active {
		a.fileTransferMu.Unlock()
		return
	}
	if total > 0 && total == a.fileTransfer.FileTotal && done < a.fileTransfer.FileDone {
		done = a.fileTransfer.FileDone
	}
	now := time.Now()
	if done < total && now.Sub(a.fileProgressAt) < 200*time.Millisecond {
		a.fileTransferMu.Unlock()
		return
	}
	if elapsed := now.Sub(a.fileSpeedAt).Seconds(); elapsed >= 0.5 && done >= a.fileSpeedDone {
		speed := float64(done-a.fileSpeedDone) / elapsed
		a.fileTransfer.Speed = speed
		if speed > 0 && total > done {
			a.fileTransfer.Remaining = int64(float64(total-done) / speed)
		} else {
			a.fileTransfer.Remaining = 0
		}
		a.fileSpeedAt = now
		a.fileSpeedDone = done
	}
	a.fileTransfer.FileDone = done
	a.fileTransfer.FileTotal = total
	a.fileProgressAt = now
	a.fileTransferMu.Unlock()
	a.changed()
}

func (a *App) clearFileTransfer() {
	a.fileTransferMu.Lock()
	a.fileTransfer = FileTransfer{}
	a.fileTransferCancel = nil
	a.fileSpeedAt = time.Time{}
	a.fileSpeedDone = 0
	a.fileTransferMu.Unlock()
	a.changed()
}

func (a *App) CancelFileTransfer() {
	a.fileTransferMu.Lock()
	cancel := a.fileTransferCancel
	a.fileTransferMu.Unlock()
	if cancel != nil {
		cancel()
	}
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
	Path      string      `json:"path"`
	Parent    string      `json:"parent"`
	Entries   []FileEntry `json:"entries"`
	Truncated bool        `json:"truncated"`
	ReadOnly  bool        `json:"read_only"`
}

func (a *App) FileRoots() []FileRoot {
	roots := []FileRoot{}
	seen := map[string]bool{}
	add := func(root FileRoot) {
		key := strings.ToLower(filepath.Clean(root.Path))
		if root.Path == "" || seen[key] {
			return
		}
		seen[key] = true
		roots = append(roots, root)
	}
	mask, _ := windows.GetLogicalDrives()
	for i := 0; i < 26; i++ {
		if mask&(1<<uint(i)) == 0 {
			continue
		}
		drive := string(rune('A'+i)) + `:\`
		add(FileRoot{ID: "drive:" + drive, Name: drive, Path: drive, Kind: "drive", Writable: true})
	}
	if home, err := os.UserHomeDir(); err == nil {
		add(FileRoot{ID: "home", Name: "主目录", Path: home, Kind: "home", Writable: true})
	}
	a.service.Mu.Lock()
	projects := make([]engine.Project, 0, len(a.cfg.Projects))
	for _, project := range a.cfg.Projects {
		projects = append(projects, project)
	}
	a.service.Mu.Unlock()
	sort.Slice(projects, func(i, j int) bool { return strings.ToLower(projects[i].Name) < strings.ToLower(projects[j].Name) })
	for _, project := range projects {
		add(FileRoot{ID: "project:" + project.Name, Name: "项目 · " + project.Name, Path: project.Path, Kind: "project", Writable: true})
	}
	return roots
}

func (a *App) LocalFiles(path string) (*FileListing, error) {
	if strings.TrimSpace(path) == "" {
		return nil, fmt.Errorf("路径不能为空")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	if internalLocalPath(abs) {
		return nil, fmt.Errorf("内部目录不可访问")
	}
	entries, err := os.ReadDir(abs)
	if err != nil {
		return nil, err
	}
	listing := &FileListing{Path: abs, Parent: localParent(abs), Entries: make([]FileEntry, 0, len(entries))}
	for _, entry := range entries {
		if engine.InternalPath(entry.Name()) {
			continue
		}
		info, infoErr := entry.Info()
		if infoErr != nil {
			continue
		}
		listing.Entries = append(listing.Entries, FileEntry{
			Name: entry.Name(), Path: filepath.Join(abs, entry.Name()),
			Dir: entry.IsDir(), Link: info.Mode()&os.ModeSymlink != 0,
			Size: info.Size(), Modified: float64(info.ModTime().UnixNano()) / 1e9, Mode: info.Mode().String(),
		})
	}
	sortFileEntries(listing.Entries)
	if len(listing.Entries) > 2000 {
		listing.Entries = listing.Entries[:2000]
		listing.Truncated = true
	}
	return listing, nil
}

func (a *App) RemoteFiles(project, path string) (*FileListing, error) {
	a.mu.Lock()
	client := a.client
	a.mu.Unlock()
	if client == nil {
		return nil, fmt.Errorf("请先连接设备")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	route := "/fs/list?project=" + url.QueryEscape(project) + "&path=" + url.QueryEscape(path)
	var listing FileListing
	if err := client.Call(ctx, "GET", route, nil, &listing, ""); err != nil {
		return nil, err
	}
	return &listing, nil
}

func canCreateInLocalDir(dir string) bool {
	clean := filepath.Clean(dir)
	if home, err := os.UserHomeDir(); err == nil && strings.EqualFold(clean, filepath.Clean(home)) {
		return true
	}
	return !protectedLocalPath(clean)
}

func sameOrDescendantNative(src, dst string) bool {
	s := filepath.Clean(src)
	d := filepath.Clean(dst)
	if strings.EqualFold(s, d) {
		return true
	}
	prefix := strings.ToLower(s)
	if !strings.HasSuffix(prefix, string(filepath.Separator)) {
		prefix += string(filepath.Separator)
	}
	return strings.HasPrefix(strings.ToLower(d), prefix)
}

func validBaseName(name string) error {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\:`) || strings.ContainsRune(name, 0) {
		return fmt.Errorf("名称无效")
	}
	// Windows silently strips trailing spaces/dots, which would make the
	// on-disk name differ from the name the user approved.
	if strings.HasSuffix(name, " ") || strings.HasSuffix(name, ".") {
		return fmt.Errorf("名称不能以空格或点结尾")
	}
	return nil
}

func (a *App) LocalMkdir(parent, name string) (string, error) {
	if err := validBaseName(name); err != nil {
		return "", err
	}
	if parent == "" {
		return "", fmt.Errorf("目录不能为空")
	}
	if !canCreateInLocalDir(parent) || internalLocalPath(parent) || a.overlapsData(parent) {
		return "", fmt.Errorf("系统目录禁止修改")
	}
	target := filepath.Join(parent, name)
	if protectedLocalPath(target) || internalLocalPath(target) || a.overlapsData(target) {
		return "", fmt.Errorf("系统目录禁止写入")
	}
	if err := os.Mkdir(target, 0700); err != nil {
		return "", err
	}
	return target, nil
}

func (a *App) LocalRename(path, name string) (string, error) {
	if err := validBaseName(name); err != nil {
		return "", err
	}
	if protectedLocalPath(path) || internalLocalPath(path) || a.overlapsData(path) {
		return "", fmt.Errorf("系统目录禁止重命名")
	}
	target := filepath.Join(filepath.Dir(path), name)
	if protectedLocalPath(target) || internalLocalPath(target) || a.overlapsData(target) {
		return "", fmt.Errorf("系统目录禁止写入")
	}
	if _, err := os.Lstat(target); err == nil {
		if !strings.EqualFold(filepath.Clean(path), filepath.Clean(target)) {
			return "", fmt.Errorf("目标名称已存在")
		}
	} else if !os.IsNotExist(err) {
		return "", err
	}
	if err := os.Rename(path, target); err != nil {
		return "", err
	}
	return target, nil
}

func (a *App) LocalDelete(path string) error {
	clean := filepath.Clean(path)
	if clean == "" || !filepath.IsAbs(clean) || filepath.Dir(clean) == clean {
		return fmt.Errorf("不能删除盘符根或相对路径")
	}
	if a.overlapsData(clean) || internalLocalPath(clean) {
		return fmt.Errorf("系统或应用内部目录禁止删除")
	}
	return recycleLocalPath(clean)
}

func (a *App) RemoteFileOp(project, op, path, name string) error {
	a.mu.Lock()
	client := a.client
	a.mu.Unlock()
	if client == nil {
		return fmt.Errorf("请先连接设备")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var reply map[string]any
	return client.Call(ctx, "POST", "/fs/op", map[string]string{
		"project": project, "op": op, "path": path, "name": name,
	}, &reply, "")
}

func (a *App) UploadFile(project, remotePath, localPath string, overwrite bool) (int64, error) {
	a.mu.Lock()
	client := a.client
	a.mu.Unlock()
	if client == nil {
		return 0, fmt.Errorf("请先连接设备")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Hour)
	defer cancel()
	a.setFileTransfer("上传", filepath.Base(localPath), 0, 1, 0, cancel)
	defer a.clearFileTransfer()
	n, err := client.UploadFS(ctx, project, remotePath, localPath, overwrite, a.setFileTransferBytes)
	if err == nil {
		a.setFileTransfer("上传", filepath.Base(localPath), 1, 1, n)
	}
	return n, err
}

func (a *App) DownloadFile(project, remotePath, localPath string, overwrite bool) (int64, error) {
	a.mu.Lock()
	client := a.client
	a.mu.Unlock()
	if client == nil {
		return 0, fmt.Errorf("请先连接设备")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Hour)
	defer cancel()
	a.setFileTransfer("下载", path.Base(remotePath), 0, 1, 0, cancel)
	defer a.clearFileTransfer()
	n, err := client.DownloadFS(ctx, project, remotePath, localPath, overwrite, a.setFileTransferBytes)
	if err == nil {
		a.setFileTransfer("下载", path.Base(remotePath), 1, 1, n)
	}
	return n, err
}

func joinRemote(base, name string) string {
	base = strings.Trim(strings.ReplaceAll(base, "\\", "/"), "/")
	name = strings.Trim(strings.ReplaceAll(name, "\\", "/"), "/")
	if base == "" {
		return name
	}
	if name == "" {
		return base
	}
	return path.Join(base, name)
}

func (a *App) ensureRemoteDir(client *engine.Client, project, remotePath string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var reply map[string]any
	return client.Call(ctx, "POST", "/fs/op", map[string]string{
		"project": project, "op": "mkdir", "path": remotePath,
	}, &reply, "")
}

func (a *App) UploadPath(project, remoteBase, localPath string, overwrite bool) (int, error) {
	a.mu.Lock()
	client := a.client
	a.mu.Unlock()
	if client == nil {
		return 0, fmt.Errorf("请先连接设备")
	}
	clean, err := filepath.Abs(localPath)
	if err != nil {
		return 0, err
	}
	if internalLocalPath(clean) {
		return 0, fmt.Errorf("内部文件不可上传")
	}
	info, err := os.Lstat(clean)
	if err != nil {
		return 0, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return 0, fmt.Errorf("不传输符号链接")
	}
	if !info.IsDir() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Hour)
		defer cancel()
		a.setFileTransfer("上传", filepath.Base(clean), 0, 1, info.Size(), cancel)
		defer a.clearFileTransfer()
		_, err := client.UploadFS(ctx, project, joinRemote(remoteBase, filepath.Base(clean)), clean, overwrite, a.setFileTransferBytes)
		if err != nil {
			return 0, err
		}
		a.setFileTransfer("上传", filepath.Base(clean), 1, 1, info.Size())
		return 1, nil
	}
	targetRoot := joinRemote(remoteBase, filepath.Base(clean))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a.setFileTransfer("上传", filepath.Base(clean), 0, 0, 0, cancel)
	defer a.clearFileTransfer()
	return a.uploadDirectory(client, project, targetRoot, clean, overwrite, ctx)
}

func (a *App) DownloadPath(project, remotePath, localBase string, isDir, overwrite bool) (int, error) {
	a.mu.Lock()
	client := a.client
	a.mu.Unlock()
	if client == nil {
		return 0, fmt.Errorf("请先连接设备")
	}
	remotePath = strings.Trim(strings.ReplaceAll(remotePath, "\\", "/"), "/")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a.setFileTransfer("下载", path.Base(remotePath), 0, 0, 0, cancel)
	defer a.clearFileTransfer()
	if !isDir {
		ctxFile, cancelFile := context.WithTimeout(ctx, time.Hour)
		defer cancelFile()
		target := filepath.Join(localBase, path.Base(remotePath))
		n, err := client.DownloadFS(ctxFile, project, remotePath, target, overwrite, a.setFileTransferBytes)
		if err != nil {
			return 0, err
		}
		a.setFileTransfer("下载", path.Base(remotePath), 1, 1, n)
		return 1, nil
	}
	targetRoot := filepath.Join(localBase, path.Base(remotePath))
	if err := os.MkdirAll(targetRoot, 0700); err != nil {
		return 0, err
	}
	return a.downloadDirectory(client, project, remotePath, targetRoot, overwrite, ctx)
}

func localParent(path string) string {
	clean := filepath.Clean(path)
	parent := filepath.Dir(clean)
	if strings.EqualFold(parent, clean) {
		return ""
	}
	return parent
}

func internalLocalPath(name string) bool {
	for _, part := range strings.Split(filepath.ToSlash(name), "/") {
		if engine.InternalPath(part) {
			return true
		}
	}
	return false
}

func sortFileEntries(entries []FileEntry) {
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].Dir != entries[j].Dir {
			return entries[i].Dir
		}
		return strings.ToLower(entries[i].Name) < strings.ToLower(entries[j].Name)
	})
}

func (a *App) ReadLocalText(path string) (engine.TextFile, error) {
	if protectedLocalPath(path) || a.overlapsData(path) {
		return engine.TextFile{}, fmt.Errorf("系统目录禁止编辑")
	}
	if internalLocalPath(path) {
		return engine.TextFile{}, fmt.Errorf("内部文件不可读取")
	}
	info, err := os.Lstat(path)
	if err != nil || info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return engine.TextFile{}, fmt.Errorf("文件不可读")
	}
	if info.Size() > 2<<20 {
		return engine.TextFile{}, fmt.Errorf("文本文件超过 2 MiB")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return engine.TextFile{}, err
	}
	return engine.TextFile{Content: string(raw), Hash: engine.Digest(raw), Size: int64(len(raw)), Modified: float64(info.ModTime().UnixNano()) / 1e9}, nil
}

func (a *App) WriteLocalText(path, content, expectedHash string) error {
	if protectedLocalPath(path) || a.overlapsData(path) {
		return fmt.Errorf("系统目录禁止编辑")
	}
	if internalLocalPath(path) {
		return fmt.Errorf("内部文件不可写入")
	}
	if len(content) > 2<<20 {
		return fmt.Errorf("文本文件超过 2 MiB")
	}
	info, err := os.Lstat(path)
	if err != nil || info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("文件不可读")
	}
	_, err = engine.WriteFileAtomic(context.Background(), filepath.Dir(path), filepath.Base(path), strings.NewReader(content), engine.AtomicOptions{
		Overwrite:   true,
		PreserveACL: true,
		ReplaceHash: expectedHash,
	})
	if errors.Is(err, engine.ErrFileChanged) {
		return fmt.Errorf("文件已被修改，请重新打开后再保存")
	}
	return err
}

func copyLocalTree(src, dst string) error {
	info, err := os.Lstat(src)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("不复制符号链接")
	}
	if info.IsDir() {
		if err := os.Mkdir(dst, 0700); err != nil {
			return err
		}
		entries, err := os.ReadDir(src)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			if engine.InternalPath(entry.Name()) {
				continue
			}
			if err := copyLocalTree(filepath.Join(src, entry.Name()), filepath.Join(dst, entry.Name())); err != nil {
				return err
			}
		}
		return nil
	}
	source, err := os.Open(src)
	if err != nil {
		return err
	}
	defer source.Close()
	_, err = engine.WriteFileAtomic(context.Background(), filepath.Dir(dst), filepath.Base(dst), source, engine.AtomicOptions{
		PreserveACL: true,
	})
	return err
}

func (a *App) LocalCopy(src, dst string) error {
	if protectedLocalPath(dst) || a.overlapsData(src) || a.overlapsData(dst) {
		return fmt.Errorf("系统目录禁止写入")
	}
	if internalLocalPath(src) || internalLocalPath(dst) {
		return fmt.Errorf("内部文件不可复制")
	}
	if sameOrDescendantNative(src, dst) {
		return fmt.Errorf("目标不能是源目录自身或子目录")
	}
	if _, err := os.Lstat(dst); err == nil {
		return fmt.Errorf("目标已存在")
	} else if !os.IsNotExist(err) {
		return err
	}
	return copyLocalTree(src, dst)
}

func (a *App) LocalMove(src, dst string) error {
	if protectedLocalPath(src) || protectedLocalPath(dst) || a.overlapsData(src) || a.overlapsData(dst) {
		return fmt.Errorf("系统目录禁止移动")
	}
	if internalLocalPath(src) || internalLocalPath(dst) {
		return fmt.Errorf("内部文件不可移动")
	}
	if sameOrDescendantNative(src, dst) {
		return fmt.Errorf("目标不能是源目录自身或子目录")
	}
	if _, err := os.Lstat(dst); err == nil {
		return fmt.Errorf("目标已存在")
	} else if !os.IsNotExist(err) {
		return err
	}
	err := os.Rename(src, dst)
	if err == nil {
		return nil
	}
	if !errors.Is(err, windows.ERROR_NOT_SAME_DEVICE) {
		return err
	}
	if copyErr := copyLocalTree(src, dst); copyErr != nil {
		_ = os.RemoveAll(dst)
		return copyErr
	}
	return os.RemoveAll(src)
}

func (a *App) RemoteCopy(project, src, dst string) error {
	a.mu.Lock()
	client := a.client
	a.mu.Unlock()
	if client == nil {
		return fmt.Errorf("请先连接设备")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Hour)
	defer cancel()
	var reply map[string]any
	return client.Call(ctx, "POST", "/fs/op", map[string]string{
		"project": project, "op": "copy", "path": src, "target": dst,
	}, &reply, "")
}

func (a *App) RemoteMove(project, src, dst string) error {
	a.mu.Lock()
	client := a.client
	a.mu.Unlock()
	if client == nil {
		return fmt.Errorf("请先连接设备")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var reply map[string]any
	return client.Call(ctx, "POST", "/fs/op", map[string]string{
		"project": project, "op": "move", "path": src, "target": dst,
	}, &reply, "")
}

func (a *App) RemoteTransfer(sourceProject, sourcePath, targetProject, targetPath string, move bool) error {
	a.mu.Lock()
	client := a.client
	a.mu.Unlock()
	if client == nil {
		return fmt.Errorf("请先连接设备")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Hour)
	defer cancel()
	return client.TransferFS(ctx, sourceProject, sourcePath, targetProject, targetPath, move)
}

func (a *App) ReadRemoteText(project, path string) (engine.TextFile, error) {
	a.mu.Lock()
	client := a.client
	a.mu.Unlock()
	if client == nil {
		return engine.TextFile{}, fmt.Errorf("请先连接设备")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return client.ReadFS(ctx, project, path)
}

func (a *App) WriteRemoteText(project, path, content, hash string) error {
	a.mu.Lock()
	client := a.client
	a.mu.Unlock()
	if client == nil {
		return fmt.Errorf("请先连接设备")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return client.WriteFS(ctx, project, path, content, hash)
}
