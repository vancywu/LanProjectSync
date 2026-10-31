//go:build windows

package ayakaleaf

import (
	"archive/tar"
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
	"path"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/windows/registry"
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
	if err := validateRegisteredDistroPath(dataDir); err != nil {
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
	if err := validateManagedDataDir(dataDir); err != nil {
		return err
	}
	return validateOwnedInstallRecord(dataDir, true)
}

func validateManagedDataDir(dataDir string) error {
	abs, err := filepath.Abs(dataDir)
	if err != nil {
		return err
	}
	if !strings.EqualFold(filepath.Base(filepath.Clean(abs)), "ayakaleaf-pro") || !strings.EqualFold(filepath.Base(filepath.Dir(abs)), "integrations") {
		return errors.New("Ayakaleaf 管理目录位置不符合预期；为保护数据已停止操作")
	}
	info, err := os.Lstat(abs)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("Ayakaleaf 管理目录无效或是符号链接；为保护数据已停止操作")
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil || !strings.EqualFold(filepath.Clean(abs), filepath.Clean(resolved)) {
		return errors.New("Ayakaleaf 管理目录经过符号链接；为保护数据已停止操作")
	}
	return nil
}

func validateOwnedInstallRecord(dataDir string, requireRoot bool) error {
	root := filepath.Join(dataDir, "wsl")
	marker := filepath.Join(dataDir, "wsl-owner.json")
	rootInfo, rootErr := os.Lstat(root)
	markerInfo, markerErr := os.Lstat(marker)
	if (requireRoot && rootErr != nil) || (!os.IsNotExist(rootErr) && rootErr != nil) || (rootErr == nil && (!rootInfo.IsDir() || rootInfo.Mode()&os.ModeSymlink != 0)) {
		return errors.New("发现同名 WSL 发行版，但不能确认它由 GeneralStore 创建；为保护数据已停止操作")
	}
	if os.IsNotExist(markerErr) && !requireRoot {
		// An interrupted import may leave only files in our private integration
		// directory. It is safe to clean those files only when no distro is
		// registered under the managed name.
		return nil
	}
	if markerErr != nil || !markerInfo.Mode().IsRegular() || markerInfo.Mode()&os.ModeSymlink != 0 || markerInfo.Size() > 4096 {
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

func validateRegisteredDistroPath(dataDir string) error {
	root, err := filepath.Abs(filepath.Join(dataDir, "wsl"))
	if err != nil {
		return err
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return err
	}
	rootPath := normalizeWindowsPath(root)
	key, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Lxss`, registry.READ)
	if err != nil {
		return fmt.Errorf("读取 WSL 注册信息失败：%w", err)
	}
	defer key.Close()
	entries, err := key.ReadSubKeyNames(-1)
	if err != nil {
		return fmt.Errorf("读取 WSL 注册信息失败：%w", err)
	}
	matches := 0
	for _, entryName := range entries {
		entry, err := registry.OpenKey(key, entryName, registry.READ)
		if err != nil {
			continue
		}
		name, _, nameErr := entry.GetStringValue("DistributionName")
		if nameErr == nil && strings.EqualFold(name, appDistroName) {
			matches++
			basePath, _, pathErr := entry.GetStringValue("BasePath")
			entry.Close()
			if pathErr != nil {
				return fmt.Errorf("读取 GeneralStore-Ayakaleaf 安装位置失败：%w", pathErr)
			}
			if normalizeWindowsPath(basePath) != rootPath {
				return errors.New("WSL 中同名发行版的位置与 GeneralStore 安装记录不符；为保护其他环境已停止操作")
			}
			continue
		}
		entry.Close()
	}
	if matches != 1 {
		return errors.New("无法唯一确认 GeneralStore-Ayakaleaf 的 WSL 注册位置；为保护其他环境已停止操作")
	}
	return nil
}

func normalizeWindowsPath(path string) string {
	path = strings.TrimPrefix(path, `\\?\`)
	return strings.ToLower(filepath.Clean(path))
}

func (m *Manager) exportAyakaleafProjects(ctx context.Context) (string, error) {
	if _, err := os.Lstat(m.dataDir); os.IsNotExist(err) {
		return "", nil
	} else if err != nil {
		return "", err
	}
	if err := validateManagedDataDir(m.dataDir); err != nil {
		return "", err
	}
	present, err := appDistroPresent(ctx, m.dataDir)
	if err != nil {
		return "", err
	}
	generalStoreDir, err := filepath.Abs(filepath.Dir(filepath.Dir(m.dataDir)))
	if err != nil {
		return "", err
	}
	storeInfo, err := os.Lstat(generalStoreDir)
	if err != nil || !storeInfo.IsDir() || storeInfo.Mode()&os.ModeSymlink != 0 {
		return "", errors.New("GeneralStore 数据目录无效；为保护论文项目已停止卸载")
	}
	resolvedStoreDir, err := filepath.EvalSymlinks(generalStoreDir)
	if err != nil || !strings.EqualFold(filepath.Clean(generalStoreDir), filepath.Clean(resolvedStoreDir)) {
		return "", errors.New("GeneralStore 数据目录经过符号链接；为保护论文项目已停止卸载")
	}

	preserveDir := filepath.Join(generalStoreDir, "Ayakaleaf-Projects-Preserved")
	createdPreserveDir := false
	if info, statErr := os.Lstat(preserveDir); statErr == nil {
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return "", errors.New("论文项目保留目录不是普通文件夹；为保护数据已停止卸载")
		}
	} else if !os.IsNotExist(statErr) {
		return "", statErr
	} else if err := os.Mkdir(preserveDir, 0700); err != nil {
		return "", fmt.Errorf("创建论文项目保留目录失败：%w", err)
	} else {
		createdPreserveDir = true
	}
	resolvedPreserveDir, err := filepath.EvalSymlinks(preserveDir)
	if err != nil || !strings.EqualFold(filepath.Clean(preserveDir), filepath.Clean(resolvedPreserveDir)) {
		return "", errors.New("论文项目保留目录经过符号链接；为保护数据已停止卸载")
	}

	archiveCreated := false
	defer func() {
		if createdPreserveDir && !archiveCreated {
			_ = os.Remove(preserveDir)
		}
	}()
	stamp := time.Now().Format("20060102-150405-000000000")
	if present {
		wslSources := []struct {
			name       string
			base       string
			stopDocker bool
		}{
			{name: "wsl", base: "$GENERALSTORE_AYAKALEAF_BASE", stopDocker: true},
			{name: "legacy-wsl", base: "$HOME/.local/share/lanprojectsync/ayakaleaf-pro"},
		}
		for _, source := range wslSources {
			archivePath := filepath.Join(preserveDir, "ayakaleaf-projects-"+source.name+"-"+stamp+".tar.gz")
			partialPath := archivePath + ".partial"
			partial, err := os.OpenFile(partialPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
			if err != nil {
				return "", fmt.Errorf("创建论文项目归档失败：%w", err)
			}
			if err := partial.Close(); err != nil {
				_ = os.Remove(partialPath)
				return "", err
			}
			defer os.Remove(partialPath)

			output, err := m.runWSLTimeout(ctx, appDistroName, exportAyakaleafProjectsFromBaseScript(partialPath, source.base, source.stopDocker), 90*time.Minute)
			m.captureOutput(output)
			if err != nil {
				return "", fmt.Errorf("导出 %s 中的论文项目数据失败：%w", source.name, err)
			}
			if strings.Contains(output, "GENERALSTORE_AYAKALEAF_PROJECT_ARCHIVE_CREATED") {
				if err := verifyAyakaleafProjectArchive(partialPath); err != nil {
					return "", fmt.Errorf("论文项目归档校验失败：%w", err)
				}
				if err := os.Rename(partialPath, archivePath); err != nil {
					return "", fmt.Errorf("保存论文项目归档失败：%w", err)
				}
				archiveCreated = true
			} else if !strings.Contains(output, "GENERALSTORE_AYAKALEAF_NO_PROJECT_DATA") {
				return "", errors.New("论文项目归档未完成；为保护数据已停止卸载")
			}
		}
	}

	createdLocalArchive, err := archiveLocalAyakaleafProjects(preserveDir, stamp, m.dataDir)
	if err != nil {
		return "", fmt.Errorf("导出本机暂存的论文项目数据失败：%w", err)
	}
	archiveCreated = archiveCreated || createdLocalArchive
	if !archiveCreated {
		return "", nil
	}
	return preserveDir, nil
}

func archiveLocalAyakaleafProjects(preserveDir, stamp, dataDir string) (bool, error) {
	candidates := []struct {
		path   string
		prefix string
	}{
		{path: filepath.Join(dataDir, "persistent", "overleaf"), prefix: "windows-data/persistent/overleaf"},
		{path: filepath.Join(dataDir, "persistent", "mongo"), prefix: "windows-data/persistent/mongo"},
		{path: filepath.Join(dataDir, "persistent", "git-bridge"), prefix: "windows-data/persistent/git-bridge"},
		{path: filepath.Join(dataDir, "toolkit", "data"), prefix: "windows-data/toolkit/data"},
	}
	hasData := false
	for _, candidate := range candidates {
		info, err := os.Lstat(candidate.path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return false, err
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return false, fmt.Errorf("项目数据路径 %s 类型异常；为保护数据已停止卸载", filepath.Base(candidate.path))
		}
		entries, err := os.ReadDir(candidate.path)
		if err != nil {
			return false, err
		}
		if len(entries) > 0 {
			hasData = true
		}
	}
	if !hasData {
		return false, nil
	}
	archivePath := filepath.Join(preserveDir, "ayakaleaf-projects-local-"+stamp+".tar.gz")
	partialPath := archivePath + ".partial"
	partial, err := os.OpenFile(partialPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return false, err
	}
	if err := partial.Close(); err != nil {
		_ = os.Remove(partialPath)
		return false, err
	}
	defer os.Remove(partialPath)
	f, err := os.OpenFile(partialPath, os.O_WRONLY|os.O_TRUNC, 0600)
	if err != nil {
		return false, err
	}
	gz := gzip.NewWriter(f)
	tarWriter := tar.NewWriter(gz)
	for _, candidate := range candidates {
		_, err := os.Lstat(candidate.path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			_ = tarWriter.Close()
			_ = gz.Close()
			_ = f.Close()
			return false, err
		}
		entries, err := os.ReadDir(candidate.path)
		if err != nil {
			_ = tarWriter.Close()
			_ = gz.Close()
			_ = f.Close()
			return false, err
		}
		if len(entries) == 0 {
			continue
		}
		if err := addAyakaleafDirectoryToArchive(tarWriter, candidate.path, candidate.prefix); err != nil {
			_ = tarWriter.Close()
			_ = gz.Close()
			_ = f.Close()
			return false, err
		}
	}
	if err := tarWriter.Close(); err != nil {
		_ = gz.Close()
		_ = f.Close()
		return false, err
	}
	if err := gz.Close(); err != nil {
		_ = f.Close()
		return false, err
	}
	if err := f.Close(); err != nil {
		return false, err
	}
	if err := verifyAyakaleafProjectArchive(partialPath); err != nil {
		return false, fmt.Errorf("本机论文项目归档校验失败：%w", err)
	}
	if err := os.Rename(partialPath, archivePath); err != nil {
		return false, err
	}
	return true, nil
}

func addAyakaleafDirectoryToArchive(writer *tar.Writer, source, prefix string) error {
	return filepath.WalkDir(source, func(filePath string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		info, err := os.Lstat(filePath)
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(source, filePath)
		if err != nil {
			return err
		}
		name := prefix
		if relative != "." {
			name = path.Join(prefix, filepath.ToSlash(relative))
		}
		link := ""
		if info.Mode()&os.ModeSymlink != 0 {
			link, err = os.Readlink(filePath)
			if err != nil {
				return err
			}
			if err := validateArchiveLink(name, filepath.ToSlash(link), true); err != nil {
				return err
			}
		} else if !info.IsDir() && !info.Mode().IsRegular() {
			return fmt.Errorf("论文项目中包含无法安全导出的文件：%s", entry.Name())
		}
		header, err := tar.FileInfoHeader(info, link)
		if err != nil {
			return err
		}
		header.Name = name
		if err := writer.WriteHeader(header); err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		file, err := os.Open(filePath)
		if err != nil {
			return err
		}
		_, copyErr := io.Copy(writer, file)
		closeErr := file.Close()
		if copyErr != nil {
			return copyErr
		}
		return closeErr
	})
}

func exportAyakaleafProjectsFromBaseScript(windowsArchivePath, baseExpression string, stopDocker bool) string {
	script := `set -euo pipefail
BASE=` + baseExpression + `
ROOT="$BASE/toolkit"
[ -d "$BASE" ] || { echo GENERALSTORE_AYAKALEAF_NO_PROJECT_DATA; exit 0; }
[ ! -L "$BASE" ] || { echo 'Ayakaleaf data directory is a symlink; refusing to export.' >&2; exit 1; }
`
	if stopDocker {
		script += `if command -v docker >/dev/null 2>&1 && docker info >/dev/null 2>&1; then
  if [ -x "$ROOT/bin/stop" ] && [ -f "$ROOT/config/overleaf.rc" ]; then
    (cd "$ROOT" && bash ./bin/stop)
  fi
  if command -v systemctl >/dev/null 2>&1; then systemctl stop docker.service docker.socket; fi
fi
`
	}
	script += `
set --
for relative in persistent/overleaf persistent/mongo persistent/git-bridge toolkit/data; do
  source="$BASE/$relative"
  [ ! -L "$source" ] || { echo "Ayakaleaf project data path is a symlink: $relative" >&2; exit 1; }
  if [ -d "$source" ] && [ -n "$(find "$source" -mindepth 1 -print -quit)" ]; then set -- "$@" "$relative"; fi
done
if [ "$#" -eq 0 ]; then echo GENERALSTORE_AYAKALEAF_NO_PROJECT_DATA; exit 0; fi
WIN_ARCHIVE=` + shellQuote(windowsArchivePath) + `
ARCHIVE="$(wslpath -a "$WIN_ARCHIVE")"
tar -czf "$ARCHIVE" -C "$BASE" "$@"
echo GENERALSTORE_AYAKALEAF_PROJECT_ARCHIVE_CREATED`
	return script
}

func verifyAyakaleafProjectArchive(filePath string) error {
	info, err := os.Stat(filePath)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() == 0 {
		return errors.New("归档文件为空或类型无效")
	}
	f, err := os.Open(filePath)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gz.Close()
	archive := tar.NewReader(gz)
	entries := 0
	for {
		header, nextErr := archive.Next()
		if nextErr == io.EOF {
			break
		}
		if nextErr != nil {
			return nextErr
		}
		name := path.Clean(strings.TrimPrefix(filepath.ToSlash(header.Name), "./"))
		if path.IsAbs(name) || name == ".." || strings.HasPrefix(name, "../") {
			return errors.New("归档内含有越界路径")
		}
		if header.Typeflag == tar.TypeSymlink {
			if err := validateArchiveLink(name, header.Linkname, true); err != nil {
				return err
			}
		} else if header.Typeflag == tar.TypeLink {
			if err := validateArchiveLink(name, header.Linkname, false); err != nil {
				return err
			}
		}
		entries++
	}
	if entries == 0 {
		return errors.New("归档中没有论文项目内容")
	}
	return nil
}

func validateArchiveLink(name, target string, relativeToEntry bool) error {
	if target == "" || path.IsAbs(target) || filepath.IsAbs(target) ||
		(len(target) >= 2 && target[1] == ':') || strings.HasPrefix(target, `\\`) {
		return errors.New("归档内含有指向外部的链接")
	}
	base := "."
	if relativeToEntry {
		base = path.Dir(name)
	}
	resolved := path.Clean(path.Join(base, filepath.ToSlash(target)))
	if resolved == ".." || strings.HasPrefix(resolved, "../") {
		return errors.New("归档内含有指向外部的链接")
	}
	return nil
}

func uninstallOwnedDistro(ctx context.Context, dataDir string, removeManagerData bool) error {
	registered, err := registeredDistro(ctx, appDistroName)
	if err != nil {
		return err
	}
	if _, err := os.Lstat(dataDir); os.IsNotExist(err) {
		if registered {
			return errors.New("WSL 中仍注册着 GeneralStore-Ayakaleaf，但本机所有权目录已丢失；为保护其他环境已停止卸载")
		}
		return nil
	} else if err != nil {
		return err
	}
	if err := validateManagedDataDir(dataDir); err != nil {
		return err
	}
	if registered {
		if err := validateOwnedDistro(dataDir); err != nil {
			return err
		}
		if err := validateRegisteredDistroPath(dataDir); err != nil {
			return err
		}
		// Terminate only the explicitly owned distro. Do not use `wsl --shutdown`,
		// which would stop the user's other Ubuntu installations too.
		terminateCtx, terminateCancel := context.WithTimeout(ctx, 30*time.Second)
		terminate := exec.CommandContext(terminateCtx, "wsl.exe", "--terminate", appDistroName)
		terminate.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
		_, _ = terminate.CombinedOutput()
		terminateCancel()
		unregisterCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
		defer cancel()
		cmd := exec.CommandContext(unregisterCtx, "wsl.exe", "--unregister", appDistroName)
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
		output, err := cmd.CombinedOutput()
		if err != nil {
			return fmt.Errorf("注销 GeneralStore-Ayakaleaf 失败：%s", strings.TrimSpace(decodeWindowsOutput(output)))
		}
		registered, err = registeredDistro(unregisterCtx, appDistroName)
		if err != nil {
			return err
		}
		if registered {
			return errors.New("GeneralStore-Ayakaleaf 注销后仍出现在 WSL 列表中；为保护数据已停止清理")
		}
	} else if err := validateOwnedInstallRecord(dataDir, false); err != nil {
		return err
	}

	for _, name := range []string{"wsl", "wsl-owner.json", "wsl-bootstrap"} {
		path := filepath.Join(dataDir, name)
		info, err := os.Lstat(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 || (name != "wsl-owner.json" && !info.IsDir()) || (name == "wsl-owner.json" && !info.Mode().IsRegular()) {
			return fmt.Errorf("Ayakaleaf 管理路径 %s 类型异常；为保护数据已停止清理", name)
		}
		if err := os.RemoveAll(path); err != nil {
			return fmt.Errorf("删除 Ayakaleaf 管理路径 %s 失败：%w", name, err)
		}
	}
	if removeManagerData {
		if err := os.RemoveAll(dataDir); err != nil {
			return fmt.Errorf("删除论文写作面板本机管理文件失败：%w", err)
		}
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
systemctl enable docker.service docker.socket >/dev/null
systemctl start docker.service docker.socket
docker info >/dev/null
docker compose version >/dev/null`
	if _, err := runWSL(ctx, distro, script); err != nil {
		return fmt.Errorf("准备独立 Docker 环境失败：%w", err)
	}
	return nil
}
