package engine

import (
	"os"
	"time"
)

// quarantineStore preserves an unreadable engine JSON store for offline
// inspection. The caller continues with an empty/default state.
func quarantineStore(path string) {
	if _, err := os.Stat(path); err != nil {
		return
	}
	_ = os.Rename(path, path+".corrupt-"+time.Now().Format("20060102-150405"))
}
