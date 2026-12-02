//go:build darwin

package app

import (
	"fmt"
	"os"
	"path/filepath"
)

func DefaultDataDir() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("定位用户配置目录失败：%w", err)
	}
	return filepath.Join(base, "GeneralStore"), nil
}

func legacyBaseDir() string {
	return ""
}

func legacyDataDirs(string) []string {
	return nil
}

func installedFrontendDir() string {
	executable, err := os.Executable()
	if err != nil {
		return ""
	}
	if resolved, resolveErr := filepath.EvalSymlinks(executable); resolveErr == nil {
		executable = resolved
	}
	exeDir := filepath.Dir(executable)
	resources := filepath.Join(exeDir, "..", "Resources", "frontend", "dist")
	if info, statErr := os.Lstat(filepath.Join(resources, "index.html")); statErr == nil && info.Mode().IsRegular() && info.Mode()&os.ModeSymlink == 0 {
		return resources
	}
	return filepath.Join(exeDir, "frontend", "dist")
}
