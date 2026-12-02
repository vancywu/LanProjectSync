//go:build !darwin

package engine

import "os"

func cloneFileNoFollow(src, dst string, mode os.FileMode) bool {
	return false
}
