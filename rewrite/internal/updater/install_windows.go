//go:build windows

package updater

import (
	"crypto/sha256"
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
	Target string `json:"target"`
	Staged string `json:"staged"`
	SHA256 string `json:"sha256"`
	Parent uint32 `json:"parent"`
	Health string `json:"health"`
}

func LaunchInstall(staged, expectedSHA, data string, parentPID int) error {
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
	if !strings.EqualFold(filepath.Base(current), AssetName) {
		return errors.New("当前程序文件名无效")
	}
	got, err := fileSHA(staged)
	if err != nil {
		return err
	}
	if !strings.EqualFold(got, expectedSHA) {
		return errors.New("更新文件校验失败，请重新下载")
	}
	stage := filepath.Join(filepath.Dir(current), ".LanProjectSync-update.tmp.exe")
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
	return nil
}

func RunInstallHelper(configPath string) error {
	configPath, err := filepath.Abs(configPath)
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
		return err
	}
	current, err := os.Executable()
	if err != nil {
		return err
	}
	if err := validateInstallConfig(cfg, configPath, current); err != nil {
		return err
	}
	proc, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.PROCESS_TERMINATE, false, cfg.Parent)
	if err == nil {
		parent, pathErr := processImage(proc)
		if pathErr != nil || !samePath(parent, cfg.Target) {
			_ = windows.CloseHandle(proc)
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
				return fmt.Errorf("旧程序未能退出：%w", terminateErr)
			}
			_, _ = windows.WaitForSingleObject(proc, 5_000)
		}
		_ = windows.CloseHandle(proc)
		if waitErr != nil {
			return waitErr
		}
	} else if !errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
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
	backup := cfg.Target + ".previous"
	if err := retryFileOperation(func() error { return os.Remove(backup) }); err != nil && !os.IsNotExist(err) {
		relaunchTarget(cfg.Target)
		return fmt.Errorf("无法清理旧备份：%w", err)
	}
	if err := retryFileOperation(func() error { return os.Rename(cfg.Target, backup) }); err != nil {
		relaunchTarget(cfg.Target)
		return fmt.Errorf("无法保存当前版本：%w", err)
	}
	if err := retryFileOperation(func() error { return os.Rename(cfg.Staged, cfg.Target) }); err != nil {
		_ = retryFileOperation(func() error { return os.Rename(backup, cfg.Target) })
		relaunchTarget(cfg.Target)
		return fmt.Errorf("无法替换程序文件：%w", err)
	}
	_ = os.Remove(cfg.Health)
	newProcess := exec.Command(cfg.Target, "--update-health-file", cfg.Health)
	err = newProcess.Start()
	if err != nil {
		return rollbackInstall(cfg, backup, nil, err)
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
				return nil
			}
		case <-deadline.C:
			_ = started.Kill()
			return rollbackInstall(cfg, backup, started, errors.New("新版启动检查超时，已恢复原版本"))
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
	if err != nil || !strings.EqualFold(filepath.Base(target), AssetName) {
		return errors.New("更新目标路径无效")
	}
	staged, err := filepath.Abs(cfg.Staged)
	if err != nil || !samePath(staged, filepath.Join(filepath.Dir(target), ".LanProjectSync-update.tmp.exe")) {
		return errors.New("待安装文件路径无效")
	}
	health, err := filepath.Abs(cfg.Health)
	if err != nil || !pathWithin(data, health) || !strings.HasPrefix(strings.ToLower(filepath.Base(health)), "update-started-") || !strings.HasSuffix(strings.ToLower(health), ".marker") {
		return errors.New("更新启动标记路径无效")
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
