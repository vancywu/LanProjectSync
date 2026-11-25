package app

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"lanprojectsync/internal/engine"
)

type QuickSyncPlan struct {
	CopyFiles int      `json:"copy_files"`
	CopyBytes int64    `json:"copy_bytes"`
	Deletes   []string `json:"deletes"`
}

const maxQuickSyncFiles = 100000

func remoteTree(client *engine.Client, project, rel string, out map[string]engine.FileEntry) error {
	rel = strings.Trim(strings.ReplaceAll(rel, "\\", "/"), "/")
	listCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	route := "/fs/list?project=" + url.QueryEscape(project) + "&path=" + url.QueryEscape(rel)
	var listing engine.FileListing
	err := client.Call(listCtx, "GET", route, nil, &listing, "")
	cancel()
	if err != nil {
		return err
	}
	if listing.Truncated {
		return fmt.Errorf("远端目录 %q 条目过多（已截断），请改用项目同步", rel)
	}
	for _, entry := range listing.Entries {
		if entry.Link || engine.InternalPath(entry.Name) {
			continue
		}
		if err := validBaseName(entry.Name); err != nil {
			return fmt.Errorf("对端返回了无法安全同步的名称 %q：%w", entry.Name, err)
		}
		child := path.Join(rel, entry.Name)
		if entry.Dir {
			if err := remoteTree(client, project, child, out); err != nil {
				return err
			}
			continue
		}
		out[child] = entry
		if len(out) > maxQuickSyncFiles {
			return fmt.Errorf("快速同步单次超过 %d 个文件，请缩小目录", maxQuickSyncFiles)
		}
	}
	return nil
}

func localTree(root string, out map[string]engine.FileEntry) error {
	return filepath.WalkDir(root, func(itemPath string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if itemPath == root || entry.Type()&os.ModeSymlink != 0 {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, itemPath)
		if err != nil {
			return err
		}
		out[filepath.ToSlash(rel)] = engine.FileEntry{Name: entry.Name(), Dir: entry.IsDir(), Size: info.Size()}
		if len(out) > maxQuickSyncFiles {
			return fmt.Errorf("快速同步单次超过 %d 个文件，请缩小目录", maxQuickSyncFiles)
		}
		return nil
	})
}

func countTreeFiles(entries map[string]engine.FileEntry) int {
	count := 0
	for _, entry := range entries {
		if !entry.Dir {
			count++
		}
	}
	return count
}

func topLevelNames(entries map[string]engine.FileEntry) map[string]bool {
	names := map[string]bool{}
	for rel := range entries {
		if i := strings.IndexByte(rel, '/'); i >= 0 {
			names[rel[:i]] = true
		} else {
			names[rel] = true
		}
	}
	return names
}

