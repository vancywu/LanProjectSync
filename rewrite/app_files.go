package main

import (
	"context"
	"fmt"
	"net/url"
	"os"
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
	a.mu.Lock()
	projects := make([]engine.Project, 0, len(a.cfg.Projects))
	for _, project := range a.cfg.Projects {
		projects = append(projects, project)
	}
	a.mu.Unlock()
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
	entries, err := os.ReadDir(abs)
	if err != nil {
		return nil, err
	}
	listing := &FileListing{Path: abs, Parent: localParent(abs), Entries: make([]FileEntry, 0, len(entries))}
	for _, entry := range entries {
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

func localParent(path string) string {
	clean := filepath.Clean(path)
	parent := filepath.Dir(clean)
	if strings.EqualFold(parent, clean) {
		return ""
	}
	return parent
}

func sortFileEntries(entries []FileEntry) {
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].Dir != entries[j].Dir {
			return entries[i].Dir
		}
		return strings.ToLower(entries[i].Name) < strings.ToLower(entries[j].Name)
	})
}
