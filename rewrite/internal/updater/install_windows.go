//go:build windows

package updater

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
)

type installConfig struct {
	Target         string `json:"target"`
	Staged         string `json:"staged"`
	SHA256         string `json:"sha256"`
	Manifest       string `json:"manifest,omitempty"`
	ManifestSHA256 string `json:"manifest_sha256,omitempty"`
	Parent         uint32 `json:"parent"`
	Health         string `json:"health"`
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
	current, err = filepath.Abs(current)
	if err != nil {
		return err
	}
	data, err = filepath.Abs(data)
	if err != nil {
		return err
	}
	updatesDir := filepath.Join(data, "updates")
	staged, err = filepath.Abs(staged)
	if err != nil {
		return err
	}
	if !pathWithin(updatesDir, staged) || !regularNonReparse(staged) {
		return errors.New("更新文件不在可信缓存目录中")
	}
	if !strings.EqualFold(filepath.Base(current), "GeneralStore.exe") {
		return errors.New("当前程序文件名无效")
	}
	got, err := fileSHA(staged)
	if err != nil {
		return err
	}
	if !strings.EqualFold(got, expectedSHA) {
		return errors.New("更新文件校验失败，请重新下载")
	}
	stage := filepath.Join(updatesDir, ".generalstore-installer.tmp.exe")
	if err := moveOrCopyRetry(staged, stage); err != nil {
		return fmt.Errorf("无法准备更新文件：%w", err)
	}
	if got, err = fileSHA(stage); err != nil || !strings.EqualFold(got, expectedSHA) {
		_ = os.Remove(stage)
		return errors.New("更新文件复制后校验失败")
	}
	if err := os.MkdirAll(data, 0700); err != nil {
		_ = os.Remove(stage)
		return err
	}
	health := filepath.Join(data, "update-started-"+fmt.Sprint(time.Now().UnixNano())+".marker")
	config := installConfig{Target: current, Staged: stage, SHA256: expectedSHA, Parent: uint32(parentPID), Health: health}
	if len(manifestPath) > 0 && strings.TrimSpace(manifestPath[0]) != "" {
		manifest, err := filepath.Abs(manifestPath[0])
		if err != nil || !pathWithin(data, manifest) || !regularNonReparse(manifest) {
			_ = os.Remove(stage)
			return errors.New("更新清单不在可信数据目录中")
		}
		config.Manifest = manifest
		config.ManifestSHA256, err = fileSHA(manifest)
		if err != nil {
			_ = os.Remove(stage)
			return err
		}
	}
	configPath := filepath.Join(data, "update-install.json")
	if err := writeConfig(configPath, config); err != nil {
		_ = os.Remove(stage)
		return err
	}
	helper := filepath.Join(data, "update-helper.exe")
	if err := copySyncedRetry(current, helper); err != nil {
		_ = os.Remove(stage)
		return err
	}
	cmd := exec.Command(helper, "--apply-update-helper", configPath)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if err := cmd.Start(); err != nil {
		_ = os.Remove(stage)
		return err
	}
	// 助手是隐藏进程、没有可见输出。若它启动后立即崩溃（缺少运行库、被杀毒软件拦截），
	// 应用仍会照常退出而无人接管，用户只会看到"软件没有重启"。
	// 这里短暂等待确认助手进程稳定存活后再返回；立即退出的按失败处理并提示用户。
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case <-done:
		_ = os.Remove(stage)
		return errors.New("更新助手启动后立即退出，请检查杀毒软件或运行库")
	case <-time.After(2 * time.Second):
	}
	return nil
}

