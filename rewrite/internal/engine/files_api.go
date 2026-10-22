package engine

import (
	"encoding/json"
	"net/http"
	"os"
	"path"
	"sort"
	"strings"
)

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

// handleFileList exposes only configured project roots. It is intentionally
// read-only in the first Files-panel slice.
func (s *Service) handleFileList(w http.ResponseWriter, r *http.Request) {
	projectID := r.URL.Query().Get("project")
	s.Mu.Lock()
	project, ok := s.Config.Projects[projectID]
	s.Mu.Unlock()
	if !ok {
		s.reply(w, r, 404, map[string]string{"error": "项目不存在"})
		return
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
	root, err := OpenSafeRoot(project.Path)
	if err != nil {
		s.reply(w, r, 400, map[string]string{"error": err.Error()})
		return
	}
	defer root.Close()
	name := "."
	if rel != "" {
		name = rel
	}
	dir, err := root.Open(name)
	if err != nil {
		s.reply(w, r, 400, map[string]string{"error": "目录不可读"})
		return
	}
	entries, err := dir.ReadDir(-1)
	dir.Close()
	if err != nil {
		s.reply(w, r, 400, map[string]string{"error": "目录不可读"})
		return
	}
	listing := FileListing{Path: rel, Parent: "", ReadOnly: !project.FileWrite, Entries: make([]FileEntry, 0, len(entries))}
	if rel != "" {
		parent := path.Dir(rel)
		if parent == "." {
			parent = ""
		}
		listing.Parent = parent
	}
	for _, entry := range entries {
		info, infoErr := entry.Info()
		if infoErr != nil {
			continue
		}
		child := entry.Name()
		if rel != "" {
			child = rel + "/" + child
		}
		listing.Entries = append(listing.Entries, FileEntry{
			Name: entry.Name(), Path: child, Dir: entry.IsDir(),
			Link: entry.Type()&os.ModeSymlink != 0, Size: info.Size(),
			Modified: float64(info.ModTime().UnixNano()) / 1e9, Mode: info.Mode().String(),
		})
	}
	sort.Slice(listing.Entries, func(i, j int) bool {
		if listing.Entries[i].Dir != listing.Entries[j].Dir {
			return listing.Entries[i].Dir
		}
		return strings.ToLower(listing.Entries[i].Name) < strings.ToLower(listing.Entries[j].Name)
	})
	if len(listing.Entries) > 2000 {
		listing.Entries = listing.Entries[:2000]
		listing.Truncated = true
	}
	s.reply(w, r, 200, listing)
}

type fileOpRequest struct {
	Project string `json:"project"`
	Op      string `json:"op"`
	Path    string `json:"path"`
	Name    string `json:"name"`
}

// handleFileOp is intentionally limited to mkdir/rename/delete. It requires the
// owner to opt a project into Files-panel writes; paired-device presence alone
// never grants delete/rename rights.
func (s *Service) handleFileOp(w http.ResponseWriter, r *http.Request, body []byte) {
	var req fileOpRequest
	if err := json.Unmarshal(body, &req); err != nil {
		s.reply(w, r, 400, map[string]string{"error": "请求格式无效"})
		return
	}
	s.Mu.Lock()
	project, ok := s.Config.Projects[req.Project]
	s.Mu.Unlock()
	if !ok {
		s.reply(w, r, 404, map[string]string{"error": "项目不存在"})
		return
	}
	if !project.FileWrite {
		s.reply(w, r, 403, map[string]string{"error": "该共享目录未开启文件写入"})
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
	switch req.Op {
	case "mkdir":
		if rel == "" {
			s.reply(w, r, 400, map[string]string{"error": "目录名不能为空"})
			return
		}
		if err := root.Mkdir(rel, 0700); err != nil {
			s.reply(w, r, 400, map[string]string{"error": err.Error()})
			return
		}
	case "rename":
		if rel == "" {
			s.reply(w, r, 400, map[string]string{"error": "不能重命名共享根"})
			return
		}
		if strings.ContainsAny(req.Name, `/\`) || req.Name == "" || req.Name == "." || req.Name == ".." {
			s.reply(w, r, 400, map[string]string{"error": "新名称无效"})
			return
		}
		target := path.Join(path.Dir(rel), req.Name)
		if err := root.Rename(rel, target); err != nil {
			s.reply(w, r, 400, map[string]string{"error": err.Error()})
			return
		}
	case "delete":
		if rel == "" {
			s.reply(w, r, 400, map[string]string{"error": "不能删除共享根"})
			return
		}
		if err := root.RemoveAll(rel); err != nil {
			s.reply(w, r, 400, map[string]string{"error": err.Error()})
			return
		}
	default:
		s.reply(w, r, 400, map[string]string{"error": "不支持的文件操作"})
		return
	}
	s.reply(w, r, 200, map[string]any{"ok": true, "path": rel})
}
