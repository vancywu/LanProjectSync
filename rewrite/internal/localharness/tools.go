package localharness

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"lanprojectsync/internal/agentapi"
	"lanprojectsync/internal/engine"
	"lanprojectsync/internal/taijiweb"
)

const (
	maxReadLines    = 400
	defaultReadRows = 200
	maxReadBytes    = 64 << 10
	maxListEntries  = 200
	maxGlobResults  = 200
	maxGrepMatches  = 80
	maxGrepFileSize = 1 << 20
	maxUploadSize   = 8 << 20
)

type toolSpec struct {
	Type     string       `json:"type"`
	Function toolFunction `json:"function"`
}

type toolFunction struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters"`
}

type toolResult struct {
	Target      string
	Summary     string
	Output      string
	AttachFiles []taijiweb.File
}

func toolCatalog() []toolSpec {
	return []toolSpec{
		{
			Type: "function",
			Function: toolFunction{
				Name:        "read",
				Description: "读取当前项目内的文件内容。文本文件返回带行号内容；图片/文档或设置 upload=true 时，在当前模型支持的情况下通过文件上传通道直接传给模型读取。",
				Parameters: map[string]any{
					"type":     "object",
					"required": []string{"file_path"},
					"properties": map[string]any{
						"file_path": map[string]any{"type": "string", "description": "项目内相对路径"},
						"offset":    map[string]any{"type": "integer", "description": "起始行号（从 1 开始）"},
						"limit":     map[string]any{"type": "integer", "description": "最大读取行数（默认 200，上限 400）"},
						"upload":    map[string]any{"type": "boolean", "description": "设为 true 时尝试通过中转站文件上传接口直接上传给模型阅读"},
					},
				},
			},
		},
		{
			Type: "function",
			Function: toolFunction{
				Name:        "list_dir",
				Description: "列出当前项目指定目录下的子目录与文件（遵循项目排除规则）。",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"path": map[string]any{"type": "string", "description": "项目内目录相对路径，留空表示项目根目录"},
					},
				},
			},
		},
		{
			Type: "function",
			Function: toolFunction{
				Name:        "glob",
				Description: "按通配符模式搜索当前项目中的文件路径（支持 *、**、?）。",
				Parameters: map[string]any{
					"type":     "object",
					"required": []string{"pattern"},
					"properties": map[string]any{
						"pattern": map[string]any{"type": "string", "description": "匹配模式，如 **/*.go 或 src/*.ts"},
						"path":    map[string]any{"type": "string", "description": "限定搜索的项目内子目录"},
					},
				},
			},
		},
		{
			Type: "function",
			Function: toolFunction{
				Name:        "grep",
				Description: "在当前项目文本文件中搜索正则表达式或关键字，返回文件路径、行号与匹配行内容。",
				Parameters: map[string]any{
					"type":     "object",
					"required": []string{"pattern"},
					"properties": map[string]any{
						"pattern":          map[string]any{"type": "string", "description": "正则表达式或文本关键字"},
						"path":             map[string]any{"type": "string", "description": "限定搜索的文件或目录相对路径"},
						"glob":             map[string]any{"type": "string", "description": "文件名过滤模式，如 *.go"},
						"case_insensitive": map[string]any{"type": "boolean", "description": "是否忽略大小写"},
					},
				},
			},
		},
		{
			Type: "function",
			Function: toolFunction{
				Name:        "write",
				Description: "在当前项目内创建或覆盖文件（需桌面端单次确认）。",
				Parameters: map[string]any{
					"type":     "object",
					"required": []string{"file_path", "content"},
					"properties": map[string]any{
						"file_path": map[string]any{"type": "string", "description": "项目内相对路径"},
						"content":   map[string]any{"type": "string", "description": "完整文件内容"},
					},
				},
			},
		},
		{
			Type: "function",
			Function: toolFunction{
				Name:        "edit",
				Description: "对当前项目内已有文件执行精确文本替换（需桌面端单次确认）。",
				Parameters: map[string]any{
					"type":     "object",
					"required": []string{"file_path", "old_string", "new_string"},
					"properties": map[string]any{
						"file_path":   map[string]any{"type": "string", "description": "项目内相对路径"},
						"old_string":  map[string]any{"type": "string", "description": "待替换的原文片段"},
						"new_string":  map[string]any{"type": "string", "description": "替换后的文本"},
						"replace_all": map[string]any{"type": "boolean", "description": "是否替换全部匹配项"},
					},
				},
			},
		},
		{
			Type: "function",
			Function: toolFunction{
				Name:        "todo_write",
				Description: "更新当前会话的任务清单，向界面展示任务执行进度。",
				Parameters: map[string]any{
					"type":     "object",
					"required": []string{"todos"},
					"properties": map[string]any{
						"todos": map[string]any{
							"type": "array",
							"items": map[string]any{
								"type":     "object",
								"required": []string{"id", "content", "status"},
								"properties": map[string]any{
									"id":      map[string]any{"type": "string"},
									"content": map[string]any{"type": "string"},
									"status":  map[string]any{"type": "string", "enum": []string{"pending", "in_progress", "completed"}},
								},
							},
						},
					},
				},
			},
		},
		{
			Type: "function",
			Function: toolFunction{
				Name:        "gs_list_peers",
				Description: "查询已授权给 AI 接入的配对设备列表与在线状态。",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"online": map[string]any{"type": "boolean"},
						"cursor": map[string]any{"type": "integer"},
					},
				},
			},
		},
		{
			Type: "function",
			Function: toolFunction{
				Name:        "gs_list_projects",
				Description: "查询授权的本机与对端共享项目及映射关系。",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"peer_id": map[string]any{"type": "string"},
						"cursor":  map[string]any{"type": "integer"},
					},
				},
			},
		},
		{
			Type: "function",
			Function: toolFunction{
				Name:        "gs_list_remote_files",
				Description: "浏览已授权对端共享项目中的目录元数据。",
				Parameters: map[string]any{
					"type":     "object",
					"required": []string{"peer_id", "remote_project_id"},
					"properties": map[string]any{
						"peer_id":           map[string]any{"type": "string"},
						"remote_project_id": map[string]any{"type": "string"},
						"path":              map[string]any{"type": "string"},
						"cursor":            map[string]any{"type": "integer"},
					},
				},
			},
		},
		{
			Type: "function",
			Function: toolFunction{
				Name:        "gs_host_metrics",
				Description: "读取已授权设备的聚合主机指标（CPU、内存、磁盘、网络）。",
				Parameters: map[string]any{
					"type":       "object",
					"required":   []string{"peer_id"},
					"properties": map[string]any{"peer_id": map[string]any{"type": "string"}},
				},
			},
		},
		{
			Type: "function",
			Function: toolFunction{
				Name:        "gs_sync_preview",
				Description: "生成授权项目同步差异预览任务（需使用当前 local_project_id）。",
				Parameters: map[string]any{
					"type":     "object",
					"required": []string{"peer_id", "local_project_id", "remote_project_id", "direction"},
					"properties": map[string]any{
						"peer_id":           map[string]any{"type": "string"},
						"local_project_id":  map[string]any{"type": "string"},
						"remote_project_id": map[string]any{"type": "string"},
						"direction":         map[string]any{"type": "string", "enum": []string{"push", "pull"}},
						"selections":        map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
						"exclusions":        map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
						"mirror":            map[string]any{"type": "boolean"},
					},
				},
			},
		},
		{
			Type: "function",
			Function: toolFunction{
				Name:        "gs_sync_execute",
				Description: "提交已生成的同步预览（将触发展示与桌面/对端确认）。",
				Parameters: map[string]any{
					"type":     "object",
					"required": []string{"preview_id", "request_id"},
					"properties": map[string]any{
						"preview_id": map[string]any{"type": "string"},
						"request_id": map[string]any{"type": "string"},
					},
				},
			},
		},
		{
			Type: "function",
			Function: toolFunction{
				Name:        "gs_send",
				Description: "发送当前项目内的文件或目录到对端设备（需桌面与对端确认）。",
				Parameters: map[string]any{
					"type":     "object",
					"required": []string{"peer_id", "local_project_id", "path", "request_id"},
					"properties": map[string]any{
						"peer_id":          map[string]any{"type": "string"},
						"local_project_id": map[string]any{"type": "string"},
						"path":             map[string]any{"type": "string"},
						"request_id":       map[string]any{"type": "string"},
					},
				},
			},
		},
		{
			Type: "function",
			Function: toolFunction{
				Name:        "gs_job_status",
				Description: "查询同步/扫描/发送任务进度与结果。",
				Parameters: map[string]any{
					"type":     "object",
					"required": []string{"job_id"},
					"properties": map[string]any{
						"job_id": map[string]any{"type": "string"},
						"cursor": map[string]any{"type": "integer"},
					},
				},
			},
		},
		{
			Type: "function",
			Function: toolFunction{
				Name:        "gs_job_cancel",
				Description: "取消进行中的任务或作废预览。",
				Parameters: map[string]any{
					"type":       "object",
					"required":   []string{"job_id"},
					"properties": map[string]any{"job_id": map[string]any{"type": "string"}},
				},
			},
		},
	}
}

