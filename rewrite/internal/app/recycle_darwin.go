//go:build darwin

package app

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework Foundation
#import <Foundation/Foundation.h>
#include <stdlib.h>
#include <string.h>

static int lps_trash_path(const char *path, char **err_out) {
	@autoreleasepool {
		NSString *nsPath = [[NSFileManager defaultManager] stringWithFileSystemRepresentation:path length:strlen(path)];
		if (!nsPath) {
			if (err_out) {
				*err_out = strdup("路径编码无效");
			}
			return 0;
		}
		NSURL *url = [NSURL fileURLWithPath:nsPath];
		NSError *error = nil;
		BOOL ok = [[NSFileManager defaultManager] trashItemAtURL:url resultingItemURL:nil error:&error];
		if (!ok) {
			const char *desc = error ? [[error localizedDescription] UTF8String] : "未知错误";
			if (err_out) {
				*err_out = strdup(desc ? desc : "未知错误");
			}
			return 0;
		}
		return 1;
	}
}
*/
import "C"

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unsafe"
)

func protectedLocalPath(path string) bool {
	clean := filepath.Clean(path)
	if clean == "" || clean == "." || filepath.Dir(clean) == clean {
		return true
	}
	exact := map[string]bool{
		"/":             true,
		"/System":       true,
		"/Library":      true,
		"/Applications": true,
		"/usr":          true,
		"/bin":          true,
		"/sbin":         true,
		"/etc":          true,
		"/var":          true,
		"/private":      true,
		"/private/etc":  true,
		"/private/var":  true,
		"/Volumes":      true,
		"/Users":        true,
		"/tmp":          true,
		"/private/tmp":  true,
		"/dev":          true,
		"/cores":        true,
		"/opt":          true,
	}
	if exact[clean] {
		return true
	}
	subtrees := []string{"/System", "/Library", "/usr", "/bin", "/sbin", "/etc", "/private/etc", "/dev"}
	for _, root := range subtrees {
		if clean == root || strings.HasPrefix(clean, root+"/") {
			return true
		}
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		cleanHome := filepath.Clean(home)
		if clean == cleanHome {
			return true
		}
		if a, errA := os.Lstat(clean); errA == nil {
			if b, errB := os.Lstat(cleanHome); errB == nil && os.SameFile(a, b) {
				return true
			}
		}
	}
	return false
}

// recycleLocalPath moves a file or directory to the macOS Trash via Foundation
// without triggering Finder Automation permission prompts.
func recycleLocalPath(path string) error {
	clean := filepath.Clean(path)
	if !filepath.IsAbs(clean) {
		return fmt.Errorf("只能删除绝对路径")
	}
	if protectedLocalPath(clean) {
		return fmt.Errorf("系统目录、用户主目录或根目录禁止删除")
	}
	if _, err := os.Lstat(clean); err != nil {
		return err
	}
	cPath := C.CString(clean)
	defer C.free(unsafe.Pointer(cPath))
	var cErr *C.char
	if C.lps_trash_path(cPath, &cErr) == 0 {
		msg := "移到废纸篓失败"
		if cErr != nil {
			msg = C.GoString(cErr)
			C.free(unsafe.Pointer(cErr))
		}
		return fmt.Errorf("移到废纸篓失败：%s", msg)
	}
	return nil
}
