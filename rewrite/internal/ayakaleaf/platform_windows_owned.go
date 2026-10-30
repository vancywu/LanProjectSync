//go:build windows

package ayakaleaf

import (
	"bufio"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

const (
	ubuntuWSLRootFS = "ubuntu-noble-wsl-amd64-wsl.rootfs.tar.gz"
	ubuntuWSLBase   = "https://cloud-images.ubuntu.com/wsl/releases/noble/current/"
)

type ownedDistroMarker struct {
	Schema  int    `json:"schema"`
	Name    string `json:"name"`
	Install string `json:"install"`
}

func appDistroPresent(ctx context.Context, dataDir string) (bool, error) {
	registered, err := registeredDistro(ctx, appDistroName)
	if err != nil || !registered {
		return registered, err
	}
	if err := validateOwnedDistro(dataDir); err != nil {
		return false, err
	}
	return true, nil
}

func ensureAppDistro(ctx context.Context, dataDir string, progress func(string)) (string, error) {
	if err := platformSupported(ctx); err != nil {
		return "", err
	}
	workCtx, cancel := context.WithTimeout(ctx, 90*time.Minute)
	defer cancel()
	present, err := appDistroPresent(workCtx, dataDir)
	if err != nil {
		return "", err
	}
	if !present {
		if err := importOwnedDistro(workCtx, dataDir, progress); err != nil {
			return "", err
		}
	}
	if progress != nil {
		progress("正在准备独立 Docker 环境")
	}
	if err := provisionDocker(workCtx, appDistroName); err != nil {
		return "", err
	}
	return appDistroName, nil
}

func registeredDistro(ctx context.Context, wanted string) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "wsl.exe", "--list", "--quiet")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	output, err := cmd.CombinedOutput()
	if err != nil {
		return false, fmt.Errorf("读取 WSL 发行版列表失败：%s", strings.TrimSpace(decodeWindowsOutput(output)))
	}
	for _, line := range strings.Split(decodeWindowsOutput(output), "\n") {
		line = strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		line = strings.TrimSpace(strings.TrimPrefix(line, "*"))
		if strings.EqualFold(line, wanted) {
			return true, nil
		}
	}
	return false, nil
}

func validateOwnedDistro(dataDir string) error {
	root := filepath.Join(dataDir, "wsl")
	marker := filepath.Join(dataDir, "wsl-owner.json")
	rootInfo, rootErr := os.Lstat(root)
	markerInfo, markerErr := os.Lstat(marker)
	if rootErr != nil || markerErr != nil || !rootInfo.IsDir() || rootInfo.Mode()&os.ModeSymlink != 0 || !markerInfo.Mode().IsRegular() || markerInfo.Mode()&os.ModeSymlink != 0 || markerInfo.Size() > 4096 {
		return errors.New("发现同名 WSL 发行版，但不能确认它由 GeneralStore 创建；为保护数据已停止操作")
	}
	raw, err := os.ReadFile(marker)
	if err != nil {
		return err
	}
	var saved ownedDistroMarker
	if json.Unmarshal(raw, &saved) != nil || saved.Schema != 1 || saved.Name != appDistroName {
		return errors.New("Ayakaleaf 独立环境所有权标记无效；为保护数据已停止操作")
	}
	install, err := filepath.Abs(root)
	if err != nil || !strings.EqualFold(filepath.Clean(install), filepath.Clean(saved.Install)) {
		return errors.New("Ayakaleaf 独立环境位置与安装记录不匹配；为保护数据已停止操作")
	}
	return nil
}

func importOwnedDistro(ctx context.Context, dataDir string, progress func(string)) error {
	root := filepath.Join(dataDir, "wsl")
	marker := filepath.Join(dataDir, "wsl-owner.json")
	if _, err := os.Lstat(marker); err == nil {
		return errors.New("Ayakaleaf WSL 安装记录存在但发行版未注册；请先修复该环境")
	} else if !os.IsNotExist(err) {
		return err
	}
	if entries, err := os.ReadDir(root); err == nil && len(entries) != 0 {
		return errors.New("Ayakaleaf WSL 目录已存在内容；为保护数据已停止安装")
	} else if err != nil && !os.IsNotExist(err) {
		return err
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		return err
	}
	bootstrap := filepath.Join(dataDir, "wsl-bootstrap")
	if err := os.MkdirAll(bootstrap, 0700); err != nil {
		return err
	}
	archive := filepath.Join(bootstrap, ubuntuWSLRootFS)
	tarPath := filepath.Join(bootstrap, "ubuntu-noble-wsl-amd64-wsl.rootfs.tar")
	defer os.Remove(archive)
	defer os.Remove(archive + ".part")
	defer os.Remove(tarPath)
	if progress != nil {
		progress("正在下载 Ubuntu 24.04 运行环境")
	}
	if err := downloadUbuntuRootFS(ctx, archive); err != nil {
		return err
	}
	if progress != nil {
		progress("正在解压并导入独立 WSL 环境")
	}
	if err := unpackRootFS(archive, tarPath); err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, "wsl.exe", "--import", appDistroName, root, tarPath, "--version", "2")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	output, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("导入 Ayakaleaf 独立 WSL 环境失败：%s", strings.TrimSpace(decodeWindowsOutput(output)))
	}
	install, err := filepath.Abs(root)
	if err != nil {
		return err
	}
	markerData, err := json.Marshal(ownedDistroMarker{Schema: 1, Name: appDistroName, Install: install})
	if err != nil {
		return err
	}
	if err := os.WriteFile(marker, markerData, 0600); err != nil {
		return err
	}
	return configureSystemd(ctx, appDistroName)
}