func RunInstallHelper(configPath string, publicKeyText ...string) (err error) {
	dataDir := filepath.Dir(configPath)
	defer func() {
		if err != nil {
			writeUpdateResult(dataDir, "failed", err.Error())
		}
	}()
	configPath, err = filepath.Abs(configPath)
	if err != nil {
		return err
	}
	if !strings.EqualFold(filepath.Base(configPath), "update-install.json") || !regularNonReparse(configPath) {
		return errors.New("更新安装记录路径无效")
	}
	info, err := os.Stat(configPath)
	if err != nil || info.Size() > 16*1024 {
		return errors.New("更新安装记录过大或不可用")
	}
	raw, err := os.ReadFile(configPath)
	if err != nil {
		return err
	}
	var cfg installConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		// 配置损坏时不能信任其中的 Target 并执行它；此时停止助手，
		// 由启动助手的应用检测失败并保留旧安装。
		return err
	}
	current, err := os.Executable()
	if err != nil {
		return failRelaunch(cfg.Target, err)
	}
	if err := validateInstallConfig(cfg, configPath, current); err != nil {
		return failRelaunch(cfg.Target, err)
	}
	proc, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.PROCESS_TERMINATE, false, cfg.Parent)
	if err == nil {
		parent, pathErr := processImage(proc)
		if pathErr != nil || !samePath(parent, cfg.Target) {
			_ = windows.CloseHandle(proc)
			relaunchTarget(cfg.Target)
			return errors.New("更新目标与启动程序不匹配")
		}
		// Never wait forever for the old process. A window that is stuck in a
		// close handler made updates appear frozen on some hosts. After a
		// bounded grace period, terminate the already-idle old process so the
		// replacement can proceed.
		event, waitErr := windows.WaitForSingleObject(proc, 10_000)
		if waitErr == nil && event == 258 {
			if terminateErr := windows.TerminateProcess(proc, 1); terminateErr != nil {
				_ = windows.CloseHandle(proc)
				relaunchTarget(cfg.Target)
				return fmt.Errorf("旧程序未能退出：%w", terminateErr)
			}
			_, _ = windows.WaitForSingleObject(proc, 5_000)
		}
		_ = windows.CloseHandle(proc)
		if waitErr != nil {
			relaunchTarget(cfg.Target)
			return waitErr
		}
	} else if !errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
		relaunchTarget(cfg.Target)
		return fmt.Errorf("等待旧程序退出失败：%w", err)
	}
	if !regularNonReparse(cfg.Staged) {
		relaunchTarget(cfg.Target)
		return errors.New("待安装文件路径无效")
	}
	if got, err := fileSHA(cfg.Staged); err != nil || !strings.EqualFold(got, cfg.SHA256) {
		relaunchTarget(cfg.Target)
		return errors.New("待安装文件校验失败")
	}
	if cfg.Manifest != "" {
		if len(publicKeyText) == 0 || strings.TrimSpace(publicKeyText[0]) == "" {
			relaunchTarget(cfg.Target)
			return errors.New("当前程序缺少更新验签公钥")
		}
		if err := verifyInstallerManifest(cfg, publicKeyText[0]); err != nil {
			relaunchTarget(cfg.Target)
			return err
		}
	}
	data := filepath.Dir(configPath)
	backup := filepath.Join(data, "update-rollback-"+fmt.Sprint(time.Now().UnixNano()))
	if err := backupManagedInstall(filepath.Dir(cfg.Target), backup); err != nil {
		relaunchTarget(cfg.Target)
		return fmt.Errorf("无法保存当前安装文件：%w", err)
	}
	installCtx, cancelInstall := context.WithTimeout(context.Background(), 30*time.Minute)
	installer := exec.CommandContext(installCtx, cfg.Staged,
		"/VERYSILENT", "/SUPPRESSMSGBOXES", "/NORESTART", "/SP-", "/CLOSEAPPLICATIONS",
		"/DIR="+filepath.Dir(cfg.Target),
	)
	installer.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	installErr := installer.Run()
	cancelInstall()
	if installErr != nil || !regularNonReparse(cfg.Target) {
		if restoreErr := restoreManagedInstall(filepath.Dir(cfg.Target), backup); restoreErr != nil {
			return failRelaunch(cfg.Target, fmt.Errorf("安装程序失败（%v），且自动恢复失败：%w", installErr, restoreErr))
		}
		relaunchTarget(cfg.Target)
		_ = os.Remove(cfg.Staged)
		_ = os.RemoveAll(backup)
		if installErr == nil {
			installErr = errors.New("安装程序未生成 GeneralStore.exe")
		}
		return fmt.Errorf("安装程序失败，已恢复旧版本：%w", installErr)
	}
	// 安装器可能因目标文件被占用而静默跳过覆盖、仍返回成功。
	// 若安装后的 exe 与备份完全一致，说明更新并未生效——按失败处理并恢复旧版本，
	// 避免"自动重启后仍是旧版本且无任何报错"。
	if oldSHA, err := fileSHA(filepath.Join(backup, filepath.Base(cfg.Target))); err == nil {
		if newSHA, shaErr := fileSHA(cfg.Target); shaErr == nil && strings.EqualFold(oldSHA, newSHA) {
			if restoreErr := restoreManagedInstall(filepath.Dir(cfg.Target), backup); restoreErr != nil {
				return failRelaunch(cfg.Target, fmt.Errorf("更新未生效，且自动恢复失败：%w", restoreErr))
			}
			relaunchTarget(cfg.Target)
			_ = os.Remove(cfg.Staged)
			_ = os.RemoveAll(backup)
			return errors.New("安装程序未替换目标文件，已恢复旧版本")
		}
	}
	if cfg.Manifest != "" {
		if err := copySyncedRetry(cfg.Manifest, filepath.Join(filepath.Dir(cfg.Target), "update-manifest.json")); err != nil {
			if restoreErr := restoreManagedInstall(filepath.Dir(cfg.Target), backup); restoreErr != nil {
				return failRelaunch(cfg.Target, fmt.Errorf("保存更新清单失败，且自动恢复失败：%w", restoreErr))
			}
			relaunchTarget(cfg.Target)
			return fmt.Errorf("保存更新清单失败：%w", err)
		}
	}
	// 在启动新版本前写入更新结果，应用下次启动时读取该文件并弹窗提示用户；
	// 若后续步骤失败，函数顶部的 defer 会用失败信息覆盖此文件。
	version := ""
	if b, e := os.ReadFile(filepath.Join(filepath.Dir(cfg.Target), "app-version.txt")); e == nil {
		version = strings.TrimSpace(string(b))
	}
	resultMsg := "更新成功"
	if version != "" {
		resultMsg = fmt.Sprintf("已更新到版本 %s", version)
	}
	writeUpdateResult(dataDir, "success", resultMsg)
	_ = os.Remove(cfg.Health)
	newProcess := exec.Command(cfg.Target, "--update-health-file", cfg.Health)
	err = newProcess.Start()
	if err != nil {
		if restoreErr := restoreManagedInstall(filepath.Dir(cfg.Target), backup); restoreErr != nil {
			return failRelaunch(cfg.Target, fmt.Errorf("新版启动失败（%v），且自动恢复失败：%w", err, restoreErr))
		}
		relaunchTarget(cfg.Target)
		return err
	}
	started := newProcess.Process
	deadline := time.NewTimer(120 * time.Second)
	ticker := time.NewTicker(100 * time.Millisecond)
	defer deadline.Stop()
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			if info, err := os.Stat(cfg.Health); err == nil && info.Size() > 0 {
				_ = os.Remove(cfg.Health)
				_ = os.Remove(configPath)
				_ = os.RemoveAll(backup)
				_ = os.Remove(cfg.Staged)
				return nil
			}
		case <-deadline.C:
			_ = started.Kill()
			_, _ = started.Wait()
			if err := restoreManagedInstall(filepath.Dir(cfg.Target), backup); err != nil {
				return failRelaunch(cfg.Target, fmt.Errorf("新版启动检查超时，自动恢复失败：%w", err))
			}
			relaunchTarget(cfg.Target)
			return errors.New("新版启动检查超时，已恢复原版本")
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
	if !samePath(helperPath, filepath.Join(data, "update-helper.exe")) {
		return errors.New("更新助手路径无效")
	}
	target, err := filepath.Abs(cfg.Target)
	if err != nil || !strings.EqualFold(filepath.Base(target), "GeneralStore.exe") {
		return errors.New("更新目标路径无效")
	}
	staged, err := filepath.Abs(cfg.Staged)
	if err != nil || !samePath(staged, filepath.Join(data, "updates", ".generalstore-installer.tmp.exe")) {
		return errors.New("待安装文件路径无效")
	}
	if cfg.Manifest != "" {
		manifest, err := filepath.Abs(cfg.Manifest)
		if err != nil || !samePath(manifest, filepath.Join(data, "updates", "update-manifest.json")) || len(cfg.ManifestSHA256) != 64 {
			return errors.New("更新清单路径无效")
		}
		if _, err := hex.DecodeString(cfg.ManifestSHA256); err != nil {
			return errors.New("更新清单摘要无效")
		}
	} else if cfg.ManifestSHA256 != "" {
		return errors.New("更新清单摘要无效")
	}
	health, err := filepath.Abs(cfg.Health)
	if err != nil || !pathWithin(data, health) || !strings.HasPrefix(strings.ToLower(filepath.Base(health)), "update-started-") || !strings.HasSuffix(strings.ToLower(health), ".marker") {
		return errors.New("更新启动标记路径无效")
	}
	return nil
}

