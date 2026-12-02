//go:build !windows

package engine

import "os"

// copyWindowsACL preserves existing execute bits when replacing an existing
// regular file on POSIX platforms where staged files are created with 0600.
func copyWindowsACL(source, destination string) error {
	if source == destination {
		return nil
	}
	srcInfo, err := os.Lstat(source)
	if err != nil || !srcInfo.Mode().IsRegular() {
		return nil
	}
	execBits := srcInfo.Mode().Perm() & 0111
	if execBits == 0 {
		return nil
	}
	dstInfo, err := os.Lstat(destination)
	if err != nil || !dstInfo.Mode().IsRegular() {
		return err
	}
	return os.Chmod(destination, dstInfo.Mode().Perm()|execBits)
}
