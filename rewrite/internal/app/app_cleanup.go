package app

import (
	"os"
	"path/filepath"
)

// cleanupLegacySnapshots removes stores from the pre-0.12.7 source-copy strategy.
// Those copies were only an optimization; every reference was removed with the
// read-time validation rewrite, so leaving multi-gigabyte clones behind would be
// pure waste.
func cleanupLegacySnapshots(data string) []string {
	removed := make([]string, 0, 3)
	for _, name := range []string{"pending-snapshots.json", "source-snapshots.json"} {
		path := filepath.Join(data, name)
		if err := os.Remove(path); err == nil {
			removed = append(removed, path)
		}
	}
	staging := filepath.Join(data, "staged-snapshots")
	if info, err := os.Lstat(staging); err == nil && info.IsDir() && !linkedPath(staging) {
		if err := os.RemoveAll(staging); err == nil {
			removed = append(removed, staging)
		}
	}
	return removed
}

func linkedPath(path string) bool {
	info, err := os.Lstat(path)
	if err != nil {
		return true
	}
	return info.Mode()&os.ModeSymlink != 0
}
