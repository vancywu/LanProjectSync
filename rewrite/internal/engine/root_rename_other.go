//go:build !windows

package engine

import "os"

func renameRoot(root *os.Root, oldname, newname string) error {
	return root.Rename(oldname, newname)
}