func verifyInstallerManifest(cfg installConfig, publicKeyText string) error {
	if !regularNonReparse(cfg.Manifest) {
		return errors.New("更新清单文件无效")
	}
	if got, err := fileSHA(cfg.Manifest); err != nil || !strings.EqualFold(got, cfg.ManifestSHA256) {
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
	if manifest.Product != ProductID || manifest.Asset != AssetName || manifest.Size != info.Size() || !strings.EqualFold(manifest.SHA256, cfg.SHA256) {
		return errors.New("签名清单与安装文件不匹配")
	}
	return nil
}

var managedInstallFiles = []string{
	"GeneralStore.exe",
	"app-version.txt",
	"update-manifest.json",
}

var managedInstallDirs = []string{
	"engine",
}

func backupManagedInstall(root, backup string) error {
	if !pathWithin(filepath.Join(root, "data"), backup) {
		return errors.New("更新回滚目录无效")
	}
	if _, err := os.Lstat(backup); err == nil {
		return errors.New("更新回滚目录已存在")
	} else if !os.IsNotExist(err) {
		return err
	}
	if err := os.MkdirAll(backup, 0700); err != nil {
		return err
	}
	for _, rel := range managedInstallFiles {
		source := filepath.Join(root, rel)
		if _, err := os.Lstat(source); os.IsNotExist(err) {
			continue
		}
		if err := copyManagedFile(root, backup, rel); err != nil {
			return err
		}
	}
	for _, rel := range managedInstallDirs {
		source := filepath.Join(root, rel)
		if _, err := os.Lstat(source); os.IsNotExist(err) {
			continue
		}
		if err := copyManagedTree(root, backup, rel); err != nil {
			return err
		}
	}
	return nil
}

func restoreManagedInstall(root, backup string) error {
	if !pathWithin(filepath.Join(root, "data"), backup) {
		return errors.New("自动恢复目录无效")
	}
	for _, rel := range managedInstallFiles {
		if _, err := os.Lstat(filepath.Join(backup, rel)); os.IsNotExist(err) {
			continue
		}
		if err := copyManagedFile(backup, root, rel); err != nil {
			return err
		}
	}
	for _, rel := range managedInstallDirs {
		if _, err := os.Lstat(filepath.Join(backup, rel)); os.IsNotExist(err) {
			continue
		}
		if err := copyManagedTree(backup, root, rel); err != nil {
			return err
		}
	}
	return nil
}

func copyManagedFile(sourceRoot, targetRoot, rel string) error {
	source := filepath.Join(sourceRoot, rel)
	if !regularNonReparse(source) {
		return fmt.Errorf("安装文件无效：%s", rel)
	}
	target := filepath.Join(targetRoot, rel)
	if err := ensureManagedParents(targetRoot, filepath.Dir(rel)); err != nil {
		return err
	}
	if info, err := os.Lstat(target); err == nil && (!info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 || !regularNonReparse(target)) {
		return fmt.Errorf("安装目标不是普通文件：%s", rel)
	}
	return copySynced(source, target)
}

func copyManagedTree(sourceRoot, targetRoot, rel string) error {
	source := filepath.Join(sourceRoot, rel)
	info, err := os.Lstat(source)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("安装目录无效：%s", rel)
	}
	err = filepath.WalkDir(source, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		fileInfo, err := os.Lstat(path)
		if err != nil {
			return err
		}
		if fileInfo.Mode()&os.ModeSymlink != 0 || fileInfo.Mode()&os.ModeIrregular != 0 {
			return fmt.Errorf("安装目录包含不支持的路径：%s", path)
		}
		relative, err := filepath.Rel(sourceRoot, path)
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return ensureManagedParents(targetRoot, relative)
		}
		if !fileInfo.Mode().IsRegular() {
			return fmt.Errorf("安装目录包含非普通文件：%s", path)
		}
		return copyManagedFile(sourceRoot, targetRoot, relative)
	})
	return err
}

