//go:build darwin

package netbird

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
)

var (
	darwinNetbirdMagic = []byte("GSN1")
	netbirdKeyMu       sync.Mutex
	netbirdKeyPathFunc = defaultNetbirdKeyPath
)

func defaultNetbirdKeyPath() (string, error) {
	cfgDir, err := os.UserConfigDir()
	if err != nil || cfgDir == "" {
		return "", errors.New("无法定位用户配置目录")
	}
	return filepath.Join(cfgDir, "GeneralStore", ".netbird-key"), nil
}

func loadOrCreateNetbirdKey() ([]byte, error) {
	netbirdKeyMu.Lock()
	defer netbirdKeyMu.Unlock()

	keyPath, err := netbirdKeyPathFunc()
	if err != nil {
		return nil, err
	}
	if existing, err := os.ReadFile(keyPath); err == nil {
		if len(existing) != 32 {
			return nil, errors.New("NetBird 本机保护密钥损坏")
		}
		return existing, nil
	} else if !os.IsNotExist(err) {
		return nil, err
	}

	if err := os.MkdirAll(filepath.Dir(keyPath), 0700); err != nil {
		return nil, err
	}
	key := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, key); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(keyPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		if os.IsExist(err) {
			existing, readErr := os.ReadFile(keyPath)
			if readErr != nil {
				return nil, readErr
			}
			if len(existing) != 32 {
				return nil, errors.New("NetBird 本机保护密钥损坏")
			}
			return existing, nil
		}
		return nil, err
	}
	_, writeErr := f.Write(key)
	syncErr := f.Sync()
	closeErr := f.Close()
	if writeErr != nil || syncErr != nil || closeErr != nil {
		_ = os.Remove(keyPath)
		if writeErr != nil {
			return nil, writeErr
		}
		if syncErr != nil {
			return nil, syncErr
		}
		return nil, closeErr
	}
	return key, nil
}

func protect(raw []byte) ([]byte, error) {
	if len(raw) == 0 {
		return nil, errors.New("空密钥")
	}
	key, err := loadOrCreateNetbirdKey()
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, err
	}
	out := make([]byte, 0, len(darwinNetbirdMagic)+len(nonce)+len(raw)+gcm.Overhead())
	out = append(out, darwinNetbirdMagic...)
	out = append(out, nonce...)
	out = gcm.Seal(out, nonce, raw, darwinNetbirdMagic)
	return out, nil
}

func unprotect(raw []byte) ([]byte, error) {
	if len(raw) == 0 {
		return nil, errors.New("空密钥")
	}
	key, err := loadOrCreateNetbirdKey()
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	headerLen := len(darwinNetbirdMagic) + gcm.NonceSize()
	if len(raw) <= headerLen || !bytes.Equal(raw[:len(darwinNetbirdMagic)], darwinNetbirdMagic) {
		return nil, errors.New("NetBird 本机加密身份格式无效")
	}
	nonce := raw[len(darwinNetbirdMagic):headerLen]
	ciphertext := raw[headerLen:]
	plain, err := gcm.Open(nil, nonce, ciphertext, darwinNetbirdMagic)
	if err != nil {
		return nil, fmt.Errorf("NetBird 本机身份解密失败：%w", err)
	}
	return plain, nil
}

func replacePrivateFile(source, target string) error {
	return os.Rename(source, target)
}
