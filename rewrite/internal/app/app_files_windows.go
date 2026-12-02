//go:build windows

package app

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"
)

func platformFileRoots() []FileRoot {
	roots := []FileRoot{}
	mask, _ := windows.GetLogicalDrives()
	for i := 0; i < 26; i++ {
		if mask&(1<<uint(i)) == 0 {
			continue
		}
		drive := string(rune('A'+i)) + `:\`
		roots = append(roots, FileRoot{ID: "drive:" + drive, Name: drive, Path: drive, Kind: "drive", Writable: true})
	}
	return roots
}

func isCrossDeviceRenameError(err error) bool {
	return errors.Is(err, windows.ERROR_NOT_SAME_DEVICE)
}

func isLocalFileLink(info fs.FileInfo) bool {
	attributes, ok := info.Sys().(*syscall.Win32FileAttributeData)
	return info.Mode()&os.ModeSymlink != 0 || ok && attributes.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0
}

func localPathKey(p string) string {
	return strings.ToLower(filepath.Clean(p))
}

func sameLocalPath(a, b string) bool {
	return strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
}

func sameOrDescendantNative(src, dst string) bool {
	s := filepath.Clean(src)
	d := filepath.Clean(dst)
	if strings.EqualFold(s, d) {
		return true
	}
	prefix := strings.ToLower(s)
	if !strings.HasSuffix(prefix, string(filepath.Separator)) {
		prefix += string(filepath.Separator)
	}
	return strings.HasPrefix(strings.ToLower(d), prefix)
}
