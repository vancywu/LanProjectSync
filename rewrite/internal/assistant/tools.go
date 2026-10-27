package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

type toolRuntime struct {
	root      string
	skillsDir string
	cfg       Config
}

type toolSpecInfo struct {
	spec ToolSpec
	risk string
}

func (r *toolRuntime) specs() []toolSpecInfo {
	return []toolSpecInfo{
		{risk: RiskRead, spec: fnSpec("list_directory", "列出工作区中的文件和子目录。只读。返回名称、类型、大小和修改时间。", map[string]any{
			"type": "object",
			"properties": map[string]any{
				"path": map[string]any{"type": "string", "description": "相对工作区的路径；省略表示根目录"},
			},
		})},
		{risk: RiskRead, spec: fnSpec("read_file", "读取工作区内的文本文件。只读，超过上限会截断。", map[string]any{
			"type": "object",
			"properties": map[string]any{
				"path":      map[string]any{"type": "string", "description": "相对工作区的文件路径"},
				"max_bytes": map[string]any{"type": "integer", "description": "最多读取字节数，默认 32768，最大 65536"},
			},
			"required": []string{"path"},
		})},
		{risk: RiskRead, spec: fnSpec("search_text", "在工作区中递归搜索文本片段，跳过 .git、node_modules 等目录。只读。", map[string]any{
			"type": "object",
			"properties": map[string]any{
				"query": map[string]any{"type": "string", "description": "要搜索的文本，至少 2 个字符"},
				"path":  map[string]any{"type": "string", "description": "相对工作区的子目录，省略表示根目录"},
			},
			"required": []string{"query"},
		})},
		{risk: RiskWrite, spec: fnSpec("write_file", "写入或覆盖工作区内的文本文件。需要用户确认；不能写到工作区外。", map[string]any{
			"type": "object",
			"properties": map[string]any{
				"path":        map[string]any{"type": "string", "description": "相对工作区的文件路径"},
				"content":     map[string]any{"type": "string", "description": "完整文件内容"},
				"create_dirs": map[string]any{"type": "boolean", "description": "是否自动创建父目录，默认 false"},
			},
			"required": []string{"path", "content"},
		})},
		{risk: RiskCommand, spec: fnSpec("run_powershell", "在全新的 Windows PowerShell 进程中执行命令，返回合并后的标准输出和错误输出。需要用户确认。", map[string]any{
			"type": "object",
			"properties": map[string]any{
				"command":         map[string]any{"type": "string", "description": "要执行的 PowerShell 脚本"},
				"timeout_seconds": map[string]any{"type": "integer", "description": "超时秒数，默认使用设置值，最大 300"},
			},
			"required": []string{"command"},
		})},
		{risk: RiskNetwork, spec: fnSpec("http_get", "读取一个公网 HTTP(S) 地址的文本响应。需要用户确认；禁止访问本机、内网和云元数据地址。", map[string]any{
			"type": "object",
			"properties": map[string]any{
				"url": map[string]any{"type": "string", "description": "完整的 http:// 或 https:// 地址"},
			},
			"required": []string{"url"},
		})},
		{risk: RiskRead, spec: fnSpec("list_skills", "列出助手数据目录 skills 中的可用技能。只读。", map[string]any{"type": "object", "properties": map[string]any{}})},
		{risk: RiskRead, spec: fnSpec("read_skill", "读取一个技能的 SKILL.md 内容。只读。", map[string]any{
			"type":       "object",
			"properties": map[string]any{"name": map[string]any{"type": "string", "description": "技能目录名"}},
			"required":   []string{"name"},
		})},
	}
}

func fnSpec(name, desc string, params map[string]any) ToolSpec {
	return ToolSpec{Type: "function", Function: FunctionSpec{Name: name, Description: desc, Parameters: params}}
}

func (r *toolRuntime) info() []ToolInfo {
	specs := r.specs()
	out := make([]ToolInfo, 0, len(specs))
	for _, item := range specs {
		out = append(out, ToolInfo{Name: item.spec.Function.Name, Description: item.spec.Function.Description, Risk: item.risk})
	}
	return out
}

func (r *toolRuntime) wireSpecs() []ToolSpec {
	specs := r.specs()
	out := make([]ToolSpec, 0, len(specs))
	for _, item := range specs {
		out = append(out, item.spec)
	}
	return out
}