func (m *Manager) executeTool(ctx context.Context, workspace Workspace, capabilities taijiweb.Capabilities, name string, args json.RawMessage) (toolResult, error) {
	if workspace.Current != nil && !workspace.Current() {
		return toolResult{}, errors.New("项目配置已变更，请重新选择项目")
	}
	canonical := strings.TrimPrefix(name, generalStoreToolPrefix)
	switch canonical {
	case "read":
		return m.toolRead(ctx, workspace, capabilities, args)
	case "list_dir":
		return m.toolListDir(ctx, workspace, args)
	case "glob":
		return m.toolGlob(ctx, workspace, args)
	case "grep":
		return m.toolGrep(ctx, workspace, args)
	case "write":
		return m.toolWrite(ctx, workspace, args)
	case "edit":
		return m.toolEdit(ctx, workspace, args)
	case "todo_write":
		return m.toolTodoWrite(ctx, args)
	case "gs_list_peers", "gs_list_projects", "gs_list_remote_files", "gs_host_metrics",
		"gs_sync_preview", "gs_sync_execute", "gs_send", "gs_job_status", "gs_job_cancel":
		return m.toolMCP(ctx, workspace, canonical, args)
	default:
		return toolResult{}, fmt.Errorf("不支持的工具 %q", name)
	}
}

