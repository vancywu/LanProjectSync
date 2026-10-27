package main

import (
	_ "embed"
	"fmt"
	"strconv"
	"strings"
)

// VERSION 是版本与发布序号的单一来源。
// 它同时服务两侧：
//   - build.ps1 / release.ps1 / verify.ps1 读取它作为脚本默认值，并用 -ldflags 注入；
//   - 这里的 go:embed 让未经 -ldflags 注入的构建（wails dev、直接 go build）也拿到同一份版本。
//
// 未被注入的变量保持空字符串，因此可以区分“脚本注入的版本”和“VERSION 文件的默认版本”。
//
//go:embed VERSION
var versionFile string

// versionDefaults 是 VERSION 文件解析出的四个字段。
type versionDefaults struct {
	AppVersion       string
	ReleaseSequence  string
	FrontendVersion  string
	FrontendSequence string
}

// parseVersionFile 解析 VERSION 的 key = value 行。序号必须是正整数，版本号不能为空。
func parseVersionFile(text string) (versionDefaults, error) {
	out := versionDefaults{}
	// VERSION 带 UTF-8 BOM：PowerShell 5.1 需要它才能按 UTF-8 解码中文注释（见 scripts/version.ps1）。
	// Go 侧必须显式去掉，否则第一个键会被读成 "\ufeffversion"。
	text = strings.TrimPrefix(text, "\ufeff")
	for index, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, found := strings.Cut(line, "=")
		if !found {
			return out, fmt.Errorf("VERSION 第 %d 行缺少 \"=\"：%s", index+1, line)
		}
		key = strings.ToLower(strings.TrimSpace(key))
		value = strings.TrimSpace(value)
		if value == "" {
			return out, fmt.Errorf("VERSION 的 %s 为空", key)
		}
		switch key {
		case "version":
			out.AppVersion = value
		case "sequence":
			if e := checkPositiveInteger(value); e != nil {
				return out, fmt.Errorf("VERSION 的 sequence 无效：%w", e)
			}
			out.ReleaseSequence = value
		case "frontend_version":
			out.FrontendVersion = value
		case "frontend_sequence":
			if e := checkPositiveInteger(value); e != nil {
				return out, fmt.Errorf("VERSION 的 frontend_sequence 无效：%w", e)
			}
			out.FrontendSequence = value
		default:
			return out, fmt.Errorf("VERSION 含未知字段：%s", key)
		}
	}
	missing := make([]string, 0, 4)
	if out.AppVersion == "" {
		missing = append(missing, "version")
	}
	if out.ReleaseSequence == "" {
		missing = append(missing, "sequence")
	}
	if out.FrontendVersion == "" {
		missing = append(missing, "frontend_version")
	}
	if out.FrontendSequence == "" {
		missing = append(missing, "frontend_sequence")
	}
	if len(missing) > 0 {
		return out, fmt.Errorf("VERSION 缺少字段：%s", strings.Join(missing, "、"))
	}
	return out, nil
}

func checkPositiveInteger(text string) error {
	value, e := strconv.ParseUint(text, 10, 64)
	if e != nil {
		return fmt.Errorf("不是无符号整数：%s", text)
	}
	if value == 0 {
		return fmt.Errorf("序号必须大于 0")
	}
	return nil
}

// applyVersionFile 用 VERSION 文件补齐没有被 -ldflags 注入的版本变量。
// 返回 true 表示走了 VERSION 回退；解析失败返回 error，调用方必须明确失败而不是静默用空版本。
func applyVersionFile() (bool, error) {
	defaults, e := parseVersionFile(versionFile)
	if e != nil {
		return false, e
	}
	used := false
	if appVersion == "" {
		appVersion = defaults.AppVersion
		used = true
	}
	if releaseSequence == "" {
		releaseSequence = defaults.ReleaseSequence
		used = true
	}
	if frontendVersion == "" {
		frontendVersion = defaults.FrontendVersion
		used = true
	}
	if frontendSequence == "" {
		frontendSequence = defaults.FrontendSequence
		used = true
	}
	if e := checkPositiveInteger(releaseSequence); e != nil {
		return used, fmt.Errorf("releaseSequence 无效：%w", e)
	}
	if e := checkPositiveInteger(frontendSequence); e != nil {
		return used, fmt.Errorf("frontendSequence 无效：%w", e)
	}
	if appVersion == "" {
		return used, fmt.Errorf("appVersion 为空")
	}
	return used, nil
}

// versionSummary 供 --self-test 与诊断输出使用，明确指出本次运行的版本来源。
func versionSummary() string {
	source := "VERSION"
	if buildVersionInjected {
		source = "ldflags"
	}
	return fmt.Sprintf("%s+%s (%s)", appVersion, releaseSequence, source)
}

// buildVersionInjected 由构建脚本在注入了 -ldflags 时一并置为 true，便于诊断“这个 EXE 的版本从哪来”。
var buildVersionInjected = false

// init 只在未经注入时尝试 VERSION 回退。解析失败不 panic：保持变量为空，由 main 显式报错退出。
func init() {
	if appVersion != "" && releaseSequence != "" && frontendVersion != "" && frontendSequence != "" {
		buildVersionInjected = true
	}
}

// requireVersion 在任何真实运行前确认版本可用，失败时返回可操作的错误。
func requireVersion() error {
	_, e := applyVersionFile()
	return e
}