func (r *toolRuntime) execute(ctx context.Context, call ToolCall) (string, bool) {
	args := map[string]any{}
	if strings.TrimSpace(call.Arguments) != "" {
		if err := json.Unmarshal([]byte(call.Arguments), &args); err != nil {
			return "参数不是合法 JSON：" + err.Error(), true
		}
	}
	switch call.Name {
	case "list_directory":
		return r.listDirectory(stringArg(args, "path"))
	case "read_file":
		return r.readFile(stringArg(args, "path"), intArg(args, "max_bytes", 32768))
	case "search_text":
		return r.searchText(stringArg(args, "query"), stringArg(args, "path"))
	case "write_file":
		return r.writeFile(stringArg(args, "path"), stringArg(args, "content"), boolArg(args, "create_dirs"))
	case "run_powershell":
		command := stringArg(args, "command")
		if strings.TrimSpace(command) == "" {
			return "命令为空", true
		}
		if len(command) > 64*1024 {
			return "命令过长（最多 64 KB）", true
		}
		timeout := r.cfg.CommandTimeout
		if v := intArg(args, "timeout_seconds", timeout); v > 0 {
			timeout = v
		}
		if timeout > 300 {
			timeout = 300
		}
		tctx, cancel := context.WithTimeout(ctx, time.Duration(timeout)*time.Second)
		defer cancel()
		out, err := runPowerShell(tctx, r.root, command, r.cfg.MaxOutput)
		if err != nil {
			if out != "" {
				out += "\n"
			}
			out += err.Error()
			return out, true
		}
		if strings.TrimSpace(out) == "" {
			return "命令执行完成，没有输出", false
		}
		return out, false
	case "http_get":
		return r.httpGet(ctx, stringArg(args, "url"))
	case "list_skills":
		return r.listSkills()
	case "read_skill":
		return r.readSkill(stringArg(args, "name"))
	default:
		return "未知工具：" + call.Name, true
	}
}

func stringArg(args map[string]any, key string) string {
	v, _ := args[key].(string)
	return strings.TrimSpace(v)
}

func intArg(args map[string]any, key string, fallback int) int {
	switch v := args[key].(type) {
	case float64:
		return int(v)
	case int:
		return v
	case string:
		n, err := strconv.Atoi(v)
		if err == nil {
			return n
		}
	}
	return fallback
}

func boolArg(args map[string]any, key string) bool {
	v, _ := args[key].(bool)
	return v
}

func (r *toolRuntime) resolve(raw string, allowRoot bool) (string, error) {
	if strings.TrimSpace(r.root) == "" {
		return "", errors.New("尚未设置工作区，请先在助手设置中选择一个项目目录")
	}
	root, err := filepath.Abs(r.root)
	if err != nil {
		return "", err
	}
	if resolved, e := filepath.EvalSymlinks(root); e == nil {
		root = resolved
	}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		if allowRoot {
			return root, nil
		}
		return "", errors.New("路径不能为空")
	}
	raw = filepath.FromSlash(raw)
	path := raw
	if !filepath.IsAbs(path) {
		path = filepath.Join(root, path)
	}
	path = filepath.Clean(path)
	if !within(root, path) {
		return "", errors.New("路径超出工作区，已拒绝")
	}
	// Resolve the nearest existing ancestor so a symlink cannot redirect a
	// write outside the workspace after the lexical check above.
	probe := path
	var suffix []string
	for {
		if _, err := os.Lstat(probe); err == nil {
			break
		}
		parent := filepath.Dir(probe)
		if parent == probe {
			break
		}
		suffix = append([]string{filepath.Base(probe)}, suffix...)
		probe = parent
	}
	if resolved, e := filepath.EvalSymlinks(probe); e == nil {
		for _, part := range suffix {
			resolved = filepath.Join(resolved, part)
		}
		if !within(root, resolved) {
			return "", errors.New("路径通过符号链接指向工作区外，已拒绝")
		}
		path = resolved
	}
	return path, nil
}

