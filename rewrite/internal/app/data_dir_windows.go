//go:build windows

package app

import (
	"fmt"
	"os"
	"path/filepath"
)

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

func legacyBaseDir() string {
	if local := os.Getenv("LOCALAPPDATA"); local != "" {
		return local
	}
	home, _ := os.UserHomeDir()
	return home
}

func legacyDataDirs(local string) []string {
	return []string{
		filepath.Join(local, "GeneralStore"),
		filepath.Join(local, "LanProjectSync-Go"),
		filepath.Join(local, "LanProjectSync"),
	}
}

func installedFrontendDir() string {
	executable, err := os.Executable()
	if err != nil {
		return ""
	}
	if resolved, resolveErr := filepath.EvalSymlinks(executable); resolveErr == nil {
		executable = resolved
	}
	return filepath.Join(filepath.Dir(executable), "frontend", "dist")
}
