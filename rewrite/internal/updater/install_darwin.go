//go:build darwin

package updater

/*
#include <libproc.h>
*/
import "C"

import (
	"archive/zip"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

const maxZipEntries = 50_000

type installConfig struct {
	Target         string   `json:"target"`
	Staged         string   `json:"staged"`
	SHA256         string   `json:"sha256"`
	Manifest       string   `json:"manifest,omitempty"`
	ManifestSHA256 string   `json:"manifest_sha256,omitempty"`
	Parent         uint32   `json:"parent"`
	Args           []string `json:"args,omitempty"`
	Ready          string   `json:"ready"`
	Health         string   `json:"health"`
}

func appBundleRoot(exePath string) (string, error) {
	abs, err := filepath.Abs(exePath)
	if err != nil {
		return "", err
	}
	clean := filepath.Clean(abs)
	if filepath.Base(clean) != "GeneralStore" {
		return "", errors.New("当前程序文件名无效")
	}
	macosDir := filepath.Dir(clean)
	if filepath.Base(macosDir) != "MacOS" {
		return "", errors.New("当前程序未位于 macOS 应用包中")
	}
	contentsDir := filepath.Dir(macosDir)
	if filepath.Base(contentsDir) != "Contents" {
		return "", errors.New("当前程序未位于 macOS 应用包中")
	}
	bundleDir := filepath.Dir(contentsDir)
	if !strings.HasSuffix(bundleDir, ".app") || filepath.Base(bundleDir) == ".app" {
		return "", errors.New("当前程序未位于有效的 .app 应用包中")
	}
	return bundleDir, nil
}

func LaunchInstall(staged, expectedSHA, data string, parentPID int, manifestPath ...string) error {
	if parentPID <= 0 || parentPID != os.Getpid() || len(expectedSHA) != 64 {
		return errors.New("更新安装参数无效")
	}
	if _, err := hex.DecodeString(expectedSHA); err != nil {
		return errors.New("更新文件校验值无效")
	}
	current, err := os.Executable()
	if err != nil {
		return err
	}
	current = resolveExistingPath(current)
	if _, err := appBundleRoot(current); err != nil {
		return err
	}
	dataAbs, err := filepath.Abs(data)
	if err != nil {
		return err
	}
	dataAbs = resolveExistingPath(dataAbs)
	updatesDir := filepath.Join(dataAbs, "updates")
	stagedAbs, err := filepath.Abs(staged)
	if err != nil {
		return err
	}
	stagedAbs = resolveExistingPath(stagedAbs)
	if !pathWithin(updatesDir, stagedAbs) || !regularNonSymlink(stagedAbs) {
		return errors.New("更新文件不在可信缓存目录中")
	}
	got, err := hashFile(stagedAbs)
	if err != nil {
		return err
	}
	if !strings.EqualFold(got, expectedSHA) {
		return errors.New("更新文件校验失败，请重新下载")
	}
	if err := os.MkdirAll(dataAbs, 0700); err != nil {
		return err
	}
	health := filepath.Join(dataAbs, "update-started-"+fmt.Sprint(time.Now().UnixNano())+".marker")
	ready := filepath.Join(dataAbs, "update-helper-ready-"+fmt.Sprint(time.Now().UnixNano())+".marker")
	config := installConfig{
		Target: current,
		Staged: stagedAbs,
		SHA256: expectedSHA,
		Parent: uint32(parentPID),
		Args:   appLaunchArgs(os.Args[1:]),
		Ready:  ready,
		Health: health,
	}
	if len(manifestPath) > 0 && strings.TrimSpace(manifestPath[0]) != "" {
		manifest, err := filepath.Abs(manifestPath[0])
		if err != nil {
			return errors.New("更新清单不在可信数据目录中")
		}
		manifest = resolveExistingPath(manifest)
		if !pathWithin(dataAbs, manifest) || !regularNonSymlink(manifest) {
			return errors.New("更新清单不在可信数据目录中")
		}
		config.Manifest = manifest
		config.ManifestSHA256, err = hashFile(manifest)
		if err != nil {
			return err
		}
	}
	configPath := filepath.Join(dataAbs, "update-install.json")
	if err := writeConfig(configPath, config); err != nil {
		return err
	}
	helper := filepath.Join(dataAbs, "update-helper")
	if err := copySynced(current, helper, 0700); err != nil {
		_ = os.Remove(configPath)
		return err
	}
	// Re-signing the standalone helper copy avoids bundle resource seal mismatches on arm64.
	_ = exec.Command("codesign", "--force", "--sign", "-", helper).Run()

	cmd := exec.Command(helper, "--apply-update-helper", configPath)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		_ = os.Remove(configPath)
		return err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	deadline := time.NewTimer(15 * time.Second)
	ticker := time.NewTicker(100 * time.Millisecond)
	defer deadline.Stop()
	defer ticker.Stop()
	for {
		select {
		case waitErr := <-done:
			if _, err := os.Stat(ready); err == nil {
				return nil
			}
			_ = os.Remove(configPath)
			if waitErr != nil {
				return fmt.Errorf("更新助手启动失败：%w", waitErr)
			}
			return errors.New("更新助手未完成启动")
		case <-ticker.C:
			if _, err := os.Stat(ready); err == nil {
				return nil
			}
		case <-deadline.C:
			if _, err := os.Stat(ready); err == nil {
				return nil
			}
			_ = cmd.Process.Kill()
			<-done
			_ = os.Remove(configPath)
			return errors.New("更新助手未能接管安装流程")
		}
	}
}

func RunInstallHelper(configPath string, publicKeyText ...string) (err error) {
	dataDir := filepath.Dir(configPath)
	var cfg installConfig
	readyForRestart := false
	parentStopped := false
	bundleSwapped := false
	var bundlePath, rollbackPath, stageDir string
	defer func() {
		if stageDir != "" && err != nil {
			_ = os.RemoveAll(stageDir)
		}
		if err != nil && readyForRestart {
			if bundleSwapped && rollbackPath != "" && bundlePath != "" {
				if _, statErr := os.Lstat(rollbackPath); statErr == nil {
					_ = os.RemoveAll(bundlePath)
					_ = os.Rename(rollbackPath, bundlePath)
				}
				if cfg.Staged != "" {
					_ = os.Remove(cfg.Staged)
				}
			}
			if noticeErr := writeUpdateResult(dataDir, err.Error()); noticeErr != nil {
				err = fmt.Errorf("%v；无法保存更新失败提示：%w", err, noticeErr)
			}
			if parentStopped || stopParent(cfg.Parent, cfg.Target) {
				relaunchTarget(cfg.Target, cfg.Args)
			}
			_ = os.Remove(cfg.Ready)
		}
	}()
	configAbs, err := filepath.Abs(configPath)
	if err != nil {
		return err
	}
	configAbs = resolveExistingPath(configAbs)
	dataDir = filepath.Dir(configAbs)
	if filepath.Base(configAbs) != "update-install.json" || !regularNonSymlink(configAbs) {
		return errors.New("更新安装记录路径无效")
	}
	info, err := os.Stat(configAbs)
	if err != nil || info.Size() > 16*1024 {
		return errors.New("更新安装记录过大或不可用")
	}
	raw, err := os.ReadFile(configAbs)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return err
	}
	current, err := os.Executable()
	if err != nil {
		return err
	}
	if err := validateInstallConfig(cfg, configAbs, current); err != nil {
		return err
	}
	bundlePath, err = appBundleRoot(cfg.Target)
	if err != nil {
		return err
	}
	parentImg, pathErr := processImage(int(cfg.Parent))
	if pathErr != nil || !samePath(parentImg, cfg.Target) {
		return errors.New("更新目标与启动程序不匹配")
	}
	if err := os.WriteFile(cfg.Ready, []byte("ready"), 0600); err != nil {
		return fmt.Errorf("更新助手无法接管安装流程：%w", err)
	}
	readyForRestart = true
	if !waitOrStopProcess(int(cfg.Parent)) {
		return errors.New("旧程序未能退出")
	}
	parentStopped = true
	defer os.Remove(cfg.Ready)

	if !regularNonSymlink(cfg.Staged) {
		return errors.New("待安装文件路径无效")
	}
	if got, err := hashFile(cfg.Staged); err != nil || !strings.EqualFold(got, cfg.SHA256) {
		return errors.New("待安装文件校验失败")
	}
	if cfg.Manifest != "" {
		if len(publicKeyText) == 0 || strings.TrimSpace(publicKeyText[0]) == "" {
			return errors.New("当前程序缺少更新验签公钥")
		}
		if err := verifyInstallerManifest(cfg, publicKeyText[0]); err != nil {
			return err
		}
	}

	parentDir := filepath.Dir(bundlePath)
	stageDir, err = os.MkdirTemp(parentDir, ".GeneralStore-update-stage-*")
	if err != nil {
		return fmt.Errorf("无法创建临时解压目录：%w", err)
	}
	extractedBundle, err := extractAppBundleZip(cfg.Staged, stageDir)
	if err != nil {
		return err
	}
	rollbackPath = filepath.Join(parentDir, fmt.Sprintf(".GeneralStore-rollback-%d.app", time.Now().UnixNano()))
	if err := swapAppBundle(bundlePath, extractedBundle, rollbackPath); err != nil {
		return err
	}
	bundleSwapped = true

	if cfg.Manifest != "" {
		sidecar := filepath.Join(filepath.Dir(cfg.Target), DefaultManifestName())
		if err := copySynced(cfg.Manifest, sidecar, 0600); err != nil {
			return fmt.Errorf("保存更新清单失败：%w", err)
		}
	}
	_ = os.Remove(cfg.Health)
	newArgs := append(appLaunchArgs(cfg.Args), "--update-health-file", cfg.Health)
	newProcess := exec.Command(cfg.Target, newArgs...)
	if err := newProcess.Start(); err != nil {
		return fmt.Errorf("新版启动失败：%w", err)
	}
	childDone := make(chan error, 1)
	go func() { childDone <- newProcess.Wait() }()
	deadline := time.NewTimer(45 * time.Second)
	ticker := time.NewTicker(100 * time.Millisecond)
	defer deadline.Stop()
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			if hInfo, err := os.Stat(cfg.Health); err == nil && hInfo.Size() > 0 {
				bundleSwapped = false
				return finishInstall(configAbs, cfg.Health, rollbackPath, stageDir, cfg.Staged)
			}
		case childErr := <-childDone:
			if hInfo, err := os.Stat(cfg.Health); err == nil && hInfo.Size() > 0 {
				bundleSwapped = false
				return finishInstall(configAbs, cfg.Health, rollbackPath, stageDir, cfg.Staged)
			}
			if childErr == nil {
				childErr = errors.New("新版程序启动后立即退出")
			}
			return fmt.Errorf("新版启动失败：%w", childErr)
		case <-deadline.C:
			_ = newProcess.Process.Kill()
			<-childDone
			return errors.New("新版程序未在启动期限内就绪")
		}
	}
}