func within(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

func (r *toolRuntime) listDirectory(raw string) (string, bool) {
	path, err := r.resolve(raw, true)
	if err != nil {
		return err.Error(), true
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		return "读取目录失败：" + err.Error(), true
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].IsDir() != entries[j].IsDir() {
			return entries[i].IsDir()
		}
		return strings.ToLower(entries[i].Name()) < strings.ToLower(entries[j].Name())
	})
	limit := len(entries)
	if limit > 200 {
		limit = 200
	}
	var b strings.Builder
	rel, _ := filepath.Rel(r.root, path)
	if rel == "." {
		rel = ""
	}
	fmt.Fprintf(&b, "目录：%s\n", filepath.ToSlash(rel))
	for _, entry := range entries[:limit] {
		info, e := entry.Info()
		if e != nil {
			continue
		}
		kind := "文件"
		if entry.IsDir() {
			kind = "目录"
		} else if entry.Type()&os.ModeSymlink != 0 {
			kind = "链接"
		}
		fmt.Fprintf(&b, "%s\t%s\t%d\t%s\n", kind, entry.Name(), info.Size(), info.ModTime().Format("2006-01-02 15:04"))
	}
	if len(entries) > limit {
		fmt.Fprintf(&b, "…仅显示前 %d 项，共 %d 项\n", limit, len(entries))
	}
	return strings.TrimRight(b.String(), "\n"), false
}

func (r *toolRuntime) readFile(raw string, maxBytes int) (string, bool) {
	path, err := r.resolve(raw, false)
	if err != nil {
		return err.Error(), true
	}
	if maxBytes < 1 {
		maxBytes = 32768
	}
	if maxBytes > 65536 {
		maxBytes = 65536
	}
	f, err := os.Open(path)
	if err != nil {
		return "读取文件失败：" + err.Error(), true
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return "读取文件信息失败：" + err.Error(), true
	}
	if info.IsDir() {
		return "这是一个目录，请使用 list_directory", true
	}
	buf := make([]byte, maxBytes+1)
	n, err := io.ReadFull(f, buf)
	if err != nil && err != io.ErrUnexpectedEOF && err != io.EOF {
		return "读取文件失败：" + err.Error(), true
	}
	data := buf[:n]
	if len(data) > maxBytes {
		data = data[:maxBytes]
	}
	if bytesContainsNUL(data) {
		return "这是二进制文件，不能作为文本读取：" + raw, true
	}
	text := string(data)
	if info.Size() > int64(maxBytes) {
		text += fmt.Sprintf("\n…（文件共 %d 字节，仅读取前 %d 字节）", info.Size(), maxBytes)
	}
	return text, false
}

func bytesContainsNUL(data []byte) bool {
	for _, b := range data {
		if b == 0 {
			return true
		}
	}
	return false
}

func (r *toolRuntime) writeFile(raw, content string, createDirs bool) (string, bool) {
	if len(content) > 256*1024 {
		return "内容过大（最多 256 KB）", true
	}
	path, err := r.resolve(raw, false)
	if err != nil {
		return err.Error(), true
	}
	if createDirs {
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			return "创建目录失败：" + err.Error(), true
		}
	}
	info, statErr := os.Stat(path)
	if statErr == nil && info.IsDir() {
		return "目标是一个目录", true
	}
	oldSize := int64(0)
	if statErr == nil {
		oldSize = info.Size()
	}
	mode := os.FileMode(0644)
	if statErr == nil {
		mode = info.Mode().Perm()
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".assistant-write-*.tmp")
	if err != nil {
		return "创建临时文件失败：" + err.Error(), true
	}
	tmpName := tmp.Name()
	ok := false
	defer func() {
		tmp.Close()
		if !ok {
			_ = os.Remove(tmpName)
		}
	}()
	if err := tmp.Chmod(mode); err != nil {
		return "设置文件权限失败：" + err.Error(), true
	}
	if _, err := tmp.WriteString(content); err != nil {
		return "写入失败：" + err.Error(), true
	}
	if err := tmp.Sync(); err != nil {
		return "刷新文件失败：" + err.Error(), true
	}
	if err := tmp.Close(); err != nil {
		return "关闭文件失败：" + err.Error(), true
	}
	if err := os.Rename(tmpName, path); err != nil {
		return "替换文件失败：" + err.Error(), true
	}
	ok = true
	return fmt.Sprintf("已写入 %s（%d 字节；原文件 %d 字节）", filepath.ToSlash(raw), len(content), oldSize), false
}

