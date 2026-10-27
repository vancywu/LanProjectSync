package assistant

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const maxWorkspaces = 50

type workspaceFile struct {
	Workspaces []Workspace `json:"workspaces"`
}

func cleanWorkspaceName(name, path string) string {
	name = strings.TrimSpace(strings.Join(strings.Fields(name), " "))
	if name == "" {
		name = filepath.Base(filepath.Clean(path))
	}
	if name == "" || name == "." || name == string(filepath.Separator) {
		name = filepath.Clean(path)
	}
	if r := []rune(name); len(r) > 60 {
		name = string(r[:60])
	}
	return name
}

func normalizeWorkspace(ws *Workspace) bool {
	if ws == nil || !validID(ws.ID) {
		return false
	}
	ws.Path = filepath.Clean(strings.TrimSpace(ws.Path))
	if ws.Path == "." || !filepath.IsAbs(ws.Path) {
		return false
	}
	ws.Name = cleanWorkspaceName(ws.Name, ws.Path)
	if ws.Created == 0 {
		ws.Created = now()
	}
	if ws.Updated == 0 {
		ws.Updated = ws.Created
	}
	return true
}

func (s *Store) LoadWorkspaces() ([]Workspace, error) {
	raw, err := readLimited(s.path("workspaces.json"), 512*1024)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var file workspaceFile
	if err := json.Unmarshal(raw, &file); err != nil {
		quarantine(s.path("workspaces.json"))
		return nil, fmt.Errorf("工作区配置损坏，已忽略：%w", err)
	}
	seenID := map[string]bool{}
	seenPath := map[string]bool{}
	out := make([]Workspace, 0, len(file.Workspaces))
	for _, ws := range file.Workspaces {
		if !normalizeWorkspace(&ws) || seenID[ws.ID] || seenPath[strings.ToLower(ws.Path)] {
			continue
		}
		seenID[ws.ID] = true
		seenPath[strings.ToLower(ws.Path)] = true
		out = append(out, ws)
		if len(out) >= maxWorkspaces {
			break
		}
	}
	return out, nil
}

func (s *Store) SaveWorkspaces(workspaces []Workspace) error {
	seenID := map[string]bool{}
	seenPath := map[string]bool{}
	out := make([]Workspace, 0, len(workspaces))
	for _, ws := range workspaces {
		if !normalizeWorkspace(&ws) || seenID[ws.ID] || seenPath[strings.ToLower(ws.Path)] {
			continue
		}
		seenID[ws.ID] = true
		seenPath[strings.ToLower(ws.Path)] = true
		out = append(out, ws)
		if len(out) >= maxWorkspaces {
			break
		}
	}
	raw, err := json.MarshalIndent(workspaceFile{Workspaces: out}, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(s.path("workspaces.json"), raw)
}

func validateWorkspacePath(path string) (string, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return "", errors.New("请选择工作区目录")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("工作区路径无效：%w", err)
	}
	abs = filepath.Clean(abs)
	info, err := os.Stat(abs)
	if err != nil {
		return "", fmt.Errorf("工作区目录不存在：%w", err)
	}
	if !info.IsDir() {
		return "", errors.New("工作区路径不是文件夹")
	}
	return abs, nil
}

func workspaceByID(workspaces []Workspace, id string) *Workspace {
	for i := range workspaces {
		if workspaces[i].ID == id {
			return &workspaces[i]
		}
	}
	return nil
}

func workspaceByPath(workspaces []Workspace, path string) *Workspace {
	clean := filepath.Clean(path)
	for i := range workspaces {
		if strings.EqualFold(filepath.Clean(workspaces[i].Path), clean) {
			return &workspaces[i]
		}
	}
	return nil
}
