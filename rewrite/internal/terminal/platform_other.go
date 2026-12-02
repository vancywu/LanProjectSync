//go:build !windows && !darwin

package terminal

import "errors"

func Supported() bool { return false }
func startConsole(string, string, int, int) (console, error) {
	return nil, errors.New("此设备不支持 Windows 终端")
}
func protect([]byte) ([]byte, error) {
	return nil, ErrVaultUnsupported
}
func unprotect([]byte) ([]byte, error) {
	return nil, ErrVaultUnsupported
}