func (r *toolRuntime) searchText(query, raw string) (string, bool) {
	query = strings.TrimSpace(query)
	if len([]rune(query)) < 2 {
		return "搜索词至少需要 2 个字符", true
	}
	root, err := r.resolve(raw, true)
	if err != nil {
		return err.Error(), true
	}
	lower := strings.ToLower(query)
	files := 0
	var scanned int64
	var b strings.Builder
	matches := 0
	walkErr := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		if d.IsDir() {
			name := strings.ToLower(d.Name())
			if path != root && (name == ".git" || name == "node_modules" || name == "dist" || name == "vendor" || strings.HasPrefix(name, ".lps-")) {
				return filepath.SkipDir
			}
			return nil
		}
		if matches >= 80 || files >= 600 || scanned > 4*1024*1024 {
			return filepath.SkipAll
		}
		info, e := d.Info()
		if e != nil || info.Size() > 512*1024 {
			return nil
		}
		rawBytes, e := os.ReadFile(path)
		if e != nil || bytesContainsNUL(rawBytes) {
			return nil
		}
		files++
		scanned += int64(len(rawBytes))
		lines := strings.Split(string(rawBytes), "\n")
		for i, line := range lines {
			if strings.Contains(strings.ToLower(line), lower) {
				rel, _ := filepath.Rel(r.root, path)
				fmt.Fprintf(&b, "%s:%d: %s\n", filepath.ToSlash(rel), i+1, strings.TrimSpace(line))
				matches++
				if matches >= 80 {
					return filepath.SkipAll
				}
			}
		}
		return nil
	})
	if walkErr != nil && walkErr != filepath.SkipAll {
		return "搜索失败：" + walkErr.Error(), true
	}
	if matches == 0 {
		return "没有找到匹配的文本", false
	}
	if matches >= 80 {
		b.WriteString("…结果过多，仅显示前 80 条\n")
	}
	return strings.TrimRight(b.String(), "\n"), false
}

func (r *toolRuntime) listSkills() (string, bool) {
	entries, err := os.ReadDir(r.skillsDir)
	if err != nil {
		return "没有可用的技能目录", false
	}
	var names []string
	for _, entry := range entries {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		names = append(names, entry.Name())
	}
	sort.Strings(names)
	if len(names) == 0 {
		return "没有安装技能。可以把技能目录放到助手数据目录的 skills 下。", false
	}
	var b strings.Builder
	for _, name := range names {
		desc := skillDescription(filepath.Join(r.skillsDir, name, "SKILL.md"))
		if desc == "" {
			desc = "（无描述）"
		}
		fmt.Fprintf(&b, "%s：%s\n", name, desc)
	}
	return strings.TrimRight(b.String(), "\n"), false
}

func skillDescription(path string) string {
	raw, err := readLimited(path, 64*1024)
	if err != nil {
		return ""
	}
	lines := strings.Split(string(raw), "\n")
	// Prefer YAML frontmatter's description field, then fall back to the first
	// prose paragraph. Returning the "name:" line is useless in the index.
	inFront := false
	frontDone := false
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "---" {
			if !frontDone {
				inFront = !inFront
				if !inFront {
					frontDone = true
				}
			}
			continue
		}
		if inFront && strings.HasPrefix(strings.ToLower(trimmed), "description:") {
			value := strings.TrimSpace(trimmed[len("description:"):])
			value = strings.Trim(value, "\"'")
			if value != "" {
				return truncateText(value, 160)
			}
		}
	}
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, "---") {
			continue
		}
		if strings.Contains(trimmed, ":") && !strings.Contains(trimmed, " ") {
			continue
		}
		return truncateText(trimmed, 160)
	}
	return ""
}

func (r *toolRuntime) readSkill(name string) (string, bool) {
	name = strings.TrimSpace(name)
	if name == "" || strings.ContainsAny(name, "/\\") || strings.Contains(name, "..") || !validID(name) {
		return "技能名称无效", true
	}
	path := filepath.Join(r.skillsDir, name, "SKILL.md")
	raw, err := readLimited(path, 64*1024)
	if err != nil {
		return "读取技能失败：" + err.Error(), true
	}
	return string(raw), false
}

