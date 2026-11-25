package engine

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// resolveTerminalDir turns a project-relative directory into a validated
// absolute working directory. Terminal creation must never escape the shared
// project root, otherwise a crafted path could open a shell anywhere on the
// host.
func resolveTerminalDir(root, relative string) (string, error) {
	root = strings.TrimSpace(root)
	if root == "" {
		return "", fmt.Errorf("终端目录不可用")
	}
	base, err := filepath.Abs(root)
	if err != nil {
		return "", fmt.Errorf("项目目录无效")
	}
	info, err := os.Stat(base)
	if err != nil || !info.IsDir() {
		return "", fmt.Errorf("项目目录不存在")
	}

	relative = strings.TrimSpace(strings.ReplaceAll(relative, "\\", "/"))
	if relative == "" || relative == "." {
		return base, nil
	}
	if len(relative) > 4096 || strings.HasPrefix(relative, "/") {
		return "", fmt.Errorf("终端目录无效")
	}
	native := filepath.FromSlash(relative)
	if filepath.IsAbs(native) || filepath.VolumeName(native) != "" {
		return "", fmt.Errorf("终端目录无效")
	}
	clean := filepath.Clean(native)
	if clean == ".." || strings.HasPrefix(clean, ".."+string(os.PathSeparator)) {
		return "", fmt.Errorf("终端目录无效")
	}
	full := filepath.Join(base, clean)
	rel, err := filepath.Rel(base, full)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return "", fmt.Errorf("终端目录无效")
	}
	safeRoot, err := OpenSafeRoot(base)
	if err != nil {
		return "", fmt.Errorf("终端目录不存在")
	}
	defer safeRoot.Close()
	if clean != "." {
		slashRel := filepath.ToSlash(clean)
		if _, err := RootSafe(safeRoot, slashRel); err != nil {
			return "", fmt.Errorf("终端目录无效")
		}
		info, err = safeRoot.Lstat(slashRel)
		if err != nil || !info.IsDir() || linked(full, info) {
			return "", fmt.Errorf("终端目录不存在")
		}
		return full, nil
	}
	info, err = os.Lstat(base)
	if err != nil || !info.IsDir() || linked(base, info) {
		return "", fmt.Errorf("终端目录不存在")
	}
	return full, nil
}
