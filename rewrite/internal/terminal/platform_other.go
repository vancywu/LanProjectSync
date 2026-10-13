//go:build !windows

package terminal

import "errors"

func Supported() bool { return false }
func startConsole(string, string, int, int) (console, error) {
	return nil, errors.New("此设备不支持 Windows 终端")
}
func protect([]byte) ([]byte, error) {
	return nil, errors.New("此平台不支持安全保存终端凭据")
}
func unprotect([]byte) ([]byte, error) {
	return nil, errors.New("此平台不支持安全读取终端凭据")
}
