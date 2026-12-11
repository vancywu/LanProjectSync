package app

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"lanprojectsync/internal/engine"
)

type FolderFile struct {
	Size     int64   `json:"size"`
	Modified float64 `json:"modified"`
}

type FolderCheckpoint struct {
	Source         FolderFile `json:"source"`
	TargetModified *float64   `json:"target_modified,omitempty"`
}

type FolderTransfer struct {
	Project   string                      `json:"project"`
	Remote    string                      `json:"remote"`
	Local     string                      `json:"local"`
	Upload    bool                        `json:"upload"`
	Overwrite bool                        `json:"overwrite"`
	Move      bool                        `json:"move"`
	Completed map[string]FolderCheckpoint `json:"completed"`
}

type FolderTransferResult struct {
	Completed map[string]FolderCheckpoint `json:"completed,omitempty"`
	Error     string                      `json:"error,omitempty"`
}

type uploadCandidate struct {
	remote  string
	local   string
	size    int64
	modTime int64
	dir     bool
}

func (c uploadCandidate) stamp() FolderFile {
	return FolderFile{Size: c.size, Modified: float64(c.modTime) / 1e9}
}

type downloadCandidate struct {
	remote string
	local  string
	stamp  FolderFile
}

func (a *App) TransferFolder(req FolderTransfer) FolderTransferResult {
	if req.Completed == nil {
		req.Completed = map[string]FolderCheckpoint{}
	}
	if _, err := a.transferFolder(req); err != nil {
		return FolderTransferResult{Completed: req.Completed, Error: err.Error()}
	}
	return FolderTransferResult{}
}

func (a *App) transferFolder(req FolderTransfer) (int, error) {
	a.mu.Lock()
	client := a.client
	a.mu.Unlock()
	if client == nil {
		return 0, fmt.Errorf("请先连接设备")
	}
	if req.Completed == nil {
		req.Completed = map[string]FolderCheckpoint{}
	}
	if req.Move {
		clear(req.Completed)
	}
	local, err := filepath.Abs(req.Local)
	if err != nil {
		return 0, err
	}
	remote := strings.Trim(strings.ReplaceAll(req.Remote, "\\", "/"), "/")
	if req.Upload {
		if internalLocalPath(local) || a.overlapsData(local) {
			return 0, fmt.Errorf("内部目录不可传输")
		}
		ctx, finish, err := a.beginFileTransfer("上传", filepath.Base(local))
		if err != nil {
			return 0, err
		}
		defer finish()
		if err := engine.ValidateRoot(local); err != nil {
			return 0, err
		}
		return a.uploadDirectory(ctx, client, req, local, joinRemote(remote, filepath.Base(local)))
	}
	if req.Move && (remote == "" || !client.Info.Capabilities["files_safe_move"]) {
		return 0, fmt.Errorf("请选择非共享根目录，并升级对端软件后再移动")
	}
	target := filepath.Join(local, path.Base(remote))
	if internalLocalPath(target) || a.overlapsData(target) {
		return 0, fmt.Errorf("不能写入内部目录")
	}
	ctx, finish, err := a.beginFileTransfer("下载", path.Base(remote))
	if err != nil {
		return 0, err
	}
	defer finish()
	return a.downloadDirectory(ctx, client, req, remote, target)
}

func addFolderPath(paths map[string]string, name string) error {
	key := strings.ToLower(name)
	if previous, exists := paths[key]; exists {
		return fmt.Errorf("目标名称冲突：%s 与 %s", previous, name)
	}
	paths[key] = name
	return nil
}

