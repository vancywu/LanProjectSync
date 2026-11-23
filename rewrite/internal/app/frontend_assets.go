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
	if !fs.ValidPath(name) || strings.ContainsAny(name, ":\\") {
		return nil, fs.ErrInvalid
	}
	a.mu.RLock()
	root := a.root
	a.mu.RUnlock()
	if root == "" {
		return a.base.Open(name)
	}

	file, err := os.Open(filepath.Join(root, filepath.FromSlash(name)))
	if err == nil {
		info, statErr := file.Stat()
		if statErr == nil && info.Mode().IsRegular() {
			return file, nil
		}
		_ = file.Close()
	}
	return a.base.Open(name)
}
