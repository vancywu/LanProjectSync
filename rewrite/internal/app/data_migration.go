package app

import (
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"lanprojectsync/internal/engine"
)

const installDataDirName = "data"

// DefaultDataDir keeps portable installs self-contained. The normal installer
// uses a per-user Programs directory, so this location is writable without
// elevation and survives application upgrades.
func DefaultDataDir() (string, error) {
	executable, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("定位安装目录失败：%w", err)
	}
	if resolved, resolveErr := filepath.EvalSymlinks(executable); resolveErr == nil {
		executable = resolved
	}
	root, err := filepath.Abs(filepath.Dir(executable))
	if err != nil {
		return "", err
	}
	return filepath.Join(root, installDataDirName), nil
}

func legacyDataDirs(local string) []string {
	return []string{
		filepath.Join(local, "GeneralStore"),
		filepath.Join(local, "LanProjectSync-Go"),
		filepath.Join(local, "LanProjectSync"),
	}
}

func safeLegacyDataDirs(data string, legacyDirs []string) []string {
	installRoot := filepath.Dir(filepath.Clean(data))
	filtered := make([]string, 0, len(legacyDirs))
	for _, old := range legacyDirs {
		// A portable install may itself live in %LOCALAPPDATA%\\GeneralStore.
		// Never treat its install root, data directory, or a parent of either as
		// a legacy data directory.
		if pathsOverlap(old, installRoot) || pathsOverlap(old, data) {
			continue
		}
		filtered = append(filtered, old)
	}
	return filtered
}

func pathsOverlap(a, b string) bool {
	contains := func(root, candidate string) bool {
		root, rootErr := filepath.Abs(filepath.Clean(root))
		candidate, candidateErr := filepath.Abs(filepath.Clean(candidate))
		if rootErr != nil || candidateErr != nil {
			return false
		}
		rel, err := filepath.Rel(root, candidate)
		if err != nil {
			return false
		}
		return rel == "." || rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
	}
	return contains(a, b) || contains(b, a)
}

// prepareLegacyData keeps current files authoritative, fills missing files
// from older directories in priority order, and uses a same-volume rename when
// possible. Cleanup happens only after the app has loaded its settings and
// opened its device certificate successfully.
func prepareLegacyData(data string, legacyDirs []string) (bool, error) {
	legacyDirs = safeLegacyDataDirs(data, legacyDirs)
	dataExists, err := checkedDirectory(data)
	if err != nil {
		return false, fmt.Errorf("检查 GeneralStore 数据目录失败：%w", err)
	}

	found := false
	for _, old := range legacyDirs {
		exists, err := checkedDirectory(old)
		if err != nil {
			return false, fmt.Errorf("检查旧数据目录失败：%w", err)
		}
		found = found || exists
	}
	if !found {
		return false, nil
	}
	if !dataExists {
		for _, old := range legacyDirs {
			exists, err := checkedDirectory(old)
			if err != nil {
				return true, err
			}
			if !exists {
				continue
			}
			if err := os.Rename(old, data); err == nil {
				dataExists = true
				break
			}
			break
		}
	}
	if !dataExists {
		if err := os.MkdirAll(data, 0700); err != nil {
			return true, fmt.Errorf("创建 GeneralStore 数据目录失败：%w", err)
		}
	}

	for _, old := range legacyDirs {
		exists, err := checkedDirectory(old)
		if err != nil {
			return true, err
		}
		if !exists {
			continue
		}
		if !validDevicePair(data) && validDevicePair(old) {
			if err := installDevicePair(old, data); err != nil {
				return true, fmt.Errorf("迁移设备证书失败：%w", err)
			}
		}
		if err := mergeLegacyDirectory(old, data); err != nil {
			return true, fmt.Errorf("迁移旧数据目录 %s 失败：%w", filepath.Base(old), err)
		}
	}
	if err := removeObsoletePythonCache(data); err != nil {
		return true, fmt.Errorf("清理旧版可重建扫描缓存失败：%w", err)
	}
	if err := quarantineUnusableSettings(data); err != nil {
		return true, fmt.Errorf("保留损坏的旧版设置失败：%w", err)
	}

	if err := restoreSettingsBackup(data); err != nil {
		return true, fmt.Errorf("恢复 GeneralStore 设置备份失败：%w", err)
	}
	return true, nil
}

func checkedDirectory(path string) (bool, error) {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return false, fmt.Errorf("%s 不是普通目录，已停止自动迁移", path)
	}
	return true, nil
}