func (m *Manager) toolRead(ctx context.Context, workspace Workspace, capabilities taijiweb.Capabilities, raw json.RawMessage) (toolResult, error) {
	var input struct {
		FilePath string `json:"file_path"`
		Offset   int    `json:"offset"`
		Limit    int    `json:"limit"`
		Upload   bool   `json:"upload"`
	}
	if err := json.Unmarshal(raw, &input); err != nil || strings.TrimSpace(input.FilePath) == "" {
		return toolResult{}, errors.New("read 参数需要有效的 file_path")
	}
	rel, err := workspace.file(input.FilePath)
	if err != nil {
		return toolResult{}, err
	}
	m.setStatus(ctx, "读取 "+rel)

	root, err := os.OpenRoot(workspace.Root)
	if err != nil {
		return toolResult{}, err
	}
	defer root.Close()
	local, err := engine.RootSafe(root, rel)
	if err != nil {
		return toolResult{}, err
	}
	info, err := root.Stat(local)
	if err != nil {
		return toolResult{}, err
	}
	if info.IsDir() {
		return toolResult{}, errors.New("目标是一个目录，请改用 list_dir")
	}

	isUploadFormat, mimeType := detectUploadFileType(rel)
	if input.Upload || isUploadFormat {
		if info.Size() <= 0 || info.Size() > maxUploadSize {
			return toolResult{}, errors.New("上传读取的文件必须非空且不超过 8 MiB")
		}
		isImage := strings.HasPrefix(mimeType, "image/")
		canUpload := capabilities.AnyFile || (isImage && capabilities.ImageInput)
		if canUpload {
			data, err := readBoundedRootFile(root, local, maxUploadSize)
			if err != nil {
				return toolResult{}, err
			}
			if mimeType == "" {
				mimeType = http.DetectContentType(data)
			}
			encoded := "data:" + mimeType + ";base64," + base64.StdEncoding.EncodeToString(data)
			fileName := filepath.Base(rel)
			summary := fmt.Sprintf("已上传 %s (%d bytes) 供模型读取", fileName, len(data))
			return toolResult{
				Target:      rel,
				Summary:     summary,
				Output:      summary + "。请直接结合上传的附件内容进行分析与回答。",
				AttachFiles: []taijiweb.File{{Name: fileName, Data: encoded}},
			}, nil
		}
		if input.Upload || isImage || isBinaryDocument(rel) {
			return toolResult{}, errors.New("当前所选模型不支持通过文件上传读取该类型文件")
		}
	}

	data, err := readBoundedRootFile(root, local, maxGrepFileSize)
	if err != nil {
		return toolResult{}, err
	}
	if bytes.IndexByte(data, 0) >= 0 {
		return toolResult{}, errors.New("目标为二进制文件，当前模型不支持上传读取")
	}
	lines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
	offset := input.Offset
	if offset < 1 {
		offset = 1
	}
	limit := input.Limit
	if limit <= 0 {
		limit = defaultReadRows
	}
	if limit > maxReadLines {
		limit = maxReadLines
	}
	startIdx := offset - 1
	if startIdx >= len(lines) {
		return toolResult{Target: rel, Summary: "超出文件末尾", Output: fmt.Sprintf("文件共 %d 行，起始行 %d 超出范围。", len(lines), offset)}, nil
	}
	endIdx := min(len(lines), startIdx+limit)
	var b strings.Builder
	written := 0
	for i := startIdx; i < endIdx; i++ {
		entry := fmt.Sprintf("%4d | %s\n", i+1, lines[i])
		if written+len(entry) > maxReadBytes {
			b.WriteString("...(内容已按字节上限截断，请指定 offset 继续读取)\n")
			break
		}
		b.WriteString(entry)
		written += len(entry)
	}
	if endIdx < len(lines) {
		b.WriteString(fmt.Sprintf("...(第 %d-%d 行 / 共 %d 行)\n", offset, endIdx, len(lines)))
	}
	return toolResult{
		Target:  rel,
		Summary: fmt.Sprintf("读取第 %d-%d 行（共 %d 行）", offset, endIdx, len(lines)),
		Output:  b.String(),
	}, nil
}

