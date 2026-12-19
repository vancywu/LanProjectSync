package localharness

import (
	"bufio"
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
	"unicode/utf8"

	"lanprojectsync/internal/engine"
	"lanprojectsync/internal/webchat"
)

const (
	maxReadLines    = 400
	defaultReadRows = 200
	maxReadBytes    = 20 << 10
	maxListEntries  = 200
	maxGlobResults  = 200
	maxGrepMatches  = 80
	maxGrepFileSize = 1 << 20
	maxUploadSize   = 5 << 20
)

type toolResult struct {
	Target           string
	Summary          string
	Output           string
	StructuredOutput json.RawMessage
	AttachFiles      []webchat.File
	Changed          bool
	Waiting          string
}

func (m *Manager) executeTool(ctx context.Context, workspace Workspace, capabilities webchat.Capabilities, name string, args json.RawMessage) (toolResult, error) {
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
	default:
		if strings.HasPrefix(canonical, "gs_") {
			return m.toolMCP(ctx, workspace, canonical, args)
		}
		return toolResult{}, fmt.Errorf("不支持的工具 %q", name)
	}
}

func (m *Manager) toolRead(ctx context.Context, workspace Workspace, capabilities webchat.Capabilities, raw json.RawMessage) (toolResult, error) {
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
	if !info.Mode().IsRegular() {
		return toolResult{}, errors.New("目标不是普通文件")
	}

	isUploadFormat, mimeType := detectUploadFileType(rel)
	if input.Upload || isUploadFormat || isBinaryDocument(rel) {
		if info.Size() <= 0 || info.Size() > maxUploadSize {
			return toolResult{}, errors.New("上传读取的文件必须非空且不超过 5 MiB")
		}
		isImage := strings.HasPrefix(mimeType, "image/")
		canUpload := capabilities.AnyFile || (isImage && capabilities.ImageInput)
		if canUpload {
			data, err := readBoundedRootFile(root, local, maxUploadSize)
			if err != nil {
				return toolResult{}, err
			}
			if mimeType == "" {
				mimeType, _, _ = strings.Cut(http.DetectContentType(data), ";")
			}
			encoded := "data:" + mimeType + ";base64," + base64.StdEncoding.EncodeToString(data)
			fileName := filepath.Base(rel)
			summary := fmt.Sprintf("已准备附件 %s（%d 字节）", fileName, len(data))
			return toolResult{
				Target:      rel,
				Summary:     summary,
				Output:      summary + "，请查看本次请求附带的文件。",
				AttachFiles: []webchat.File{{Name: fileName, Data: encoded}},
			}, nil
		}
		if input.Upload || isImage || isBinaryDocument(rel) {
			return toolResult{}, errors.New("当前所选模型不支持通过文件上传读取该类型文件")
		}
	}

	file, err := root.Open(local)
	if err != nil {
		return toolResult{}, err
	}
	defer file.Close()
	reader := bufio.NewReader(file)
	head, err := reader.Peek(512)
	if err != nil && !errors.Is(err, io.EOF) {
		return toolResult{}, err
	}
	if bytes.IndexByte(head, 0) >= 0 {
		return toolResult{}, errors.New("目标不是普通文本。如模型支持该类型的附件，可用 upload=true 读取")
	}
	offset := max(input.Offset, 1)
	limit := input.Limit
	if limit <= 0 {
		limit = defaultReadRows
	}
	if limit > maxReadLines {
		limit = maxReadLines
	}
	output, last, err := readTextWindow(ctx, reader, offset, limit)
	if err != nil {
		return toolResult{}, err
	}
	if last < offset {
		return toolResult{Target: rel, Summary: "没有可读取的行", Output: fmt.Sprintf("文件共 %d 行，起始行 %d 超出范围。", last, offset)}, nil
	}
	return toolResult{
		Target:  rel,
		Summary: fmt.Sprintf("读取第 %d-%d 行", offset, last),
		Output:  output,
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

	lines, err := listDirLines(workspace, relDir, maxListEntries)
	if err != nil {
		return toolResult{}, err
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

func listDirLines(workspace Workspace, relDir string, maxEntries int) ([]string, error) {
	if workspace.Root == "" {
		return nil, errors.New("未选择本机项目")
	}
	absDir := workspace.Root
	if relDir != "" {
		absDir = filepath.Join(workspace.Root, filepath.FromSlash(relDir))
	}
	entries, err := os.ReadDir(absDir)
	if err != nil {
		return nil, err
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
		if maxEntries > 0 && len(lines) >= maxEntries {
			lines = append(lines, "...(条目过多，已截断)")
			break
		}
	}
	return lines, nil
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
		FilePath string  `json:"file_path"`
		Content  *string `json:"content"`
	}
	if err := json.Unmarshal(raw, &input); err != nil || strings.TrimSpace(input.FilePath) == "" || input.Content == nil {
		return toolResult{}, errors.New("write 参数需要有效的 file_path 和 content")
	}
	rel, err := workspace.file(input.FilePath)
	if err != nil {
		return toolResult{}, err
	}
	root, err := os.OpenRoot(workspace.Root)
	if err != nil {
		return toolResult{Target: rel}, err
	}
	defer root.Close()
	local, err := engine.RootSafe(root, rel)
	if err != nil {
		return toolResult{Target: rel}, err
	}
	before, err := projectFileInfo(root, local)
	if err != nil {
		return toolResult{Target: rel}, err
	}
	action, mode := "创建新文件", fs.FileMode(0644)
	if before != nil {
		action, mode = "覆盖已有文件", before.Mode().Perm()
	}
	if err := m.confirmFileChange(ctx, workspace, "write", rel, action+"\n"+truncatePreview(*input.Content, 2000)); err != nil {
		return toolResult{Target: rel}, err
	}
	after, err := projectFileInfo(root, local)
	if err != nil {
		return toolResult{Target: rel}, err
	}
	if (before == nil) != (after == nil) || before != nil &&
		(!os.SameFile(before, after) || !before.ModTime().Equal(after.ModTime()) || before.Size() != after.Size()) {
		return toolResult{Target: rel}, errors.New("文件在确认期间已发生变化，请重新读取后再提交改动")
	}
	if err := ctx.Err(); err != nil {
		return toolResult{Target: rel}, err
	}
	if err := engine.RootWrite(ctx, root, rel, strings.NewReader(*input.Content), mode); err != nil {
		return toolResult{Target: rel}, err
	}
	summary := fmt.Sprintf("已写入 %s（%d 字节）", rel, len(*input.Content))
	return toolResult{Target: rel, Summary: summary, Output: summary, Changed: true}, nil
}

func (m *Manager) toolEdit(ctx context.Context, workspace Workspace, raw json.RawMessage) (toolResult, error) {
	var input struct {
		FilePath   string  `json:"file_path"`
		OldString  string  `json:"old_string"`
		NewString  *string `json:"new_string"`
		ReplaceAll bool    `json:"replace_all"`
	}
	if err := json.Unmarshal(raw, &input); err != nil || strings.TrimSpace(input.FilePath) == "" || input.OldString == "" || input.NewString == nil {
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
	const maxEditSize = 4 << 20
	rawBytes, err := readBoundedRootFile(root, local, maxEditSize)
	if err != nil {
		return toolResult{}, err
	}
	current := string(rawBytes)
	oldText, newText := input.OldString, *input.NewString
	if strings.Contains(current, "\r\n") && !strings.Contains(current, oldText) {
		oldText = withCRLF(oldText)
	}
	if strings.Contains(oldText, "\r\n") || !strings.Contains(oldText, "\n") && strings.Count(current, "\r\n")*2 > strings.Count(current, "\n") {
		newText = withCRLF(newText)
	}
	count := strings.Count(current, oldText)
	if count == 0 {
		return toolResult{}, errors.New("文件中未找到匹配的 old_string")
	}
	if count > 1 && !input.ReplaceAll {
		return toolResult{}, fmt.Errorf("old_string 在文件中匹配到 %d 处，请提供更精确上下文或设置 replace_all=true", count)
	}
	var updated string
	if input.ReplaceAll {
		updated = strings.ReplaceAll(current, oldText, newText)
	} else {
		updated = strings.Replace(current, oldText, newText, 1)
	}
	if updated == current {
		return toolResult{Target: rel, Summary: "文件内容已符合要求", Output: "替换内容与原文件相同。"}, nil
	}
	detail := fmt.Sprintf("--- %s\n+++ %s\n- %s\n+ %s", rel, rel, truncatePreview(oldText, 800), truncatePreview(newText, 800))
	if err := m.confirmFileChange(ctx, workspace, "edit", rel, detail); err != nil {
		return toolResult{Target: rel}, err
	}
	latest, err := readBoundedRootFile(root, local, maxEditSize)
	if err != nil {
		return toolResult{Target: rel}, err
	}
	if !bytes.Equal(latest, rawBytes) {
		return toolResult{Target: rel}, errors.New("文件在确认期间已发生变化，请重新读取后再提交改动")
	}
	info, err := root.Stat(local)
	if err != nil {
		return toolResult{Target: rel}, err
	}
	if err := ctx.Err(); err != nil {
		return toolResult{Target: rel}, err
	}
	if err := engine.RootWrite(ctx, root, rel, strings.NewReader(updated), info.Mode().Perm()); err != nil {
		return toolResult{Target: rel}, err
	}
	summary := fmt.Sprintf("已修改 %s（替换 %d 处）", rel, count)
	return toolResult{Target: rel, Summary: summary, Output: summary, Changed: true}, nil
}

func (m *Manager) toolTodoWrite(ctx context.Context, raw json.RawMessage) (toolResult, error) {
	var input struct {
		Todos []TodoItem `json:"todos"`
	}
	if err := json.Unmarshal(raw, &input); err != nil || input.Todos == nil {
		return toolResult{}, errors.New("todo_write 参数无效")
	}
	ids := make(map[string]bool)
	for _, item := range input.Todos {
		if strings.TrimSpace(item.ID) == "" || strings.TrimSpace(item.Content) == "" || ids[item.ID] {
			return toolResult{}, errors.New("任务需使用唯一 ID 和非空说明")
		}
		switch item.Status {
		case "pending", "in_progress", "completed":
		default:
			return toolResult{}, errors.New("任务状态须为 pending、in_progress 或 completed")
		}
		ids[item.ID] = true
	}
	m.mu.Lock()
	if err := ctx.Err(); err != nil {
		m.mu.Unlock()
		return toolResult{}, err
	}
	m.todos = slices.Clone(input.Todos)
	m.mu.Unlock()
	m.changed()
	summary := fmt.Sprintf("已更新 %d 项任务状态", len(input.Todos))
	return toolResult{Target: "任务清单", Summary: summary, Output: summary}, nil
}

var errStopWalk = errors.New("stop walk")

func walkProjectFiles(ctx context.Context, workspace Workspace, baseRel string, visit func(rel string, d fs.DirEntry) error) error {
	startAbs := workspace.Root
	if baseRel != "" {
		startAbs = filepath.Join(workspace.Root, filepath.FromSlash(baseRel))
	}
	return filepath.WalkDir(startAbs, func(curr string, d fs.DirEntry, err error) error {
		if err != nil {
			if curr == startAbs {
				return err
			}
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
	chars := []rune(pattern)
	for i := 0; i < len(chars); i++ {
		ch := chars[i]
		if ch == '*' {
			if i+1 < len(chars) && chars[i+1] == '*' {
				if i+2 < len(chars) && chars[i+2] == '/' {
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

func withCRLF(text string) string {
	return strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\n", "\r\n")
}

func (m *Manager) confirmFileChange(ctx context.Context, workspace Workspace, tool, rel, detail string) error {
	if !m.ask(ctx, tool, rel, detail) {
		if err := ctx.Err(); err != nil {
			return err
		}
		return errors.New("用户取消了文件修改，请勿重复尝试同一修改，直接回复用户")
	}
	if workspace.Current != nil && !workspace.Current() {
		return errors.New("项目配置已变更，请重新选择项目")
	}
	return ctx.Err()
}

func projectFileInfo(root *os.Root, local string) (fs.FileInfo, error) {
	info, err := root.Stat(local)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err == nil && !info.Mode().IsRegular() {
		return nil, errors.New("目标不是普通文件")
	}
	return info, err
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
	end := max
	for end > 0 && !utf8.RuneStart(s[end]) {
		end--
	}
	return s[:end] + "\n...（省略 " + strconv.Itoa(len(s)-end) + " 字节）"
}
