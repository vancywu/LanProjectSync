//go:build !windows

package engine

import (
	"errors"
	"os"
	"syscall"
)

func retryableFileError(err error) bool {
	if err == nil || errors.Is(err, os.ErrNotExist) {
		return false
	}
	return errors.Is(err, os.ErrPermission) || errors.Is(err, syscall.EBUSY)
}

func isOSNotDirectoryError(err error) bool {
	return err != nil && errors.Is(err, syscall.ENOTDIR)
}