func (m *Manager) toolListDir(ctx context.Context, workspace Workspace, raw json.RawMessage) (toolResult, error) {
	var input struct {
		Path string `json:"path"`
	}
	if len(raw) > 0 && string(raw) != "null" {
		if err := json.Unmarshal(raw, &input); err != nil {
			return toolResult{}, errors.New("list_dir 参数无效")
		}
	}
	relDir, err := workspace.dir(input.Path)
	if err != nil {
		return toolResult{}, err
	}
	targetLabel := relDir
	if targetLabel == "" {
		targetLabel = "."
	}
	m.setStatus(ctx, "浏览目录 "+targetLabel)

	absDir := workspace.Root
	if relDir != "" {
		absDir = filepath.Join(workspace.Root, filepath.FromSlash(relDir))
	}
	entries, err := os.ReadDir(absDir)
	if err != nil {
		return toolResult{}, err
	}
	sort.Slice(entries, func(i, j int) bool {
		di, dj := entries[i].IsDir(), entries[j].IsDir()
		if di != dj {
			return di
		}
		return entries[i].Name() < entries[j].Name()
	})
	var lines []string
	for _, entry := range entries {
		if entry.Type()&os.ModeSymlink != 0 {
			continue
		}
		childRel := entry.Name()
		if relDir != "" {
			childRel = relDir + "/" + entry.Name()
		}
		if engine.InternalPath(childRel) || (workspace.Excluded != nil && workspace.Excluded(childRel)) {
			continue
		}
		if entry.IsDir() {
			lines = append(lines, entry.Name()+"/")
		} else {
			info, err := entry.Info()
			size := int64(0)
			if err == nil {
				size = info.Size()
			}
			lines = append(lines, fmt.Sprintf("%s (%d B)", entry.Name(), size))
		}
		if len(lines) >= maxListEntries {
			lines = append(lines, "...(条目过多，已截断)")
			break
		}
	}
	if len(lines) == 0 {
		return toolResult{Target: targetLabel, Summary: "空目录", Output: "(空目录)"}, nil
	}
	return toolResult{
		Target:  targetLabel,
		Summary: fmt.Sprintf("列出 %d 项", len(lines)),
		Output:  strings.Join(lines, "\n"),
	}, nil
}

