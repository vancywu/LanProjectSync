//go:build darwin

package engine

/*
#include <stdlib.h>
#include <sys/clonefile.h>
*/
import "C"

import (
	"os"
	"unsafe"
)

func cloneFileNoFollow(src, dst string, mode os.FileMode) bool {
	if src == "" || dst == "" {
		return false
	}
	// Verify src is a regular non-symlink file before cloning so CLONE_NOFOLLOW
	// never clones a symlink object onto dst.
	info, err := os.Lstat(src)
	if err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
		return false
	}
	cSrc := C.CString(src)
	cDst := C.CString(dst)
	defer C.free(unsafe.Pointer(cSrc))
	defer C.free(unsafe.Pointer(cDst))
	if C.clonefile(cSrc, cDst, C.CLONE_NOFOLLOW) != 0 {
		return false
	}
	if err := os.Chmod(dst, mode); err != nil {
		_ = os.Remove(dst)
		return false
	}
	return true
}