func ensureManagedParents(root, rel string) error {
	if rel == "." || rel == "" {
		return nil
	}
	clean := filepath.Clean(rel)
	if clean == ".." || strings.HasPrefix(clean, ".."+string(os.PathSeparator)) || filepath.IsAbs(clean) {
		return errors.New("安装路径越界")
	}
	current := root
	for _, part := range strings.Split(clean, string(os.PathSeparator)) {
		current = filepath.Join(current, part)
		info, err := os.Lstat(current)
		if os.IsNotExist(err) {
			if err := os.Mkdir(current, 0700); err != nil && !os.IsExist(err) {
				return err
			}
			continue
		}
		if err != nil {
			return err
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("安装路径包含非目录或重解析点：%s", current)
		}
		p, err := windows.UTF16PtrFromString(current)
		if err != nil {
			return err
		}
		attrs, err := windows.GetFileAttributes(p)
		if err != nil || attrs&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
			return fmt.Errorf("安装路径包含重解析点：%s", current)
		}
	}
	return nil
}

func samePath(a, b string) bool {
	aa, errA := filepath.Abs(a)
	bb, errB := filepath.Abs(b)
	return errA == nil && errB == nil && strings.EqualFold(filepath.Clean(aa), filepath.Clean(bb))
}

func pathWithin(root, target string) bool {
	rootAbs, errRoot := filepath.Abs(root)
	targetAbs, errTarget := filepath.Abs(target)
	if errRoot != nil || errTarget != nil {
		return false
	}
	rel, err := filepath.Rel(rootAbs, targetAbs)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator)) && !filepath.IsAbs(rel)
}