func validateInstallConfig(cfg installConfig, configPath, helperPath string) error {
	if cfg.Parent == 0 || cfg.Parent == uint32(os.Getpid()) || len(cfg.SHA256) != 64 {
		return errors.New("更新安装记录无效")
	}
	if _, err := hex.DecodeString(cfg.SHA256); err != nil {
		return errors.New("更新安装记录校验值无效")
	}
	data := filepath.Dir(configPath)
	if !samePath(helperPath, filepath.Join(data, "update-helper")) {
		return errors.New("更新助手路径无效")
	}
	if _, err := appBundleRoot(cfg.Target); err != nil {
		return errors.New("更新目标路径无效")
	}
	staged, err := filepath.Abs(cfg.Staged)
	if err != nil || !pathWithin(filepath.Join(data, "updates"), staged) {
		return errors.New("待安装文件路径无效")
	}
	if cfg.Manifest != "" {
		manifest, err := filepath.Abs(cfg.Manifest)
		updatesDir := filepath.Join(data, "updates")
		if err != nil || len(cfg.ManifestSHA256) != 64 || (!samePath(manifest, filepath.Join(updatesDir, "update-manifest.json")) && !samePath(manifest, filepath.Join(updatesDir, DefaultManifestName()))) {
			return errors.New("更新清单路径无效")
		}
		if _, err := hex.DecodeString(cfg.ManifestSHA256); err != nil {
			return errors.New("更新清单摘要无效")
		}
	} else if cfg.ManifestSHA256 != "" {
		return errors.New("更新清单摘要无效")
	}
	ready, err := filepath.Abs(cfg.Ready)
	if err != nil || !pathWithin(data, ready) || !strings.HasPrefix(filepath.Base(ready), "update-helper-ready-") || !strings.HasSuffix(filepath.Base(ready), ".marker") {
		return errors.New("更新助手就绪标记路径无效")
	}
	health, err := filepath.Abs(cfg.Health)
	if err != nil || !pathWithin(data, health) || !strings.HasPrefix(filepath.Base(health), "update-started-") || !strings.HasSuffix(filepath.Base(health), ".marker") {
		return errors.New("更新启动标记路径无效")
	}
	return nil
}