func (m *Manager) toolGlob(ctx context.Context, workspace Workspace, raw json.RawMessage) (toolResult, error) {
	var input struct {
		Pattern string `json:"pattern"`
		Path    string `json:"path"`
	}
	if err := json.Unmarshal(raw, &input); err != nil || strings.TrimSpace(input.Pattern) == "" {
		return toolResult{}, errors.New("glob 参数需要 pattern")
	}
	baseRel, err := workspace.dir(input.Path)
	if err != nil {
		return toolResult{}, err
	}
	m.setStatus(ctx, "匹配文件 "+input.Pattern)
	matcher, err := compileGlobRegex(filepath.ToSlash(strings.TrimSpace(input.Pattern)))
	if err != nil {
		return toolResult{}, err
	}
	var matches []string
	err = walkProjectFiles(ctx, workspace, baseRel, func(rel string, _ fs.DirEntry) error {
		checkPath := rel
		if baseRel != "" {
			checkPath = strings.TrimPrefix(rel, baseRel+"/")
		}
		if matcher.MatchString(checkPath) || matcher.MatchString(rel) || matcher.MatchString(path.Base(rel)) {
			matches = append(matches, rel)
			if len(matches) >= maxGlobResults {
				return errStopWalk
			}
		}
		return nil
	})
	if err != nil && !errors.Is(err, errStopWalk) {
		return toolResult{}, err
	}
	if len(matches) == 0 {
		return toolResult{Target: input.Pattern, Summary: "无匹配文件", Output: "未找到匹配的文件。"}, nil
	}
	return toolResult{
		Target:  input.Pattern,
		Summary: fmt.Sprintf("匹配 %d 个文件", len(matches)),
		Output:  strings.Join(matches, "\n"),
	}, nil
}

