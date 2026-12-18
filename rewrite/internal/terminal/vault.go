package terminal

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
)

// Only outgoing capabilities need secrecy. Server grants store their hashes.
// DPAPI binds these credentials to the current Windows user's profile.
var ErrVaultUnsupported = errors.New("此平台不支持安全保存终端凭据")

type Vault struct {
	mu     sync.Mutex
	path   string
	values map[string]string
}

func OpenVault(data string) (*Vault, error) {
	v := &Vault{path: filepath.Join(data, "terminal-credentials.dat"), values: map[string]string{}}
	raw, err := os.ReadFile(v.path)
	if os.IsNotExist(err) {
		return v, nil
	}
	if err != nil {
		return nil, err
	}
	raw, err = unprotect(raw)
	if err != nil {
		return nil, errors.New("无法解密终端凭据，请使用原 Windows 用户启动软件")
	}
	if err = json.Unmarshal(raw, &v.values); err != nil {
		return nil, err
	}
	if v.values == nil {
		v.values = map[string]string{}
	}
	return v, nil
}
func (v *Vault) Get(pin string) (string, error) {
	return v.get(pin, "")
}

func (v *Vault) GetSyncToken(deviceID, pin string) (string, error) {
	if deviceID == "" {
		return "", errors.New("对端设备标识无效")
	}
	return v.get("sync:device:"+deviceID, "sync:"+pin)
}

func (v *Vault) get(key, legacy string) (string, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if value := v.values[key]; validSecret(value) {
		return value, nil
	}
	if value := v.values[legacy]; legacy != "" && validSecret(value) {
		v.values[key] = value
		if err := v.saveLocked(); err != nil {
			delete(v.values, key)
			return "", err
		}
		return value, nil
	}
	value := Secret()
	v.values[key] = value
	if err := v.saveLocked(); err != nil {
		delete(v.values, key)
		return "", err
	}
	return value, nil
}

func (v *Vault) saveLocked() error {
	raw, err := json.Marshal(v.values)
	if err != nil {
		return err
	}
	return WriteProtectedFile(v.path, raw)
}

// ReadProtectedFile reads credentials encrypted by the platform vault.
func ReadProtectedFile(path string) ([]byte, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return unprotect(raw)
}

// WriteProtectedFile atomically replaces a credential file after encrypting it.
func WriteProtectedFile(path string, raw []byte) error {
	sealed, err := protect(raw)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".credentials-*")
	if err != nil {
		return err
	}
	temp := f.Name()
	defer os.Remove(temp)
	if _, err = f.Write(sealed); err == nil {
		err = f.Sync()
	}
	closed := f.Close()
	if err != nil {
		return err
	}
	if closed != nil {
		return closed
	}
	return os.Rename(temp, path)
}
