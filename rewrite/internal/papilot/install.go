package papilot

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

func runtimeOS() string { return runtime.GOOS + "/" + runtime.GOARCH }

func (m *Manager) fetchLatest(ctx context.Context) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, npmLatest, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "application/json")
	client := &http.Client{Timeout: 20 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("查询 Papilot 稳定版失败：%w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("查询 Papilot 稳定版失败：npm registry 返回 HTTP %d", resp.StatusCode)
	}
	var release struct {
		Version string `json:"version"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&release); err != nil {
		return "", fmt.Errorf("读取 Papilot 稳定版信息失败：%w", err)
	}
	if !stableVersion.MatchString(release.Version) {
		return "", fmt.Errorf("npm registry 返回了无效的 Papilot 版本：%q", release.Version)
	}
	return release.Version, nil
}

func (m *Manager) ensureNode(ctx context.Context) error {
	if runtimeOS() != "windows/amd64" {
		return errors.New("Papilot 集成目前支持 Windows x64。")
	}
	nodeExe := filepath.Join(m.nodeHome, "node.exe")
	npmCLI := filepath.Join(m.nodeHome, "node_modules", "npm", "bin", "npm-cli.js")
	if fileExists(nodeExe) && fileExists(npmCLI) {
		return nil
	}
	if err := os.MkdirAll(m.cacheDir, 0700); err != nil {
		return fmt.Errorf("创建 Papilot 缓存目录失败：%w", err)
	}
	archivePath := filepath.Join(m.cacheDir, "node-v"+nodeVersion+"-win-x64.zip")
	if !fileExists(archivePath) {
		m.setProgress("下载 Node.js " + nodeVersion + "…")
		url := "https://nodejs.org/dist/v" + nodeVersion + "/node-v" + nodeVersion + "-win-x64.zip"
		if err := downloadFile(ctx, url, archivePath); err != nil {
			return fmt.Errorf("下载 Node.js 运行时失败：%w", err)
		}
	}
	if err := os.MkdirAll(filepath.Dir(m.nodeHome), 0700); err != nil {
		return err
	}
	temp, err := os.MkdirTemp(filepath.Dir(m.nodeHome), ".node-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(temp)
	reader, err := zip.OpenReader(archivePath)
	if err != nil {
		return fmt.Errorf("打开 Node.js 压缩包失败：%w", err)
	}
	defer reader.Close()
	prefix := "node-v" + nodeVersion + "-win-x64/"
	for _, entry := range reader.File {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !strings.HasPrefix(entry.Name, prefix) {
			continue
		}
		relative := strings.TrimPrefix(entry.Name, prefix)
		if relative == "" {
			continue
		}
		clean := filepath.Clean(filepath.FromSlash(relative))
		if clean == "." || clean == ".." || filepath.IsAbs(clean) || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
			return fmt.Errorf("Node.js 压缩包路径无效：%s", entry.Name)
		}
		destination := filepath.Join(temp, clean)
		if entry.FileInfo().IsDir() {
			if err := os.MkdirAll(destination, 0700); err != nil {
				return err
			}
			continue
		}
		if !entry.Mode().IsRegular() {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(destination), 0700); err != nil {
			return err
		}
		source, err := entry.Open()
		if err != nil {
			return err
		}
		output, err := os.OpenFile(destination, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
		if err != nil {
			source.Close()
			return err
		}
		_, copyErr := io.Copy(output, contextReader{ctx: ctx, reader: source})
		closeOutputErr := output.Close()
		closeSourceErr := source.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeOutputErr != nil {
			return closeOutputErr
		}
		if closeSourceErr != nil {
			return closeSourceErr
		}
	}
	if !fileExists(filepath.Join(temp, "node.exe")) || !fileExists(filepath.Join(temp, "node_modules", "npm", "bin", "npm-cli.js")) {
		return errors.New("Node.js 压缩包缺少 node.exe 或 npm。")
	}
	if err := os.RemoveAll(m.nodeHome); err != nil {
		return err
	}
	if err := os.Rename(temp, m.nodeHome); err != nil {
		return fmt.Errorf("安装 Node.js 运行时失败：%w", err)
	}
	return nil
}

func (m *Manager) installVersion(ctx context.Context, version string) (string, error) {
	if err := os.MkdirAll(m.versions, 0700); err != nil {
		return "", err
	}
	stage, err := os.MkdirTemp(m.versions, ".install-")
	if err != nil {
		return "", err
	}
	nodeExe := filepath.Join(m.nodeHome, "node.exe")
	npmCLI := filepath.Join(m.nodeHome, "node_modules", "npm", "bin", "npm-cli.js")
	// The published server includes the web build. Install its Node dependencies
	// without resolving optional peers such as b4a's React Native runtime.
	cmd := exec.CommandContext(ctx, nodeExe, npmCLI, "install", "--prefix", stage, "--legacy-peer-deps", "--no-audit", "--no-fund", "--no-update-notifier", "papilot@"+version)
	hideConsole(cmd)
	cmd.Env = replaceEnv(os.Environ(), map[string]string{
		"PAPILOT_DATA":               m.dataDir,
		"PAPILOT_INSTALL_METHOD":     "managed",
		"NPM_CONFIG_CACHE":           m.cacheDir,
		"NPM_CONFIG_UPDATE_NOTIFIER": "false",
	})
	output, err := cmd.CombinedOutput()
	if writeErr := m.writeLog("install-"+version+".log", output); writeErr != nil {
		os.RemoveAll(stage)
		return "", writeErr
	}
	if err != nil {
		os.RemoveAll(stage)
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", fmt.Errorf("安装 Papilot %s 失败（日志：%s）：%s", version, filepath.Join(m.logDir, "install-"+version+".log"), outputTail(output, 1200))
	}
	packageFile := filepath.Join(stage, "node_modules", "papilot", "package.json")
	var installed struct {
		Version string `json:"version"`
	}
	raw, err := os.ReadFile(packageFile)
	if err != nil {
		os.RemoveAll(stage)
		return "", fmt.Errorf("Papilot 安装包缺少 package.json：%w", err)
	}
	if err := json.Unmarshal(raw, &installed); err != nil || installed.Version != version {
		os.RemoveAll(stage)
		return "", fmt.Errorf("Papilot 安装版本不匹配：需要 %s，得到 %q", version, installed.Version)
	}
	return stage, nil
}

func downloadFile(ctx context.Context, url, destination string) error {
	if err := os.MkdirAll(filepath.Dir(destination), 0700); err != nil {
		return err
	}
	temp, err := os.CreateTemp(filepath.Dir(destination), ".download-")
	if err != nil {
		return err
	}
	tempPath := temp.Name()
	defer os.Remove(tempPath)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		temp.Close()
		return err
	}
	client := &http.Client{Timeout: 15 * time.Minute}
	resp, err := client.Do(req)
	if err != nil {
		temp.Close()
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		temp.Close()
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	if _, err := io.Copy(temp, resp.Body); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tempPath, destination); err != nil {
		return err
	}
	return nil
}

func (m *Manager) writeLog(name string, content []byte) error {
	if err := os.MkdirAll(m.logDir, 0700); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(m.logDir, name), content, 0600)
}

func replaceEnv(environment []string, values map[string]string) []string {
	updated := make([]string, 0, len(environment)+len(values))
	for _, entry := range environment {
		key, _, ok := strings.Cut(entry, "=")
		if !ok {
			updated = append(updated, entry)
			continue
		}
		remove := false
		for name := range values {
			if strings.EqualFold(name, key) {
				remove = true
				break
			}
		}
		if !remove {
			updated = append(updated, entry)
		}
	}
	for key, value := range values {
		updated = append(updated, key+"="+value)
	}
	return updated
}

func outputTail(output []byte, limit int) string {
	text := strings.TrimSpace(string(output))
	if len(text) > limit {
		text = text[len(text)-limit:]
	}
	if text == "" {
		return "npm 未返回错误详情。"
	}
	return text
}