func (m *Manager) toolGrep(ctx context.Context, workspace Workspace, raw json.RawMessage) (toolResult, error) {
	var input struct {
		Pattern         string `json:"pattern"`
		Path            string `json:"path"`
		Glob            string `json:"glob"`
		CaseInsensitive bool   `json:"case_insensitive"`
	}
	if err := json.Unmarshal(raw, &input); err != nil || input.Pattern == "" {
		return toolResult{}, errors.New("grep 参数需要 pattern")
	}
	pattern := input.Pattern
	if input.CaseInsensitive {
		pattern = "(?i)" + pattern
	}
	re, err := regexp.Compile(pattern)
	if err != nil {
		re = regexp.MustCompile(regexp.QuoteMeta(input.Pattern))
	}
	var globRe *regexp.Regexp
	if strings.TrimSpace(input.Glob) != "" {
		globRe, _ = compileGlobRegex(filepath.ToSlash(strings.TrimSpace(input.Glob)))
	}
	m.setStatus(ctx, "搜索 "+input.Pattern)

	var matches []string
	checkFile := func(rel string) error {
		if globRe != nil && !globRe.MatchString(path.Base(rel)) && !globRe.MatchString(rel) {
			return nil
		}
		abs := filepath.Join(workspace.Root, filepath.FromSlash(rel))
		info, err := os.Stat(abs)
		if err != nil || info.IsDir() || info.Size() == 0 || info.Size() > maxGrepFileSize {
			return nil
		}
		data, err := os.ReadFile(abs)
		if err != nil || bytes.IndexByte(data, 0) >= 0 {
			return nil
		}
		lines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
		for idx, line := range lines {
			if re.MatchString(line) {
				snippet := strings.TrimRight(line, "\r")
				if len(snippet) > 220 {
					snippet = snippet[:220] + "…"
				}
				matches = append(matches, fmt.Sprintf("%s:%d: %s", rel, idx+1, snippet))
				if len(matches) >= maxGrepMatches {
					return errStopWalk
				}
			}
		}
		return nil
	}

	if strings.TrimSpace(input.Path) != "" {
		if relFile, err := workspace.file(input.Path); err == nil {
			info, statErr := os.Stat(filepath.Join(workspace.Root, filepath.FromSlash(relFile)))
			if statErr == nil && !info.IsDir() {
				if err := checkFile(relFile); err != nil && !errors.Is(err, errStopWalk) {
					return toolResult{}, err
				}
				goto done
			}
		}
	}

	{
		baseRel, err := workspace.dir(input.Path)
		if err != nil {
			return toolResult{}, err
		}
		err = walkProjectFiles(ctx, workspace, baseRel, func(rel string, _ fs.DirEntry) error {
			return checkFile(rel)
		})
		if err != nil && !errors.Is(err, errStopWalk) {
			return toolResult{}, err
		}
	}

done:
	if len(matches) == 0 {
		return toolResult{Target: input.Pattern, Summary: "无匹配内容", Output: "未找到匹配的内容。"}, nil
	}
	return toolResult{
		Target:  input.Pattern,
		Summary: fmt.Sprintf("找到 %d 处匹配", len(matches)),
		Output:  strings.Join(matches, "\n"),
	}, nil
}

func (m *Manager) toolWrite(ctx context.Context, workspace Workspace, raw json.RawMessage) (toolResult, error) {
	var input struct {
		FilePath string `json:"file_path"`
		Content  string `json:"content"`
	}
	if err := json.Unmarshal(raw, &input); err != nil || strings.TrimSpace(input.FilePath) == "" {
		return toolResult{}, errors.New("write 参数需要有效的 file_path 和 content")
	}
	rel, err := workspace.file(input.FilePath)
	if err != nil {
		return toolResult{}, err
	}
	preview := input.Content
	if len(preview) > 2000 {
		preview = preview[:2000] + "\n...(预览已截断)"
	}
	if !m.ask(ctx, "write", rel, preview) {
		return toolResult{}, errors.New("用户取消了文件修改，请勿重复尝试同一修改，直接回复用户")
	}
	if workspace.Current != nil && !workspace.Current() {
		return toolResult{}, errors.New("项目配置已变更，请重新选择项目")
	}
	if err := writeProjectFile(workspace.Root, rel, []byte(input.Content)); err != nil {
		return toolResult{}, err
	}
	summary := fmt.Sprintf("已写入 %s（%d 字节）", rel, len(input.Content))
	return toolResult{Target: rel, Summary: summary, Output: summary}, nil
}

