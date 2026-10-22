package main

import (
	"os"
	"time"
)

// quarantineCorruptStore preserves an unreadable JSON store instead of silently
// overwriting it on the next save. A support bundle still contains the
// .corrupt-* file only if the user explicitly includes it; the normal
// diagnostics bundle intentionally lists only known stores.
func (a *App) quarantineCorruptStore(path, reason string) {
	if _, err := os.Stat(path); err != nil {
		return
	}
	target := path + ".corrupt-" + time.Now().Format("20060102-150405")
	if err := os.Rename(path, target); err != nil {
		a.Log("无法隔离损坏的存储文件 " + path + "：" + err.Error())
		return
	}
	a.Log("存储文件损坏，已隔离为 " + target + "：" + reason)
	a.LogEvent("error", "storage.quarantined", reason, map[string]any{"source": path, "backup": target})
}
