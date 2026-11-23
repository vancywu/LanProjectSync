//go:build windows

package engine

import (
	"os"
	"path/filepath"
)

func renameRoot(root *os.Root, oldname, newname string) error {
	oldLocal, err := RootName(filepath.ToSlash(oldname))
	if err != nil {
		return err
	}
	newLocal, err := RootName(filepath.ToSlash(newname))
	if err != nil {
		return err
	}
	return os.Rename(filepath.Join(root.Name(), oldLocal), filepath.Join(root.Name(), newLocal))
}