func (m *Manager) toolEdit(ctx context.Context, workspace Workspace, raw json.RawMessage) (toolResult, error) {
	var input struct {
		FilePath   string `json:"file_path"`
		OldString  string `json:"old_string"`
		NewString  string `json:"new_string"`
		ReplaceAll bool   `json:"replace_all"`
	}
	if err := json.Unmarshal(raw, &input); err != nil || strings.TrimSpace(input.FilePath) == "" || input.OldString == "" {
		return toolResult{}, errors.New("edit 参数需要 file_path、old_string 和 new_string")
	}
	rel, err := workspace.file(input.FilePath)
	if err != nil {
		return toolResult{}, err
	}
	root, err := os.OpenRoot(workspace.Root)
	if err != nil {
		return toolResult{}, err
	}
	defer root.Close()
	local, err := engine.RootSafe(root, rel)
	if err != nil {
		return toolResult{}, err
	}
	rawBytes, err := readBoundedRootFile(root, local, 4<<20)
	if err != nil {
		return toolResult{}, err
	}
	current := string(rawBytes)
	count := strings.Count(current, input.OldString)
	if count == 0 {
		return toolResult{}, errors.New("文件中未找到匹配的 old_string")
	}
	if count > 1 && !input.ReplaceAll {
		return toolResult{}, fmt.Errorf("old_string 在文件中匹配到 %d 处，请提供更精确上下文或设置 replace_all=true", count)
	}
	var updated string
	if input.ReplaceAll {
		updated = strings.ReplaceAll(current, input.OldString, input.NewString)
	} else {
		updated = strings.Replace(current, input.OldString, input.NewString, 1)
	}
	detail := fmt.Sprintf("--- %s\n+++ %s\n- %s\n+ %s", rel, rel, truncatePreview(input.OldString, 800), truncatePreview(input.NewString, 800))
	if !m.ask(ctx, "edit", rel, detail) {
		return toolResult{}, errors.New("用户取消了文件修改，请勿重复尝试同一修改，直接回复用户")
	}
	if workspace.Current != nil && !workspace.Current() {
		return toolResult{}, errors.New("项目配置已变更，请重新选择项目")
	}
	if err := writeProjectFile(workspace.Root, rel, []byte(updated)); err != nil {
		return toolResult{}, err
	}
	summary := fmt.Sprintf("已修改 %s（替换 %d 处）", rel, count)
	return toolResult{Target: rel, Summary: summary, Output: summary}, nil
}

func (m *Manager) toolTodoWrite(ctx context.Context, raw json.RawMessage) (toolResult, error) {
	var input struct {
		Todos []TodoItem `json:"todos"`
	}
	if err := json.Unmarshal(raw, &input); err != nil {
		return toolResult{}, errors.New("todo_write 参数无效")
	}
	m.mu.Lock()
	if ctx.Err() == nil {
		m.todos = slices.Clone(input.Todos)
		m.view.Todos = slices.Clone(input.Todos)
	}
	m.mu.Unlock()
	m.changed()
	summary := fmt.Sprintf("已更新 %d 项任务状态", len(input.Todos))
	return toolResult{Target: "任务清单", Summary: summary, Output: summary}, nil
}

func (m *Manager) toolMCP(ctx context.Context, workspace Workspace, name string, raw json.RawMessage) (toolResult, error) {
	methodMap := map[string]string{
		"gs_list_peers":        agentapi.ListPeers,
		"gs_list_projects":     agentapi.ListProjects,
		"gs_list_remote_files": agentapi.ListRemoteFiles,
		"gs_host_metrics":      agentapi.HostMetrics,
		"gs_sync_preview":      agentapi.SyncPreview,
		"gs_sync_execute":      agentapi.SyncExecute,
		"gs_send":              agentapi.Send,
		"gs_job_status":        agentapi.JobStatus,
		"gs_job_cancel":        agentapi.JobCancel,
	}
	method := methodMap[name]
	if name == "gs_send" || name == "gs_sync_preview" {
		var input struct {
			Project string `json:"local_project_id"`
		}
		if json.Unmarshal(raw, &input) != nil || input.Project != workspace.ID {
			return toolResult{}, errors.New("请使用当前项目 ID 发起同步或发送")
		}
	}
	m.setStatus(ctx, "调用协同工具 "+name)

	m.mu.Lock()
	client := m.mcpClient
	if client == nil {
		client = agentapi.NewClient(m.data)
		m.mcpClient = client
	}
	m.mu.Unlock()

	var payload any = map[string]any{}
	if len(raw) > 0 && string(raw) != "null" {
		if err := json.Unmarshal(raw, &payload); err != nil {
			return toolResult{}, errors.New("协同工具参数 JSON 无效")
		}
	}
	var out json.RawMessage
	if err := client.Call(ctx, method, payload, &out); err != nil {
		return toolResult{}, err
	}
	return toolResult{
		Target:  name,
		Summary: "调用成功",
		Output:  string(out),
	}, nil
}