func sortedNames(set map[string]bool) []string {
	out := make([]string, 0, len(set))
	for name := range set {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

func (a *App) QuickSyncPreview(project, localPath, remotePath, direction string, mirror bool) (QuickSyncPlan, error) {
	a.mu.Lock()
	client := a.client
	a.mu.Unlock()
	if client == nil {
		return QuickSyncPlan{}, fmt.Errorf("请先连接设备")
	}
	if direction != "push" && direction != "pull" {
		return QuickSyncPlan{}, fmt.Errorf("同步方向无效")
	}
	if a.overlapsData(localPath) || internalLocalPath(localPath) || (direction != "push" && protectedLocalPath(localPath)) {
		return QuickSyncPlan{}, fmt.Errorf("不能向系统目录或用户目录同步")
	}
	local := map[string]engine.FileEntry{}
	if err := localTree(localPath, local); err != nil {
		return QuickSyncPlan{}, err
	}
	remote := map[string]engine.FileEntry{}
	if err := remoteTree(client, project, remotePath, remote); err != nil {
		return QuickSyncPlan{}, err
	}
	plan := QuickSyncPlan{}
	localNames := topLevelNames(local)
	remoteNames := topLevelNames(remote)
	if direction == "push" {
		for _, entry := range local {
			if entry.Dir {
				continue
			}
			plan.CopyFiles++
			plan.CopyBytes += entry.Size
		}
		if mirror {
			for name := range remoteNames {
				if !localNames[name] {
					plan.Deletes = append(plan.Deletes, name)
				}
			}
		}
	} else {
		for _, entry := range remote {
			if entry.Dir {
				continue
			}
			plan.CopyFiles++
			plan.CopyBytes += entry.Size
		}
		if mirror {
			for name := range localNames {
				if !remoteNames[name] {
					plan.Deletes = append(plan.Deletes, name)
				}
			}
		}
	}
	return plan, nil
}

func (a *App) QuickSync(project, localPath, remotePath, direction string, mirror bool) error {
	a.mu.Lock()
	client := a.client
	a.mu.Unlock()
	if client == nil {
		return fmt.Errorf("请先连接设备")
	}
	if direction != "push" && direction != "pull" {
		return fmt.Errorf("同步方向无效")
	}
	if a.overlapsData(localPath) || internalLocalPath(localPath) || (direction != "push" && protectedLocalPath(localPath)) {
		return fmt.Errorf("不能向系统目录或用户目录同步")
	}
	local := map[string]engine.FileEntry{}
	if err := localTree(localPath, local); err != nil {
		return err
	}
	remote := map[string]engine.FileEntry{}
	if err := remoteTree(client, project, remotePath, remote); err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// The transfer counter counts files that will actually be copied. The tree
	// maps also contain directories, and on a pull the local tree contains
	// files this run does not download; using len(local) as the denominator
	// left a completed quick sync stuck just below 100% (typically 99%).
	total := countTreeFiles(local)
	if direction != "push" {
		total = countTreeFiles(remote)
	}
	a.setFileTransfer("快速同步", localPath, 0, total, 0, cancel)
	defer a.clearFileTransfer()
	done := 0
	var bytes int64
	copyFile := func(rel string, size int64, upload bool) error {
		a.setFileTransfer("快速同步", rel, done, total, bytes)
		var err error
		if upload {
			fileCtx, fileCancel := context.WithTimeout(ctx, time.Hour)
			_, err = client.UploadFS(fileCtx, project, joinRemote(remotePath, rel), filepath.Join(localPath, filepath.FromSlash(rel)), true, a.setFileTransferBytes)
			fileCancel()
		} else {
			fileCtx, fileCancel := context.WithTimeout(ctx, time.Hour)
			_, err = client.DownloadFS(fileCtx, project, joinRemote(remotePath, rel), filepath.Join(localPath, filepath.FromSlash(rel)), true, a.setFileTransferBytes)
			fileCancel()
		}
		if err != nil {
			return err
		}
		done++
		bytes += size
		a.setFileTransfer("快速同步", rel, done, total, bytes)
		return nil
	}
	if direction == "push" {
		localNames := topLevelNames(local)
		remoteNames := topLevelNames(remote)
		for rel, entry := range local {
			if entry.Dir {
				continue
			}
			parent := path.Dir(rel)
			if parent != "." {
				if err := a.ensureRemoteDir(client, project, joinRemote(remotePath, parent)); err != nil {
					return err
				}
			}
			if err := copyFile(rel, entry.Size, true); err != nil {
				return err
			}
		}
		if mirror {
			for _, name := range sortedNames(remoteNames) {
				if localNames[name] {
					continue
				}
				if err := validBaseName(name); err != nil || engine.InternalPath(name) {
					continue
				}
				var reply map[string]any
				opCtx, opCancel := context.WithTimeout(context.Background(), 20*time.Second)
				err := client.Call(opCtx, "POST", "/fs/op", map[string]string{
					"project": project, "op": "delete", "path": joinRemote(remotePath, name),
				}, &reply, "")
				opCancel()
				if err != nil {
					return err
				}
			}
		}
		return nil
	}
	localNames := topLevelNames(local)
	remoteNames := topLevelNames(remote)
	for rel, entry := range remote {
		if entry.Dir {
			continue
		}
		target := filepath.Join(localPath, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
			return err
		}
		if err := copyFile(rel, entry.Size, false); err != nil {
			return err
		}
	}
	if mirror {
		for _, name := range sortedNames(localNames) {
			if remoteNames[name] {
				continue
			}
			if err := validBaseName(name); err != nil || engine.InternalPath(name) {
				return fmt.Errorf("本地包含无法安全清理的名称 %q", name)
			}
			target, err := containedJoin(localPath, name)
			if err != nil {
				return err
			}
			if err := recycleLocalPath(target); err != nil {
				return err
			}
		}
	}
	return nil
}
