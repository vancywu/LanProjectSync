package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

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

func (a *App) beginFileTransfer(op, current string) (context.Context, func(), error) {
	a.fileTransferMu.Lock()
	if a.fileTransfer.Active {
		a.fileTransferMu.Unlock()
		return nil, nil, fmt.Errorf("已有文件任务正在运行")
	}
	ctx, cancel := context.WithCancel(a.task)
	a.fileTransferCancel = cancel
	a.fileTransfer = FileTransfer{Active: true, Op: op, Current: current}
	a.fileProgressAt = time.Now()
	a.fileSpeedAt = a.fileProgressAt
	a.fileTransferMu.Unlock()
	a.changed()
	return ctx, func() {
		cancel()
		a.clearFileTransfer()
	}, nil
}

func (a *App) setFileTransfer(op, current string, done, total int, bytes int64) {
	a.fileTransferMu.Lock()
	a.fileTransfer = FileTransfer{Active: true, Op: op, Current: current, Done: done, Total: total, Bytes: bytes}
	a.fileProgressAt = time.Now()
	a.fileSpeedAt = time.Now()
	a.fileSpeedDone = 0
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

func (a *App) FileRoots() []FileRoot {
	roots := []FileRoot{}
	seen := map[string]bool{}
	add := func(root FileRoot) {
		key := localPathKey(root.Path)
		if root.Path == "" || seen[key] {
			return
		}
		seen[key] = true
		roots = append(roots, root)
	}
	for _, root := range platformFileRoots() {
		add(root)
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

func (a *App) LocalFiles(path string) (*engine.FileListing, error) {
	return a.FilePage("", path, 0)
}

func (a *App) RemoteFiles(project, path string) (*engine.FileListing, error) {
	if project == "" {
		return nil, fmt.Errorf("请选择对端项目")
	}
	return a.FilePage(project, path, 0)
}

func (a *App) FilePage(project, path string, offset int) (*engine.FileListing, error) {
	if project != "" {
		a.mu.Lock()
		client := a.client
		a.mu.Unlock()
		if client == nil {
			return nil, fmt.Errorf("请先连接设备")
		}
		ctx, cancel := context.WithTimeout(a.task, 20*time.Second)
		defer cancel()
		return client.ListFS(ctx, project, path, offset)
	}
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
	dir, err := os.Open(abs)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	listing, err := engine.ReadFilePage(dir, abs, abs, offset, false)
	if err != nil {
		return nil, err
	}
	listing.Parent = localParent(abs)
	return listing, nil
}

func canCreateInLocalDir(dir string) bool {
	clean := filepath.Clean(dir)
	if home, err := os.UserHomeDir(); err == nil && sameLocalPath(clean, home) {
		return true
	}
	return !protectedLocalPath(clean)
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
	if dstInfo, err := os.Lstat(target); err == nil {
		srcInfo, srcErr := os.Lstat(path)
		if srcErr != nil || !os.SameFile(srcInfo, dstInfo) {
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
	return a.transferFile(project, remotePath, localPath, true, overwrite, false)
}

func (a *App) DownloadFile(project, remotePath, localPath string, overwrite bool) (int64, error) {
	return a.transferFile(project, remotePath, localPath, false, overwrite, false)
}

func (a *App) MoveFile(project, remotePath, localPath string, upload, overwrite bool) error {
	_, err := a.transferFile(project, remotePath, localPath, upload, overwrite, true)
	return err
}

func (a *App) transferFile(project, remotePath, localPath string, upload, overwrite, move bool) (int64, error) {
	a.mu.Lock()
	client := a.client
	a.mu.Unlock()
	if client == nil {
		return 0, fmt.Errorf("请先连接设备")
	}
	op, name := "下载", path.Base(remotePath)
	if upload {
		op, name = "上传", filepath.Base(localPath)
	}
	ctx, finish, err := a.beginFileTransfer(op, name)
	if err != nil {
		return 0, err
	}
	defer finish()
	ctx, cancel := context.WithTimeout(ctx, time.Hour)
	defer cancel()
	var result engine.WriteResult
	if upload {
		var source os.FileInfo
		if move {
			if !filepath.IsAbs(localPath) || a.overlapsData(localPath) || internalLocalPath(localPath) || protectedLocalPath(localPath) {
				return 0, fmt.Errorf("此路径不可剪切")
			}
			source, err = os.Lstat(localPath)
			if err != nil {
				return 0, err
			}
			if !source.Mode().IsRegular() || isLocalFileLink(source) {
				return 0, fmt.Errorf("只能剪切普通文件")
			}
		}
		result, err = client.UploadFS(ctx, project, remotePath, localPath, overwrite, a.setFileTransferBytes)
		if err == nil && move {
			current, statErr := os.Lstat(localPath)
			if statErr != nil || !os.SameFile(source, current) || source.Size() != current.Size() || !source.ModTime().Equal(current.ModTime()) {
				return result.Size, fmt.Errorf("源文件已变化，已保留源路径")
			}
			if err := ctx.Err(); err != nil {
				return result.Size, err
			}
			err = a.LocalDelete(localPath)
		}
	} else {
		result, err = client.DownloadFS(ctx, project, remotePath, localPath, overwrite, move, a.setFileTransferBytes)
	}
	if err == nil {
		a.setFileTransfer(op, name, 1, 1, result.Size)
	}
	return result.Size, err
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

func ensureRemoteDir(ctx context.Context, client *engine.Client, project, remotePath string) error {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	var reply map[string]any
	return client.Call(ctx, "POST", "/fs/op", map[string]string{
		"project": project, "op": "mkdir", "path": remotePath,
	}, &reply, "")
}

func (a *App) UploadPath(project, remoteBase, localPath string, overwrite bool) (int, error) {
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
		if _, err := a.UploadFile(project, joinRemote(remoteBase, filepath.Base(clean)), clean, overwrite); err != nil {
			return 0, err
		}
		return 1, nil
	}
	return a.transferFolder(FolderTransfer{Project: project, Remote: remoteBase, Local: clean, Upload: true, Overwrite: overwrite})
}

func (a *App) DownloadPath(project, remotePath, localBase string, isDir, overwrite bool) (int, error) {
	remotePath = strings.Trim(strings.ReplaceAll(remotePath, "\\", "/"), "/")
	if !isDir {
		target := filepath.Join(localBase, path.Base(remotePath))
		if _, err := a.DownloadFile(project, remotePath, target, overwrite); err != nil {
			return 0, err
		}
		return 1, nil
	}
	return a.transferFolder(FolderTransfer{Project: project, Remote: remotePath, Local: localBase, Overwrite: overwrite})
}

func localParent(path string) string {
	clean := filepath.Clean(path)
	parent := filepath.Dir(clean)
	if parent == clean {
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

func copyLocalTree(ctx context.Context, src, dst string, move bool) error {
	source, err := engine.OpenSafeRoot(filepath.Dir(src))
	if err != nil {
		return err
	}
	defer source.Close()
	destination, err := engine.OpenSafeRoot(filepath.Dir(dst))
	if err != nil {
		return err
	}
	defer destination.Close()
	return engine.CopyWorkspaceTree(ctx, source, destination, filepath.Base(src), filepath.Base(dst), move)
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
	ctx, finish, err := a.beginFileTransfer("复制", filepath.Base(src))
	if err != nil {
		return err
	}
	defer finish()
	return copyLocalTree(ctx, src, dst, false)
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
	ctx, finish, err := a.beginFileTransfer("移动", filepath.Base(src))
	if err != nil {
		return err
	}
	defer finish()
	if err := ctx.Err(); err != nil {
		return err
	}
	err = os.Rename(src, dst)
	if err == nil {
		return nil
	}
	if !isCrossDeviceRenameError(err) {
		return err
	}
	if copyErr := copyLocalTree(ctx, src, dst, true); copyErr != nil {
		return copyErr
	}
	if err := ctx.Err(); err != nil {
		return err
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
	ctx, finish, err := a.beginFileTransfer("复制", path.Base(src))
	if err != nil {
		return err
	}
	defer finish()
	ctx, cancel := context.WithTimeout(ctx, time.Hour)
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
	ctx, finish, err := a.beginFileTransfer("移动", path.Base(src))
	if err != nil {
		return err
	}
	defer finish()
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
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
	op := "复制"
	if move {
		op = "移动"
	}
	ctx, finish, err := a.beginFileTransfer(op, path.Base(sourcePath))
	if err != nil {
		return err
	}
	defer finish()
	ctx, cancel := context.WithTimeout(ctx, time.Hour)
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