func verifyInstallerManifest(cfg installConfig, publicKeyText string) error {
	if !regularNonSymlink(cfg.Manifest) {
		return errors.New("更新清单文件无效")
	}
	if got, err := hashFile(cfg.Manifest); err != nil || !strings.EqualFold(got, cfg.ManifestSHA256) {
		return errors.New("更新清单摘要校验失败")
	}
	raw, err := os.ReadFile(cfg.Manifest)
	if err != nil || len(raw) == 0 || len(raw) > MaxManifest {
		return errors.New("更新清单大小无效")
	}
	keyBytes, err := base64.StdEncoding.DecodeString(strings.TrimSpace(publicKeyText))
	if err != nil {
		return errors.New("更新验签公钥编码无效")
	}
	key, err := ParsePublicKey(keyBytes)
	if err != nil {
		return err
	}
	verified, err := Verify(raw, key, time.Now())
	if err != nil {
		return err
	}
	info, err := os.Stat(cfg.Staged)
	if err != nil {
		return err
	}
	manifest := verified.Manifest
	if manifest.Product != ProductID || !isAllowedAssetForPlatform(manifest.Asset, runtime.GOOS, runtime.GOARCH) || manifest.Size != info.Size() || !strings.EqualFold(manifest.SHA256, cfg.SHA256) {
		return errors.New("签名清单与安装文件不匹配")
	}
	return nil
}