func uploadTree(ctx context.Context, root, target string, move bool) ([]uploadCandidate, error) {
	var candidates []uploadCandidate
	paths := map[string]string{}
	files := 0
	err := filepath.WalkDir(root, func(name string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if isLocalFileLink(info) || (name != root && engine.InternalPath(entry.Name())) {
			if move {
				return fmt.Errorf("目录含有无法移动的条目：%s", name)
			}
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if name == root && !entry.IsDir() {
			return fmt.Errorf("请选择目录")
		}
		if !entry.IsDir() {
			files++
			if files > 50000 {
				return fmt.Errorf("单次目录上传超过 50000 个文件")
			}
		}
		rel, err := filepath.Rel(root, name)
		if err != nil {
			return err
		}
		candidate := uploadCandidate{remote: joinRemote(target, filepath.ToSlash(rel)), local: name, dir: entry.IsDir()}
		if err := addFolderPath(paths, candidate.remote); err != nil {
			return err
		}
		if !candidate.dir {
			candidate.size = info.Size()
			candidate.modTime = info.ModTime().UnixNano()
		}
		candidates = append(candidates, candidate)
		return nil
	})
	return candidates, err
}

func remoteFolderStamps(ctx context.Context, client *engine.Client, project, folder string) map[string]FolderFile {
	files := map[string]FolderFile{}
	for offset := 0; ; {
		listCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		page, err := client.ListFS(listCtx, project, folder, offset)
		cancel()
		if err != nil {
			return files
		}
		for _, entry := range page.Entries {
			if !entry.Dir && !entry.Link {
				files[entry.Path] = FolderFile{Size: entry.Size, Modified: entry.Modified}
			}
		}
		if page.NextOffset <= offset {
			return files
		}
		offset = page.NextOffset
	}
}

func (a *App) uploadDirectory(ctx context.Context, client *engine.Client, req FolderTransfer, source, target string) (int, error) {
	candidates, err := uploadTree(ctx, source, target, req.Move)
	if err != nil {
		return 0, err
	}
	pending := make([]uploadCandidate, 0, len(candidates))
	targetFiles := map[string]map[string]FolderFile{}
	count, total := 0, 0
	for _, candidate := range candidates {
		if !candidate.dir {
			total++
			if checkpoint, ok := req.Completed[candidate.remote]; ok && checkpoint.TargetModified != nil && checkpoint.Source == candidate.stamp() {
				parent := path.Dir(candidate.remote)
				stamps, found := targetFiles[parent]
				if !found {
					stamps = remoteFolderStamps(ctx, client, req.Project, parent)
					targetFiles[parent] = stamps
				}
				if stamp, exists := stamps[candidate.remote]; exists && stamp.Size == checkpoint.Source.Size && stamp.Modified == *checkpoint.TargetModified {
					count++
					continue
				}
			}
		}
		pending = append(pending, candidate)
	}
	a.setFileTransfer("上传", filepath.Base(source), count, total, 0)
	maxFiles, maxPayload, maxFile := engine.FileBatchLimits()
	batch := client.Info.Capabilities["files_batch"]
	var bytes int64
	var group []engine.FileBatchSource
	var groupBytes int64
	flush := func() error {
		if len(group) == 0 {
			return nil
		}
		current := group[0].Path
		var wire int64
		result, err := client.BatchUploadFS(ctx, req.Project, group, req.Overwrite, func(n int64) {
			wire += n
			a.setFileTransfer("上传", current, count, total, bytes+wire)
		})
		completed := 0
		for _, item := range group {
			if completed == result.Files {
				break
			}
			if !item.Dir {
				checkpoint := FolderCheckpoint{Source: FolderFile{Size: item.Size, Modified: float64(item.ModTime) / 1e9}}
				if completed < len(result.Modified) {
					checkpoint.TargetModified = &result.Modified[completed]
				}
				req.Completed[item.Path] = checkpoint
				completed++
			}
		}
		count += result.Files
		bytes += result.Bytes
		group, groupBytes = nil, 0
		a.setFileTransfer("上传", current, count, total, bytes)
		return err
	}
	if batch {
		for _, candidate := range pending {
			if !candidate.dir && candidate.size > maxFile {
				continue
			}
			if len(group) >= maxFiles || (!candidate.dir && groupBytes+candidate.size > maxPayload) {
				if err := flush(); err != nil {
					return count, err
				}
			}
			group = append(group, engine.FileBatchSource{
				Path: candidate.remote, LocalPath: candidate.local, Size: candidate.size,
				ModTime: candidate.modTime, Dir: candidate.dir,
			})
			groupBytes += candidate.size
		}
		if err := flush(); err != nil {
			return count, err
		}
	}
	for _, candidate := range pending {
		if candidate.dir {
			if !batch {
				if err := ensureRemoteDir(ctx, client, req.Project, candidate.remote); err != nil {
					return count, err
				}
			}
			continue
		}
		if batch && candidate.size <= maxFile {
			continue
		}
		ctxFile, cancel := context.WithTimeout(ctx, time.Hour)
		written, err := client.UploadFS(ctxFile, req.Project, candidate.remote, candidate.local, req.Overwrite, a.setFileTransferBytes)
		cancel()
		if err != nil {
			return count, err
		}
		req.Completed[candidate.remote] = FolderCheckpoint{Source: candidate.stamp(), TargetModified: written.Modified}
		count++
		bytes += written.Size
		a.setFileTransfer("上传", candidate.remote, count, total, bytes)
	}
	if req.Move {
		current, err := uploadTree(ctx, source, target, true)
		if err != nil {
			return count, err
		}
		if !slices.Equal(candidates, current) {
			return count, fmt.Errorf("上传期间源目录已变化，源目录已保留")
		}
		if err := ctx.Err(); err != nil {
			return count, err
		}
		return count, a.LocalDelete(source)
	}
	return count, nil
}

func downloadTree(ctx context.Context, client *engine.Client, project, source string, move bool) ([]downloadCandidate, []string, error) {
	var files []downloadCandidate
	dirs := []string{""}
	paths := map[string]string{}
	var walk func(rel, localRel string) error
	walk = func(rel, localRel string) error {
		for offset := 0; ; {
			listCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
			listing, err := client.ListFS(listCtx, project, rel, offset)
			cancel()
			if err != nil {
				return err
			}
			if move && listing.Skipped > 0 {
				return fmt.Errorf("目录含有无法移动的条目：%s", rel)
			}
			if move && listing.ReadOnly {
				return fmt.Errorf("对端项目为只读，无法剪切目录")
			}
			for _, entry := range listing.Entries {
				if entry.Link || engine.InternalPath(entry.Name) {
					if move {
						return fmt.Errorf("目录含有无法移动的条目：%s", entry.Path)
					}
					continue
				}
				if err := validBaseName(entry.Name); err != nil {
					return fmt.Errorf("对端返回了无法保存的名称 %q：%w", entry.Name, err)
				}
				child := path.Join(localRel, entry.Name)
				if err := addFolderPath(paths, child); err != nil {
					return err
				}
				if entry.Dir {
					dirs = append(dirs, child)
					if err := walk(entry.Path, child); err != nil {
						return err
					}
					continue
				}
				if len(files) >= 50000 {
					return fmt.Errorf("单次目录下载超过 50000 个文件")
				}
				files = append(files, downloadCandidate{remote: entry.Path, local: child, stamp: FolderFile{Size: entry.Size, Modified: entry.Modified}})
			}
			if !listing.Truncated {
				return nil
			}
			if listing.NextOffset <= offset {
				return fmt.Errorf("对端只提供目录 %q 的前 2000 项，请升级对端或使用项目同步", rel)
			}
			offset = listing.NextOffset
		}
	}
	err := walk(source, "")
	return files, dirs, err
}

func containedJoin(root, rel string) (string, error) {
	target := filepath.Join(root, filepath.FromSlash(rel))
	check, err := filepath.Rel(root, target)
	if err != nil || check == ".." || strings.HasPrefix(check, ".."+string(os.PathSeparator)) {
		return "", fmt.Errorf("目标路径越界：%s", rel)
	}
	return target, nil
}

func (a *App) downloadDirectory(ctx context.Context, client *engine.Client, req FolderTransfer, source, target string) (int, error) {
	files, dirs, err := downloadTree(ctx, client, req.Project, source, req.Move)
	if err != nil {
		return 0, err
	}
	if err := os.MkdirAll(target, 0700); err != nil {
		return 0, err
	}
	root, err := engine.OpenSafeRoot(target)
	if err != nil {
		return 0, err
	}
	defer root.Close()
	for _, dir := range dirs[1:] {
		localDir, err := engine.RootSafe(root, dir)
		if err != nil {
			return 0, err
		}
		if err := root.MkdirAll(localDir, 0700); err != nil {
			return 0, err
		}
	}
	pending := make([]downloadCandidate, 0, len(files))
	count := 0
	for _, file := range files {
		if checkpoint, ok := req.Completed[file.remote]; ok && checkpoint.TargetModified != nil && checkpoint.Source == file.stamp {
			localFile := filepath.Join(target, filepath.FromSlash(file.local))
			if info, err := os.Lstat(localFile); err == nil && info.Mode().IsRegular() && !isLocalFileLink(info) &&
				info.Size() == checkpoint.Source.Size && float64(info.ModTime().UnixNano())/1e9 == *checkpoint.TargetModified {
				count++
				continue
			}
		}
		pending = append(pending, file)
	}
	a.setFileTransfer("下载", path.Base(source), count, len(files), 0)
	maxFiles, maxPayload, maxFile := engine.FileBatchLimits()
	batch := client.Info.Capabilities["files_batch"]
	var bytes int64
	var group []engine.FileBatchTarget
	var groupFiles []downloadCandidate
	var groupBytes int64
	flush := func() error {
		if len(group) == 0 {
			return nil
		}
		current := group[0].RemotePath
		var wire int64
		result, err := client.BatchDownloadFS(ctx, req.Project, target, group, req.Overwrite, func(n int64) {
			wire += n
			a.setFileTransfer("下载", current, count, len(files), bytes+wire)
		})
		for i, item := range groupFiles[:result.Files] {
			req.Completed[item.remote] = FolderCheckpoint{Source: item.stamp, TargetModified: &result.Modified[i]}
		}
		count += result.Files
		bytes += result.Bytes
		group, groupFiles, groupBytes = nil, nil, 0
		a.setFileTransfer("下载", current, count, len(files), bytes)
		return err
	}
	if batch {
		for _, file := range pending {
			if file.stamp.Size > maxFile {
				continue
			}
			if len(group) >= maxFiles || groupBytes+file.stamp.Size > maxPayload {
				if err := flush(); err != nil {
					return count, err
				}
			}
			group = append(group, engine.FileBatchTarget{RemotePath: file.remote, LocalName: file.local})
			groupFiles = append(groupFiles, file)
			groupBytes += file.stamp.Size
		}
		if err := flush(); err != nil {
			return count, err
		}
	}
	for _, file := range pending {
		if batch && file.stamp.Size <= maxFile {
			continue
		}
		localFile, err := containedJoin(target, file.local)
		if err != nil {
			return count, err
		}
		ctxFile, cancel := context.WithTimeout(ctx, time.Hour)
		written, err := client.DownloadFS(ctxFile, req.Project, file.remote, localFile, req.Overwrite, false, a.setFileTransferBytes)
		cancel()
		if err != nil {
			return count, err
		}
		req.Completed[file.remote] = FolderCheckpoint{Source: file.stamp, TargetModified: written.Modified}
		count++
		bytes += written.Size
		a.setFileTransfer("下载", file.remote, count, len(files), bytes)
	}
	if req.Move {
		current, currentDirs, err := downloadTree(ctx, client, req.Project, source, true)
		if err != nil {
			return count, err
		}
		if !slices.Equal(files, current) || !slices.Equal(dirs, currentDirs) {
			return count, fmt.Errorf("下载期间源目录已变化，源目录已保留")
		}
		deleteCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		return count, client.Call(deleteCtx, "POST", "/fs/op", map[string]string{"project": req.Project, "op": "delete", "path": source}, nil, "")
	}
	return count, nil
}