var errStopWalk = errors.New("stop walk")

func walkProjectFiles(ctx context.Context, workspace Workspace, baseRel string, visit func(rel string, d fs.DirEntry) error) error {
	startAbs := workspace.Root
	if baseRel != "" {
		startAbs = filepath.Join(workspace.Root, filepath.FromSlash(baseRel))
	}
	return filepath.WalkDir(startAbs, func(curr string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if curr == startAbs {
			return nil
		}
		relRaw, relErr := filepath.Rel(workspace.Root, curr)
		if relErr != nil {
			return filepath.SkipDir
		}
		rel := filepath.ToSlash(relRaw)
		if d.Type()&os.ModeSymlink != 0 || engine.InternalPath(rel) || (workspace.Excluded != nil && workspace.Excluded(rel)) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		return visit(rel, d)
	})
}

func compileGlobRegex(pattern string) (*regexp.Regexp, error) {
	var b strings.Builder
	b.WriteString("^")
	for i := 0; i < len(pattern); i++ {
		ch := pattern[i]
		if ch == '*' {
			if i+1 < len(pattern) && pattern[i+1] == '*' {
				if i+2 < len(pattern) && pattern[i+2] == '/' {
					b.WriteString("(?:.*/)?")
					i += 2
				} else {
					b.WriteString(".*")
					i++
				}
			} else {
				b.WriteString("[^/]*")
			}
		} else if ch == '?' {
			b.WriteString("[^/]")
		} else {
			b.WriteString(regexp.QuoteMeta(string(ch)))
		}
	}
	b.WriteString("$")
	return regexp.Compile(b.String())
}

func readBoundedRootFile(root *os.Root, local string, limit int64) ([]byte, error) {
	file, err := root.Open(local)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("文件大小超过限制（%d bytes）", limit)
	}
	return data, nil
}

func writeProjectFile(rootDir, rel string, data []byte) error {
	root, err := os.OpenRoot(rootDir)
	if err != nil {
		return err
	}
	defer root.Close()
	local, err := engine.RootSafe(root, rel)
	if err != nil {
		return err
	}
	parent := filepath.Dir(local)
	if parent != "." && parent != "" {
		if err := root.MkdirAll(parent, 0755); err != nil {
			return err
		}
	}
	file, err := root.OpenFile(local, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0644)
	if err != nil {
		return err
	}
	_, writeErr := file.Write(data)
	closeErr := file.Close()
	return errors.Join(writeErr, closeErr)
}

func detectUploadFileType(rel string) (bool, string) {
	ext := strings.ToLower(path.Ext(rel))
	switch ext {
	case ".png":
		return true, "image/png"
	case ".jpg", ".jpeg":
		return true, "image/jpeg"
	case ".gif":
		return true, "image/gif"
	case ".webp":
		return true, "image/webp"
	case ".pdf":
		return true, "application/pdf"
	case ".docx":
		return true, "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	case ".xlsx":
		return true, "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
	case ".pptx":
		return true, "application/vnd.openxmlformats-officedocument.presentationml.presentation"
	default:
		if mt := mime.TypeByExtension(ext); strings.HasPrefix(mt, "image/") {
			return true, mt
		}
		return false, ""
	}
}

func isBinaryDocument(rel string) bool {
	switch strings.ToLower(path.Ext(rel)) {
	case ".pdf", ".doc", ".docx", ".xls", ".xlsx", ".ppt", ".pptx":
		return true
	default:
		return false
	}
}

func truncatePreview(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max] + "\n..." + strconv.Itoa(len(s)-max) + " bytes omitted"
}