func downloadUbuntuRootFS(ctx context.Context, destination string) error {
	client := &http.Client{Timeout: 30 * time.Minute, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if req.URL.Scheme != "https" || req.URL.Host != "cloud-images.ubuntu.com" || len(via) > 3 {
			return errors.New("Ubuntu 运行环境下载地址无效")
		}
		return nil
	}}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, ubuntuWSLBase+"SHA256SUMS", nil)
	if err != nil {
		return err
	}
	resp, err := client.Do(request)
	if err != nil {
		return fmt.Errorf("下载 Ubuntu 校验清单失败：%w", err)
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return fmt.Errorf("Ubuntu 校验清单返回 HTTP %d", resp.StatusCode)
	}
	sums, readErr := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	resp.Body.Close()
	if readErr != nil {
		return readErr
	}
	expected := ""
	scanner := bufio.NewScanner(strings.NewReader(string(sums)))
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) == 2 && filepath.Base(fields[1]) == ubuntuWSLRootFS {
			expected = strings.ToLower(fields[0])
			break
		}
	}
	if len(expected) != sha256.Size*2 {
		return errors.New("Ubuntu 校验清单中没有找到目标运行环境")
	}
	if _, err := hex.DecodeString(expected); err != nil {
		return errors.New("Ubuntu 校验值格式无效")
	}
	request, err = http.NewRequestWithContext(ctx, http.MethodGet, ubuntuWSLBase+ubuntuWSLRootFS, nil)
	if err != nil {
		return err
	}
	resp, err = client.Do(request)
	if err != nil {
		return fmt.Errorf("下载 Ubuntu 运行环境失败：%w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.ContentLength > 2<<30 {
		return fmt.Errorf("Ubuntu 运行环境响应无效（HTTP %d）", resp.StatusCode)
	}
	tmp := destination + ".part"
	file, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	hash := sha256.New()
	_, copyErr := io.Copy(io.MultiWriter(file, hash), io.LimitReader(resp.Body, (2<<30)+1))
	syncErr := file.Sync()
	closeErr := file.Close()
	if copyErr != nil {
		return copyErr
	}
	if syncErr != nil {
		return syncErr
	}
	if closeErr != nil {
		return closeErr
	}
	if info, statErr := os.Stat(tmp); statErr != nil || info.Size() > 2<<30 || !strings.EqualFold(hex.EncodeToString(hash.Sum(nil)), expected) {
		return errors.New("Ubuntu 运行环境 SHA-256 校验失败")
	}
	return os.Rename(tmp, destination)
}

func unpackRootFS(archive, target string) error {
	input, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer input.Close()
	reader, err := gzip.NewReader(input)
	if err != nil {
		return fmt.Errorf("Ubuntu WSL 镜像格式无效：%w", err)
	}
	defer reader.Close()
	output, err := os.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(output, io.LimitReader(reader, 8<<30))
	syncErr := output.Sync()
	closeErr := output.Close()
	if copyErr != nil {
		return copyErr
	}
	if syncErr != nil {
		return syncErr
	}
	return closeErr
}

func configureSystemd(ctx context.Context, distro string) error {
	script := `set -euo pipefail
cat > /etc/wsl.conf <<'EOF'
[boot]
systemd=true
EOF`
	if _, err := runWSL(ctx, distro, script); err != nil {
		return fmt.Errorf("启用 Ayakaleaf WSL systemd 失败：%w", err)
	}
	cmd := exec.CommandContext(ctx, "wsl.exe", "--terminate", distro)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	_, _ = cmd.CombinedOutput()
	return nil
}

func provisionDocker(ctx context.Context, distro string) error {
	if err := configureSystemd(ctx, distro); err != nil {
		return err
	}
	script := `set -euo pipefail
export DEBIAN_FRONTEND=noninteractive
apt-get update
apt-get install -y --no-install-recommends ca-certificates curl git docker.io docker-compose-v2
systemctl disable docker docker.socket >/dev/null 2>&1 || true
systemctl start docker
docker info >/dev/null
docker compose version >/dev/null`
	if _, err := runWSL(ctx, distro, script); err != nil {
		return fmt.Errorf("准备独立 Docker 环境失败：%w", err)
	}
	return nil
}
