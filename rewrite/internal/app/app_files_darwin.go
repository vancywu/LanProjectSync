//go:build darwin

package app

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

func platformFileRoots() []FileRoot {
	roots := []FileRoot{}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		roots = append(roots, FileRoot{ID: "home", Name: "主目录", Path: home, Kind: "home", Writable: true})
		for _, quick := range []struct {
			id    string
			label string
			dir   string
		}{
			{id: "desktop", label: "桌面", dir: "Desktop"},
			{id: "documents", label: "文稿", dir: "Documents"},
			{id: "downloads", label: "下载", dir: "Downloads"},
		} {
			p := filepath.Join(home, quick.dir)
			if info, statErr := os.Stat(p); statErr == nil && info.IsDir() {
				roots = append(roots, FileRoot{ID: "home:" + quick.id, Name: quick.label, Path: p, Kind: "home", Writable: true})
			}
		}
	}
	if entries, err := os.ReadDir("/Volumes"); err == nil {
		for _, entry := range entries {
			name := entry.Name()
			if name == "" || strings.HasPrefix(name, ".") {
				continue
			}
			full := filepath.Join("/Volumes", name)
			info, lerr := os.Lstat(full)
			if lerr != nil || info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
				continue
			}
			roots = append(roots, FileRoot{
				ID: "volume:" + name, Name: name, Path: full, Kind: "drive", Writable: true,
			})
		}
	}
	return roots
}

func isCrossDeviceRenameError(err error) bool {
	return errors.Is(err, syscall.EXDEV)
}

func isLocalFileLink(info fs.FileInfo) bool {
	return info.Mode()&os.ModeSymlink != 0
}

func localPathKey(p string) string {
	return filepath.Clean(p)
}

func sameLocalPath(a, b string) bool {
	cleanA := filepath.Clean(a)
	cleanB := filepath.Clean(b)
	if cleanA == cleanB {
		return true
	}
	ai, aErr := os.Lstat(cleanA)
	bi, bErr := os.Lstat(cleanB)
	if aErr == nil && bErr == nil {
		return os.SameFile(ai, bi)
	}
	return false
}

func sameOrDescendantNative(src, dst string) bool {
	s := filepath.Clean(src)
	d := filepath.Clean(dst)
	if sameLocalPath(s, d) {
		return true
	}
	if s == string(filepath.Separator) {
		return strings.HasPrefix(d, string(filepath.Separator))
	}
	return strings.HasPrefix(d, s+string(filepath.Separator))
}
