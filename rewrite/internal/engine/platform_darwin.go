//go:build darwin

package engine

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

func replaceFile(from, to string) error {
	return os.Rename(from, to)
}

func linked(path string, info os.FileInfo) bool {
	if info == nil {
		var err error
		info, err = os.Lstat(path)
		if err != nil {
			return true
		}
	}
	return info.Mode()&os.ModeSymlink != 0
}

func enumeratedLink(path string, info os.FileInfo) bool {
	if info != nil {
		return info.Mode()&os.ModeSymlink != 0
	}
	return linked(path, info)
}

func statIdentity(info os.FileInfo) string {
	if info == nil {
		return ""
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || st == nil {
		return ""
	}
	return fmt.Sprintf("%d|%d|%d.%09d", st.Dev, st.Ino, st.Ctimespec.Sec, st.Ctimespec.Nsec)
}

func identity(path string, info os.FileInfo) string {
	if path != "" {
		if current, err := os.Lstat(path); err == nil {
			return statIdentity(current)
		}
		return ""
	}
	return statIdentity(info)
}

func identityFile(file *os.File) string {
	if file == nil {
		return ""
	}
	info, err := file.Stat()
	if err != nil {
		return ""
	}
	return statIdentity(info)
}

func diskFree(path string) (uint64, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0, err
	}
	if st.Bsize <= 0 {
		return 0, nil
	}
	return st.Bavail * uint64(st.Bsize), nil
}

func objectIdentity(path string, info os.FileInfo) string {
	return objectIdentityValue(identity(path, info))
}

func objectIdentityFromFile(file *os.File, info os.FileInfo) string {
	return objectIdentityValue(identityFile(file))
}

func objectIdentityValue(value string) string {
	if i := len(value) - 1; i >= 0 {
		for ; i >= 0; i-- {
			if value[i] == '|' {
				return value[:i]
			}
		}
	}
	return value
}

func longPath(path string) string {
	return path
}

func sameNativePath(a, b string) bool {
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

func nativePathKey(path string) string {
	return filepath.Clean(path)
}