func regularNonReparse(path string) bool {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
		return false
	}
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return false
	}
	attrs, err := windows.GetFileAttributes(p)
	return err == nil && attrs&windows.FILE_ATTRIBUTE_REPARSE_POINT == 0
}

func processImage(proc windows.Handle) (string, error) {
	buffer := make([]uint16, 32768)
	size := uint32(len(buffer))
	if err := windows.QueryFullProcessImageName(proc, 0, &buffer[0], &size); err != nil {
		return "", err
	}
	return syscall.UTF16ToString(buffer[:size]), nil
}

// writeUpdateResult 把更新结果写入数据目录，供应用下次启动时弹窗提示。
func writeUpdateResult(dataDir, status, message string) {
	if dataDir == "" || dataDir == "." {
		return
	}
	payload := struct {
		Status  string `json:"status"`
		Message string `json:"message,omitempty"`
		Time    int64  `json:"time"`
	}{Status: status, Message: message, Time: time.Now().Unix()}
	raw, _ := json.Marshal(payload)
	_ = os.MkdirAll(dataDir, 0700)
	_ = os.WriteFile(filepath.Join(dataDir, "update-result.json"), raw, 0600)
}

// failRelaunch 保证更新助手的任何失败路径都会把旧版本程序拉起一次：
// 应用侧在 LaunchInstall 成功后立即退出，若助手静默死亡且无人接管，
// 用户会看到"软件没有重启、手动打开仍是旧版本"。
func failRelaunch(target string, err error) error {
	if target != "" {
		relaunchTarget(target)
	}
	return err
}

func relaunchTarget(target string) {
	if regularNonReparse(target) {
		_ = exec.Command(target).Start()
	}
}

func rollbackInstall(cfg installConfig, backup string, started *os.Process, cause error) error {
	if started != nil {
		_ = started.Kill()
		_, _ = started.Wait()
	}
	_ = retryFileOperation(func() error { return os.Remove(cfg.Target) })
	if err := retryFileOperation(func() error { return os.Rename(backup, cfg.Target) }); err != nil {
		return fmt.Errorf("%v；自动恢复失败：%w", cause, err)
	}
	if cfg.Target != "" {
		_ = exec.Command(cfg.Target).Start()
	}
	return cause
}

// retryFileOperation handles the transient sharing/scanning locks that make
// Windows updates fail or appear to hang on some antivirus/indexer setups.
func retryFileOperation(operation func() error) error {
	var err error
	for attempt := 0; attempt < 12; attempt++ {
		if err = operation(); err == nil {
			return nil
		}
		if os.IsNotExist(err) && attempt == 0 {
			return err
		}
		delay := time.Duration(60*(attempt+1)) * time.Millisecond
		if delay > 600*time.Millisecond {
			delay = 600 * time.Millisecond
		}
		time.Sleep(delay)
	}
	return err
}

func copySyncedRetry(source, target string) error {
	return retryFileOperation(func() error { return copySynced(source, target) })
}

func moveOrCopyRetry(source, target string) error {
	if err := retryFileOperation(func() error { return os.Remove(target) }); err != nil && !os.IsNotExist(err) {
		return err
	}
	// A same-volume move is just a directory-entry update. If it is not
	// possible (different volume or a transient lock), fall back directly to a
	// retried copy instead of sleeping through rename retries.
	if err := os.Rename(source, target); err == nil {
		return nil
	}
	return copySyncedRetry(source, target)
}

func copySynced(source, target string) error {
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0700)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, in)
	syncErr := out.Sync()
	closeErr := out.Close()
	if copyErr != nil {
		_ = os.Remove(target)
		return copyErr
	}
	if syncErr != nil {
		_ = os.Remove(target)
		return syncErr
	}
	if closeErr != nil {
		_ = os.Remove(target)
		return closeErr
	}
	return nil
}

func fileSHA(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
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
