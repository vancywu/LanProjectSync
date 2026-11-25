package app

import (
	"context"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"lanprojectsync/internal/engine"
)

type uploadCandidate struct {
	remote  string
	local   string
	size    int64
	modTime int64
	dir     bool
}

type downloadCandidate struct {
	remote string
	local  string
	size   int64
}

// uploadDirectory uses the file-workspace packet endpoint when available. The
// packet carries a self-describing manifest, so the receiver can create the
// directory tree and atomically commit each file without one HTTP request per
// file. Files larger than the batch per-file limit continue through UploadFS.
func (a *App) uploadDirectory(client *engine.Client, project, targetRoot, clean string, overwrite bool, ctx context.Context) (int, error) {
	candidates := []uploadCandidate{{remote: targetRoot, dir: true}}
	total := 0
	err := filepath.WalkDir(clean, func(itemPath string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if itemPath == clean {
			return nil
		}
		if entry.Type()&os.ModeSymlink != 0 {
			return nil
		}
		if engine.InternalPath(entry.Name()) {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(clean, itemPath)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		remoteRel := joinRemote(targetRoot, rel)
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if entry.IsDir() {
			candidates = append(candidates, uploadCandidate{remote: remoteRel, dir: true})
			return nil
		}
		if total >= 50000 {
			return fmt.Errorf("单次目录上传超过 50000 个文件")
		}
		total++
		candidates = append(candidates, uploadCandidate{
			remote: remoteRel, local: itemPath, size: info.Size(), modTime: info.ModTime().UnixNano(),
		})
		return nil
	})
	if err != nil {
		return 0, err
	}
	a.setFileTransfer("上传", filepath.Base(clean), 0, total, 0)
	defer a.clearFileTransfer()
	maxFiles, maxPayload, maxFile := engine.FileBatchLimits()
	batch := client.Info.Capabilities["files_batch"]
	count := 0
	var bytes int64
	var group []engine.FileBatchSource
	groupBytes := int64(0)
	flush := func() error {
		if len(group) == 0 {
			return nil
		}
		current := group[0].Path
		var wire int64
		result, err := client.BatchUploadFS(ctx, project, group, overwrite, func(n int64) {
			wire += n
			a.setFileTransfer("上传", current, count, total, bytes+wire)
		})
		if err != nil {
			return err
		}
		count += result.Files
		bytes += result.Bytes
		group = nil
		groupBytes = 0
		a.setFileTransfer("上传", current, count, total, bytes)
		return nil
	}
	if batch {
		for _, candidate := range candidates {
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
			if !candidate.dir {
				groupBytes += candidate.size
			}
		}
		if err := flush(); err != nil {
			return count, err
		}
	}
	for _, candidate := range candidates {
		if candidate.dir {
			if !batch {
				if err := a.ensureRemoteDir(client, project, candidate.remote); err != nil {
					return count, err
				}
			}
			continue
		}
		if batch && candidate.size <= maxFile {
			continue
		}
		if err := a.ensureRemoteDir(client, project, path.Dir(candidate.remote)); err != nil {
			return count, err
		}
		ctxFile, cancelFile := context.WithTimeout(ctx, time.Hour)
		_, err := client.UploadFS(ctxFile, project, candidate.remote, candidate.local, overwrite, a.setFileTransferBytes)
		cancelFile()
		if err != nil {
			return count, err
		}
		count++
		bytes += candidate.size
		a.setFileTransfer("上传", strings.TrimPrefix(candidate.remote, targetRoot+"/"), count, total, bytes)
	}
	return count, nil
}

// containedJoin resolves a slash-separated relative path below root and refuses
// any result that escapes it. The remote listing is untrusted input.
func containedJoin(root, rel string) (string, error) {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	target := filepath.Join(absRoot, filepath.FromSlash(rel))
	check, err := filepath.Rel(absRoot, target)
	if err != nil || check == ".." || strings.HasPrefix(check, ".."+string(os.PathSeparator)) {
		return "", fmt.Errorf("目标路径越界：%s", rel)
	}
	return target, nil
}

// downloadDirectory first builds the remote tree locally, then downloads small
// files in packets and falls back to one-file downloads for the large tail.
func (a *App) downloadDirectory(client *engine.Client, project, remotePath, targetRoot string, overwrite bool, ctx context.Context) (int, error) {
	var candidates []downloadCandidate
	total := 0
	var walk func(rel, localRel string) error
	walk = func(rel, localRel string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		listCtx, cancelList := context.WithTimeout(ctx, 20*time.Second)
		route := "/fs/list?project=" + url.QueryEscape(project) + "&path=" + url.QueryEscape(rel)
		var listing FileListing
		err := client.Call(listCtx, "GET", route, nil, &listing, "")
		cancelList()
		if err != nil {
			return err
		}
		if listing.Truncated {
			return fmt.Errorf("目录 %q 条目过多（已截断），请改用项目同步", rel)
		}
		for _, entry := range listing.Entries {
			if entry.Link || engine.InternalPath(entry.Name) {
				continue
			}
			if err := validBaseName(entry.Name); err != nil {
				return fmt.Errorf("对端返回了无法安全保存的名称 %q：%w", entry.Name, err)
			}
			nextLocal := path.Join(localRel, entry.Name)
			localTarget, err := containedJoin(targetRoot, nextLocal)
			if err != nil {
				return err
			}
			if entry.Dir {
				if err := os.MkdirAll(localTarget, 0700); err != nil {
					return err
				}
				if err := walk(entry.Path, nextLocal); err != nil {
					return err
				}
				continue
			}
			if total >= 50000 {
				return fmt.Errorf("单次目录下载超过 50000 个文件")
			}
			total++
			candidates = append(candidates, downloadCandidate{remote: entry.Path, local: nextLocal, size: entry.Size})
		}
		return nil
	}
	if err := walk(remotePath, ""); err != nil {
		return 0, err
	}
	a.setFileTransfer("下载", path.Base(remotePath), 0, total, 0)
	defer a.clearFileTransfer()
	maxFiles, maxPayload, maxFile := engine.FileBatchLimits()
	batch := client.Info.Capabilities["files_batch"]
	count := 0
	var bytes int64
	var group []engine.FileBatchTarget
	groupBytes := int64(0)
	flush := func() error {
		if len(group) == 0 {
			return nil
		}
		current := group[0].RemotePath
		var wire int64
		result, err := client.BatchDownloadFS(ctx, project, targetRoot, group, overwrite, func(n int64) {
			wire += n
			a.setFileTransfer("下载", current, count, total, bytes+wire)
		})
		if err != nil {
			return err
		}
		count += result.Files
		bytes += result.Bytes
		group = nil
		groupBytes = 0
		a.setFileTransfer("下载", current, count, total, bytes)
		return nil
	}
	if batch {
		for _, candidate := range candidates {
			if candidate.size > maxFile {
				continue
			}
			if len(group) >= maxFiles || groupBytes+candidate.size > maxPayload {
				if err := flush(); err != nil {
					return count, err
				}
			}
			group = append(group, engine.FileBatchTarget{RemotePath: candidate.remote, LocalName: candidate.local})
			groupBytes += candidate.size
		}
		if err := flush(); err != nil {
			return count, err
		}
	}
	for _, candidate := range candidates {
		if batch && candidate.size <= maxFile {
			continue
		}
		target, err := containedJoin(targetRoot, candidate.local)
		if err != nil {
			return count, err
		}
		ctxFile, cancelFile := context.WithTimeout(ctx, time.Hour)
		n, err := client.DownloadFS(ctxFile, project, candidate.remote, target, overwrite, a.setFileTransferBytes)
		cancelFile()
		if err != nil {
			return count, err
		}
		count++
		bytes += n
		a.setFileTransfer("下载", candidate.remote, count, total, bytes)
	}
	return count, nil
}
