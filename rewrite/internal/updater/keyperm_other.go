//go:build !windows

package updater

import "os"

func SecurePrivate(path string) error { return os.Chmod(path, 0600) }