func mergeLegacyDirectory(source, destination string) error {
	return mergeLegacyDirectoryLevel(source, destination, true)
}

func mergeLegacyDirectoryLevel(source, destination string, dataRoot bool) error {
	entries, err := os.ReadDir(source)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if dataRoot && (entry.Name() == "pending-snapshots.json" || entry.Name() == "source-snapshots.json" || entry.Name() == "staged-snapshots") {
			// These whole-tree source copies are obsolete in 0.12.7. Do not
			// duplicate potentially hundreds of gigabytes during migration;
			// the legacy directory cleanup removes them after startup succeeds.
			continue
		}
		src := filepath.Join(source, entry.Name())
		dst := filepath.Join(destination, entry.Name())
		info, err := os.Lstat(src)
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("旧目录包含符号链接：%s", src)
		}

		if entry.Name() == "settings.json" {
			if settingsUsable(dst) || settingsRecoverable(destination) {
				continue
			}
			if !settingsUsable(src) {
				if info.Mode().IsRegular() {
					corrupt := dst + ".corrupt-legacy-" + time.Now().UTC().Format("20060102T150405.000000000Z")
					if err := moveFile(src, corrupt, info.Mode().Perm()); err != nil {
						return err
					}
				}
				continue
			}
			if _, err := os.Lstat(dst); err == nil {
				quarantine := dst + ".corrupt-migration-" + time.Now().UTC().Format("20060102T150405.000000000Z")
				if err := os.Rename(dst, quarantine); err != nil {
					return err
				}
			} else if !os.IsNotExist(err) {
				return err
			}
			if err := moveFile(src, dst, info.Mode().Perm()); err != nil {
				return err
			}
			continue
		}
		if entry.Name() == "device.crt" || entry.Name() == "device.key" {
			continue
		}

		if info.IsDir() {
			dstInfo, statErr := os.Lstat(dst)
			if os.IsNotExist(statErr) {
				if err := os.Rename(src, dst); err == nil {
					continue
				}
				if err := os.MkdirAll(dst, info.Mode().Perm()); err != nil {
					return err
				}
				if err := mergeLegacyDirectoryLevel(src, dst, false); err != nil {
					return err
				}
				continue
			}
			if statErr != nil {
				return statErr
			}
			if dstInfo.Mode()&os.ModeSymlink != 0 {
				return fmt.Errorf("GeneralStore 包含符号链接：%s", dst)
			}
			if dstInfo.IsDir() {
				if err := mergeLegacyDirectoryLevel(src, dst, false); err != nil {
					return err
				}
			}
			continue
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("旧目录包含不支持的文件类型：%s", src)
		}
		if _, err := os.Lstat(dst); os.IsNotExist(err) {
			if err := moveFile(src, dst, info.Mode().Perm()); err != nil {
				return err
			}
		} else if err != nil {
			return err
		}
	}
	return nil
}
func moveFile(source, destination string, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(destination), 0700); err != nil {
		return err
	}
	if _, err := os.Lstat(destination); err == nil {
		return os.ErrExist
	} else if !os.IsNotExist(err) {
		return err
	}
	if err := os.Rename(source, destination); err == nil {
		return nil
	}
	if err := copyFileExclusive(source, destination, mode); err != nil {
		return err
	}
	return os.Remove(source)
}

func copyFileExclusive(source, destination string, mode os.FileMode) error {
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.CreateTemp(filepath.Dir(destination), ".generalstore-migrate-*")
	if err != nil {
		return err
	}
	temp := out.Name()
	defer os.Remove(temp)
	if err := out.Chmod(mode); err != nil {
		_ = out.Close()
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	if err := out.Sync(); err != nil {
		_ = out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	if _, err := os.Lstat(destination); err == nil {
		return os.ErrExist
	} else if !os.IsNotExist(err) {
		return err
	}
	return os.Rename(temp, destination)
}

func validDevicePair(root string) bool {
	for _, name := range []string{"device.crt", "device.key"} {
		info, err := os.Lstat(filepath.Join(root, name))
		if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			return false
		}
	}
	_, err := tls.LoadX509KeyPair(filepath.Join(root, "device.crt"), filepath.Join(root, "device.key"))
	return err == nil
}

func removeObsoletePythonCache(data string) error {
	path := filepath.Join(data, "scan-cache.sqlite3")
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return fmt.Errorf("%s 不是普通缓存文件", path)
	}
	return os.Remove(path)
}