func extractAppBundleZip(zipPath, stageDir string) (string, error) {
	reader, err := zip.OpenReader(zipPath)
	if err != nil {
		return "", fmt.Errorf("打开更新压缩包失败：%w", err)
	}
	defer reader.Close()
	if len(reader.File) == 0 || len(reader.File) > maxZipEntries {
		return "", errors.New("更新压缩包条目数量异常")
	}

	bundleRoot := filepath.Join(stageDir, "GeneralStore.app")
	var totalBytes int64
	for _, entry := range reader.File {
		relName, skip, err := sanitizeBundleZipEntry(entry.Name)
		if err != nil {
			return "", err
		}
		if skip {
			continue
		}
		dest := filepath.Join(stageDir, filepath.FromSlash(relName))
		if dest != bundleRoot && !pathWithin(bundleRoot, dest) {
			return "", errors.New("更新压缩包包含越界路径")
		}
		if err := ensureExtractedParents(stageDir, filepath.Dir(dest)); err != nil {
			return "", err
		}
		mode := entry.Mode()
		if mode&os.ModeSymlink != 0 {
			if err := extractBundleSymlink(entry, dest, bundleRoot); err != nil {
				return "", err
			}
			continue
		}
		if entry.FileInfo().IsDir() {
			if err := os.MkdirAll(dest, 0755); err != nil {
				return "", err
			}
			continue
		}
		if mode&(os.ModeDevice|os.ModeNamedPipe|os.ModeSocket) != 0 {
			return "", errors.New("更新压缩包包含不受支持的文件类型")
		}
		written, err := extractBundleFile(entry, dest, mode, MaxAsset-totalBytes)
		if err != nil {
			return "", err
		}
		totalBytes += written
	}

	exe := filepath.Join(bundleRoot, "Contents", "MacOS", "GeneralStore")
	info, err := os.Lstat(exe)
	if err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
		return "", errors.New("更新压缩包缺少有效的 GeneralStore 主程序")
	}
	if info.Mode().Perm()&0100 == 0 {
		if err := os.Chmod(exe, info.Mode().Perm()|0755); err != nil {
			return "", err
		}
	}
	return bundleRoot, nil
}

