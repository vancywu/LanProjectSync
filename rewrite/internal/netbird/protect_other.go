//go:build !windows && !darwin

package netbird

import (
	"errors"
	"os"
)

func protect([]byte) ([]byte, error) {
	return nil, errors.New("NetBird 本机身份保护仅支持 Windows")
}

func unprotect([]byte) ([]byte, error) {
	return nil, errors.New("NetBird 本机身份保护仅支持 Windows")
}

func replacePrivateFile(source, target string) error { return os.Rename(source, target) }
