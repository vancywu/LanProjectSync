package app

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

type frontendAssetFS struct {
	mu   sync.RWMutex
	base fs.FS
	root string
}

func newFrontendAssetFS(base fs.FS) *frontendAssetFS { return &frontendAssetFS{base: base} }

func (a *frontendAssetFS) SetRoot(root string) error {
	if root != "" {
		info, err := os.Lstat(filepath.Join(root, "index.html"))
		if err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
			return errors.New("界面资源目录无效")
		}
		root, err = filepath.Abs(root)
		if err != nil {
			return err
		}
	}
	a.mu.Lock()
	a.root = root
	a.mu.Unlock()
	return nil
}

func (a *frontendAssetFS) Open(name string) (fs.File, error) {
	if !fs.ValidPath(name) || strings.ContainsAny(name, `:\`) {
		return nil, fs.ErrInvalid
	}
	a.mu.RLock()
	root := a.root
	a.mu.RUnlock()
	if root != "" {
		local := root
		safe := true
		for _, part := range strings.Split(name, "/") {
			local = filepath.Join(local, part)
			info, err := os.Lstat(local)
			if err != nil || info.Mode()&os.ModeSymlink != 0 {
				safe = false
				break
			}
		}
		if safe {
			if info, err := os.Stat(local); err == nil && info.Mode().IsRegular() {
				return os.Open(local)
			}
		}
	}
	return a.base.Open(name)
}

func validFrontendRoot(root string) (bool, error) {
	info, err := os.Lstat(filepath.Join(root, "index.html"))
	if err != nil {
		return false, err
	}
	return info.Mode().IsRegular() && info.Mode()&os.ModeSymlink == 0, nil
}