func sanitizeBundleZipEntry(raw string) (string, bool, error) {
	if raw == "" || strings.Contains(raw, "\\") || strings.HasPrefix(raw, "/") {
		return "", false, errors.New("更新压缩包包含非法路径")
	}
	trimmed := strings.TrimSuffix(raw, "/")
	if trimmed == "" {
		return "", false, errors.New("更新压缩包包含空路径")
	}
	if trimmed == "__MACOSX" || strings.HasPrefix(trimmed, "__MACOSX/") {
		return "", true, nil
	}
	parts := strings.Split(trimmed, "/")
	for _, part := range parts {
		if part == "" || part == "." || part == ".." {
			return "", false, errors.New("更新压缩包包含越界路径")
		}
	}
	clean := path.Clean(trimmed)
	if clean != "GeneralStore.app" && !strings.HasPrefix(clean, "GeneralStore.app/") {
		return "", false, fmt.Errorf("更新压缩包包含意外目录：%s", raw)
	}
	return clean, false, nil
}

func ensureExtractedParents(root, dir string) error {
	if dir == root {
		return nil
	}
	if !pathWithin(root, dir) {
		return errors.New("更新解压目标目录越界")
	}
	rel, err := filepath.Rel(root, dir)
	if err != nil {
		return err
	}
	curr := root
	for _, part := range strings.Split(rel, string(os.PathSeparator)) {
		curr = filepath.Join(curr, part)
		info, err := os.Lstat(curr)
		if os.IsNotExist(err) {
			if err := os.Mkdir(curr, 0755); err != nil && !os.IsExist(err) {
				return err
			}
			continue
		}
		if err != nil {
			return err
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("更新解压路径包含非目录或符号链接：%s", curr)
		}
	}
	return nil
}

func extractBundleSymlink(entry *zip.File, dest, bundleRoot string) error {
	rc, err := entry.Open()
	if err != nil {
		return err
	}
	defer rc.Close()
	rawTarget, err := io.ReadAll(io.LimitReader(rc, 4097))
	if err != nil {
		return err
	}
	if len(rawTarget) == 0 || len(rawTarget) > 4096 {
		return errors.New("更新压缩包符号链接目标无效")
	}
	target := strings.TrimSpace(string(rawTarget))
	if target == "" || strings.HasPrefix(target, "/") || strings.Contains(target, "\\") || strings.ContainsRune(target, 0) {
		return errors.New("更新压缩包包含禁止的符号链接")
	}
	resolved := filepath.Clean(filepath.Join(filepath.Dir(dest), filepath.FromSlash(target)))
	if resolved != bundleRoot && !pathWithin(bundleRoot, resolved) {
		return errors.New("更新压缩包符号链接逃逸应用包目录")
	}
	_ = os.Remove(dest)
	return os.Symlink(filepath.FromSlash(target), dest)
}

func extractBundleFile(entry *zip.File, dest string, mode os.FileMode, remaining int64) (int64, error) {
	if remaining < 0 {
		return 0, errors.New("更新压缩包解压体积超过上限")
	}
	rc, err := entry.Open()
	if err != nil {
		return 0, err
	}
	defer rc.Close()
	perm := mode.Perm()
	if perm == 0 {
		perm = 0644
	} else {
		perm |= 0600
	}
	out, err := os.OpenFile(dest, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, perm)
	if err != nil {
		return 0, err
	}
	n, copyErr := io.Copy(out, io.LimitReader(rc, remaining+1))
	closeErr := out.Close()
	if copyErr != nil {
		_ = os.Remove(dest)
		return 0, copyErr
	}
	if n > remaining {
		_ = os.Remove(dest)
		return 0, errors.New("更新压缩包解压体积超过上限")
	}
	if closeErr != nil {
		_ = os.Remove(dest)
		return 0, closeErr
	}
	return n, nil
}

func swapAppBundle(bundlePath, extractedBundle, rollbackPath string) error {
	if err := os.Rename(bundlePath, rollbackPath); err != nil {
		return fmt.Errorf("无法备份现有应用包：%w", err)
	}
	if err := os.Rename(extractedBundle, bundlePath); err != nil {
		if restoreErr := os.Rename(rollbackPath, bundlePath); restoreErr != nil {
			return fmt.Errorf("替换应用包失败（%v），且自动回滚失败：%w", err, restoreErr)
		}
		return fmt.Errorf("替换应用包失败，已恢复旧版本：%w", err)
	}
	return nil
}

func processImage(pid int) (string, error) {
	if pid <= 0 {
		return "", errors.New("进程编号无效")
	}
	buf := make([]byte, C.PROC_PIDPATHINFO_MAXSIZE)
	n := C.proc_pidpath(C.int(pid), unsafe.Pointer(&buf[0]), C.uint32_t(len(buf)))
	if n <= 0 {
		return "", errors.New("无法读取进程可执行路径")
	}
	return string(buf[:n]), nil
}

