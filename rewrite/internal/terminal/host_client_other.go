//go:build !windows

package terminal

import (
	"errors"
	"time"
)

func discoverTermHostBinary() string { return "" }

func cleanupStaleTermHostDirs(string, map[string]bool) {}

func spawnHostedSession(string, string, string, View, string, func()) (managedSession, error) {
	return nil, errors.New("此设备不支持独立终端宿主")
}

func attachHostedSession(persistedSession, func()) (managedSession, error) {
	return nil, errors.New("此设备不支持独立终端宿主")
}

func RunHostFromStdin() error {
	return errors.New("此设备不支持独立终端宿主")
}

func hostRetentionCheck(time.Time, time.Time) bool { return false }
