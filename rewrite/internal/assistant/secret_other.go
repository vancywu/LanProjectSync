//go:build !windows

package assistant

import "errors"

func protect([]byte) ([]byte, error) {
	return nil, errors.New("智能助手密钥保护仅支持 Windows")
}

func unprotect([]byte) ([]byte, error) {
	return nil, errors.New("智能助手密钥保护仅支持 Windows")
}