func (r *toolRuntime) httpGet(ctx context.Context, raw string) (string, bool) {
	u, err := validateRemoteURL(ctx, raw)
	if err != nil {
		return err.Error(), true
	}
	client := &http.Client{
		Timeout: 25 * time.Second,
		Transport: &http.Transport{
			// Do not use environment proxies here: a proxy would resolve and
			// connect to the target on our behalf, bypassing the address checks.
			Proxy:               nil,
			DialContext:         safeDialContext,
			TLSHandshakeTimeout: 10 * time.Second,
			MaxIdleConns:        2,
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("重定向次数过多")
			}
			if _, err := validateRemoteURL(req.Context(), req.URL.String()); err != nil {
				return err
			}
			return nil
		},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return "地址无效：" + err.Error(), true
	}
	req.Header.Set("User-Agent", "LanProjectSync-Assistant/1")
	req.Header.Set("Accept", "text/html,application/json,text/plain;q=0.9,*/*;q=0.5")
	resp, err := client.Do(req)
	if err != nil {
		return "读取网页失败：" + redactError(err), true
	}
	defer resp.Body.Close()
	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	if ct != "" && !strings.HasPrefix(ct, "text/") && !strings.Contains(ct, "json") && !strings.Contains(ct, "xml") && !strings.Contains(ct, "javascript") && !strings.Contains(ct, "x-www-form-urlencoded") {
		return "响应不是文本类型：" + ct + "（为避免下载二进制内容已拒绝）", true
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 512*1024+1))
	if err != nil {
		return "读取响应失败：" + err.Error(), true
	}
	truncated := len(body) > 512*1024
	if truncated {
		body = body[:512*1024]
	}
	if bytesContainsNUL(body) {
		return "响应包含二进制内容，已拒绝", true
	}
	out := fmt.Sprintf("HTTP %d\nURL: %s\nContent-Type: %s\n\n%s", resp.StatusCode, resp.Request.URL.String(), ct, string(body))
	if truncated {
		out += "\n…（响应已截断）"
	}
	return out, false
}

func validateRemoteURL(ctx context.Context, raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return nil, errors.New("网址无效")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, errors.New("只允许 http 或 https 地址")
	}
	if u.User != nil {
		return nil, errors.New("网址不能包含用户名或密码")
	}
	host := u.Hostname()
	if strings.EqualFold(host, "localhost") || strings.HasSuffix(strings.ToLower(host), ".localhost") {
		return nil, errors.New("禁止访问本机地址")
	}
	ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil || len(ips) == 0 {
		return nil, errors.New("无法解析网址主机")
	}
	for _, item := range ips {
		if !publicIP(item.IP) {
			return nil, errors.New("禁止访问内网、本机或保留地址")
		}
	}
	return u, nil
}

func publicIP(ip net.IP) bool {
	if ip == nil || ip.IsLoopback() || ip.IsPrivate() || ip.IsUnspecified() || ip.IsMulticast() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() {
		return false
	}
	if ip4 := ip.To4(); ip4 != nil {
		switch {
		case ip4[0] == 0, ip4[0] >= 240:
			return false
		case ip4[0] == 100 && ip4[1] >= 64 && ip4[1] <= 127: // carrier-grade NAT
			return false
		case ip4[0] == 169 && ip4[1] == 254: // link local / metadata
			return false
		case ip4[0] == 198 && (ip4[1] == 18 || ip4[1] == 19): // benchmarking
			return false
		case ip4[0] == 192 && ip4[1] == 0 && ip4[2] == 2: // documentation
			return false
		case ip4[0] == 198 && ip4[1] == 51 && ip4[2] == 100:
			return false
		case ip4[0] == 203 && ip4[1] == 0 && ip4[2] == 113:
			return false
		}
	} else if len(ip) >= 4 && ip[0] == 0x20 && ip[1] == 0x01 && ip[2] == 0x0d && ip[3] == 0xb8 {
		// IPv6 documentation prefix.
		return false
	}
	return true
}

func safeDialContext(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil || len(ips) == 0 {
		return nil, errors.New("无法解析目标主机")
	}
	dialer := &net.Dialer{Timeout: 10 * time.Second}
	for _, item := range ips {
		if !publicIP(item.IP) {
			return nil, errors.New("目标地址属于内网或保留地址")
		}
		conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(item.IP.String(), port))
		if err == nil {
			return conn, nil
		}
	}
	return nil, errors.New("无法连接目标主机")
}
