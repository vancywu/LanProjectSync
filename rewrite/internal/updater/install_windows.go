//go:build windows

package updater

import (
	"bytes"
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
	if err := os.MkdirAll(data, 0700); err != nil {
		return err
	}
	health := filepath.Join(data, "update-started-"+fmt.Sprint(time.Now().UnixNano())+".marker")
	ready := filepath.Join(data, "update-helper-ready-"+fmt.Sprint(time.Now().UnixNano())+".marker")
	config := installConfig{Target: current, Staged: staged, SHA256: expectedSHA, Parent: uint32(parentPID), Args: appLaunchArgs(os.Args[1:]), Ready: ready, Health: health}
	if len(manifestPath) > 0 && strings.TrimSpace(manifestPath[0]) != "" {
		manifest, err := filepath.Abs(manifestPath[0])
		if err != nil || !pathWithin(data, manifest) || !regularNonReparse(manifest) {
			return errors.New("更新清单不在可信数据目录中")
		}
		config.Manifest = manifest
		config.ManifestSHA256, err = fileSHA(manifest)
		if err != nil {
			return err
		}
	}
	configPath := filepath.Join(data, "update-install.json")
	if err := writeConfig(configPath, config); err != nil {
		return err
	}
	helper := filepath.Join(data, "update-helper.exe")
	if err := copySyncedRetry(current, helper); err != nil {
		_ = os.Remove(configPath)
		return err
	}
	cmd := exec.Command(helper, "--apply-update-helper", configPath)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	var helperStderr bytes.Buffer
	cmd.Stderr = &helperStderr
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
				if message := strings.TrimSpace(helperStderr.String()); message != "" {
					return fmt.Errorf("更新助手启动失败：%s", message)
				}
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
	defer func() {
		if err != nil && readyForRestart {
			if noticeErr := writeUpdateResult(dataDir, err.Error()); noticeErr != nil {
				err = fmt.Errorf("%v；无法保存更新失败提示：%w", err, noticeErr)
			}
			if parentStopped || stopParent(cfg.Parent, cfg.Target) {
				relaunchTarget(cfg.Target, cfg.Args)
			}
			_ = os.Remove(cfg.Ready)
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
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return err
	}
	current, err := os.Executable()
	if err != nil {
		return err
	}
	if err := validateInstallConfig(cfg, configPath, current); err != nil {
		return err
	}
	if cfg.Manifest != "" {
		if len(publicKeyText) == 0 || strings.TrimSpace(publicKeyText[0]) == "" {
			return errors.New("当前程序缺少更新验签公钥")
		}
		if err := verifyInstallerManifest(cfg, publicKeyText[0]); err != nil {
			return err
		}
	}
	proc, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.PROCESS_TERMINATE, false, cfg.Parent)
	if err != nil {
		return fmt.Errorf("无法确认旧程序：%w", err)
	}
	parent, pathErr := processImage(proc)
	if pathErr != nil || !samePath(parent, cfg.Target) {
		_ = windows.CloseHandle(proc)
		return errors.New("更新目标与启动程序不匹配")
	}
	if err := os.WriteFile(cfg.Ready, []byte("ready"), 0600); err != nil {
		_ = windows.CloseHandle(proc)
		return fmt.Errorf("更新助手无法接管安装流程：%w", err)
	}
	readyForRestart = true
	event, waitErr := windows.WaitForSingleObject(proc, 10_000)
	if waitErr == nil && event == 0 {
		parentStopped = true
	} else if waitErr == nil && event == 258 {
		if terminateErr := windows.TerminateProcess(proc, 1); terminateErr != nil {
			_ = windows.CloseHandle(proc)
			return fmt.Errorf("旧程序未能退出：%w", terminateErr)
		}
		event, waitErr = windows.WaitForSingleObject(proc, 5_000)
		parentStopped = waitErr == nil && event == 0
	}
	_ = windows.CloseHandle(proc)
	if waitErr != nil {
		return waitErr
	}
	if !parentStopped {
		return errors.New("旧程序未能退出")
	}
	defer os.Remove(cfg.Ready)
	if !regularNonReparse(cfg.Staged) {
		return errors.New("待安装文件路径无效")
	}
	if got, err := fileSHA(cfg.Staged); err != nil || !strings.EqualFold(got, cfg.SHA256) {
		return errors.New("待安装文件校验失败")
	}
	root := filepath.Dir(cfg.Target)
	backup := filepath.Join(root, "data", "update-rollback-"+fmt.Sprint(time.Now().UnixNano()))
	if err := backupManagedInstall(root, backup); err != nil {
		_ = os.RemoveAll(backup)
		return fmt.Errorf("无法保存当前安装文件：%w", err)
	}
	installCtx, cancelInstall := context.WithTimeout(context.Background(), 10*time.Minute)
	installer := exec.CommandContext(installCtx, cfg.Staged,
		"/VERYSILENT", "/SUPPRESSMSGBOXES", "/NORESTART", "/SP-", "/CLOSEAPPLICATIONS",
		"/DIR="+filepath.Dir(cfg.Target),
	)
	installer.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	installErr := installer.Run()
	cancelInstall()
	if installErr != nil || !regularNonReparse(cfg.Target) {
		if installErr == nil {
			installErr = errors.New("安装程序未生成 GeneralStore.exe")
		}
		return restoreAndReturn(root, backup, cfg.Staged, fmt.Errorf("安装程序失败：%w", installErr))
	}
	// 安装器可能因目标文件被占用而静默跳过覆盖、仍返回成功。
	// 若安装后的 exe 与备份完全一致，说明更新并未生效——按失败处理并恢复旧版本，
	// 避免"自动重启后仍是旧版本且无任何报错"。
	if oldSHA, err := fileSHA(filepath.Join(backup, filepath.Base(cfg.Target))); err == nil {
		if newSHA, shaErr := fileSHA(cfg.Target); shaErr == nil && strings.EqualFold(oldSHA, newSHA) {
			return restoreAndReturn(root, backup, cfg.Staged, errors.New("安装程序未替换目标文件"))
		}
	}
	if cfg.Manifest != "" {
		if err := copySyncedRetry(cfg.Manifest, filepath.Join(root, "update-manifest.json")); err != nil {
			return restoreAndReturn(root, backup, cfg.Staged, fmt.Errorf("保存更新清单失败：%w", err))
		}
	}
	_ = os.Remove(cfg.Health)
	newArgs := append(appLaunchArgs(cfg.Args), "--update-health-file", cfg.Health)
	newProcess := exec.Command(cfg.Target, newArgs...)
	err = newProcess.Start()
	if err != nil {
		return restoreAndReturn(root, backup, cfg.Staged, fmt.Errorf("新版启动失败：%w", err))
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
			if info, err := os.Stat(cfg.Health); err == nil && info.Size() > 0 {
				return finishInstall(configPath, cfg.Health, backup, cfg.Staged)
			}
		case childErr := <-childDone:
			if info, err := os.Stat(cfg.Health); err == nil && info.Size() > 0 {
				return finishInstall(configPath, cfg.Health, backup, cfg.Staged)
			}
			if childErr == nil {
				childErr = errors.New("新版程序启动后立即退出")
			}
			return restoreAndReturn(root, backup, cfg.Staged, fmt.Errorf("新版启动失败：%w", childErr))
		case <-deadline.C:
			_ = newProcess.Process.Kill()
			<-childDone
			return restoreAndReturn(root, backup, cfg.Staged, errors.New("新版程序未在启动期限内就绪"))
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
	if err != nil || !pathWithin(filepath.Join(data, "updates"), staged) {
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
	ready, err := filepath.Abs(cfg.Ready)
	if err != nil || !pathWithin(data, ready) || !strings.HasPrefix(strings.ToLower(filepath.Base(ready)), "update-helper-ready-") || !strings.HasSuffix(strings.ToLower(ready), ".marker") {
		return errors.New("更新助手就绪标记路径无效")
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
	"GeneralStore-TermHost.exe",
	"app-version.txt",
	"install.ps1",
	"uninstall.ps1",
	"update-manifest.json",
}

var managedInstallDirs = []string{
	"engine",
	"frontend",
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
		if err := os.Remove(filepath.Join(root, rel)); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	for _, rel := range managedInstallDirs {
		if err := os.RemoveAll(filepath.Join(root, rel)); err != nil {
			return err
		}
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

// writeUpdateResult 保存失败信息，供应用下次启动时显示。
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

func restoreAndReturn(root, backup, staged string, cause error) error {
	if err := restoreManagedInstall(root, backup); err != nil {
		return fmt.Errorf("%v；自动恢复失败：%w", cause, err)
	}
	_ = os.Remove(staged)
	_ = os.RemoveAll(backup)
	return fmt.Errorf("%v，已恢复旧版本", cause)
}

func finishInstall(configPath, health, backup, staged string) error {
	_ = os.Remove(health)
	_ = os.Remove(configPath)
	if digest, ok := strings.CutSuffix(filepath.Base(staged), "-"+AssetName); ok {
		_ = cleanupOtherCaches(filepath.Dir(staged), digest, AssetName)
	}
	_ = os.RemoveAll(backup)
	_ = os.Remove(filepath.Join(filepath.Dir(configPath), "update-result.json"))
	return nil
}

func relaunchTarget(target string, args []string) {
	if regularNonReparse(target) {
		_ = exec.Command(target, appLaunchArgs(args)...).Start()
	}
}

func stopParent(pid uint32, target string) bool {
	proc, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.PROCESS_TERMINATE, false, pid)
	if errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
		return true
	}
	if err != nil {
		return false
	}
	defer windows.CloseHandle(proc)
	image, err := processImage(proc)
	if err != nil || !samePath(image, target) {
		return false
	}
	event, err := windows.WaitForSingleObject(proc, 10_000)
	if err != nil {
		return false
	}
	if event == 0 {
		return true
	}
	if event != 258 || windows.TerminateProcess(proc, 1) != nil {
		return false
	}
	event, err = windows.WaitForSingleObject(proc, 5_000)
	return err == nil && event == 0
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