func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

func waitForExit(pid int, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for {
		if !processAlive(pid) {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func waitOrStopProcess(pid int) bool {
	if waitForExit(pid, 10*time.Second) {
		return true
	}
	_ = syscall.Kill(pid, syscall.SIGTERM)
	if waitForExit(pid, 5*time.Second) {
		return true
	}
	_ = syscall.Kill(pid, syscall.SIGKILL)
	return waitForExit(pid, 2*time.Second)
}

func stopParent(pid uint32, target string) bool {
	if !processAlive(int(pid)) {
		return true
	}
	image, err := processImage(int(pid))
	if err != nil || !samePath(image, target) {
		return false
	}
	return waitOrStopProcess(int(pid))
}

func relaunchTarget(target string, args []string) {
	if regularNonSymlink(target) {
		_ = exec.Command(target, appLaunchArgs(args)...).Start()
	}
}

func finishInstall(configPath, health, rollbackPath, stageDir, staged string) error {
	_ = os.Remove(health)
	_ = os.Remove(configPath)
	if digest, ok := strings.CutSuffix(filepath.Base(staged), "-"+DefaultAssetName()); ok {
		_ = cleanupOtherCaches(filepath.Dir(staged), digest, DefaultAssetName())
	}
	if rollbackPath != "" {
		_ = os.RemoveAll(rollbackPath)
	}
	if stageDir != "" {
		_ = os.RemoveAll(stageDir)
	}
	_ = os.Remove(filepath.Join(filepath.Dir(configPath), "update-result.json"))
	return nil
}

func writeUpdateResult(dataDir, message string) error {
	if dataDir == "" || dataDir == "." {
		return errors.New("更新数据目录无效")
	}
	payload := struct {
		Status  string `json:"status"`
		Message string `json:"message,omitempty"`
		Time    int64  `json:"time"`
	}{Status: "failed", Message: message, Time: time.Now().Unix()}
	raw, _ := json.Marshal(payload)
	if err := os.MkdirAll(dataDir, 0700); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dataDir, "update-result.json"), raw, 0600)
}

func appLaunchArgs(args []string) []string {
	filtered := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--apply-update-helper" || arg == "--update-health-file" || strings.HasPrefix(arg, "--apply-update-helper=") || strings.HasPrefix(arg, "--update-health-file=") {
			if !strings.Contains(arg, "=") && i+1 < len(args) {
				i++
			}
			continue
		}
		filtered = append(filtered, arg)
	}
	return filtered
}

func resolveExistingPath(p string) string {
	abs, err := filepath.Abs(p)
	if err != nil {
		return filepath.Clean(p)
	}
	abs = filepath.Clean(abs)
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		return filepath.Clean(resolved)
	}
	curr := abs
	var suffix []string
	for {
		parent := filepath.Dir(curr)
		if parent == curr {
			return abs
		}
		suffix = append(suffix, filepath.Base(curr))
		if resolved, err := filepath.EvalSymlinks(parent); err == nil {
			out := resolved
			for i := len(suffix) - 1; i >= 0; i-- {
				out = filepath.Join(out, suffix[i])
			}
			return filepath.Clean(out)
		}
		curr = parent
	}
}

func samePath(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	return resolveExistingPath(a) == resolveExistingPath(b)
}

func pathWithin(root, target string) bool {
	rootClean := resolveExistingPath(root)
	targetClean := resolveExistingPath(target)
	rel, err := filepath.Rel(rootClean, targetClean)
	return err == nil && rel != "" && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator)) && !filepath.IsAbs(rel)
}

func regularNonSymlink(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode().IsRegular() && info.Mode()&os.ModeSymlink == 0
}

func copySynced(source, target string, mode os.FileMode) error {
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, in)
	syncErr := out.Sync()
	closeErr := out.Close()
	if copyErr != nil || syncErr != nil || closeErr != nil {
		_ = os.Remove(target)
		if copyErr != nil {
			return copyErr
		}
		if syncErr != nil {
			return syncErr
		}
		return closeErr
	}
	return nil
}

func writeConfig(path string, c installConfig) error {
	b, err := json.Marshal(c)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	return closeErr
}
