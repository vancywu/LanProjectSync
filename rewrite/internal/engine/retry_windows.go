//go:build windows

package engine

import (
	"errors"
	"os"

	"golang.org/x/sys/windows"
)

// retryableFileError distinguishes a target that is temporarily held open or
// permission-blocked from a missing/corrupt source that a retry cannot fix.
func retryableFileError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, os.ErrNotExist) {
		return false
	}
	if errors.Is(err, os.ErrPermission) {
		return true
	}
	for _, code := range []windows.Errno{
		windows.ERROR_ACCESS_DENIED,
		windows.ERROR_SHARING_VIOLATION,
		windows.ERROR_LOCK_VIOLATION,
		windows.ERROR_BUSY,
		windows.ERROR_USER_MAPPED_FILE,
	} {
		if errors.Is(err, code) {
			return true
		}
	}
	return false
}

func isOSNotDirectoryError(err error) bool {
	// ENOTDIR aliases ERROR_PATH_NOT_FOUND on Windows, including missing directories.
	return errors.Is(err, windows.ERROR_DIRECTORY)
}