func installDevicePair(source, destination string) error {
	temp, err := os.MkdirTemp(destination, ".device-migration-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(temp)
	for _, name := range []string{"device.crt", "device.key"} {
		src := filepath.Join(source, name)
		dst := filepath.Join(temp, name)
		info, err := os.Stat(src)
		if err != nil {
			return err
		}
		if err := copyFileExclusive(src, dst, info.Mode().Perm()); err != nil {
			return err
		}
	}
	if _, err := tls.LoadX509KeyPair(filepath.Join(temp, "device.crt"), filepath.Join(temp, "device.key")); err != nil {
		return fmt.Errorf("来源目录中的证书和私钥无法配对：%w", err)
	}

	stamp := time.Now().UTC().Format("20060102T150405.000000000Z")
	for _, name := range []string{"device.crt", "device.key"} {
		dst := filepath.Join(destination, name)
		if _, err := os.Lstat(dst); err == nil {
			quarantine := dst + ".invalid-migration-" + stamp
			if err := os.Rename(dst, quarantine); err != nil {
				return err
			}
		} else if !os.IsNotExist(err) {
			return err
		}
	}
	for _, name := range []string{"device.crt", "device.key"} {
		if err := os.Rename(filepath.Join(temp, name), filepath.Join(destination, name)); err != nil {
			return err
		}
	}
	if !validDevicePair(destination) {
		return fmt.Errorf("迁移后的证书和私钥无法配对")
	}
	return nil
}

func settingsUsable(path string) bool {
	info, err := os.Lstat(path)
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return false
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	var cfg engine.Config
	if json.Unmarshal(raw, &cfg) != nil {
		return false
	}
	code := strings.TrimSpace(cfg.Code)
	return strings.TrimSpace(cfg.ID) != "" && strings.TrimSpace(cfg.Name) != "" && len(code) >= 16 && len(code) <= 128
}

func settingsRecoverable(root string) bool {
	settings := filepath.Join(root, "settings.json")
	raw, err := os.ReadFile(settings)
	if err != nil {
		return false
	}
	var cfg engine.Config
	if json.Unmarshal(raw, &cfg) == nil {
		return false
	}
	return settingsUsable(settings + ".bak")
}

func quarantineUnusableSettings(root string) error {
	if settingsUsable(filepath.Join(root, "settings.json")) || settingsRecoverable(root) {
		return nil
	}
	settings := filepath.Join(root, "settings.json")
	if _, err := os.Lstat(settings); os.IsNotExist(err) {
		return nil
	} else if err != nil {
		return err
	}
	quarantine := settings + ".corrupt-migration-" + time.Now().UTC().Format("20060102T150405.000000000Z")
	return os.Rename(settings, quarantine)
}

func restoreSettingsBackup(root string) error {
	settings := filepath.Join(root, "settings.json")
	if _, err := os.Lstat(settings); err == nil {
		return nil
	} else if !os.IsNotExist(err) {
		return err
	}
	backup := settings + ".bak"
	if !settingsUsable(backup) {
		return nil
	}
	info, err := os.Stat(backup)
	if err != nil {
		return err
	}
	return moveFile(backup, settings, info.Mode().Perm())
}

func generalStoreComplete(data string) bool {
	return settingsUsable(filepath.Join(data, "settings.json")) && validDevicePair(data)
}

func cleanupLegacyData(local, data string, legacyDirs []string) error {
	if !generalStoreComplete(data) {
		return fmt.Errorf("GeneralStore 设置或设备证书尚未完整，保留旧数据目录")
	}
	legacyDirs = safeLegacyDataDirs(data, legacyDirs)
	var failures []string
	for _, old := range legacyDirs {
		if !strings.EqualFold(filepath.Clean(filepath.Dir(old)), filepath.Clean(local)) {
			failures = append(failures, "拒绝清理非用户数据目录："+old)
			continue
		}
		name := filepath.Base(old)
		if !strings.EqualFold(name, "GeneralStore") && !strings.EqualFold(name, "LanProjectSync-Go") && !strings.EqualFold(name, "LanProjectSync") {
			failures = append(failures, "拒绝清理非旧版目录："+old)
			continue
		}
		exists, err := checkedDirectory(old)
		if err != nil {
			failures = append(failures, err.Error())
			continue
		}
		if exists {
			if err := os.RemoveAll(old); err != nil {
				failures = append(failures, fmt.Sprintf("清理 %s 失败：%v", name, err))
			}
		}
	}
	if len(failures) > 0 {
		return fmt.Errorf("%s", strings.Join(failures, "；"))
	}
	return nil
}
