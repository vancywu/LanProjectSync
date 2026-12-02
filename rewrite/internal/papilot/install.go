package papilot

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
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

func supportedRuntime() bool {
	osArch := runtimeOS()
	return osArch == "windows/amd64" || osArch == "darwin/arm64"
}

func nodeExecutable(nodeHome string) string {
	if runtimeOS() == "darwin/arm64" {
		return filepath.Join(nodeHome, "bin", "node")
	}
	return filepath.Join(nodeHome, "node.exe")
}

func npmCLIPath(nodeHome string) string {
	if runtimeOS() == "darwin/arm64" {
		return filepath.Join(nodeHome, "lib", "node_modules", "npm", "bin", "npm-cli.js")
	}
	return filepath.Join(nodeHome, "node_modules", "npm", "bin", "npm-cli.js")
}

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
	if !supportedRuntime() {
		return errors.New("Papilot 集成目前支持 Windows x64 与 macOS Apple Silicon。")
	}
	nodeExe := nodeExecutable(m.nodeHome)
	npmCLI := npmCLIPath(m.nodeHome)
	if fileExists(nodeExe) && fileExists(npmCLI) {
		return nil
	}
	if err := os.MkdirAll(m.cacheDir, 0700); err != nil {
		return fmt.Errorf("创建 Papilot 缓存目录失败：%w", err)
	}
	archiveName := "node-v" + nodeVersion + "-win-x64.zip"
	prefix := "node-v" + nodeVersion + "-win-x64/"
	if runtimeOS() == "darwin/arm64" {
		archiveName = "node-v" + nodeVersion + "-darwin-arm64.tar.gz"
		prefix = "node-v" + nodeVersion + "-darwin-arm64/"
	}
	archivePath := filepath.Join(m.cacheDir, archiveName)
	if !fileExists(archivePath) {
		m.setProgress("下载 Node.js " + nodeVersion + "…")
		url := "https://nodejs.org/dist/v" + nodeVersion + "/" + archiveName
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
	if runtimeOS() == "darwin/arm64" {
		if err := extractNodeTarGz(ctx, archivePath, prefix, temp); err != nil {
			return err
		}
	} else {
		if err := extractNodeZip(ctx, archivePath, prefix, temp); err != nil {
			return err
		}
	}
	if !fileExists(nodeExecutable(temp)) || !fileExists(npmCLIPath(temp)) {
		return errors.New("Node.js 压缩包缺少 node 或 npm。")
	}
	if err := os.RemoveAll(m.nodeHome); err != nil {
		return err
	}
	if err := os.Rename(temp, m.nodeHome); err != nil {
		return fmt.Errorf("安装 Node.js 运行时失败：%w", err)
	}
	return nil
}

func extractNodeZip(ctx context.Context, archivePath, prefix, temp string) error {
	reader, err := zip.OpenReader(archivePath)
	if err != nil {
		return fmt.Errorf("打开 Node.js 压缩包失败：%w", err)
	}
	defer reader.Close()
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
	return nil
}

func extractNodeTarGz(ctx context.Context, archivePath, prefix, temp string) error {
	file, err := os.Open(archivePath)
	if err != nil {
		return fmt.Errorf("打开 Node.js 压缩包失败：%w", err)
	}
	defer file.Close()
	gz, err := gzip.NewReader(file)
	if err != nil {
		return fmt.Errorf("解压 Node.js 压缩包失败：%w", err)
	}
	defer gz.Close()

	absTemp, err := filepath.Abs(temp)
	if err != nil {
		return err
	}
	tr := tar.NewReader(gz)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		header, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("读取 Node.js 压缩包失败：%w", err)
		}
		name := strings.TrimPrefix(header.Name, "./")
		if !strings.HasPrefix(name, prefix) {
			continue
		}
		relative := strings.TrimPrefix(name, prefix)
		if relative == "" {
			continue
		}
		clean := filepath.Clean(filepath.FromSlash(relative))
		if clean == "." || clean == ".." || filepath.IsAbs(clean) || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
			return fmt.Errorf("Node.js 压缩包路径无效：%s", header.Name)
		}
		destination := filepath.Join(absTemp, clean)
		switch header.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(destination, 0700); err != nil {
				return err
			}
		case tar.TypeReg, tar.TypeRegA:
			if err := os.MkdirAll(filepath.Dir(destination), 0700); err != nil {
				return err
			}
			mode := os.FileMode(header.Mode)&os.ModePerm | 0600
			output, err := os.OpenFile(destination, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode)
			if err != nil {
				return err
			}
			_, copyErr := io.Copy(output, contextReader{ctx: ctx, reader: tr})
			chmodErr := output.Chmod(mode)
			closeErr := output.Close()
			if copyErr != nil {
				return copyErr
			}
			if chmodErr != nil {
				return chmodErr
			}
			if closeErr != nil {
				return closeErr
			}
		case tar.TypeSymlink:
			if filepath.IsAbs(header.Linkname) || strings.HasPrefix(header.Linkname, "/") {
				return fmt.Errorf("Node.js 压缩包链接目标无效：%s -> %s", header.Name, header.Linkname)
			}
			resolved := filepath.Clean(filepath.Join(filepath.Dir(destination), filepath.FromSlash(header.Linkname)))
			rel, relErr := filepath.Rel(absTemp, resolved)
			if relErr != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				return fmt.Errorf("Node.js 压缩包链接越界：%s -> %s", header.Name, header.Linkname)
			}
			if err := os.MkdirAll(filepath.Dir(destination), 0700); err != nil {
				return err
			}
			_ = os.Remove(destination)
			if err := os.Symlink(header.Linkname, destination); err != nil {
				return err
			}
		}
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
	nodeExe := nodeExecutable(m.nodeHome)
	npmCLI := npmCLIPath(m.nodeHome)
	// The published server includes the web build. Install its Node dependencies
	// without resolving optional peers such as b4a's React Native runtime.
	cmd := exec.CommandContext(ctx, nodeExe, npmCLI, "install", "--prefix", stage, "--legacy-peer-deps", "--no-audit", "--no-fund", "--no-update-notifier", "papilot@"+version)
	hideConsole(cmd)
	cmd.Env = augmentProcessEnv(replaceEnv(os.Environ(), map[string]string{
		"PAPILOT_DATA":               m.dataDir,
		"PAPILOT_INSTALL_METHOD":     "managed",
		"NPM_CONFIG_CACHE":           m.cacheDir,
		"NPM_CONFIG_UPDATE_NOTIFIER": "false",
	}))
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
